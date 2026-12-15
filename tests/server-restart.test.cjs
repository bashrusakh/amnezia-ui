const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../internal/web/static/js/server.js'), 'utf8');

test('restart message follows edited address and MTU and restores initial state', () => {
  const handlers = {};
  const field = (name, value) => ({ value, getAttribute: () => name, addEventListener(type, fn) { handlers[name] = fn; } });
  const address = field('address', '10.8.1.1/24'), mtu = field('mtu', '1420');
  const message = { textContent: 'Only needed when changing settings', getAttribute: () => 'Connections will be interrupted' };
  const block = { querySelector: () => message, classList: { toggle(_, value) { block.dirty = value; } } };
  const basic = { querySelector: selector => selector.includes('address') ? address : mtu };
  vm.runInNewContext(source, { document: { getElementById: id => id === 'restart-block' ? block : null, querySelector: () => basic } });
  address.value = '10.8.1.2/24'; handlers.address();
  assert.equal(block.dirty, true);
  assert.equal(message.textContent, 'Connections will be interrupted');
  mtu.value = '1400'; handlers.mtu();
  address.value = '10.8.1.1/24'; handlers.address();
  assert.equal(block.dirty, true);
  mtu.value = '1420'; handlers.mtu();
  assert.equal(block.dirty, false);
  assert.equal(message.textContent, 'Only needed when changing settings');
});

test('restart message is not reassigned while the resulting text is unchanged', () => {
  const handlers = {};
  const field = (name, value) => ({ value, getAttribute: () => name, addEventListener(type, fn) { handlers[name] = fn; } });
  const address = field('address', '10.8.1.1/24'), mtu = field('mtu', '1420');
  let sets = 0;
  let current = 'Only needed when changing settings';
  const message = { getAttribute: () => 'Connections will be interrupted' };
  Object.defineProperty(message, 'textContent', {
    get: () => current,
    set(value) { sets += 1; current = value; },
  });
  const block = { querySelector: () => message, classList: { toggle(_, value) { block.dirty = value; } } };
  const basic = { querySelector: selector => selector.includes('address') ? address : mtu };
  vm.runInNewContext(source, { document: { getElementById: id => id === 'restart-block' ? block : null, querySelector: () => basic } });

  // Quiet -> dirty assigns the dirty text exactly once.
  address.value = '10.8.1.2/24'; handlers.address();
  assert.equal(block.dirty, true);
  assert.equal(message.textContent, 'Connections will be interrupted');
  assert.equal(sets, 1);

  // Further dirty edits keep the same resulting text: no reassignment,
  // so the aria-live region is not re-announced on every keystroke.
  mtu.value = '1400'; handlers.mtu();
  address.value = '10.8.1.3/24'; handlers.address();
  address.value = '10.8.1.1/24'; handlers.address(); // MTU still dirty
  assert.equal(block.dirty, true);
  assert.equal(message.textContent, 'Connections will be interrupted');
  assert.equal(sets, 1);

  // Dirty -> revert assigns the quiet text exactly once.
  mtu.value = '1420'; handlers.mtu();
  assert.equal(block.dirty, false);
  assert.equal(message.textContent, 'Only needed when changing settings');
  assert.equal(sets, 2);

  // A further clean input event keeps the same quiet text: no reassignment.
  handlers.address();
  assert.equal(sets, 2);
});
