const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.resolve(__dirname, '..');
const source = fs.readFileSync(path.join(root, 'internal/web/static/js/monitoring.js'), 'utf8');

// Drives the real monitoring.js poller with a minimal mock DOM (same style
// as tests/dashboard-poll.test.cjs). Only the refresh-status and
// session-expiry branches are exercised; fragment rendering is covered by
// TestMonitoringPollingLifecycle in internal/web.
function harness() {
  const requests = [], assigned = [], timers = new Map();
  let timerID = 0;
  const fakeSetTimeout = (fn, ms) => { const id = ++timerID; timers.set(id, { fn, ms }); return id; };
  const fakeClearTimeout = (id) => timers.delete(id);

  const chart = {
    clientWidth: 320, attrs: {}, children: [],
    getAttribute(k) { return k === 'data-interval' ? '10' : k === 'data-empty' ? 'empty' : null; },
    querySelector() { return null; },
    removeChild() {}, appendChild(n) { this.children.push(n); },
    setAttribute(k, v) { this.attrs[k] = v; },
  };
  const updated = { textContent: '', getAttribute(k) { return k === 'data-none' ? '—' : null; } };
  const freshness = {
    attrs: { 'data-generated-at': '', 'data-stale': 'STALE', 'data-offline': 'OFFLINE', 'data-updated': 'UPDATED' },
    classList: { toggle() {} },
    getAttribute(k) { return this.attrs[k] ?? null; },
  };
  const refreshStatus = {
    textContent: 'PENDING', hidden: true,
    getAttribute(k) { return k === 'data-in-progress' ? 'INPROGRESS' : null; },
  };
  const refresh = { listeners: {}, addEventListener(type, fn) { this.listeners[type] = fn; } };
  const nodes = {
    'mon-chart': chart,
    'mon-updated': updated,
    'mon-freshness': freshness,
    'mon-freshness-label': { textContent: '' },
    'mon-freshness-status': {},
    'mon-age': { hidden: true, textContent: '' },
    'mon-refresh': refresh,
    'mon-refresh-status': refreshStatus,
  };
  const document = {
    getElementById: (id) => nodes[id] || null,
    createElementNS: () => ({
      attrs: {}, children: [], setAttribute(k, v) { this.attrs[k] = v; }, appendChild(n) { this.children.push(n); },
    }),
    activeElement: null,
    querySelector: () => null,
  };
  const windowObj = {
    location: { href: 'https://panel.example/monitoring', assign: (url) => assigned.push(url) },
    addEventListener() {}, scrollX: 0, scrollY: 0, scrollTo() {},
  };
  function fetch(p, options = {}) {
    assert.equal(p, '/monitoring/fragment');
    assert.equal(options.cache, 'no-store');
    assert.equal(options.credentials, 'same-origin');
    let resolve, reject;
    const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
    const req = { options, resolve, reject };
    if (options.signal) options.signal.addEventListener('abort', () => reject(new Error('aborted')));
    requests.push(req);
    return promise;
  }
  vm.runInNewContext(source, {
    document, window: windowObj, fetch,
    AbortController: globalThis.AbortController,
    setTimeout: fakeSetTimeout, clearTimeout: fakeClearTimeout,
    setInterval: () => 0, clearInterval: () => {},
    URL: globalThis.URL,
  });
  const response = ({ status = 200, ok = true, redirected = false, url = 'https://panel.example/monitoring/fragment' } = {}) => ({
    status, ok, redirected, url, text: () => Promise.resolve('<html></html>'),
  });
  async function flush() {
    for (let i = 0; i < 15; i++) await Promise.resolve();
    await new Promise((r) => setImmediate(r));
    for (let i = 0; i < 15; i++) await Promise.resolve();
  }
  return {
    requests, assigned, refreshStatus, flush, response,
    clickRefresh() { refresh.listeners.click({ preventDefault() {} }); },
  };
}

test('session expiry redirects for login-shaped, setup-shaped and 401 responses; generic errors do not', async () => {
  const cases = [
    ['login-shaped redirect',
      { redirected: true, url: 'https://panel.example/login?next=%2Fmonitoring' },
      ['/login?next=%2Fmonitoring']],
    ['setup-shaped redirect',
      { redirected: true, url: 'https://panel.example/setup' },
      ['/setup']],
    ['401 response',
      { status: 401, ok: false },
      ['/login?next=%2Fmonitoring']],
    ['generic 503 does not redirect',
      { status: 503, ok: false },
      []],
  ];
  for (const [name, shape, want] of cases) {
    const h = harness();
    assert.equal(h.requests.length, 1, `${name}: initial poll fetch missing`);
    h.requests[0].resolve(h.response(shape));
    await h.flush();
    assert.deepEqual(h.assigned, want, name);
  }
});

test('manual refresh: below-cap click shows pending text; at-cap click shows in-progress text, starts nothing, hides on drain', async () => {
  const h = harness();
  assert.equal(h.requests.length, 1, 'initial poll is the one in-flight request');
  assert.equal(h.refreshStatus.hidden, true);

  // Below cap (1 of 2 in flight): pending text, request starts.
  h.clickRefresh();
  assert.equal(h.requests.length, 2, 'below-cap click must start a request');
  assert.equal(h.refreshStatus.textContent, 'PENDING');
  assert.equal(h.refreshStatus.hidden, false);

  // At cap (2 of 2 in flight): in-progress label, no third request.
  h.clickRefresh();
  assert.equal(h.requests.length, 2, 'at-cap click must not start a third request');
  assert.equal(h.refreshStatus.textContent, 'INPROGRESS');
  assert.equal(h.refreshStatus.hidden, false);

  // One drain keeps the note visible; the last drain hides it.
  h.requests[0].reject(new Error('network failure'));
  await h.flush();
  assert.equal(h.refreshStatus.hidden, false, 'note stays while a request is still in flight');
  h.requests[1].reject(new Error('network failure'));
  await h.flush();
  assert.equal(h.refreshStatus.hidden, true, 'note hides when in-flight requests drain');
  assert.deepEqual(h.assigned, [], 'rejections must not redirect');

  // After draining, refresh works again with the pending label.
  h.clickRefresh();
  assert.equal(h.requests.length, 3);
  assert.equal(h.refreshStatus.textContent, 'PENDING');
  assert.equal(h.refreshStatus.hidden, false);
  h.requests[2].reject(new Error('network failure'));
  await h.flush();
  assert.equal(h.refreshStatus.hidden, true);
});
