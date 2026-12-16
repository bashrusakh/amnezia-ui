/* Guard explicitly opted-in native POST forms after validation and confirmation. */
(function () {
  'use strict';
  var pending = new Map();

  // window, not document: the submit event bubbles document -> window, so
  // every page listener (delete confirmations, HTMX interception) has already
  // had its say. A cancelled confirmation is visible as defaultPrevented and
  // must leave the form reusable instead of locking it.
  window.addEventListener('submit', function (ev) {
    var form = ev.target;
    if (!form.matches || !form.matches('form[data-submit-pending]')) return;
    if (pending.has(form)) {
      ev.preventDefault();
      return;
    }
    if (ev.defaultPrevented) return;

    var buttons = [];
    Array.from(form.elements).forEach(function (button) {
      // Do not disable named submitters: their name/value belongs to the POST.
      if (button.tagName !== 'BUTTON' || button.type !== 'submit' || button.name || button.disabled) return;
      // Buttons with markup (icons, screen-reader text) keep their content:
      // overwriting textContent would drop the accessible client name.
      var text = button.children && button.children.length ? null : button.textContent;
      if (text !== null) button.textContent = form.getAttribute('data-submit-pending');
      button.disabled = true;
      buttons.push({ button: button, text: text });
    });
    pending.set(form, buttons);
    form.setAttribute('aria-busy', 'true');
  });

  // Back/forward cache may restore the old DOM after the POST navigation.
  window.addEventListener('pageshow', function () {
    pending.forEach(function (buttons, form) {
      buttons.forEach(function (entry) {
        if (entry.text !== null) entry.button.textContent = entry.text;
        entry.button.disabled = false;
      });
      form.removeAttribute('aria-busy');
    });
    pending.clear();
  });
})();
