const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.resolve(__dirname, '..');
const script = fs.readFileSync(path.join(root, 'internal/web/static/js/clients.js'), 'utf8');

class El {
  constructor(attrs = {}) {
    this.attrs = { ...attrs };
    this.listeners = {};
    this.hidden = false;
    this.disabled = false;
    this.value = '';
    this.textContent = '';
    this.open = false;
    this.parentNode = null;
    const classes = new Set();
    this.classList = {
      add: (v) => classes.add(v),
      remove: (v) => classes.delete(v),
      contains: (v) => classes.has(v),
      toggle: (v, force) => { if (force) classes.add(v); else classes.delete(v); },
    };
  }
  getAttribute(name) {
    if (name === 'src' && this.src !== undefined) return this.src;
    return this.attrs[name] ?? null;
  }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  removeAttribute(name) { delete this.attrs[name]; }
  addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }
  dispatch(type) { for (const fn of this.listeners[type] || []) fn({ target: this }); }
  querySelectorAll() { return []; }
  querySelector() { return null; }
  appendChild(child) { child.parentNode = this; }
  cloneNode() {
    const copy = new El({ ...this.attrs });
    copy.parentNode = this.parentNode;
    copy.hidden = this.hidden;
    if (this.src !== undefined) copy.src = this.src;
    return copy;
  }
  showModal() { this.open = true; }
  focus() {}
  select() {}
  remove() {}
  click() { this.clicked = (this.clicked || 0) + 1; }
}

