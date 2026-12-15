const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../internal/web/static/js/panel.js'), 'utf8');

test('Dashboard keeps a stale notice until a structurally valid response is swapped', () => {
  const handlers = {};
  const root = {classList: {contains: () => true}, querySelector: () => ({})};
  const notice = {hidden: true}, target = {id: 'dash-status', querySelectorAll: () => []};
  let now = 0, tick;
  const document = {getElementById: () => target, querySelector: () => notice,
    addEventListener(type, fn) { (handlers[type] ||= []).push(fn); }};
  class DOMParser {parseFromString(text) {
    return {body: {children: text === 'valid' ? [root] : [], firstElementChild: text === 'valid' ? root : null}};
  }}
  vm.runInNewContext(source, {document, window: {htmx: {}, setInterval(fn) {tick = fn;}},
    Date: {now: () => now}, DOMParser});
  const ctx = text => ({target, text, response: {raw: {status: 200, redirected: false}}});
  function dispatch(type, data) {
    const event = {detail: {ctx: data}, defaultPrevented: false, preventDefault() {this.defaultPrevented = true;}};
    for (const fn of handlers[type] || []) fn(event);
    return event;
  }
  now = 20000; tick();
  assert.equal(notice.hidden, false);
  assert.equal(dispatch('htmx:after:request', ctx('bad')).defaultPrevented, true);
  assert.equal(notice.hidden, false);
  assert.equal(dispatch('htmx:after:request', ctx('valid')).defaultPrevented, false);
  assert.equal(notice.hidden, false);
  dispatch('htmx:after:swap', ctx('valid'));
  assert.equal(notice.hidden, true);
  now = 39999; tick(); assert.equal(notice.hidden, true);
  now = 40000; tick(); assert.equal(notice.hidden, false);
});
