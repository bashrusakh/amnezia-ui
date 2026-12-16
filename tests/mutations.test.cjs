const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const script = fs.readFileSync(path.join(__dirname, '../internal/web/static/js/mutations.js'), 'utf8');

function harness() {
  const listeners = {};
  const pageListeners = {};
  vm.runInNewContext(script, {
    document: { addEventListener(type, fn) { pageListeners[type] = fn; } },
    window: { addEventListener(type, fn) { listeners[type] = fn; } },
  });
  const button = (name = '', disabled = false) => ({ tagName: 'BUTTON', type: 'submit', name, disabled, textContent: 'Apply' });
  const form = (elements, optedIn = true) => ({
    elements, attrs: {}, matches: () => optedIn,
    getAttribute: () => 'Working…',
    setAttribute(key, value) { this.attrs[key] = value; },
    removeAttribute(key) { delete this.attrs[key]; },
  });
  function submit(target, cancelled = false) {
    const ev = { target, defaultPrevented: cancelled, preventDefault() { this.defaultPrevented = true; } };
    // Page listeners are on document and run before the window-level guard,
    // exactly as the browser dispatches the bubbling submit event.
    if (pageListeners.submit) pageListeners.submit(ev);
    listeners.submit(ev);
    return ev.defaultPrevented;
  }
  return { button, form, submit, restore: () => listeners.pageshow(), onPageSubmit: (fn) => { pageListeners.submit = fn; } };
}

test('cancelled confirmation never locks the form; accepted submission locks it once', () => {
  const h = harness();
  const b = h.button(), external = h.button(), f = h.form([b, external]);
  assert.equal(h.submit(f, true), true);
  assert.equal(b.disabled, false);
  assert.equal(h.submit(f), false);
  assert.equal(b.disabled, true);
  assert.equal(external.disabled, true);
  assert.equal(b.textContent, 'Working…');
  assert.equal(f.attrs['aria-busy'], 'true');
  assert.equal(h.submit(f), true);
});

test('a confirmation that cancels on the page leaves the form reusable', () => {
  const h = harness();
  const b = h.button(), f = h.form([b]);
  let confirmed = false;
  h.onPageSubmit((ev) => { if (!confirmed) ev.preventDefault(); });
  assert.equal(h.submit(f), true);
  assert.equal(b.disabled, false);
  assert.equal(f.attrs['aria-busy'], undefined);
  confirmed = true;
  assert.equal(h.submit(f), false);
  assert.equal(b.disabled, true);
});

test('the second submit of a double click/Enter is prevented while the first is pending', () => {
  const h = harness();
  const f = h.form([h.button()]);
  assert.equal(h.submit(f), false);
  assert.equal(h.submit(f), true);
  assert.equal(h.submit(f), true);
});

test('a button with markup keeps its accessible content while pending', () => {
  const h = harness();
  const b = h.button();
  b.children = [{ tagName: 'SPAN' }];
  const f = h.form([b]);
  assert.equal(h.submit(f), false);
  assert.equal(b.disabled, true);
  assert.equal(b.textContent, 'Apply');
  h.restore();
  assert.equal(b.disabled, false);
});

test('a named submitter keeps its name/value and stays enabled', () => {
  const h = harness();
  const named = h.button('action'), plain = h.button();
  const f = h.form([named, plain]);
  assert.equal(h.submit(f), false);
  assert.equal(named.disabled, false);
  assert.equal(named.textContent, 'Apply');
  assert.equal(plain.disabled, true);
});

test('restore resets only modified buttons and allows a new submission', () => {
  const h = harness();
  const b = h.button(), named = h.button('action'), disabled = h.button('', true);
  const f = h.form([b, named, disabled]);
  h.submit(f);
  assert.equal(named.disabled, false);
  assert.equal(named.textContent, 'Apply');
  h.restore();
  assert.equal(b.disabled, false);
  assert.equal(b.textContent, 'Apply');
  assert.equal(disabled.disabled, true);
  assert.equal(f.attrs['aria-busy'], undefined);
  assert.equal(h.submit(f), false);
});

test('unmarked forms and independent forms retain their own lifecycle', () => {
  const h = harness();
  const a = h.form([h.button()]), b = h.form([h.button()]), unmarked = h.form([h.button()], false);
  h.submit(a);
  assert.equal(h.submit(b), false);
  assert.equal(h.submit(unmarked), false);
  assert.equal(unmarked.elements[0].disabled, false);
});
