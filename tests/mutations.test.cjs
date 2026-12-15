const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const script = fs.readFileSync(path.join(__dirname, '../internal/web/static/js/mutations.js'), 'utf8');

function harness() {
  const listeners = {};
  vm.runInNewContext(script, {
    document: { addEventListener(type, fn) { listeners[type] = fn; } },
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
    listeners.submit(ev);
    return ev.defaultPrevented;
  }
  return { button, form, submit, restore: () => listeners.pageshow() };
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
