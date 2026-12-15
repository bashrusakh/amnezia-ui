/* Guard explicitly opted-in native POST forms after validation and confirmation. */
(function () {
  'use strict';
  var pending = new Map();

  document.addEventListener('submit', function (ev) {
    var form = ev.target;
    if (!form.matches('form[data-submit-pending]')) return;
    if (pending.has(form)) {
      ev.preventDefault();
      return;
    }
    if (ev.defaultPrevented) return;

    var buttons = [];
    Array.from(form.elements).forEach(function (button) {
      // Do not disable named submitters: their name/value belongs to the POST.
      if (button.tagName !== 'BUTTON' || button.type !== 'submit' || button.name || button.disabled) return;
      buttons.push({ button: button, text: button.textContent });
      button.textContent = form.getAttribute('data-submit-pending');
      button.disabled = true;
    });
    pending.set(form, buttons);
    form.setAttribute('aria-busy', 'true');
  });

  // Back/forward cache may restore the old DOM after the POST navigation.
  window.addEventListener('pageshow', function () {
    pending.forEach(function (buttons, form) {
      buttons.forEach(function (entry) {
        entry.button.textContent = entry.text;
        entry.button.disabled = false;
      });
      form.removeAttribute('aria-busy');
    });
    pending.clear();
  });
})();
