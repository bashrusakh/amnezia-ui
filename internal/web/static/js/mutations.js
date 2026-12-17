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

    var pendingText = form.getAttribute('data-submit-pending') || '';
    var buttons = [];
    Array.from(form.elements).forEach(function (button) {
      // Do not disable named submitters: their name/value belongs to the POST.
      if (button.tagName !== 'BUTTON' || button.type !== 'submit' || button.name || button.disabled) return;
      var entry = { button: button, text: null, pendingLabel: null };
      if (button.children && button.children.length) {
        // Buttons with markup (icons, screen-reader text) keep their content:
        // overwriting textContent would drop the accessible client name.
        // Append the pending state instead, so both remain available.
        var label = document.createElement('span');
        label.className = 'sr-only';
        label.textContent = pendingText ? ' ' + pendingText : '';
        button.appendChild(label);
        entry.pendingLabel = label;
      } else {
        entry.text = button.textContent;
        button.textContent = pendingText;
      }
      button.disabled = true;
      buttons.push(entry);
    });
    pending.set(form, buttons);
    form.setAttribute('aria-busy', 'true');
  });

  // Back/forward cache may restore the old DOM after the POST navigation.
  window.addEventListener('pageshow', function () {
    pending.forEach(function (buttons, form) {
      buttons.forEach(function (entry) {
        if (entry.pendingLabel) {
          if (entry.pendingLabel.parentNode === entry.button) entry.button.removeChild(entry.pendingLabel);
        } else if (entry.text !== null) {
          entry.button.textContent = entry.text;
        }
        entry.button.disabled = false;
      });
      form.removeAttribute('aria-busy');
    });
    pending.clear();
  });
})();
