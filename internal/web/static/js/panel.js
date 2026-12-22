/* AmneziaWG panel — минимальный vanilla JS (ТЗ §2.2):
   1) мгновенное переключение темы (cookie + data-theme) без перезагрузки;
   2) закрытие flash-сообщений.
   Тема system работает в CSS через prefers-color-scheme и JS не требует. */
(function () {
  'use strict';

  var THEME_COOKIE_MAX_AGE = 60 * 60 * 24 * 365;

  function applyTheme(value) {
    if (value !== 'light' && value !== 'dark' && value !== 'system') return;
    document.cookie = 'theme=' + value + '; path=/; max-age=' + THEME_COOKIE_MAX_AGE + '; SameSite=Lax';
    document.documentElement.dataset.theme = value;
  }

  function markPressed(group, active) {
    var buttons = group.querySelectorAll('[data-theme-set]');
    for (var i = 0; i < buttons.length; i++) {
      buttons[i].setAttribute('aria-pressed', buttons[i] === active ? 'true' : 'false');
    }
  }

  // #live-status is the page's only polite live region; reset first so an
  // identical repeated message is announced again.
  function announce(msg) {
    var live = document.getElementById('live-status');
    if (!live) return;
    live.textContent = '';
    if (msg) live.textContent = msg;
  }

  document.addEventListener('click', function (ev) {
    var target = ev.target;
    if (!target || !target.closest) return;

    var themeBtn = target.closest('[data-theme-set]');
    if (themeBtn) {
      // Без JS форма отправляется обычным POST (значения в name/value кнопок);
      // с JS — cookie является единственным источником сохранённой темы.
      ev.preventDefault();
      var value = themeBtn.getAttribute('data-theme-set');
      applyTheme(value);
      var group = themeBtn.closest('.segmented');
      if (group) markPressed(group, themeBtn);
      return;
    }

    var closeBtn = target.closest('[data-dismiss]');
    if (closeBtn) {
      var flash = closeBtn.closest('.flash');
      if (flash) flash.remove();
    }
  });

  document.addEventListener('change', function (ev) {
    var input = ev.target;
    if (!input || input.name !== 'file' || !input.form ||
        input.form.getAttribute('action') !== '/settings/restore') return;
    var confirm = input.form.querySelector('[name="confirm"]');
    if (confirm) confirm.checked = false;
  });

  // InfoHint (UIC-05): CSS shows the hint on hover/focus; Escape dismisses it,
  // and a coarse pointer can toggle it by tap. The hint text stays in the DOM
  // and in aria-describedby, so dismissal only hides the visual tooltip.
  function infoHint(target) {
    return target && target.closest ? target.closest('.info-hint') : null;
  }

  function closeOpenHints() {
    var open = document.querySelectorAll('.info-hint.is-open');
    for (var i = 0; i < open.length; i++) open[i].classList.remove('is-open');
  }

  document.addEventListener('click', function (ev) {
    var hint = infoHint(ev.target);
    if (!hint) { closeOpenHints(); return; }
    // Desktop keeps hover/focus; touch has no hover, so a tap toggles.
    if (window.matchMedia && window.matchMedia('(hover: none)').matches) {
      var open = !hint.classList.contains('is-open');
      hint.classList.toggle('is-open', open);
      if (!open) hint.blur();
    }
  });

  document.addEventListener('keydown', function (ev) {
    if (ev.key !== 'Escape') return;
    var shown = document.querySelectorAll('.info-hint.is-open, .info-hint:focus, .info-hint:hover');
    if (!shown.length) return;
    for (var i = 0; i < shown.length; i++) {
      shown[i].classList.add('is-dismissed');
      shown[i].classList.remove('is-open');
    }
  });

  // A dismissed tooltip may open again once the pointer leaves and returns.
  document.addEventListener('pointerout', function (ev) {
    var hint = infoHint(ev.target);
    if (hint && !hint.contains(ev.relatedTarget)) hint.classList.remove('is-dismissed');
  });
  document.addEventListener('focusin', function (ev) {
    var hint = infoHint(ev.target);
    if (hint) hint.classList.remove('is-dismissed');
  });

  // HTMX-опрос #dash-status (каждые 10с, innerHTML) уничтожает фокус и
  // открытые <details> внутри фрагмента: beforeSwap запоминает состояние,
  // afterSwap восстанавливает его без прокрутки и без паузы polling.
  // События названы и в стиле htmx 4 («htmx:before:swap»), и в стиле
  // htmx 1/2 («htmx:beforeSwap») — в бандле 4.0.2 действует первый вариант.
  if (document.getElementById('dash-status') && window.htmx) {
    var savedFocusPath = null;
    var savedFocusFallbackPath = null;
    var savedOpenPaths = [];
    var lastDashboardSwap = Date.now();
    // HTMX already bounds requests; mark an old snapshot stale independently.
    window.setInterval(function () {
      if (Date.now() - lastDashboardSwap >= 20000) setDashboardStale(true);
    }, 1000);

    function swapTarget(ev) {
      var detail = (ev && ev.detail) || {};
      var elt = detail.elt || (detail.ctx && detail.ctx.target) ||
        (ev && ev.target);
      return elt && elt.id === 'dash-status' ? elt : null;
    }

    function setDashboardStale(stale) {
      var notice = document.querySelector('[data-dash-refresh-error]');
      if (!notice) return;
      // Announce only the transition: the interval re-asserts the same state
      // every second and must not repeat the message.
      var wasHidden = notice.hidden;
      notice.hidden = !stale;
      if (stale && wasHidden) announce(notice.textContent);
      else if (!stale && !wasHidden) announce('');
    }

    function dashboardResponseInvalid(ctx) {
      var raw = ctx && ctx.response && ctx.response.raw;
      if (!raw) return true;
      if (raw.status === 401 ||
          (raw.redirected && raw.url && new URL(raw.url, location.href).pathname === '/login')) {
        location.assign('/login?next=%2Fdashboard');
        return true;
      }
      if (raw.redirected || raw.status < 200 || raw.status >= 300 || typeof ctx.text !== 'string') return true;
      try {
        var doc = new DOMParser().parseFromString(ctx.text, 'text/html');
        var root = doc.body.firstElementChild;
        return doc.body.children.length !== 1 || !root || !root.classList.contains('dash-stack') ||
          !root.querySelector('.dash-status-strip') || !root.querySelector('#dash-metrics-title') ||
          !root.querySelector('#dash-events-title');
      } catch (_) { return true; }
    }

    // HTMX 4 emits after:request before swapping even an HTTP error response.
    document.addEventListener('htmx:after:request', function (ev) {
      var ctx = ev && ev.detail && ev.detail.ctx;
      if (!ctx || !ctx.target || ctx.target.id !== 'dash-status') return;
      if (dashboardResponseInvalid(ctx)) {
        setDashboardStale(true);
        ev.preventDefault();
      }
    });

    // Preserve the last good fragment; htmx:error covers fetch/transport failures.
    document.addEventListener('htmx:error', function (ev) {
      var ctx = ev && ev.detail && ev.detail.ctx;
      if (ctx && ctx.target && ctx.target.id === 'dash-status') {
        setDashboardStale(true);
      }
    });

    function rejectDashboardErrorSwap(ev) {
      var ctx = ev && ev.detail && ev.detail.ctx;
      if (ctx && ctx.target && ctx.target.id === 'dash-status' &&
          dashboardResponseInvalid(ctx) && ev.preventDefault) ev.preventDefault();
    }
    ['htmx:before:swap', 'htmx:beforeSwap'].forEach(function (type) {
      document.addEventListener(type, rejectDashboardErrorSwap);
    });

    // Стабильный путь внутри фрагмента: id, если есть, иначе tag:nth-child.
    function nodePath(root, node) {
      if (!node || !root.contains(node)) return null;
      if (node.id) return '#' + node.id;
      var parts = [];
      for (var cur = node; cur && cur !== root; cur = cur.parentElement) {
        var n = 1, sib = cur;
        while ((sib = sib.previousElementSibling)) n++;
        parts.unshift(cur.tagName.toLowerCase() + ':' + n);
      }
      return parts.join('>');
    }

    function findPath(root, path) {
      if (!path) return null;
      if (path.charAt(0) === '#') {
        var byId = document.getElementById(path.slice(1));
        return byId && root.contains(byId) ? byId : null;
      }
      var cur = root;
      var parts = path.split('>');
      for (var i = 0; i < parts.length && cur; i++) {
        var seg = parts[i].split(':');
        var idx = parseInt(seg[1], 10) || 1;
        var kid = cur.children ? cur.children[idx - 1] : null;
        if (!kid || kid.tagName.toLowerCase() !== seg[0]) return null;
        cur = kid;
      }
      return cur;
    }

    // Куда вернуть фокус, если его объект исчез из нового фрагмента: заголовок
    // журнала событий для строк журнала, иначе сам контейнер опроса. Угадывать
    // другую строку по позиции нельзя — это и был баг.
    function focusFallback(target, node) {
      var events = target.querySelector ? target.querySelector('.dash-events') : null;
      if (events && events.contains && events.contains(node)) return '#dash-events-title';
      return target.id ? '#' + target.id : null;
    }

    function onBeforeSwap(ev) {
      var target = swapTarget(ev);
      if (!target) return;
      var active = document.activeElement;
      savedFocusPath = active ? nodePath(target, active) : null;
      savedFocusFallbackPath = savedFocusPath ? focusFallback(target, active) : null;
      savedOpenPaths = [];
      var open = target.querySelectorAll('details[open]');
      for (var i = 0; i < open.length; i++) {
        var p = nodePath(target, open[i]);
        if (p) savedOpenPaths.push(p);
      }
    }

    function onAfterSwap(ev) {
      var target = swapTarget(ev);
      if (!target) return;
      lastDashboardSwap = Date.now();
      setDashboardStale(false);
      for (var i = 0; i < savedOpenPaths.length; i++) {
        var d = findPath(target, savedOpenPaths[i]);
        if (d && d.tagName === 'DETAILS') d.open = true;
      }
      var focusEl = findPath(target, savedFocusPath);
      if (!focusEl && savedFocusPath) focusEl = findPath(target, savedFocusFallbackPath);
      if (focusEl && focusEl.focus) focusEl.focus({ preventScroll: true });
      savedFocusPath = null;
      savedFocusFallbackPath = null;
      savedOpenPaths = [];
    }

    ['htmx:before:swap', 'htmx:beforeSwap'].forEach(function (type) {
      document.addEventListener(type, onBeforeSwap);
    });
    ['htmx:after:swap', 'htmx:afterSwap'].forEach(function (type) {
      document.addEventListener(type, onAfterSwap);
    });
  }
})();
