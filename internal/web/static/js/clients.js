/* AmneziaWG panel — страница Clients (Этап 3, пакет P3: ростер строк вместо
   12-колоночной таблицы; ТЗ §4.2/§4.3, §2.2 — vanilla JS, без фреймворков):
   1) поиск, фильтр по статусу и сортировка ростера (чтение DOM, по умолчанию
      «сначала новые» — выбор сортировки, не прыжки при вводе);
   2) массовый выбор: только видимые строки, indeterminate, счётчик выбранных,
      блокировка bulk-кнопок без выбора, подтверждение необратимого удаления;
   3) экспорт .conf/ZIP с читаемой ошибкой (409 без SERVER_ENDPOINT и др.);
   4) QR: ссылка ведёт на изображение без JS, с JS открывает диалог;
   5) vpn://: ссылка открывает диалог с копированием и ручным фолбэком
      (HTTP-панель вне secure context — есть execCommand-фолбэк).
   Мутации остаются обычными формами method="post"; JS только улучшает UX. */
(function () {
  'use strict';

  var roster = document.getElementById('clients-roster');
  var rows = roster ? Array.prototype.slice.call(roster.querySelectorAll('[data-client-row]')) : [];
  var search = document.getElementById('clients-search');
  var filter = document.getElementById('clients-filter');
  var sortSel = document.getElementById('clients-sort');
  var count = document.getElementById('clients-count');
  var noMatch = document.getElementById('clients-no-match');
  var resetBtn = document.getElementById('clients-reset');
  var selectAll = document.getElementById('clients-all');
  var selectVisible = document.getElementById('clients-select-visible');
  var bulkForm = document.getElementById('clients-bulk');
  var bulkActions = document.getElementById('clients-bulk-actions');
  var selectedOut = document.getElementById('clients-selected');
  var exportError = document.getElementById('export-error');
  var bulkButtons = bulkForm
    ? Array.prototype.slice.call(bulkForm.querySelectorAll('button[name="action"]'))
    : [];

  function attr(el, name) { return el && el.getAttribute ? el.getAttribute(name) : null; }
  function on(el, type, fn) { if (el) el.addEventListener(type, fn); }

  function fallbackText(el) { return (el && attr(el, 'data-fallback')) || ''; }

  function responseType(res) {
    return (res.headers.get('Content-Type') || '').split(';')[0].trim().toLowerCase();
  }

  function requireSession(res) {
    if (res.status === 401 || (res.redirected && new URL(res.url, location.href).pathname === '/login')) {
      location.assign('/login?next=%2Fclients');
      throw new Error('Session expired');
    }
    if (res.redirected) throw new Error('Unexpected redirect');
  }

  function exportFailure(res, fallback) {
    return responseType(res) === 'text/plain' ? res.text() : Promise.resolve(fallback);
  }

  function showExportError(text) {
    if (!exportError) return;
    // Сначала показываем узел, потом меняем текст: live-region успевает
    // объявить содержимое (порядок раскрытия и объявления).
    exportError.hidden = false;
    exportError.textContent = (text || '').trim() || fallbackText(exportError);
  }

  // applyCountTpl — подстановка в шаблон счётчика: первый %d → первое значение,
  // последующие → второе («Показано X из Y», «Выбрано: N»).
  function applyCountTpl(el, first, second) {
    if (!el) return;
    var tpl = attr(el, 'data-count-tpl');
    if (!tpl) return;
    var n = 0;
    el.textContent = tpl.replace(/%d/g, function () {
      n += 1;
      return n === 1 ? String(first) : String(second);
    });
  }

  function num(v) { var n = parseFloat(v); return isNaN(n) ? 0 : n; }

  /* ---------- 1. Поиск + фильтр (§4.2): пересборка видимости строк ---------- */

  function rowCheckbox(row) { return row.querySelector('input[name="id"]'); }

  function clearHiddenSelections() {
    rows.forEach(function (row) {
      if (!row.hidden) return;
      var cb = rowCheckbox(row);
      if (cb && cb.checked) cb.checked = false;
    });
  }

  var selectedCount = 0;
  function updateSelection() {
    var checked = 0;
    var visTotal = 0;
    var visChecked = 0;
    rows.forEach(function (row) {
      var cb = rowCheckbox(row);
      if (!cb) return;
      if (cb.checked) checked++;
      if (!row.hidden) {
        visTotal++;
        if (cb.checked) visChecked++;
      }
    });
    if (selectAll) {
      selectAll.checked = visTotal > 0 && visChecked === visTotal;
      selectAll.indeterminate = visChecked > 0 && visChecked < visTotal;
    }
    selectedCount = checked;
    applyCountTpl(selectedOut, checked, checked);
    bulkButtons.forEach(function (btn) { btn.disabled = checked === 0; });
    if (bulkActions) {
      bulkActions.hidden = checked === 0;
      if (checked === 0) {
        var danger = bulkActions.querySelector('details');
        if (danger) danger.open = false;
      }
    }
  }

  function applyFilters() {
    var q = ((search && search.value) || '').trim().toLowerCase();
    var f = (filter && filter.value) || 'all';
    // Без опроса AWG online/offline у строк неизвестны (это не «не в сети»):
    // программный выбор такого фильтра даёт «нет совпадений», а не ложь.
    var runtimeOK = attr(roster, 'data-runtime') === '1';
    var shown = 0;
    rows.forEach(function (row) {
      var ok = true;
      if (q && (attr(row, 'data-search') || '').toLowerCase().indexOf(q) === -1) ok = false;
      if (ok && (f === 'online' || f === 'offline') && !runtimeOK) ok = false;
      if (ok && (f === 'enabled' || f === 'disabled')) {
        ok = attr(row, 'data-enabled') === (f === 'enabled' ? '1' : '0');
      } else if (ok && f === 'online') {
        ok = attr(row, 'data-online') === '1';
      } else if (ok && f === 'offline') {
        ok = attr(row, 'data-enabled') === '1' &&
          attr(row, 'data-peer') === '1' &&
          attr(row, 'data-online') === '0';
      }
      row.hidden = !ok;
      if (ok) shown++;
    });
    clearHiddenSelections();
    if (noMatch) noMatch.hidden = shown !== 0 || rows.length === 0;
    applyCountTpl(count, shown, rows.length);
    updateSelection();
    syncNameReveal();
  }

  // Only the online filter is represented in the URL. Remember its last
  // observed value so a hash-only traversal does not reset unrelated filters.
  var lastOnlineQuery = null;

  function restoreOnlineQuery() {
    if (!filter || typeof location === 'undefined' || typeof URLSearchParams !== 'function') return false;
    var online = new URLSearchParams(location.search).get('status') === 'online';
    if (online === lastOnlineQuery) return false;
    lastOnlineQuery = online;
    filter.value = online && attr(roster, 'data-runtime') === '1' ? 'online' : 'all';
    return true;
  }

  // Keep the dashboard's online deep link consistent with the chosen filter.
  function syncOnlineQuery() {
    if (!filter || typeof location === 'undefined' || typeof history === 'undefined' ||
        typeof URLSearchParams !== 'function' || !history.replaceState) return;
    var params = new URLSearchParams(location.search);
    lastOnlineQuery = filter.value === 'online' && attr(roster, 'data-runtime') === '1';
    if (lastOnlineQuery) {
      if (params.get('status') === 'online') return;
      params.set('status', 'online');
    } else {
      if (params.get('status') !== 'online') return;
      params.delete('status');
    }
    var query = params.toString();
    history.replaceState(history.state, '', location.pathname + (query ? '?' + query : '') + location.hash);
  }

  on(search, 'input', applyFilters);
  on(filter, 'change', function () {
    applyFilters();
    syncOnlineQuery();
  });

  on(resetBtn, 'click', function () {
    if (search) search.value = '';
    if (filter) filter.value = 'all';
    applyFilters();
    syncOnlineQuery();
    if (search) search.focus();
  });

  /* ---------- 2. Сортировка: выбор в #clients-sort. Неизвестный handshake
     остаётся в конце в обоих направлениях; поиск строки не пересортировывает. ---------- */

  function sortValue(row, key) {
    if (key === 'name') return attr(row, 'data-name') || '';
    if (key === 'ip') {
      return String(attr(row, 'data-ip') || '').split('.').reduce(function (n, part) {
        return n * 256 + (parseInt(part, 10) || 0);
      }, 0);
    }
    if (key === 'handshake') {
      var age = parseFloat(attr(row, 'data-handshake'));
      return isNaN(age) || age < 0 ? null : age;
    }
    if ((key === 'traffic' || key === 'rx' || key === 'tx') && attr(row, 'data-counters-ok') === '0') return null;
    if (key === 'traffic') return num(attr(row, 'data-rx')) + num(attr(row, 'data-tx'));
    return num(attr(row, 'data-' + key));
  }

  function applySort(value) {
    if (!roster) return;
    var parts = String(value || 'created-desc').split('-');
    var key = parts[0];
    var descending = parts[1] !== 'asc';
    if (key === 'created' && parts.length === 1) descending = true;
    rows.sort(function (a, b) {
      var va = sortValue(a, key);
      var vb = sortValue(b, key);
      if (va === null) return vb === null ? 0 : 1;
      if (vb === null) return -1;
      var cmp = key === 'name'
        ? String(va).toLowerCase().localeCompare(String(vb).toLowerCase())
        : va - vb;
      return descending ? -cmp : cmp;
    });
    rows.forEach(function (row) { roster.appendChild(row); });
  }

  on(sortSel, 'change', function () {
    applySort(sortSel ? sortSel.value : 'created');
    applyFilters();
  });

  /* ---------- 3. Массовый выбор: только видимые строки ---------- */

  on(selectAll, 'change', function () {
    rows.forEach(function (row) {
      if (row.hidden) return;
      var cb = rowCheckbox(row);
      if (cb) cb.checked = selectAll.checked;
    });
    updateSelection();
  });

  on(roster, 'change', function (ev) {
    var t = ev.target;
    if (t && t.name === 'id') updateSelection();
  });

  /* ---------- 4. Пустое состояние: ссылка «Создать клиента» открывает
     disclosure создания (без JS якорь просто прокручивает к открытому
     disclosure — при пустом списке он открыт сервером). ---------- */

  document.addEventListener('click', function (ev) {
    var a = ev.target && ev.target.closest ? ev.target.closest('[data-open-create]') : null;
    if (!a) return;
    var box = document.getElementById('create-client');
    if (!box) return;
    ev.preventDefault();
    box.open = true;
    var input = box.querySelector('input[name="name"]');
    if (input && input.focus) input.focus();
  });

  function confirmationText(button) {
    var countText = attr(button, 'data-confirm-count');
    return countText ? countText.replace('%d', String(selectedCount)) : (attr(button, 'data-confirm') || '');
  }

  /* ---------- 5. Подтверждение удаления (необратимо, §4.1) ---------- */

  document.addEventListener('click', function (ev) {
    var summary = ev.target && ev.target.closest ? ev.target.closest('.row-delete-disclosure > summary') : null;
    if (summary) {
      var deleteForm = summary.parentElement.querySelector('.row-delete-form');
      // The submit handler supplies the single confirmation. Without JS or
      // requestSubmit, the existing two-step disclosure remains available.
      if (deleteForm && typeof deleteForm.requestSubmit === 'function') {
        ev.preventDefault();
        deleteForm.requestSubmit();
        return;
      }
    }
    var bulkSummary = ev.target && ev.target.closest ? ev.target.closest('.bulk-danger > summary') : null;
    if (bulkSummary && bulkForm && typeof bulkForm.requestSubmit === 'function') {
      var deleteButton = bulkSummary.parentElement.querySelector('button[name="action"][value="delete"]');
      if (deleteButton && !deleteButton.disabled) {
        ev.preventDefault();
        if (window.confirm(confirmationText(deleteButton))) bulkForm.requestSubmit(deleteButton);
        return;
      }
    }
    var el = ev.target && ev.target.closest ? ev.target.closest('[data-confirm]') : null;
    if (!el || el.tagName === 'FORM') return;
    if (!window.confirm(confirmationText(el))) ev.preventDefault();
  });
  document.addEventListener('submit', function (ev) {
    var form = ev.target;
    if (!form || !form.hasAttribute || !form.hasAttribute('data-confirm')) return;
    if (!window.confirm(attr(form, 'data-confirm') || '')) ev.preventDefault();
  });

  // Bound both the response and body read. AbortController is required for
  // enhanced exports; unsupported browsers keep the original native links.
  var exportTimeoutMs = 30000;
  function requestExport(url, consume) {
    var controller = new AbortController();
    var timer = setTimeout(function () { controller.abort(); }, exportTimeoutMs);
    return fetch(url, { credentials: 'same-origin', cache: 'no-store', signal: controller.signal })
      .then(consume).finally(function () { clearTimeout(timer); });
  }

  var exportStatus = document.getElementById('export-status');
  var activeExports = new Set();

  /* ---------- 6. Экспорт .conf/ZIP: ошибка сервера человекочитаемо ---------- */

  document.addEventListener('click', function (ev) {
    var a = ev.target && ev.target.closest ? ev.target.closest('a[data-export]') : null;
    if (!a || typeof AbortController !== 'function') return;
    ev.preventDefault();
    if (activeExports.has(a)) return;
    activeExports.add(a);
    a.setAttribute('aria-busy', 'true');
    if (exportStatus) exportStatus.hidden = false;
    if (exportError) exportError.hidden = true;
    requestExport(attr(a, 'href'), function (res) {
        requireSession(res);
        if (!res.ok) {
          return exportFailure(res, fallbackText(exportError)).then(showExportError);
        }
        var expected = attr(a, 'data-export') === 'zip' ? 'application/zip' : 'text/plain';
        if (responseType(res) !== expected ||
            !/^attachment\b/i.test(res.headers.get('Content-Disposition') || '')) {
          throw new Error('Unexpected export response');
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
      .catch(function () { showExportError(fallbackText(exportError)); })
      .finally(function () {
        activeExports.delete(a);
        a.removeAttribute('aria-busy');
        if (exportStatus) exportStatus.hidden = activeExports.size === 0;
      });
  });

  /* ---------- 7. QR: крупный просмотр; без JS/без <dialog> ссылка ведёт
     на изображение напрямую ---------- */

  var qrDialog = document.getElementById('qr-dialog');
  var qrImg = document.getElementById('qr-dialog-img');
  var qrError = document.getElementById('qr-error');
  var qrOpening = 0;
  var qrLoading = document.getElementById('qr-loading');
  var qrRetry = document.getElementById('qr-retry');
  var qrName = document.getElementById('qr-client-name');
  var qrLink = null;
  var qrTimer = null;

  function clearQRLoading() {
    if (qrTimer !== null) window.clearTimeout(qrTimer);
    qrTimer = null;
    if (qrLoading) qrLoading.hidden = true;
  }

  function openDialog(dlg) {
    if (!dlg) return false;
    if (typeof dlg.showModal === 'function') { dlg.showModal(); return true; }
    if (typeof dlg.show === 'function') { dlg.show(); return true; }
    return false;
  }

  function readQRFailure(url, opening) {
    if (typeof AbortController !== 'function') { showQRDialogError(fallbackText(qrError)); return; }
    return requestExport(url, function (res) {
        if (opening !== qrOpening) return '';
        requireSession(res);
        return !res.ok ? exportFailure(res, fallbackText(qrError)) : fallbackText(qrError);
      })
      .catch(function () { return fallbackText(qrError); })
      .then(function (text) {
        if (opening === qrOpening) showQRDialogError(text);
      });
  }

  function showQRDialogError(text) {
    clearQRLoading();
    if (qrRetry) qrRetry.hidden = false;
    if (!qrError) { showExportError(text); return; }
    qrError.textContent = (text || '').trim() || fallbackText(qrError);
    qrError.hidden = false;
    if (qrImg) qrImg.hidden = true;
  }

  function startQR(link) {
    qrLink = link;
    var url = attr(link, 'data-qr');
    clearQRLoading();
    var opening = ++qrOpening;
    var name = attr(link, 'data-client-name');
    if (qrName) qrName.textContent = name ? ' — ' + name : '';
    if (qrLoading) qrLoading.hidden = false;
    if (qrRetry) qrRetry.hidden = true;
    if (typeof window.setTimeout === 'function') {
      qrTimer = window.setTimeout(function () {
        if (opening !== qrOpening) return;
        qrOpening += 1;
        showQRDialogError(fallbackText(qrError));
      }, exportTimeoutMs);
    }
    // A queued error event belongs to the image element that received it.
    // Replace the node so an old request cannot report against a newer src.
    if (qrImg && qrImg.parentNode && qrImg.cloneNode) {
      var previousImg = qrImg;
      qrImg = previousImg.cloneNode(false);
      previousImg.parentNode.replaceChild(qrImg, previousImg);
      on(qrImg, 'load', function () { if (opening === qrOpening) clearQRLoading(); });
      on(qrImg, 'error', function () {
        if (opening !== qrOpening) return;
        var failedURL = qrImg.getAttribute('src');
        if (failedURL) readQRFailure(failedURL, opening);
      });
    }
    if (qrError) { qrError.hidden = true; qrError.textContent = ''; }
    if (qrImg) {
      qrImg.hidden = false;
      // Force a fresh QR request on every dialog open: the endpoint may have
      // changed since the row thumbnail or a previous dialog was loaded.
      qrImg.src = url + (url.indexOf('?') >= 0 ? '&' : '?') + 't=' + Date.now();
    }
  }

  document.addEventListener('click', function (ev) {
    var link = ev.target && ev.target.closest ? ev.target.closest('[data-qr]') : null;
    if (!link || !openDialog(qrDialog)) return;
    ev.preventDefault();
    startQR(link);
  });
  on(qrRetry, 'click', function () { if (qrLink) startQR(qrLink); });
  on(qrDialog, 'close', function () {
    qrOpening += 1;
    clearQRLoading();
    qrLink = null;
  });

  /* ---------- 8. vpn://: копирование + показ строки ---------- */

  var vpnDialog = document.getElementById('vpn-dialog');
  var vpnLink = document.getElementById('vpn-link');
  var vpnStatus = document.getElementById('vpn-status');
  var vpnCopy = document.getElementById('vpn-copy');
  var vpnName = document.getElementById('vpn-client-name');
  var pendingVPN = 0;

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

  function copyVPN(text, requestID) {
    if (!text) return;
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(function () {
        if (requestID !== undefined && pendingVPN !== requestID) return;
        setVPNStatus(vpnMsg('copied'), false);
      }, function () {
        if (requestID !== undefined && pendingVPN !== requestID) return;
        manualCopy();
      });
      return;
    }
    manualCopy();
  }

  function loadVPN(url) {
    var requestID = ++pendingVPN;
    if (vpnLink) vpnLink.value = '';
    if (vpnCopy) vpnCopy.disabled = true;
    setVPNStatus(vpnMsg('loading'), false);
    requestExport(url, function (res) {
        if (pendingVPN !== requestID) return;
        requireSession(res);
        if (!res.ok) {
          return exportFailure(res, vpnMsg('failed')).then(function (text) {
            if (pendingVPN === requestID) setVPNStatus(text || vpnMsg('failed'), true);
          });
        }
        if (responseType(res) !== 'text/plain') throw new Error('Unexpected VPN response');
        return res.text().then(function (text) {
          if (pendingVPN !== requestID) return;
          text = text.trim();
          if (!/^vpn:\/\/\S+$/.test(text)) throw new Error('Invalid VPN response');
          if (vpnLink) vpnLink.value = text;
          if (vpnCopy) vpnCopy.disabled = false;
          copyVPN(text, requestID);
        });
      })
      .catch(function () {
        if (pendingVPN === requestID) setVPNStatus(vpnMsg('failed'), true);
      });
  }

  on(vpnDialog, 'close', function () {
    pendingVPN += 1;
    if (vpnCopy) vpnCopy.disabled = true;
    if (vpnLink) vpnLink.value = '';
  });

  document.addEventListener('click', function (ev) {
    var link = ev.target && ev.target.closest ? ev.target.closest('[data-vpn]') : null;
    if (!link) return;
    // Без диалога (нет <dialog>) — перейти по href: ссылка работает и без JS.
    if (typeof AbortController !== 'function' || !openDialog(vpnDialog)) return;
    ev.preventDefault();
    var name = attr(link, 'data-client-name');
    if (vpnName) vpnName.textContent = name ? ' — ' + name : '';
    loadVPN(attr(link, 'data-vpn'));
  });

  on(vpnCopy, 'click', function () {
    if (vpnLink && vpnLink.value) copyVPN(vpnLink.value, pendingVPN);
  });

  /* ---------- 9. Инициализация: сортировка по умолчанию + первый расчёт
     счётчиков/выбора ---------- */

  var hashManaged = null;
  var lastNavigationHash = null;

  function openClientFromHash() {
    if (typeof location === 'undefined') return;
    lastNavigationHash = location.hash;
    var details = /^#manage-[a-fA-F0-9]{16}$/.test(location.hash)
      ? document.getElementById(location.hash.slice(1)) : null;
    // Close only the previous hash target, not independently opened rows.
    if (hashManaged && hashManaged !== details) hashManaged.open = false;
    hashManaged = details;
    if (!details) return;
    var row = details.closest('[data-client-row]');
    if (row && row.hidden) {
      if (search) search.value = '';
      if (filter) filter.value = 'all';
      applyFilters();
      syncOnlineQuery();
    }
    details.open = true;
    if (details.scrollIntoView) details.scrollIntoView({block: 'nearest'});
  }

  function restoreNavigation() {
    var changed = restoreOnlineQuery();
    if (changed) applyFilters();
    // A traversal may fire both popstate and hashchange. Process the target
    // once, after restoring the filter, and retain unrelated local filters
    // on hash-only transitions.
    if (changed || (typeof location !== 'undefined' && location.hash !== lastNavigationHash)) {
      openClientFromHash();
    }
  }

  /* ---------- 9. Независимые формы одной страницы ---------- */

  // Several management forms can be edited at once, but any POST reloads the
  // document and discards unsaved input in the others. Make that explicit
  // with one confirmation instead of losing the input silently; without JS
  // the browser's normal reload behavior remains.
  //
  // The baseline is the RENDERED state captured once at load, not the
  // defaultValue/defaultSelected attributes: a select whose markup has no
  // `selected` option still displays its first option while every
  // defaultSelected flag stays false, so attribute comparison would report
  // an untouched form as dirty forever.
  var fieldBaseline = new WeakMap();

  function captureBaselines() {
    if (typeof document.querySelectorAll !== 'function') return;
    var forms = document.querySelectorAll('form');
    for (var i = 0; i < forms.length; i++) {
      var fields = forms[i].querySelectorAll ? forms[i].querySelectorAll('input, textarea, select') : [];
      for (var j = 0; j < fields.length; j++) fieldBaseline.set(fields[j], fields[j].value);
    }
  }

  function dirtyField(field) {
    var type = String(field.type || '').toLowerCase();
    if (!field.name || field.disabled) return false;
    if (type === 'file' || type === 'checkbox' || type === 'radio' ||
        type === 'submit' || type === 'button' || type === 'hidden') return false;
    // A control inserted after load has no rendered baseline; never guess it
    // dirty from attribute defaults (nothing on this page creates controls).
    if (!fieldBaseline.has(field)) return false;
    return field.value !== fieldBaseline.get(field);
  }

  function dirtyForm(form) {
    var fields = form.querySelectorAll ? form.querySelectorAll('input, textarea, select') : [];
    for (var i = 0; i < fields.length; i++) {
      if (dirtyField(fields[i])) return true;
    }
    return false;
  }

  document.addEventListener('submit', function (ev) {
    var form = ev.target;
    if (ev.defaultPrevented || !form || typeof document.querySelectorAll !== 'function') return;
    if (String(attr(form, 'method') || '').toLowerCase() !== 'post') return;
    var forms = document.querySelectorAll('form');
    for (var i = 0; i < forms.length; i++) {
      if (forms[i] === form || !dirtyForm(forms[i])) continue;
      var panel = document.querySelector ? document.querySelector('.clients-panel') : null;
      if (!window.confirm(attr(panel, 'data-unsaved-confirm') || '')) ev.preventDefault();
      return;
    }
  });

  // Restore one-shot list context around a mutation. Row operations are
  // matched to their target (hash, server-opened disclosure, POST URL or
  // ?manage=<id> signal, stripped after the check). Create, delete and bulk
  // land on the plain list redirect: the saved search/filter/sort is
  // reapplied once on the next clients page load. Context is written only on
  // submit, never on an ordinary entry into the section; selections are
  // deliberately not saved, and a deleted target is never reopened.
  var contextKey = 'amnezia.clients.mutation-context';
  var rowMutationRe = /^\/clients\/([a-fA-F0-9]{16})\/(metadata|enable|disable|limits|quota(?:\/restore)?)$/;
  var deleteMutationRe = /^\/clients\/([a-fA-F0-9]{16})\/delete$/;

  function mutationContext(form) {
    var action = attr(form, 'action') || '';
    var match = rowMutationRe.exec(action);
    if (match) return { kind: 'row', id: match[1] };
    match = deleteMutationRe.exec(action);
    if (match) return { kind: 'delete', id: match[1] };
    if (action === '/clients') return { kind: 'create' };
    if (action === '/clients/bulk') return { kind: 'bulk' };
    return null;
  }

  document.addEventListener('submit', function (ev) {
    if (ev.defaultPrevented || typeof sessionStorage === 'undefined') return;
    var context = mutationContext(ev.target);
    if (!context) return;
    context.search = search ? search.value : '';
    context.filter = filter ? filter.value : 'all';
    context.sort = sortSel ? sortSel.value : 'created-desc';
    try { sessionStorage.setItem(contextKey, JSON.stringify(context)); } catch (_) {}
  });

  var restoredContextId = null;
  // Server-emitted one-shot signal (?manage=<id> on ErrNoConfig redirects):
  // capture it, then strip it so a reload is a plain visit. Other query
  // params (e.g. ?status=online) are preserved.
  var signalId = null;
  if (typeof location !== 'undefined' && typeof URLSearchParams === 'function') {
    try {
      var signalParams = new URLSearchParams(location.search || '');
      signalId = signalParams.get('manage');
      if (signalId !== null) {
        signalParams.delete('manage');
        var signalQuery = signalParams.toString();
        try {
          if (typeof history !== 'undefined' && history.replaceState) {
            history.replaceState(history.state, '', location.pathname + (signalQuery ? '?' + signalQuery : '') + location.hash);
          }
        } catch (_) {}
      }
    } catch (_) { signalId = null; }
  }
  // The server echoes the roster context of a create/delete/bulk redirect as
  // q/f/s. Apply it once, then strip it so a reload is a plain visit; the
  // hidden form fields carry the current context into the next mutation.
  var listContext = null;
  if (typeof location !== 'undefined' && typeof URLSearchParams === 'function') {
    try {
      var listParams = new URLSearchParams(location.search || '');
      if (listParams.has('q') || listParams.has('f') || listParams.has('s')) {
        listContext = { q: listParams.get('q'), f: listParams.get('f'), s: listParams.get('s') };
        listParams.delete('q');
        listParams.delete('f');
        listParams.delete('s');
        var listQuery = listParams.toString();
        if (typeof history !== 'undefined' && history.replaceState) {
          history.replaceState(history.state, '', location.pathname + (listQuery ? '?' + listQuery : '') + location.hash);
        }
      }
    } catch (_) { listContext = null; }
  }
  restoreOnlineQuery();
  if (listContext) {
    if (search && listContext.q !== null) search.value = listContext.q;
    if (filter && listContext.f !== null &&
        Array.from(filter.options).some(function (option) { return option.value === listContext.f && !option.disabled; })) {
      filter.value = listContext.f;
    }
    if (sortSel && listContext.s !== null &&
        Array.from(sortSel.options).some(function (option) { return option.value === listContext.s; })) {
      sortSel.value = listContext.s;
    }
  }
  if (typeof sessionStorage !== 'undefined') {
    try {
      var saved = JSON.parse(sessionStorage.getItem(contextKey) || 'null');
      sessionStorage.removeItem(contextKey);
      if (saved && (saved.id || saved.kind)) {
        var kind = saved.kind || 'row';
        var savedDetails = saved.id ? document.getElementById('manage-' + saved.id) : null;
        var isMutationResult;
        if (kind === 'row') {
          var postMatch = typeof location !== 'undefined' ? rowMutationRe.exec(location.pathname || '') : null;
          isMutationResult = location.hash === '#manage-' + saved.id ||
            (savedDetails && (savedDetails.open || signalId === saved.id || (postMatch && postMatch[1] === saved.id)));
        } else {
          isMutationResult = true;
        }
        if (isMutationResult) {
          if (kind === 'row') restoredContextId = saved.id;
          if (search) search.value = saved.search;
          if (filter && Array.from(filter.options).some(function (option) { return option.value === saved.filter && !option.disabled; })) filter.value = saved.filter;
          if (sortSel && Array.from(sortSel.options).some(function (option) { return option.value === saved.sort; })) sortSel.value = saved.sort;
          syncOnlineQuery();
        }
      }
    } catch (_) {}
  }
  applySort((sortSel && sortSel.value) || 'created-desc');
  // These controls depend on script-maintained state; reveal only after the
  // first calculation below has produced a truthful selection count.
  applyFilters();
  if (selectVisible) selectVisible.hidden = false;
  if (selectedOut) selectedOut.hidden = false;
  // Error re-render (no hash): keep the target visible and open, as the hash path does.
  if (restoredContextId && location.hash !== '#manage-' + restoredContextId) {
    var restoredDetails = document.getElementById('manage-' + restoredContextId);
    var restoredRow = restoredDetails && restoredDetails.closest ? restoredDetails.closest('[data-client-row]') : null;
    if (restoredRow && restoredRow.hidden) {
      if (search) search.value = '';
      if (filter) filter.value = 'all';
      applyFilters();
      syncOnlineQuery();
    }
    if (restoredDetails) restoredDetails.open = true;
  }
  openClientFromHash();
  if (window.addEventListener) {
    window.addEventListener('popstate', restoreNavigation);
    window.addEventListener('hashchange', restoreNavigation);
  }
  // Every restored value (q/f/s, one-shot context, hash) is in place: record
  // the rendered baseline before the user can edit anything.
  captureBaselines();

  /* ---------- 10. Полное имя клиента: доступно с клавиатуры и касанием ----------
     Усечённое имя хранит полный текст в DOM. Только реально усечённая строка
     становится фокусируемой: фокус (клавиатура) или касание раскрывает
     наложение с полным именем, а строки, где имя помещается, не получают
     лишнюю точку табуляции. */
  function syncNameReveal() {
    var names = roster ? roster.querySelectorAll('.row-name') : [];
    Array.prototype.forEach.call(names, function (name) {
      if (name.scrollWidth > name.clientWidth + 1) name.setAttribute('tabindex', '0');
      else name.removeAttribute('tabindex');
    });
  }
  var nameRevealTimer = null;
  function scheduleNameReveal() {
    if (nameRevealTimer !== null) window.clearTimeout(nameRevealTimer);
    nameRevealTimer = window.setTimeout(syncNameReveal, 100);
  }
  if (document.fonts && document.fonts.ready && document.fonts.ready.then) {
    document.fonts.ready.then(syncNameReveal);
  }
  if (window.addEventListener) window.addEventListener('resize', scheduleNameReveal);
})();