function harness() {
  const nodes = {};
  const docListeners = {};
  const windowListeners = {};
  const requests = [];
  const timers = new Map();
  let timerID = 0;
  const fakeSetTimeout = (fn, ms) => { const id = ++timerID; timers.set(id, { fn, ms }); return id; };
  const fakeClearTimeout = (id) => timers.delete(id);
  function fireTimers(ms) {
    for (const [id, t] of [...timers.entries()]) {
      if (t.ms === ms) { timers.delete(id); t.fn(); }
    }
  }
  const createdAnchors = [];
  const createdUrls = [], revokedUrls = [], clipboardWrites = [];

  const roster = new El({ 'data-runtime': '1' });
  nodes['clients-roster'] = roster;
  // The persistent announcer records every assignment, so a reset-then-set
  // (and therefore a repeated identical message) is observable.
  const announcements = [];
  const live = { _text: '' };
  Object.defineProperty(live, 'textContent', {
    get() { return this._text; },
    set(value) { announcements.push(value); this._text = value; },
  });
  nodes['live-status'] = live;
  nodes['export-status'] = new El(); nodes['export-status'].hidden = true;
  nodes['export-status'].textContent = 'Preparing configuration…';
  nodes['export-error'] = new El({ 'data-fallback': 'Export failed' }); nodes['export-error'].hidden = true;

  const imgParent = {
    replaceChild(next, prev) {
      next.parentNode = this; prev.parentNode = null; nodes['qr-dialog-img'] = next;
    },
  };
  const qrImg = new El({ id: 'qr-dialog-img', alt: 'QR' });
  qrImg.parentNode = imgParent;
  nodes['qr-dialog-img'] = qrImg;
  nodes['qr-dialog'] = new El();
  nodes['qr-loading'] = new El(); nodes['qr-loading'].hidden = true;
  nodes['qr-loading'].textContent = 'Preparing configuration…';
  nodes['qr-error'] = new El({ 'data-fallback': 'QR failed' }); nodes['qr-error'].hidden = true;
  nodes['qr-retry'] = new El(); nodes['qr-retry'].hidden = true;
  nodes['qr-client-name'] = new El();

  nodes['vpn-dialog'] = new El({
    'data-loading': 'Loading', 'data-copied': 'Copied',
    'data-manual': 'Manual', 'data-failed': 'Export failed',
  });
  nodes['vpn-link'] = new El();
  nodes['vpn-status'] = new El();
  nodes['vpn-copy'] = new El(); nodes['vpn-copy'].disabled = true;
  nodes['vpn-client-name'] = new El();

  const document = {
    getElementById: (id) => nodes[id] || null,
    addEventListener(type, fn) { (docListeners[type] ||= []).push(fn); },
    createElement() { const el = new El(); createdAnchors.push(el); return el; },
    body: { appendChild() {} },
    execCommand: () => true,
  };
  const windowObj = {
    addEventListener(type, fn) { windowListeners[type] = fn; },
    confirm: () => true,
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
  };
  function fetch(url, options = {}) {
    if (options.cache !== 'no-store' || options.credentials !== 'same-origin') {
      throw new Error('export fetch options changed');
    }
    let resolve, reject;
    const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
    const req = { url, options, resolve, reject };
    if (options.signal) {
      options.signal.addEventListener('abort', () =>
        reject(Object.assign(new Error('AbortError'), { name: 'AbortError' })));
    }
    requests.push(req);
    return promise;
  }
  class FakeURL extends URL {}
  FakeURL.createObjectURL = (blob) => { createdUrls.push(blob); return 'blob:fake-' + createdUrls.length; };
  FakeURL.revokeObjectURL = (u) => revokedUrls.push(u);

  vm.runInNewContext(script, {
    document, window: windowObj,
    navigator: { clipboard: { writeText: (text) => { clipboardWrites.push(text); return Promise.resolve(); } } },
    location: { pathname: '/clients', hash: '', search: '', href: 'https://panel.example/clients' },
    history: { state: {}, replaceState() {} },
    fetch, AbortController, URL: FakeURL, URLSearchParams,
    setTimeout: fakeSetTimeout, clearTimeout: fakeClearTimeout,
  });

  function anchor(attrs, selector) {
    const el = new El(attrs);
    el.closest = (sel) => (sel === selector ? el : null);
    return el;
  }
  function click(target) {
    const ev = { target, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } };
    for (const fn of docListeners.click || []) fn(ev);
    return ev;
  }
  async function flush() {
    for (let i = 0; i < 15; i++) await Promise.resolve();
    await new Promise((r) => setImmediate(r));
    for (let i = 0; i < 15; i++) await Promise.resolve();
  }
  const response = ({ ok = true, status = 200, type = 'text/plain', disposition = 'attachment; filename="x"', text = '', blob = {} } = {}) => ({
    ok, status, redirected: false, url: 'https://panel.example/x',
    headers: { get: (n) => (n.toLowerCase() === 'content-type' ? type
      : n.toLowerCase() === 'content-disposition' ? disposition : '') },
    text: () => Promise.resolve(text),
    blob: () => Promise.resolve(blob),
  });
  return {
    nodes, announcements, live, requests, createdAnchors, createdUrls, revokedUrls, clipboardWrites,
    anchor, click, flush, response, fireTimers, timers,
    timerCount: (ms) => [...timers.values()].filter((t) => t.ms === ms).length,
  };
}

