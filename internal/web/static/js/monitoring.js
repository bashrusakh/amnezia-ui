/* AmneziaWG panel — Monitoring (vanilla JS, no libraries):
   1) refresh cards and client rows from GET /monitoring/data (JSON shape and
      cadence are fixed by contract §14.3);
   2) draw the short history as an SVG chart with real timestamps, axes and
      speed units.
   The server-rendered page remains readable without JS. On polling failure the
   last values stay in place and only freshness changes; counters are never
   replaced with fabricated zeros. All server data is written with textContent
   or a DOM builder — never raw HTML injection. */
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
  var runtimeWarning = document.getElementById('mon-runtime-warning');

  var ifaceBlock = document.getElementById('mon-iface-block');
  var ifaceState = document.getElementById('mon-iface-state');
  var iface = document.getElementById('mon-iface');
  var ifaceSub = document.getElementById('mon-iface-sub');
  var ifaceCause = document.getElementById('mon-iface-cause');

  var online = document.getElementById('mon-online');
  var onlineHint = document.getElementById('mon-online-hint');

  var rxBps = document.getElementById('mon-rx-bps');
  var txBps = document.getElementById('mon-tx-bps');
  var rxTotal = document.getElementById('mon-rx');
  var txTotal = document.getElementById('mon-tx');
  var trafficNote = document.getElementById('mon-traffic-note');

  var rangeEl = document.getElementById('mon-range');
  var chartMsg = document.getElementById('mon-chart-msg');
  var summary = document.getElementById('mon-chart-summary');
  var peakEl = document.getElementById('mon-peak');
  var latestEl = document.getElementById('mon-latest');
  var historyMeta = document.getElementById('mon-history-meta');

  var table = document.getElementById('mon-clients');
  var tbody = document.getElementById('mon-rows');
  var emptyRow = tbody ? tbody.querySelector('[data-mon-empty]') : null;
  var rowTpl = document.getElementById('mon-row-template');
  var labels = table ? table.dataset : {};

  var none = updated.getAttribute('data-none') || '—';
  var lastSuccess = null;
  var lastAcceptedRequestId = 0;
  // countersSeen distinguishes "was sampled, now stale" from "never polled".
  // Seed only from the server's true counter-sample marker; note visibility
  // also occurs for the never-polled empty state.
  var countersSeen = !!(trafficNote && trafficNote.getAttribute('data-counters-at'));
  var lastHistory = [];
  var lastInterval = parseInt(chart.getAttribute('data-interval'), 10) || 10;
  var rowsById = Object.create(null);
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
  function label(name, fallback) {
    var v = labels[name];
    if (v === undefined || v === null) return fallback;
    // html/template квотирует data-online-* значения (attrType: data- strip +
    // эвристика on* → JS), dataset отдаёт их в кавычках — снимаем одну пару.
    return v.replace(/^["']|["']$/g, '');
  }

  /* ---------- formats (mirror humanBytes/humanSpeed/humanUptime) ---------- */

  // Decimal MB/GB traffic volumes (GB = 1e9, matching quota). Zero stays
  // "0 MB"; a nonzero volume below 0.01 MB is "<0.01 MB". No KiB/MiB/B units.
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

  function fmtClock(d) {
    return p2(d.getHours()) + ':' + p2(d.getMinutes()) + ':' + p2(d.getSeconds());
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

  /* ---------- now panel ---------- */

  function setStatusClass(node, state) {
    if (node) node.className = 'status status-' + state;
  }

  function updateInterface(d) {
    if (!ifaceBlock) return;
    var data = d.interface || {};
    var present = !!data.present;
    var runtime = !!d.runtime_ok;

    if (present) {
      set(iface, data.name || none);
      setStatusClass(ifaceState, 'ok');
      set(ifaceSub, data.listen_port || '');
      set(ifaceCause, '');
      if (ifaceCause) ifaceCause.hidden = true;
      return;
    }

    set(ifaceSub, '');
    if (runtime) {
      set(iface, ifaceBlock.getAttribute('data-absent') || none);
      setStatusClass(ifaceState, 'absent');
      set(ifaceCause, ifaceBlock.getAttribute('data-cause-absent') || '');
    } else {
      set(iface, ifaceBlock.getAttribute('data-no-poll') || none);
      setStatusClass(ifaceState, 'unknown');
      set(ifaceCause, ifaceBlock.getAttribute('data-cause-no-poll') || '');
    }
    if (ifaceCause) ifaceCause.hidden = false;
  }

  function updateOnline(d) {
    var rows = d.clients || [];
    var count = 0;
    rows.forEach(function (c) { if (c.online) count++; });
    set(online, d.runtime_ok ? count + ' / ' + rows.length
      : (online && online.getAttribute('data-no-poll')) || none);
    if (onlineHint) {
      var hint = onlineHint.getAttribute('data-hint');
      if (hint) onlineHint.textContent = hint.replace('%s', fmtDur(d.online_threshold_seconds || 0));
    }
  }

  function updateTotals(d) {
    var totals = d.totals || {};
    var ok = !!totals.counters_ok;
    var noData = label('noData', none);
    if (ok) {
      set(rxBps, fmtSpeed(totals.rx_bps || 0));
      set(txBps, fmtSpeed(totals.tx_bps || 0));
      set(rxTotal, fmtBytes(totals.rx_bytes || 0));
      set(txTotal, fmtBytes(totals.tx_bytes || 0));
      if (trafficNote) trafficNote.hidden = true;
      countersSeen = true;
      return;
    }
    set(rxBps, noData);
    set(txBps, noData);
    set(rxTotal, noData);
    set(txTotal, noData);
    if (!trafficNote) return;
    var stale = trafficNote.getAttribute('data-stale');
    var unpolled = trafficNote.getAttribute('data-unpolled');
    // generated_at is page freshness, not the counter sample timestamp.
    trafficNote.textContent = countersSeen ? (stale || '') : (unpolled || '');
    trafficNote.hidden = false;
  }

  /* ---------- per-client rows ---------- */

  function initRows() {
    if (!tbody) return;
    var rows = tbody.querySelectorAll('[data-mon-row]');
    for (var i = 0; i < rows.length; i++) {
      rowsById[rows[i].getAttribute('data-id')] = rows[i];
    }
  }

  function setCell(tr, key, text) {
    var cell = tr.querySelector('[data-mon="' + key + '"]');
    if (cell) cell.textContent = text;
  }

  function srLabel(text) {
    var s = document.createElement('span');
    s.className = 'sr-only';
    s.textContent = text;
    return s;
  }

  function renderPair(cell, arrow1, value1, label1, arrow2, value2, label2) {
    while (cell.firstChild) cell.removeChild(cell.firstChild);
    var line1 = document.createElement('span');
    line1.className = 'mon-line';
    line1.appendChild(srLabel(label1));
    var a1 = document.createElement('span');
    a1.setAttribute('aria-hidden', 'true');
    a1.textContent = arrow1;
    line1.appendChild(a1);
    line1.appendChild(document.createTextNode(' ' + value1));

    var line2 = document.createElement('span');
    line2.className = 'mon-line';
    line2.appendChild(srLabel(label2));
    var a2 = document.createElement('span');
    a2.setAttribute('aria-hidden', 'true');
    a2.textContent = arrow2;
    line2.appendChild(a2);
    line2.appendChild(document.createTextNode(' ' + value2));

    cell.appendChild(line1);
    cell.appendChild(line2);
  }

  function updateStatus(tr, c, runtime) {
    var cell = tr.querySelector('[data-mon="status"]');
    if (!cell) return;
    while (cell.firstChild) cell.removeChild(cell.firstChild);
    var hasStatus = false;
    function append(text, state) {
      if (hasStatus) cell.appendChild(document.createTextNode(' '));
      var span = document.createElement('span');
      span.className = 'status status-' + state;
      span.textContent = text;
      cell.appendChild(span);
      hasStatus = true;
    }
    append(label(c.enabled ? 'enabledLabel' : 'disabledLabel', ''),
      c.enabled ? 'enabled' : 'disabled');
    if (!runtime) {
      if (c.enabled) append(label('noPoll', none), 'unknown');
    } else if (c.enabled && !c.peer_present) {
      append(label('peerMissingLabel', ''), 'degraded');
    } else if (c.online) {
      append(label('onlineShortLabel', label('onlineLabel', '')), 'ok');
    } else if (c.enabled) {
      append(label('offlineShortLabel', label('offlineLabel', '')), 'offline');
    }
  }

  function updateRow(tr, c, runtime) {
    setCell(tr, 'name', c.name || label('unnamed', none));
    setCell(tr, 'ip', c.vpn_ip || none);

    updateStatus(tr, c, runtime);

    var handshake = tr.querySelector('[data-mon="handshake"]');
    if (handshake) {
      if (!runtime) handshake.textContent = label('noPoll', none);
      else if (c.handshake_ok) {
        handshake.textContent = fmtDur(c.last_handshake_seconds);
      } else handshake.textContent = none;
    }

    var traffic = tr.querySelector('[data-mon="traffic"]');
    if (traffic) {
      if (!c.counters_ok) set(traffic, label('noData', none));
      else renderPair(traffic, '↑', fmtBytes(c.upload_bytes),
        label('uploadLabel', ''), '↓', fmtBytes(c.download_bytes),
        label('downloadLabel', ''));
    }

    var speed = tr.querySelector('[data-mon="speed"]');
    if (speed) {
      if (!c.counters_ok) set(speed, label('noData', none));
      else renderPair(speed, '↑', fmtSpeed(c.upload_bps),
        label('uploadLabel', ''), '↓', fmtSpeed(c.download_bps),
        label('downloadLabel', ''));
    }
  }

  function updateRows(d) {
    if (!tbody) return;
    var rows = d.clients || [];
    var runtime = !!d.runtime_ok;
    var seen = Object.create(null);

    rows.forEach(function (c) {
      var tr = rowsById[c.id];
      if (!tr && rowTpl) {
        tr = rowTpl.content.firstElementChild.cloneNode(true);
        tr.setAttribute('data-id', c.id);
        rowsById[c.id] = tr;
        tbody.insertBefore(tr, emptyRow || null);
      }
      if (!tr) return;
      seen[c.id] = true;
      updateRow(tr, c, runtime);
    });

    Object.keys(rowsById).forEach(function (id) {
      if (seen[id]) return;
      var tr = rowsById[id];
      if (tr && tr.parentNode) tr.parentNode.removeChild(tr);
      delete rowsById[id];
    });

    if (emptyRow) emptyRow.hidden = rows.length > 0;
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
      rangeEl.textContent = tpl
        ? fill2(tpl, fmtRange(minTs), fmtRange(maxTs))
        : fmtRange(minTs) + '–' + fmtRange(maxTs);
    }
    var aria = chart.getAttribute('data-aria');
    if (aria) chart.setAttribute('aria-label', fill2(aria, fmtRange(minTs), fmtRange(maxTs)));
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

  /* ---------- polling: cadence stays within 5–15 s ---------- */

  function update(d) {
    if (runtimeWarning) {
      runtimeWarning.hidden = !!d.runtime_ok;
      if (!d.runtime_ok) {
        set(runtimeWarning, runtimeWarning.getAttribute('data-runtime-off') || '');
      }
    }
    var ts = parseTs(d.generated_at);
    if (ts) {
      lastSuccess = ts;
      setFreshness('fresh', ts);
    } else {
      setFreshness(lastSuccess ? 'stale' : 'offline', lastSuccess);
    }
    updateInterface(d);
    updateOnline(d);
    updateTotals(d);
    updateRows(d);
    updateHistory(d.history || [], d.history_interval_seconds || lastInterval);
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
    var response = controller || !xhr ? fetch('/monitoring/data', options) : new Promise(function (resolve, reject) {
      xhr.open('GET', '/monitoring/data', true);
      xhr.withCredentials = true;
      xhr.timeout = requestTimeoutMs;
      xhr.setRequestHeader('Cache-Control', 'no-store');
      xhr.onload = function () {
        resolve({ ok: xhr.status >= 200 && xhr.status < 300, status: xhr.status,
          json: function () { return Promise.resolve(JSON.parse(xhr.responseText)); } });
      };
      xhr.onerror = xhr.ontimeout = xhr.onabort = function () { reject(new Error('monitoring data request failed')); };
      xhr.send();
    });
    response
      .then(function (res) {
        if (!res.ok) throw new Error('monitoring data: ' + res.status);
        return res.json();
      })
      .then(function (data) {
        if (request.released) return;
        release();
        if (request.timedOut) return;
        var responseTs = parseTs(data.generated_at);
        // Request start order is not data freshness: a delayed older snapshot
        // must never replace a newer snapshot already displayed.
        if (lastSuccess && !responseTs) return;
        if (responseTs && lastSuccess &&
            (responseTs.getTime() < lastSuccess.getTime() ||
             (responseTs.getTime() === lastSuccess.getTime() && id <= lastAcceptedRequestId))) {
          return;
        }
        if (responseTs) lastAcceptedRequestId = id;
        update(data);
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
      fetchData();
    });
  }

  if (window.addEventListener) {
    window.addEventListener('resize', function () {
      if (resizeTimer) clearTimeout(resizeTimer);
      resizeTimer = setTimeout(function () { drawChart(lastHistory); }, 150);
    });
  }

  initRows();
  initFreshness();

  var sec = parseInt(chart.getAttribute('data-interval'), 10) || 10;
  var every = Math.min(Math.max(sec, 5), 15) * 1000;

  fetchData();
  setInterval(fetchData, every);
})();
