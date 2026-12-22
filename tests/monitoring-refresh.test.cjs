const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.resolve(__dirname, '..');
const source = fs.readFileSync(path.join(root, 'internal/web/static/js/monitoring.js'), 'utf8');
const clockSource = fs.readFileSync(path.join(root, 'internal/web/static/js/clock.js'), 'utf8');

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
  // Persistent announcer: record every assignment so reset-then-set is visible.
  const announcements = [];
  const live = { _text: '' };
  Object.defineProperty(live, 'textContent', {
    get() { return this._text; },
    set(value) { announcements.push(value); this._text = value; },
  });
  const nodes = {
    'mon-chart': chart,
    'mon-updated': updated,
    'mon-freshness': freshness,
    'mon-freshness-label': { textContent: '' },
    'mon-freshness-status': {},
    'mon-age': { hidden: true, textContent: '' },
    'mon-refresh': refresh,
    'mon-refresh-status': refreshStatus,
    'live-status': live,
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
    requests, assigned, refreshStatus, announcements, live, flush, response,
    clickRefresh() { refresh.listeners.click({ preventDefault() {} }); },
  };
}

// Drives the real monitoring.js poller together with the real clock.js in one
// vm context: the chart summary (#mon-chart aria-label) and the visible range
// (#mon-range) must come from the same shipped clock rule, and an empty poll
// must keep the empty-state summary. Range formatting is not re-implemented
// here; only the agreed localized parts are compared.
function pollHarness() {
  const nodes = {};
  const timers = new Map();
  const intervals = [];
  const requests = [];
  let timerID = 0;
  let fragmentNodes = {};

  function makeNode(id, attrs = {}) {
    return {
      id: id || '', attrs: { ...attrs }, children: [], textContent: '', hidden: false,
      classList: { toggle() {}, contains() { return false; } },
      getAttribute(k) { return this.attrs[k] ?? null; },
      setAttribute(k, v) { this.attrs[k] = v; },
      querySelector(sel) { return sel === 'svg' ? this.children[0] || null : null; },
      querySelectorAll() { return []; },
      appendChild(n) { this.children.push(n); },
      removeChild(n) { this.children.splice(this.children.indexOf(n), 1); },
      contains() { return false; },
      replaceWith(replacement) { nodes[id] = replacement; },
      focus() {},
    };
  }

  const chart = makeNode('mon-chart', {
    'data-interval': '10',
    'data-empty': 'History will appear after the first measurements',
    'data-aria': 'Server speed chart, %s–%s, Upload/Download, Mbps',
    'data-range-from': '2026-12-16T12:32:00Z',
    'data-range-to': '2026-12-16T12:44:27Z',
    'aria-label': 'Server speed chart, 16.12 12:32–16.12 12:44 (UTC)',
  });
  chart.clientWidth = 320;
  nodes['mon-chart'] = chart;
  const range = makeNode('mon-range', { 'data-range': 'Range: %s–%s' });
  nodes['mon-range'] = range;
  const updated = makeNode('mon-updated', { 'data-none': '—' });
  nodes['mon-updated'] = updated;
  nodes['mon-freshness'] = makeNode('mon-freshness', {
    'data-stale': 'STALE', 'data-offline': 'OFFLINE', 'data-updated': 'UPDATED',
  });
  for (const id of ['mon-freshness-label', 'mon-freshness-status', 'mon-age',
    'mon-now', 'mon-clients-panel', 'mon-runtime-warning']) {
    nodes[id] = makeNode(id);
  }

  function fragment(points, generatedAt) {
    const byId = {};
    const state = makeNode('mon-poll-state', {
      'data-generated-at': generatedAt, 'data-history-interval': '10',
    });
    state.querySelectorAll = (sel) => sel !== '[data-mon-history-point]' ? [] : points.map((p) => makeNode('', {
      'data-ts': p.ts, 'data-rx-bps': String(p.rx), 'data-tx-bps': String(p.tx),
    }));
    byId['mon-poll-state'] = state;
    for (const id of ['mon-now', 'mon-clients-panel', 'mon-runtime-warning']) byId[id] = makeNode(id);
    return byId;
  }

  const document = {
    activeElement: null,
    getElementById: (id) => nodes[id] || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener() {},
    createElementNS: () => makeNode(''),
  };
  const windowObj = {
    location: { href: 'https://panel.example/monitoring', assign() {} },
    addEventListener() {}, scrollX: 0, scrollY: 0, scrollTo() {},
  };
  function fetch(p) {
    assert.equal(p, '/monitoring/fragment');
    let resolve;
    const promise = new Promise((res) => { resolve = res; });
    requests.push({ resolve });
    return promise;
  }
  class DOMParser {
    parseFromString() { return { getElementById: (id) => fragmentNodes[id] || null }; }
  }

  const context = vm.createContext({
    document, window: windowObj, fetch,
    AbortController: globalThis.AbortController,
    setTimeout(fn) { const id = ++timerID; timers.set(id, fn); return id; },
    clearTimeout(id) { timers.delete(id); },
    setInterval(fn) { intervals.push(fn); return intervals.length; },
    clearInterval() {},
    URL: globalThis.URL, DOMParser,
  });
  vm.runInContext(clockSource, context);
  vm.runInContext(source, context);

  async function flush() {
    for (let i = 0; i < 20; i++) await Promise.resolve();
    await new Promise((r) => setImmediate(r));
    for (let i = 0; i < 20; i++) await Promise.resolve();
  }
  async function poll(points, generatedAt) {
    const req = requests[requests.length - 1];
    assert.ok(req, 'poll request missing');
    fragmentNodes = fragment(points, generatedAt);
    req.resolve({
      ok: true, status: 200, redirected: false,
      url: 'https://panel.example/monitoring/fragment',
      text: () => Promise.resolve(''),
    });
    await flush();
  }
  // The interval callback is the real poll cadence; the initial fetch already
  // consumed the first request.
  function nextPoll() { intervals[0](); }

  return { chart, range, updated, poll, nextPoll };
}

