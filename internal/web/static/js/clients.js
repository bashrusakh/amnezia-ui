/* AmneziaWG panel — страница Clients (Этап 3, пакет 3.2; ТЗ §4.2/§4.3, §2.2 —
   vanilla JS, без фреймворков и сторонних библиотек):
   1) поиск, фильтр по статусу и сортировка списка клиентов (чтение DOM);
   2) массовый выбор строк + подтверждение необратимого удаления;
   3) экспорт .conf/ZIP с читаемой ошибкой (409 без SERVER_ENDPOINT и др.);
   4) QR: крупный просмотр для сканирования телефоном;
   5) vpn://: получение ссылки, копирование в буфер и показ строки для
      ручной вставки (HTTP-панель вне secure context — есть execCommand-фолбэк).
   Мутации остаются обычными формами method="post"; JS только улучшает UX. */
(function () {
  'use strict';

  var table = document.getElementById('clients-table');
  if (!table) return;

  var tbody = table.tBodies[0];
  var rows = Array.prototype.slice.call(table.querySelectorAll('[data-client-row]'));
  var search = document.getElementById('clients-search');
  var filter = document.getElementById('clients-filter');
  var count = document.getElementById('clients-count');
  var noMatch = document.getElementById('clients-no-match');
  var selectAll = document.getElementById('clients-all');
  var exportError = document.getElementById('export-error');

  function attr(el, name) { return el && el.getAttribute ? el.getAttribute(name) : null; }
  function on(el, type, fn) { if (el) el.addEventListener(type, fn); }

  function fallbackText(el) { return (el && attr(el, 'data-fallback')) || ''; }

  function showExportError(text) {
    if (!exportError) return;
    exportError.textContent = (text || '').trim() || fallbackText(exportError);
    exportError.hidden = false;
  }

  /* ---------- 1. Поиск + фильтр (§4.2) ---------- */

  function applyFilters() {
    var q = ((search && search.value) || '').trim().toLowerCase();
    var f = (filter && filter.value) || 'all';
    var shown = 0;
    rows.forEach(function (tr) {
      var ok = true;
      if (q && (attr(tr, 'data-search') || '').toLowerCase().indexOf(q) === -1) ok = false;
      if (ok && (f === 'enabled' || f === 'disabled')) {
        ok = attr(tr, 'data-enabled') === (f === 'enabled' ? '1' : '0');
      } else if (ok && f === 'online') {
        ok = attr(tr, 'data-online') === '1';
      } else if (ok && f === 'offline') {
        ok = attr(tr, 'data-online') === '0';
      }
      tr.hidden = !ok;
      if (ok) shown++;
    });
    if (noMatch) noMatch.hidden = shown !== 0 || rows.length === 0;
    updateCount(shown);
  }

  function updateCount(shown) {
    if (!count) return;
    var tpl = attr(count, 'data-count-tpl') || '%d / %d';
    var n = 0;
    count.textContent = tpl.replace(/%d/g, function () {
      n += 1;
      return n === 1 ? String(shown) : String(rows.length);
    });
  }

  on(search, 'input', applyFilters);
  on(filter, 'change', applyFilters);

  /* ---------- 2. Сортировка по клику на заголовок ---------- */

  function ipKey(value) {
    var parts = String(value || '').split('.');
    var n = 0;
    for (var i = 0; i < 4; i++) n = n * 256 + (parseInt(parts[i], 10) || 0);
    return n;
  }

  function sortValue(tr, key) {
    var raw = attr(tr, 'data-' + key);
    if (key === 'ip') return ipKey(raw);
    if (key === 'name') return raw || '';
    var n = parseFloat(raw);
    return isNaN(n) ? 0 : n;
  }

  Array.prototype.forEach.call(table.querySelectorAll('.sort-btn'), function (btn) {
    on(btn, 'click', function () {
      var th = btn.parentNode;
      var key = attr(btn, 'data-sort') || '';
      var asc = attr(th, 'aria-sort') !== 'ascending';
      var numeric = key !== 'name';

      rows.sort(function (a, b) {
        var va = sortValue(a, key);
        var vb = sortValue(b, key);
        var r;
        if (numeric) r = va - vb;
        else r = String(va).toLowerCase().localeCompare(String(vb).toLowerCase());
        return asc ? r : -r;
      });
      rows.forEach(function (tr) { tbody.appendChild(tr); });
      if (noMatch) tbody.appendChild(noMatch);

      Array.prototype.forEach.call(table.querySelectorAll('th[data-sort-col]'), function (h) {
        h.setAttribute('aria-sort', 'none');
      });
      th.setAttribute('aria-sort', asc ? 'ascending' : 'descending');
      applyFilters();
    });
  });

  /* ---------- 3. Массовый выбор ---------- */

  on(selectAll, 'change', function () {
    rows.forEach(function (tr) {
      if (tr.hidden) return;
      var cb = tr.querySelector('input[name="id"]');
      if (cb) cb.checked = selectAll.checked;
    });
  });

  /* ---------- 4. Подтверждение удаления (необратимо, §4.1) ---------- */

  document.addEventListener('click', function (ev) {
    var el = ev.target && ev.target.closest ? ev.target.closest('[data-confirm]') : null;
    if (!el || el.tagName === 'FORM') return;
    if (!window.confirm(attr(el, 'data-confirm') || '')) ev.preventDefault();
  });
  document.addEventListener('submit', function (ev) {
    var form = ev.target;
    if (!form || !form.hasAttribute || !form.hasAttribute('data-confirm')) return;
    if (!window.confirm(attr(form, 'data-confirm') || '')) ev.preventDefault();
  });

  /* ---------- 5. Экспорт .conf/ZIP: ошибка сервера человекочитаемо ---------- */

  document.addEventListener('click', function (ev) {
    var a = ev.target && ev.target.closest ? ev.target.closest('a[data-export]') : null;
    if (!a) return;
    ev.preventDefault();
    if (exportError) exportError.hidden = true;
    fetch(attr(a, 'href'), { credentials: 'same-origin' })
      .then(function (res) {
        if (!res.ok) {
          return res.text().then(function (text) { showExportError(text); });
        }
        return res.blob().then(function (blob) {
          var url = URL.createObjectURL(blob);
          var tmp = document.createElement('a');
          tmp.href = url;
          tmp.download = attr(a, 'data-filename') || '';
          document.body.appendChild(tmp);
          tmp.click();
          tmp.remove();
          setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
        });
      })
      .catch(function () { showExportError(fallbackText(exportError)); });
  });

  /* ---------- 6. QR: крупный просмотр ---------- */

  var qrDialog = document.getElementById('qr-dialog');
  var qrImg = document.getElementById('qr-dialog-img');
  var qrError = document.getElementById('qr-error');

  function openDialog(dlg) {
    if (!dlg) return false;
    if (typeof dlg.showModal === 'function') { dlg.showModal(); return true; }
    if (typeof dlg.show === 'function') { dlg.show(); return true; }
    return false;
  }

  function readQRFailure(url) {
    return fetch(url, { credentials: 'same-origin' })
      .then(function (res) { return res.text(); })
      .catch(function () { return fallbackText(qrError); })
      .then(function (text) { showQRDialogError(text); });
  }

  function showQRDialogError(text) {
    if (!qrError) { showExportError(text); return; }
    qrError.textContent = (text || '').trim() || fallbackText(qrError);
    qrError.hidden = false;
    if (qrImg) qrImg.hidden = true;
  }

  Array.prototype.forEach.call(table.querySelectorAll('[data-qr] img'), function (img) {
    on(img, 'error', function () { img.setAttribute('data-failed', 'true'); });
  });

  document.addEventListener('click', function (ev) {
    var btn = ev.target && ev.target.closest ? ev.target.closest('[data-qr]') : null;
    if (!btn) return;
    var url = attr(btn, 'data-qr');
    var thumb = btn.querySelector('img');
    if (qrError) { qrError.hidden = true; qrError.textContent = ''; }
    if (qrImg) qrImg.hidden = false;

    if (thumb && thumb.getAttribute('data-failed') === 'true') {
      // Миниатюра уже не загрузилась (404/409): показать текст ошибки сервера.
      readQRFailure(url);
      if (qrDialog) openDialog(qrDialog);
      return;
    }
    if (qrImg) qrImg.src = url;
    if (!openDialog(qrDialog)) window.open(url, '_blank', 'noopener');
  });

  on(qrImg, 'error', function () {
    var url = qrImg.getAttribute('src');
    if (url) readQRFailure(url);
  });

  /* ---------- 7. vpn://: копирование + показ строки ---------- */

  var vpnDialog = document.getElementById('vpn-dialog');
  var vpnLink = document.getElementById('vpn-link');
  var vpnStatus = document.getElementById('vpn-status');
  var vpnCopy = document.getElementById('vpn-copy');
  var pendingVPN = null;

  function vpnMsg(name) { return attr(vpnDialog, 'data-' + name) || ''; }

  function setVPNStatus(text, isError) {
    if (!vpnStatus) return;
    vpnStatus.textContent = (text || '').trim();
    if (isError) vpnStatus.classList.add('is-error');
    else vpnStatus.classList.remove('is-error');
  }

  function manualCopy() {
    var ok = false;
    try {
      vpnLink.focus();
      vpnLink.select();
      ok = document.execCommand('copy');
    } catch (e) { ok = false; }
    setVPNStatus(ok ? vpnMsg('copied') : vpnMsg('manual'), !ok);
  }

  function copyVPN(text) {
    if (!text) return;
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(function () {
        setVPNStatus(vpnMsg('copied'), false);
      }, manualCopy);
      return;
    }
    manualCopy();
  }

  function loadVPN(url) {
    pendingVPN = url;
    if (vpnLink) vpnLink.value = '';
    setVPNStatus(vpnMsg('loading'), false);
    fetch(url, { credentials: 'same-origin' })
      .then(function (res) {
        if (!res.ok) {
          return res.text().then(function (text) {
            if (pendingVPN === url) setVPNStatus(text || vpnMsg('failed'), true);
          });
        }
        return res.text().then(function (text) {
          if (pendingVPN !== url) return;
          if (vpnLink) vpnLink.value = text;
          copyVPN(text);
        });
      })
      .catch(function () { setVPNStatus(vpnMsg('failed'), true); });
  }

  document.addEventListener('click', function (ev) {
    var btn = ev.target && ev.target.closest ? ev.target.closest('[data-vpn]') : null;
    if (!btn || !vpnDialog) return;
    if (!openDialog(vpnDialog)) return;
    loadVPN(attr(btn, 'data-vpn'));
  });

  on(vpnCopy, 'click', function () {
    if (vpnLink && vpnLink.value) copyVPN(vpnLink.value);
  });

  /* ---------- 8. Счётчик показанных строк (после инициализации) ---------- */
  applyFilters();
})();
