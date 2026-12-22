/* AmneziaWG panel — Monitoring (vanilla JS, no libraries):
   1) refresh live status and client rows from GET /monitoring/fragment;
   2) draw the short history as an SVG chart with real timestamps, axes and
      speed units.
   The server-rendered page remains readable without JS. On polling failure the
   last values stay in place and only freshness changes. The response is rendered
   by html/template; only its fixed live-section IDs are replaced, with no
   unchecked HTML assignment. */
(function () {
  'use strict';

  var chart = document.getElementById('mon-chart');
  var updated = document.getElementById('mon-updated');
  if (!chart || !updated) return;

  var freshness = document.getElementById('mon-freshness');
  var freshnessStatus = document.getElementById('mon-freshness-status');
  var freshnessLabel = document.getElementById('mon-freshness-label');
  var ageEl = document.getElementById('mon-age');
  var refresh = document.getElementById('mon-refresh');
  var refreshStatus = document.getElementById('mon-refresh-status');
  var refreshPendingText = refreshStatus ? refreshStatus.textContent : '';

  var rangeEl = document.getElementById('mon-range');
  var chartMsg = document.getElementById('mon-chart-msg');
  var summary = document.getElementById('mon-chart-summary');
  var peakEl = document.getElementById('mon-peak');
  var latestEl = document.getElementById('mon-latest');
  var historyMeta = document.getElementById('mon-history-meta');

  var none = updated.getAttribute('data-none') || '—';
  // Shared clock labeler (clock.js); the server text stays when it is absent.
  var clock = window.PanelClock || null;
  var lastSuccess = null;
  var freshnessState = 'offline';
  var lastAcceptedRequestId = 0;
  var lastHistory = [];
  var lastInterval = parseInt(chart.getAttribute('data-interval'), 10) || 10;
  // Keep physical fetches bounded while allowing one slow success to overlap a
  // later poll. A timeout signals abort; the slot remains held until fetch
  // actually settles, including on browsers without AbortController.
  var activeRequests = Object.create(null);
  var nextRequestId = 0;
  var maxActiveRequests = 2;
  var requestTimeoutMs = 45000;
  var resizeTimer = null;

  // Без перезаписи идентичного текста: role="status"-метка свежести
  // не объявляется заново на каждом цикле опроса.
  function set(node, text) { if (node && node.textContent !== text) node.textContent = text; }
  function p2(n) { return (n < 10 ? '0' : '') + n; }

  // #live-status is the page's only polite live region; reset first so an
  // identical repeated message is announced again.
  function announce(msg) {
    var live = document.getElementById('live-status');
    if (!live) return;
    live.textContent = '';
    if (msg) live.textContent = msg;
  }

  /* ---------- formats (mirror humanBytes/humanSpeed/humanUptime) ---------- */

  // Kept in parity with the server humanBytes volume formatting.
  function fmtBytes(n) {
    n = n || 0;
    if (!(n > 0)) return '0 MB';
    if (n < 1e4) return '<0.01 MB';
    var div = 1e6, unit = 'MB';
    if (n >= 1e9) { div = 1e9; unit = 'GB'; }
    var s = (n / div).toFixed(2);
    if (s.indexOf('.') >= 0) s = s.replace(/0+$/, '').replace(/\.$/, '');
    return s + ' ' + unit;
  }
  // Mbps-only display with at most two decimals; zero stays "0 Mbps" and a
  // nonzero rate below 0.01 Mbps is "<0.01 Mbps" (never a false zero or a long
  // fraction). Chart ticks use the same formatter; tiny nonzero ticks
  // intentionally collapse to "<0.01 Mbps" instead of switching units.
  function fmtSpeed(bps) {
    bps = bps || 0;
    if (!(bps > 0)) return '0 Mbps';
    var mbps = bps / 1e6;
    if (mbps < 0.01) return '<0.01 Mbps';
    var s = mbps.toFixed(2).replace(/0+$/, '').replace(/\.$/, '');
    return s + ' Mbps';
  }

  function fmtDur(sec) {
    if (!(sec >= 0)) return none;
    if (sec < 60) return Math.round(sec) + ' s';
    var mins = Math.round(sec / 60);
    var h = Math.floor(mins / 60), m = mins % 60;
    if (h >= 24) return Math.floor(h / 24) + 'd ' + p2(h % 24) + 'h ' + p2(m) + 'm';
    if (h > 0) return h + 'h ' + p2(m) + 'm';
    return m + 'm';
  }

  function parseTs(value) {
    if (!value) return null;
    var d = new Date(value);
    return isNaN(d.getTime()) ? null : d;
  }

  // Every clock display names its zone; the browser zone applies after JS.
  function zoneLabel(d) { return clock ? ' (' + clock.zone(d) + ')' : ''; }

  function fmtClock(d) {
    return p2(d.getHours()) + ':' + p2(d.getMinutes()) + ':' + p2(d.getSeconds()) + zoneLabel(d);
  }

  function fmtRange(d) {
    return p2(d.getDate()) + '.' + p2(d.getMonth() + 1) + ' ' +
      p2(d.getHours()) + ':' + p2(d.getMinutes());
  }

  function fmtAxis(d) {
    return p2(d.getHours()) + ':' + p2(d.getMinutes());
  }

  function fill2(tpl, a, b) {
    return tpl.replace('%s', a).replace('%s', b);
  }

  /* ---------- freshness ---------- */

  function ageText(ts) {
    var sec = Math.max(0, Math.floor((Date.now() - ts.getTime()) / 1000));
    if (sec < 60) {
      return (freshness.getAttribute('data-ago-seconds') || '%s').replace('%s', sec);
    }
    var min = Math.floor(sec / 60);
    if (min < 60) {
      return (freshness.getAttribute('data-ago-minutes') || '%s').replace('%s', min);
    }
    return (freshness.getAttribute('data-ago-hours') || '%s').replace('%s', Math.floor(min / 60));
  }

  function setFreshness(state, ts) {
    if (!freshness) return;
    freshnessState = state;
    var text = state === 'stale' ? freshness.getAttribute('data-stale')
      : state === 'offline' ? freshness.getAttribute('data-offline')
      : freshness.getAttribute('data-updated');
    set(freshnessLabel, text || '');
    set(updated, ts ? fmtClock(ts) : none);
    if (ageEl) {
      if (ts) {
        ageEl.hidden = false;
        ageEl.textContent = ageText(ts);
      } else {
        ageEl.hidden = true;
        ageEl.textContent = '';
      }
    }
    if (freshnessStatus) {
      freshnessStatus.className = 'status status-' +
        (state === 'stale' ? 'stale' : state === 'offline' ? 'unknown' : 'ok');
    }
    freshness.classList.toggle('is-stale', state === 'stale');
    freshness.classList.toggle('is-offline', state === 'offline');
  }

  /* ---------- history chart ---------- */

  var SVGNS = 'http://www.w3.org/2000/svg';

  function niceMax(v) {
    if (!(v > 0)) return 0;
    if (v < 1000) return Math.ceil(v / 4) * 4;
    var exp = Math.floor(Math.log10(v));
    var base = Math.pow(10, exp);
    var n = v / base;
    var step = n <= 1 ? 1 : n <= 2 ? 2 : n <= 5 ? 5 : 10;
    return step * base;
  }

  function svgEl(name) {
    return document.createElementNS(SVGNS, name);
  }

  function drawChart(points) {
    lastHistory = points || [];
    var old = chart.querySelector('svg');
    if (old) chart.removeChild(old);

    if (!points || !points.length) {
      if (chartMsg) {
        chartMsg.hidden = false;
        chartMsg.textContent = chart.getAttribute('data-empty') || none;
      }
      if (summary) summary.hidden = true;
      set(peakEl, none);
      set(latestEl, none);
      set(rangeEl, none);
      chart.setAttribute('aria-label', chart.getAttribute('data-empty') || '');
      return;
    }

    var parsed = [];
    var minTs = null, maxTs = null, maxV = 0;
    points.forEach(function (p) {
      var ts = parseTs(p.ts);
      if (!ts) return;
      var rx = p.rx_bps || 0, tx = p.tx_bps || 0;
      parsed.push({ ts: ts, rx: rx, tx: tx });
      if (!minTs || ts < minTs) minTs = ts;
      if (!maxTs || ts > maxTs) maxTs = ts;
      if (rx > maxV) maxV = rx;
      if (tx > maxV) maxV = tx;
    });

    if (!parsed.length) {
      if (chartMsg) {
        chartMsg.hidden = false;
        chartMsg.textContent = chart.getAttribute('data-empty') || none;
      }
      if (summary) summary.hidden = true;
      set(peakEl, none);
      set(latestEl, none);
      if (rangeEl) {
        var lastTpl = rangeEl.getAttribute('data-range-last');
        var spanSec = (lastInterval || 1) * points.length;
        rangeEl.textContent = lastTpl ? lastTpl.replace('%s', fmtDur(spanSec)) : none;
      }
      chart.setAttribute('aria-label', chart.getAttribute('data-empty') || '');
      return;
    }

    if (chartMsg) chartMsg.hidden = true;
    if (summary) summary.hidden = false;

    var W = Math.max(280, chart.clientWidth || 320);
    var H = 180;
    var padL = 88, padR = 10, padT = 10, padB = 26;
    var innerW = Math.max(1, W - padL - padR);
    var innerH = Math.max(1, H - padT - padB);
    var span = maxTs.getTime() - minTs.getTime();
    var yMax = niceMax(maxV);

    function xOf(p, idx) {
      if (span > 0) {
        return padL + ((p.ts.getTime() - minTs.getTime()) / span) * innerW;
      }
      return padL + (parsed.length === 1 ? innerW / 2
        : (idx / (parsed.length - 1)) * innerW);
    }

    function yOf(v) {
      if (yMax <= 0) return padT + innerH;
      return padT + innerH - (v / yMax) * innerH;
    }

    var svg = svgEl('svg');
    svg.setAttribute('viewBox', '0 0 ' + W + ' ' + H);
    svg.setAttribute('width', W);
    svg.setAttribute('height', H);
    svg.setAttribute('preserveAspectRatio', 'none');
    svg.setAttribute('aria-hidden', 'true');

    var grid = svgEl('g');
    var ticks = yMax > 0 ? [0, yMax / 4, yMax / 2, (yMax * 3) / 4, yMax] : [0];
    ticks.forEach(function (v) {
      var y = yOf(v);
      var line = svgEl('line');
      line.setAttribute('x1', padL);
      line.setAttribute('x2', W - padR);
      line.setAttribute('y1', y);
      line.setAttribute('y2', y);
      line.setAttribute('class', v === 0 ? 'chart-zero' : 'chart-grid');
      grid.appendChild(line);
    });
    svg.appendChild(grid);

    [['rx', 'spark-rx'], ['tx', 'spark-tx']].forEach(function (series) {
      var pts = [];
      parsed.forEach(function (p, idx) {
        pts.push(xOf(p, idx).toFixed(1) + ',' + yOf(p[series[0]]).toFixed(1));
      });
      var line = svgEl('polyline');
      line.setAttribute('points', pts.join(' '));
      line.setAttribute('fill', 'none');
      line.setAttribute('class', series[1]);
      line.setAttribute('vector-effect', 'non-scaling-stroke');
      svg.appendChild(line);
    });

    var axis = svgEl('g');
    axis.setAttribute('class', 'chart-axis');
    ticks.forEach(function (v) {
      var text = svgEl('text');
      text.setAttribute('x', padL - 8);
      text.setAttribute('y', yOf(v) + 4);
      text.setAttribute('text-anchor', 'end');
      text.textContent = fmtSpeed(v);
      axis.appendChild(text);
    });

    var indexes = parsed.length === 1 ? [0]
      : [0, Math.floor((parsed.length - 1) / 2), parsed.length - 1];
    var seen = Object.create(null);
    indexes.forEach(function (idx) {
      if (seen[idx]) return;
      seen[idx] = true;
      var text = svgEl('text');
      text.setAttribute('x', xOf(parsed[idx], idx));
      text.setAttribute('y', H - 6);
      text.setAttribute('text-anchor', idx === 0 ? 'start'
        : idx === parsed.length - 1 ? 'end' : 'middle');
      text.textContent = fmtAxis(parsed[idx].ts);
      axis.appendChild(text);
    });
    svg.appendChild(axis);
    chart.appendChild(svg);

    var peak = 0;
    parsed.forEach(function (p) { peak = Math.max(peak, p.rx, p.tx); });
    var last = parsed[parsed.length - 1];
    set(peakEl, fmtSpeed(peak));
    set(latestEl, '↑ ' + fmtSpeed(last.rx) + ' · ↓ ' + fmtSpeed(last.tx));

    if (rangeEl) {
      var tpl = rangeEl.getAttribute('data-range');
      rangeEl.textContent = clock
        ? clock.range(minTs, maxTs, tpl)
        : tpl ? fill2(tpl, fmtRange(minTs), fmtRange(maxTs)) : fmtRange(minTs) + '–' + fmtRange(maxTs);
    }
    if (clock && clock.ariaRange) {
      // Same clock owner as the visible range: the chart summary and #mon-range
      // keep one zone label and one range text.
      clock.ariaRange(chart, minTs, maxTs);
    } else {
      // Degraded path only (clock.js absent or a cached pre-ariaRange copy):
      // keep the previous unzoned text instead of dropping the update.
      var aria = chart.getAttribute('data-aria');
      if (aria) chart.setAttribute('aria-label', fill2(aria, fmtRange(minTs), fmtRange(maxTs)) + zoneLabel(maxTs));
    }
  }

  function updateHistory(points, intervalSec) {
    lastInterval = intervalSec || lastInterval;
    if (historyMeta) {
      var meta = historyMeta.getAttribute('data-meta');
      if (meta) {
        historyMeta.textContent = meta.replace('%s', String(points.length))
          .replace('%s', String(intervalSec));
      }
    }
    drawChart(points);
  }

  function readFragment(source) {
    var doc = new DOMParser().parseFromString(source, 'text/html');
    var state = doc.getElementById('mon-poll-state');
    var now = doc.getElementById('mon-now');
    var clients = doc.getElementById('mon-clients-panel');
    var warning = doc.getElementById('mon-runtime-warning');
    var ts = parseTs(state && state.getAttribute('data-generated-at'));
    if (!ts || !now || !clients || !warning) throw new Error('incomplete monitoring fragment');

    var points = [];
    var items = state.querySelectorAll('[data-mon-history-point]');
    for (var i = 0; i < items.length; i++) {
      points.push({
        ts: items[i].getAttribute('data-ts'),
        rx_bps: Number(items[i].getAttribute('data-rx-bps')) || 0,
        tx_bps: Number(items[i].getAttribute('data-tx-bps')) || 0
      });
    }
    return {
      doc: doc, ts: ts, points: points,
      interval: Number(state.getAttribute('data-history-interval')) || lastInterval
    };
  }

  function replaceLive(fragment) {
    var ids = ['mon-runtime-warning', 'mon-now', 'mon-clients-panel'];
    var scrollX = window.scrollX || 0, scrollY = window.scrollY || 0;
    var scrolls = [];
    var active = document.activeElement;
    var focus = null;

    ids.forEach(function (id) {
      var current = document.getElementById(id);
      var replacement = fragment.doc.getElementById(id);
      if (!current || !replacement) throw new Error('missing monitoring fragment node');
      if (current.contains && current.contains(active)) {
        focus = { id: active.id || '', region: current.id === 'mon-clients-panel' &&
          active.classList && active.classList.contains('mon-table-wrap') };
      }
      var regions = current.querySelectorAll ? current.querySelectorAll('.mon-table-wrap') : [];
      for (var i = 0; i < regions.length; i++) {
        scrolls.push({ id: id, left: regions[i].scrollLeft, top: regions[i].scrollTop });
      }
      current.replaceWith(replacement);
    });

    scrolls.forEach(function (saved) {
      var root = document.getElementById(saved.id);
      var region = root && root.querySelector('.mon-table-wrap');
      if (region) { region.scrollLeft = saved.left; region.scrollTop = saved.top; }
    });
    if (focus) {
      var target = focus.region
        ? document.querySelector('#mon-clients-panel .mon-table-wrap')
        : focus.id ? document.getElementById(focus.id) : null;
      if (target && target.focus) {
        try { target.focus({preventScroll: true}); } catch (_) { target.focus(); }
      }
    }
    if (window.scrollTo) window.scrollTo(scrollX, scrollY);

    freshness = document.getElementById('mon-freshness');
    freshnessStatus = document.getElementById('mon-freshness-status');
    freshnessLabel = document.getElementById('mon-freshness-label');
    ageEl = document.getElementById('mon-age');
    updated = document.getElementById('mon-updated');
    none = updated && updated.getAttribute('data-none') || none;
    var now = document.getElementById('mon-now');
    if (clock && now) clock.localize(now);
  }

  /* ---------- polling: cadence stays within 5–15 s ---------- */

  function update(fragment) {
    replaceLive(fragment);
    lastSuccess = fragment.ts;
    setFreshness('fresh', fragment.ts);
    updateHistory(fragment.points, fragment.interval);
  }

  function fetchData() {
    var activeCount = Object.keys(activeRequests).length;
    if (activeCount >= maxActiveRequests) return;
    var id = ++nextRequestId;
    var controller = typeof AbortController === 'function' ? new AbortController() : null;
    var xhr = !controller && typeof XMLHttpRequest === 'function' ? new XMLHttpRequest() : null;
    var request = { controller: controller, xhr: xhr, timer: null, released: false, timedOut: false };
    activeRequests[id] = request;

    function release() {
      if (request.released) return;
      request.released = true;
      if (request.timer !== null) clearTimeout(request.timer);
      delete activeRequests[id];
      if (refreshStatus && Object.keys(activeRequests).length === 0) refreshStatus.hidden = true;
    }

    request.timer = setTimeout(function () {
      request.timedOut = true;
      if (controller) controller.abort();
      else if (xhr) xhr.abort();
      if (id >= lastAcceptedRequestId &&
          (!lastSuccess || Date.now() - lastSuccess.getTime() >= requestTimeoutMs)) {
        setFreshness(lastSuccess ? 'stale' : 'offline', lastSuccess);
      }
    }, requestTimeoutMs);

    var options = { credentials: 'same-origin', cache: 'no-store' };
    if (controller) options.signal = controller.signal;
    var response = controller || !xhr ? fetch('/monitoring/fragment', options) : new Promise(function (resolve, reject) {
      xhr.open('GET', '/monitoring/fragment', true);
      xhr.withCredentials = true;
      xhr.timeout = requestTimeoutMs;
      xhr.setRequestHeader('Cache-Control', 'no-store');
      xhr.onload = function () {
        resolve({ ok: xhr.status >= 200 && xhr.status < 300, status: xhr.status, url: xhr.responseURL,
          text: function () { return Promise.resolve(xhr.responseText); } });
      };
      xhr.onerror = xhr.ontimeout = xhr.onabort = function () { reject(new Error('monitoring data request failed')); };
      xhr.send();
    });
    response
      .then(function (res) {
        if (request.timedOut || request.released) throw new Error('obsolete monitoring response');
        var path = res.url && window.location ? new URL(res.url, window.location.href).pathname : '';
        if (res.status === 401 || path === '/login' || path === '/setup') {
          if (window.location) window.location.assign(path === '/setup' ? '/setup' : '/login?next=%2Fmonitoring');
          throw new Error('monitoring session expired');
        }
        if (res.redirected || !res.ok) throw new Error('monitoring data: ' + res.status);
        return res.text();
      })
      .then(function (source) {
        if (request.released) return;
        if (request.timedOut) { release(); return; }
        var fragment;
        try {
          fragment = readFragment(source);
        } catch (_) {
          release();
          if (id >= lastAcceptedRequestId) {
            setFreshness(lastSuccess ? 'stale' : 'offline', lastSuccess);
          }
          return;
        }
        release();
        var responseTs = fragment.ts;
        // Request start order is not data freshness: a delayed older snapshot
        // must never replace a newer snapshot already displayed.
        if (lastSuccess && !responseTs) return;
        if (responseTs && lastSuccess &&
            (id <= lastAcceptedRequestId || responseTs.getTime() < lastSuccess.getTime())) {
          return;
        }
        if (responseTs) lastAcceptedRequestId = id;
        try { update(fragment); } catch (_) {
          setFreshness(lastSuccess ? 'stale' : 'offline', lastSuccess);
        }
      })
      .catch(function () {
        if (request.released) return;
        release();
        if (id >= lastAcceptedRequestId) {
          setFreshness(lastSuccess ? 'stale' : 'offline', lastSuccess);
        }
      });
  }

  function initFreshness() {
    var ts = parseTs(freshness && freshness.getAttribute('data-generated-at'));
    if (ts) {
      lastSuccess = ts;
      setFreshness('fresh', ts);
    } else {
      setFreshness('offline', null);
    }
  }

  if (refresh) {
    refresh.addEventListener('click', function (ev) {
      ev.preventDefault();
      if (refreshStatus) {
        // At the in-flight cap no new request starts: say so instead of
        // implying a fresh refresh is running. The note stays visible
        // until the in-flight requests drain (see release()).
        var atCap = Object.keys(activeRequests).length >= maxActiveRequests;
        var inProgress = atCap ? refreshStatus.getAttribute('data-in-progress') : null;
        refreshStatus.textContent = inProgress || refreshPendingText;
        refreshStatus.hidden = false;
        announce(refreshStatus.textContent);
      }
      fetchData();
    });
  }

  if (window.addEventListener) {
    window.addEventListener('resize', function () {
      if (resizeTimer) clearTimeout(resizeTimer);
      resizeTimer = setTimeout(function () { drawChart(lastHistory); }, 150);
    });
  }

  initFreshness();

  var sec = parseInt(chart.getAttribute('data-interval'), 10) || 10;
  var every = Math.min(Math.max(sec, 5), 15) * 1000;

  fetchData();
  setInterval(fetchData, every);
  // A hung request must not keep an old snapshot marked fresh. Preserve
  // explicit failure states until a successful snapshot is accepted.
  setInterval(function () {
    if (!lastSuccess) return;
    if (freshnessState === 'fresh' && Date.now() - lastSuccess.getTime() >= 2 * every) {
      setFreshness('stale', lastSuccess);
    } else if (ageEl) {
      set(ageEl, ageText(lastSuccess));
    }
  }, 1000);
})();