test('CONF/ZIP: same-link duplicate clicks suppressed; pending clears on success, failure and timeout-abort', async () => {
  const h = harness();
  const conf = h.anchor({ 'data-export': 'conf', href: '/clients/a/conf', 'data-filename': 'amnezia_for_awg.conf' }, 'a[data-export]');
  const zip = h.anchor({ 'data-export': 'zip', href: '/clients/zip', 'data-filename': 'amnezia-clients.zip' }, 'a[data-export]');
  const status = h.nodes['export-status'], error = h.nodes['export-error'];

  h.click(conf); h.click(conf); h.click(conf);
  assert.equal(h.requests.length, 1, 'same-link duplicate clicks must not refetch');
  assert.equal(conf.getAttribute('aria-busy'), 'true');
  assert.equal(status.hidden, false);
  assert.equal(h.live.textContent, 'Preparing configuration…', 'export start is announced');
  assert.deepEqual(h.announcements, ['', 'Preparing configuration…'],
    'the announcer is reset before the message is set');

  h.click(zip);
  assert.equal(h.requests.length, 2, 'a different link is not suppressed by the pending one');
  assert.deepEqual(h.announcements.slice(-2), ['', 'Preparing configuration…'],
    'an identical repeated message is announced again');

  h.requests[0].resolve(h.response({ blob: { kind: 'conf' } }));
  await h.flush();
  assert.equal(h.createdAnchors.length, 1);
  assert.equal(h.createdAnchors[0].download, 'amnezia_for_awg.conf');
  assert.equal(h.createdAnchors[0].clicked, 1);
  assert.equal(conf.getAttribute('aria-busy'), null, 'success must clear pending');
  assert.equal(status.hidden, false, 'status stays while ZIP is still pending');

  // Failure clears pending: a retry click starts a fresh request.
  h.click(conf);
  assert.equal(h.requests.length, 3);
  h.requests[2].reject(new Error('network failure'));
  await h.flush();
  assert.equal(conf.getAttribute('aria-busy'), null);
  assert.equal(error.hidden, false);
  assert.equal(error.textContent, 'Export failed');

  // Server-text failure on ZIP shows the server text and drains the status.
  h.requests[1].resolve(h.response({ ok: false, status: 409, text: 'No endpoint set' }));
  await h.flush();
  assert.equal(error.textContent, 'No endpoint set');
  assert.equal(zip.getAttribute('aria-busy'), null);
  assert.equal(status.hidden, true, 'status hides when the last export drains');
  assert.equal(h.live.textContent, '', 'a role=alert error is not echoed by the announcer');

  // Timeout-abort clears pending: the 30s timer aborts, then a retry works.
  h.click(zip);
  assert.equal(h.requests.length, 4);
  h.fireTimers(30000);
  assert.equal(h.requests[3].options.signal.aborted, true);
  await h.flush();
  assert.equal(zip.getAttribute('aria-busy'), null, 'timeout-abort must clear pending');
  assert.equal(error.textContent, 'Export failed');
  assert.equal(status.hidden, true);
  assert.equal(h.live.textContent, '', 'a timed-out export only clears the announcer');

  h.click(zip);
  assert.equal(h.requests.length, 5, 'retry after timeout-abort must start a new request');
  h.requests[4].resolve(h.response({ type: 'application/zip', blob: { kind: 'zip' } }));
  await h.flush();
  assert.equal(h.createdAnchors.at(-1).download, 'amnezia-clients.zip');
  assert.equal(zip.getAttribute('aria-busy'), null);
  assert.equal(h.live.textContent, '', 'a successful drain clears the announcer');
});