test('chart summary and visible range stay on one browser-zone clock rule across polling', async () => {
  const savedTZ = process.env.TZ;
  process.env.TZ = 'Asia/Tokyo';
  try {
    const h = pollHarness();
    const parts = (text) => {
      const span = text.match(/(\d{2}\.\d{2} \d{2}:\d{2})–(\d{2}\.\d{2} \d{2}:\d{2})/);
      const zones = text.match(/\((?:GMT[+-]\d+(?::\d{2})?|UTC)\)/g) || [];
      assert.ok(span, `no range in ${JSON.stringify(text)}`);
      assert.equal(zones.length, 1, `exactly one zone label in ${JSON.stringify(text)}`);
      return { from: span[1], to: span[2], zone: zones[0].slice(1, -1) };
    };
    const want = { from: '16.12 21:32', to: '16.12 21:44', zone: 'GMT+9' };

    await h.poll([
      { ts: '2026-12-16T12:32:00Z', rx: 1000000, tx: 2000000 },
      { ts: '2026-12-16T12:38:00Z', rx: 3000000, tx: 1000000 },
      { ts: '2026-12-16T12:44:27Z', rx: 2000000, tx: 4000000 },
    ], '2026-12-16T12:44:27Z');
    assert.deepEqual(parts(h.range.textContent), want);
    assert.deepEqual(parts(h.chart.attrs['aria-label']), want);
    // The freshness clock in the page header is relabeled in the same zone.
    assert.equal(h.updated.textContent, '21:44:27 (GMT+9)');

    // Empty poll: the empty-state summary stays on the chart, no stale range.
    h.nextPoll();
    await h.poll([], '2026-12-16T12:45:27Z');
    assert.equal(h.chart.attrs['aria-label'], 'History will appear after the first measurements');
    assert.equal(h.range.textContent, '—');
    assert.equal(h.updated.textContent, '21:45:27 (GMT+9)');
  } finally {
    if (savedTZ === undefined) delete process.env.TZ;
    else process.env.TZ = savedTZ;
  }
});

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
  assert.equal(h.live.textContent, 'PENDING', 'pending refresh is announced');
  assert.deepEqual(h.announcements, ['', 'PENDING'], 'announcer resets before the message');

  // At cap (2 of 2 in flight): in-progress label, no third request.
  h.clickRefresh();
  assert.equal(h.requests.length, 2, 'at-cap click must not start a third request');
  assert.equal(h.refreshStatus.textContent, 'INPROGRESS');
  assert.equal(h.refreshStatus.hidden, false);
  assert.equal(h.live.textContent, 'INPROGRESS', 'in-progress refresh is announced');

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
