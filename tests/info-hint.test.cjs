const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '../internal/web/static/js/panel.js'), 'utf8');

// Minimal DOM for the InfoHint block: one focused hint, document-level
// listeners and nothing for the dashboard block (no #dash-status).
function harness({ hoverNone = false } = {}) {
  const handlers = {};
  const classes = new Set();
  const hint = {
    blurred: 0,
    classList: {
      add: (v) => classes.add(v),
      remove: (v) => classes.delete(v),
      contains: (v) => classes.has(v),
      toggle: (v, force) => {
        const on = force === undefined ? !classes.has(v) : force;
        if (on) classes.add(v); else classes.delete(v);
        return on;
      },
    },
    closest(selector) { return selector === '.info-hint' ? this : null; },
    contains() { return false; },
    blur() {
      this.blurred += 1;
      if (document.activeElement === this) document.activeElement = null;
    },
  };
  const document = {
    activeElement: hint,
    cookie: '',
    documentElement: { dataset: {} },
    getElementById: () => null,
    addEventListener(type, fn) { (handlers[type] ||= []).push(fn); },
    querySelectorAll(selector) {
      const matched = String(selector).split(',').some((part) => {
        part = part.trim();
        if (part === '.info-hint.is-open') return classes.has('is-open');
        return part === '.info-hint:focus' || part === '.info-hint:hover';
      });
      return matched ? [hint] : [];
    },
  };
  const window = {
    matchMedia: (query) => ({ matches: hoverNone && query === '(hover: none)' }),
  };
  vm.runInNewContext(source, { document, window });
  function dispatch(type, init = {}) {
    const ev = {
      target: hint, relatedTarget: null, key: '',
      defaultPrevented: false, preventDefault() { this.defaultPrevented = true; },
      ...init,
    };
    for (const fn of handlers[type] || []) fn(ev);
    return ev;
  }
  return { hint, classes, document, dispatch };
}

test('Escape dismisses an InfoHint but keeps focus on its trigger', () => {
  const h = harness();
  h.classes.add('is-open');

  h.dispatch('keydown', { key: 'Escape' });
  assert.equal(h.classes.has('is-open'), false, 'the tooltip closes');
  assert.equal(h.classes.has('is-dismissed'), true, 'the dismissed state hides it');
  assert.equal(h.hint.blurred, 0, 'focus must stay on the trigger');
  assert.equal(h.document.activeElement, h.hint);

  // A non-Escape key leaves the hint alone.
  h.classes.delete('is-dismissed');
  h.classes.add('is-open');
  h.dispatch('keydown', { key: 'Tab' });
  assert.equal(h.classes.has('is-open'), true);
  assert.equal(h.classes.has('is-dismissed'), false);

  // The dismissed tooltip may open again after the pointer leaves and returns.
  h.dispatch('keydown', { key: 'Escape' });
  assert.equal(h.classes.has('is-dismissed'), true);
  h.dispatch('pointerout', { relatedTarget: {} });
  assert.equal(h.classes.has('is-dismissed'), false);
  h.dispatch('keydown', { key: 'Escape' });
  h.dispatch('focusin');
  assert.equal(h.classes.has('is-dismissed'), false);
});

test('tap toggle on a coarse pointer still closes and blurs the hint', () => {
  const h = harness({ hoverNone: true });
  h.classes.add('is-open');

  h.dispatch('click');
  assert.equal(h.classes.has('is-open'), false, 'tap closes the open hint');
  assert.equal(h.hint.blurred, 1, 'closing by tap returns focus to the page');

  h.dispatch('click');
  assert.equal(h.classes.has('is-open'), true, 'tap reopens it');
  assert.equal(h.hint.blurred, 1, 'opening does not blur');
});