test('QR dialog: loading -> error -> retry re-run, timeout -> retry, name via textContent (empty degrades)', async () => {
  const h = harness();
  const dialog = h.nodes['qr-dialog'], loading = h.nodes['qr-loading'];
  const error = h.nodes['qr-error'], retry = h.nodes['qr-retry'], name = h.nodes['qr-client-name'];
  const link = h.anchor({ 'data-qr': '/clients/a/qr', 'data-client-name': 'alice' }, '[data-qr]');

  const ev = h.click(link);
  assert.equal(ev.defaultPrevented, true);
  assert.equal(dialog.open, true);
  assert.equal(loading.hidden, false, 'loading visible after open');
  assert.equal(h.live.textContent, 'Preparing configuration…', 'QR open is announced');
  assert.equal(retry.hidden, true);
  assert.equal(name.textContent, ' — alice');
  assert.equal(h.requests.length, 0, 'image load itself drives the QR request');
  assert.ok(h.nodes['qr-dialog-img'].src.startsWith('/clients/a/qr?t='), 'cache-busted QR src');
  assert.equal(h.timerCount(30000), 1, 'QR timeout armed');

  h.nodes['qr-dialog-img'].dispatch('load');
  assert.equal(loading.hidden, true, 'load clears loading');
  assert.equal(h.timerCount(30000), 0, 'load clears the timeout timer');

  // Reopen, then image error -> diagnostic fetch -> visible error + retry.
  h.click(link);
  assert.equal(loading.hidden, false);
  const failedSrc = h.nodes['qr-dialog-img'].src;
  h.nodes['qr-dialog-img'].dispatch('error');
  assert.equal(h.requests.length, 1);
  assert.equal(h.requests[0].url, failedSrc);
  assert.equal(loading.hidden, false, 'loading stays during the diagnostic fetch');
  const announcedBeforeError = h.announcements.length;
  h.requests[0].resolve(h.response({ ok: false, status: 404, text: 'QR boom' }));
  await h.flush();
  assert.equal(loading.hidden, true, 'error clears loading');
  assert.equal(retry.hidden, false, 'error offers retry');
  assert.equal(error.hidden, false);
  assert.equal(error.textContent, 'QR boom');
  assert.equal(h.announcements.length, announcedBeforeError,
    'the role=alert QR error is not echoed by the announcer');
  assert.equal(h.nodes['qr-dialog-img'].hidden, true);

  // Retry re-runs the whole opening.
  retry.dispatch('click');
  assert.equal(loading.hidden, false, 'retry shows loading again');
  assert.equal(retry.hidden, true, 'retry hides itself while loading');
  assert.equal(error.hidden, true);
  assert.equal(error.textContent, '');
  assert.equal(h.live.textContent, 'Preparing configuration…', 'retry announces loading again');
  assert.equal(name.textContent, ' — alice');

  // Timeout (no load/error within 30s) -> fallback error + retry.
  const announcedBeforeTimeout = h.announcements.length;
  h.fireTimers(30000);
  assert.equal(loading.hidden, true, 'timeout clears loading');
  assert.equal(retry.hidden, false, 'timeout offers retry');
  assert.equal(error.textContent, 'QR failed');
  assert.equal(h.announcements.length, announcedBeforeTimeout,
    'the role=alert timeout error is not echoed by the announcer');

  // Retry after timeout recovers; a load settles it.
  retry.dispatch('click');
  assert.equal(loading.hidden, false);
  h.nodes['qr-dialog-img'].dispatch('load');
  assert.equal(loading.hidden, true);

  // Name is assigned as text (markup-like names stay literal text), and an
  // absent name degrades to the empty suffix instead of " — undefined".
  h.click(h.anchor({ 'data-qr': '/clients/b/qr', 'data-client-name': 'ali<b>ce' }, '[data-qr]'));
  assert.equal(name.textContent, ' — ali<b>ce');
  h.click(h.anchor({ 'data-qr': '/clients/b/qr' }, '[data-qr]'));
  assert.equal(name.textContent, '', 'empty client name degrades gracefully');

  // Closing invalidates the opening: a late image error starts no fetch.
  const before = h.requests.length;
  dialog.dispatch('close');
  assert.equal(loading.hidden, true);
  h.nodes['qr-dialog-img'].dispatch('error');
  assert.equal(h.requests.length, before, 'late error after close must be inert');
});

test('VPN dialog: close after a loaded link re-disables copy and clears the link', async () => {
  const h = harness();
  const link = h.anchor({ 'data-vpn': '/clients/a/vpn', 'data-client-name': 'alice' }, '[data-vpn]');
  const copy = h.nodes['vpn-copy'], field = h.nodes['vpn-link'], status = h.nodes['vpn-status'];

  h.click(link);
  assert.equal(h.nodes['vpn-dialog'].open, true);
  assert.equal(h.nodes['vpn-client-name'].textContent, ' — alice');
  assert.equal(copy.disabled, true);
  assert.equal(status.textContent, 'Loading');

  h.requests[0].resolve(h.response({ text: 'vpn://example\n' }));
  await h.flush();
  assert.equal(field.value, 'vpn://example');
  assert.equal(copy.disabled, false, 'copy enabled once the link loaded');
  assert.deepEqual(h.clipboardWrites, ['vpn://example']);

  h.nodes['vpn-dialog'].dispatch('close');
  assert.equal(copy.disabled, true, 'close must re-disable copy');
  assert.equal(field.value, '', 'close must clear the copied link');
});
