/* AmneziaWG panel — страница Monitoring (Этап 5, пакет 5.2; ТЗ §2.2 — vanilla
   JS, без библиотек):
   1) автообновление карточек и строк таблицы через polling GET /monitoring/data
      (JSON, контракт §14.3; интервал — каденс семплирования истории, 5–15 с);
   2) короткая история — собственный SVG-спарклайн (rx/tx, 720 точек) без
      сторонних графических библиотек.
   Первичный рендер — серверный: без JS страница остаётся читаемой, при сбое
   polling значения НЕ затираются — только отметка «обновлено» становится «—»
   (нет данных ≠ 0, §3.4). Форматы зеркалят template-func web.go (bytes/speed/
   uptime) — расхождение формата не ломает восприятие, но и не дублирует логику
   учёта. Статусы/handshake строк обновляет только полная перезагрузка. */
(function () {
  'use strict';

  var chart = document.getElementById('mon-chart');
  var updated = document.getElementById('mon-updated');
  if (!chart || !updated) return;

  var none = updated.getAttribute('data-none') || '—';
  var chartMsg = document.getElementById('mon-chart-msg');
  var ifaceSub = document.getElementById('mon-iface-sub');
  var peersTpl = ifaceSub ? ifaceSub.getAttribute('data-peers') : null;

  function el(id) { return document.getElementById(id); }
  function set(node, text) { if (node) node.textContent = text; }
  function p2(n) { return (n < 10 ? '0' : '') + n; }

  /* ---------- форматы (зеркало humanBytes/humanSpeed/humanUptime) ---------- */

  function fmtBytes(n) {
    n = n || 0;
    if (n < 1024) return n + ' B';
    var div = 1024, exp = 0;
    for (var m = Math.floor(n / 1024); m >= 1024; m = Math.floor(m / 1024)) {
      div *= 1024;
      exp++;
    }
    return (n / div).toFixed(1) + ' ' + 'KMGTPE'[exp] + 'iB';
  }

  function fmtSpeed(bps) {
    bps = bps || 0;
    if (bps >= 1e9) return (bps / 1e9).toFixed(2) + ' Gbps';
    if (bps >= 1e6) return (bps / 1e6).toFixed(1) + ' Mbps';
    if (bps >= 1e3) return Math.round(bps / 1e3) + ' kbps';
    return bps + ' bps';
  }

  function fmtDur(sec) {
    if (!(sec > 0)) return none;
    var mins = Math.round(sec / 60);
    var h = Math.floor(mins / 60), m = mins % 60;
    if (h >= 24) return Math.floor(h / 24) + 'd ' + p2(h % 24) + 'h ' + p2(m) + 'm';
    if (h > 0) return h + 'h ' + p2(m) + 'm';
    return m + 'm';
  }

  function fmtTs(d) { // макет сервера "02.01 15:04:05"
    return p2(d.getDate()) + '.' + p2(d.getMonth() + 1) + ' ' +
      p2(d.getHours()) + ':' + p2(d.getMinutes()) + ':' + p2(d.getSeconds());
  }

  /* ---------- SVG-спарклайн истории ---------- */

  var SVGNS = 'http://www.w3.org/2000/svg';

  function drawChart(points) {
    var old = chart.querySelector('svg');
    if (old) chart.removeChild(old);
    if (!points || !points.length) {
      if (chartMsg) {
        chartMsg.hidden = false;
        chartMsg.textContent = (chartMsg.getAttribute('data-empty') || none);
      }
      return;
    }
    if (chartMsg) chartMsg.hidden = true;

    var W = 720, H = 160, pad = 3;
    var max = 1, n = points.length;
    points.forEach(function (p) {
      max = Math.max(max, p.rx_bps || 0, p.tx_bps || 0);
    });
    function px(i) { return n === 1 ? W : (i / (n - 1)) * W; }
    function py(v) { return H - pad - (v / max) * (H - pad * 2); }
    function pointsOf(key) {
      var out = [];
      for (var i = 0; i < n; i++) {
        out.push(px(i).toFixed(1) + ',' + py(points[i][key] || 0).toFixed(1));
      }
      return out.join(' ');
    }

    var svg = document.createElementNS(SVGNS, 'svg');
    svg.setAttribute('viewBox', '0 0 ' + W + ' ' + H);
    svg.setAttribute('preserveAspectRatio', 'none');
    [['rx_bps', 'spark-rx'], ['tx_bps', 'spark-tx']].forEach(function (s) {
      var line = document.createElementNS(SVGNS, 'polyline');
      line.setAttribute('points', pointsOf(s[0]));
      line.setAttribute('class', s[1]);
      line.setAttribute('fill', 'none');
      line.setAttribute('vector-effect', 'non-scaling-stroke');
      svg.appendChild(line);
    });
    chart.appendChild(svg);
  }

  /* ---------- обновление карточек и строк ---------- */

  var rowsById = {};
  Array.prototype.forEach.call(
    document.querySelectorAll('[data-mon-row]'),
    function (tr) { rowsById[tr.getAttribute('data-id')] = tr; }
  );

  function setCell(tr, key, text) {
    var td = tr.querySelector('[data-mon="' + key + '"]');
    if (td) td.textContent = text;
  }

  function update(d) {
    var ts = d.generated_at ? new Date(d.generated_at) : null;
    set(updated, ts && !isNaN(ts.getTime()) ? fmtTs(ts) : none);

    var iface = d.interface || {};
    set(el('mon-iface'), iface.present && iface.name ? iface.name : none);
    var sub = none;
    if (iface.present) {
      sub = iface.listen_port ? iface.listen_port + ' · ' : '';
      sub += peersTpl ? peersTpl.replace('%s', String(iface.peers || 0))
        : String(iface.peers || 0);
    }
    set(el('mon-iface-sub'), sub);

    var rows = d.clients || [];
    var online = 0, freshest = 0;
    rows.forEach(function (c) {
      if (c.online) online++;
      if (c.handshake_ok && c.last_handshake_seconds > 0 &&
          (!freshest || c.last_handshake_seconds < freshest)) {
        freshest = c.last_handshake_seconds;
      }
    });
    set(el('mon-online'), d.runtime_ok ? online + ' / ' + rows.length : none);
    set(el('mon-handshake'), d.runtime_ok ? fmtDur(freshest) : none);

    var totals = d.totals || {};
    set(el('mon-rx'), totals.counters_ok ? fmtBytes(totals.rx_bytes) : none);
    set(el('mon-tx'), totals.counters_ok ? fmtBytes(totals.tx_bytes) : none);
    set(el('mon-speed'), totals.counters_ok
      ? fmtSpeed(totals.rx_bps) + ' ↑ · ' + fmtSpeed(totals.tx_bps) + ' ↓'
      : none);

    rows.forEach(function (c) {
      var tr = rowsById[c.id];
      if (!tr) return;
      setCell(tr, 'up-bytes', c.counters_ok ? fmtBytes(c.upload_bytes) : none);
      setCell(tr, 'down-bytes', c.counters_ok ? fmtBytes(c.download_bytes) : none);
      setCell(tr, 'speed', c.counters_ok
        ? fmtSpeed(c.upload_bps) + ' ↑ · ' + fmtSpeed(c.download_bps) + ' ↓'
        : none);
    });

    drawChart(d.history || []);
  }

  /* ---------- polling: каденс истории в диапазоне 5–15 с (ТЗ/контракт §14) ---------- */

  function fetchData() {
    fetch('/monitoring/data', { credentials: 'same-origin' })
      .then(function (res) {
        if (!res.ok) throw new Error('monitoring data: ' + res.status);
        return res.json();
      })
      .then(update)
      .catch(function () {
        // Сбой polling: значения остаются последними известными, честно
        // помечается только свежесть — «обновлено» → «—».
        set(updated, none);
      });
  }

  var sec = parseInt(chart.getAttribute('data-interval'), 10) || 10;
  var every = Math.min(Math.max(sec, 5), 15) * 1000;

  fetchData();
  setInterval(fetchData, every);
})();
