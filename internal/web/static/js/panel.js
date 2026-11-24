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

  document.addEventListener('click', function (ev) {
    var target = ev.target;
    if (!target || !target.closest) return;

    var themeBtn = target.closest('[data-theme-set]');
    if (themeBtn) {
      // Без JS форма отправляется обычным POST (значения в name/value кнопок);
      // с JS — мгновенный отклик, серверу уходит тот же POST отдельным запросом.
      ev.preventDefault();
      var value = themeBtn.getAttribute('data-theme-set');
      applyTheme(value);
      var group = themeBtn.closest('.segmented');
      if (group) markPressed(group, themeBtn);
      fetch('/settings/theme', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
        body: 'theme=' + encodeURIComponent(value),
        credentials: 'same-origin'
      }).catch(function () { /* состояние уже применено cookie+атрибутом */ });
      return;
    }

    var closeBtn = target.closest('[data-dismiss]');
    if (closeBtn) {
      var flash = closeBtn.closest('.flash');
      if (flash) flash.remove();
    }
  });
})();
