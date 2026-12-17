const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

function test(name, fn) {
  fn();
  console.log(`ok - ${name}`);
}

const root = path.resolve(__dirname, '..');
const script = fs.readFileSync(path.join(root, 'internal/web/static/js/clients.js'), 'utf8');
const template = fs.readFileSync(path.join(root, 'internal/web/templates/clients.html'), 'utf8');
const ru = fs.readFileSync(path.join(root, 'internal/i18n/catalog_ru.go'), 'utf8');
const en = fs.readFileSync(path.join(root, 'internal/i18n/catalog_en.go'), 'utf8');

class Element {
  constructor(attrs = {}) {
    this.attrs = { ...attrs };
    this.handlers = {};
    this.hidden = false;
    this.checked = false;
    this.indeterminate = false;
    this.disabled = false;
    this.value = '';
    this.textContent = '';
    this.children = [];
  }
  getAttribute(name) { return this.attrs[name] ?? null; }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  removeAttribute(name) { delete this.attrs[name]; }
  addEventListener(type, fn) { (this.handlers[type] ||= []).push(fn); }
  dispatch(type, target = this) {
    for (const fn of this.handlers[type] || []) fn({ target, preventDefault() {} });
  }
  querySelector(selector) {
    if (selector === 'input[name="id"]') return this.checkbox;
    if (selector === '.row-name') return this.nameEl;
    return null;
  }
  querySelectorAll(selector) {
    if (selector === '[data-client-row]') return this.children;
    if (selector === '.row-name') return this.children.flatMap((child) => (child.nameEl ? [child.nameEl] : []));
    return [];
  }
  appendChild(row) {
    this.children = this.children.filter((child) => child !== row);
    this.children.push(row);
    row.parentNode = this;
  }
}

function harness(initialRows, runtime = '1', initialLocation = { hash: '', search: '' }, options = {}) {
  const row = (data) => {
    const el = new Element(data);
    el.checkbox = new Element();
    el.checkbox.name = 'id';
    el.checkbox.checked = false;
    el.nameEl = new Element();
    el.nameEl.scrollWidth = 0;
    el.nameEl.clientWidth = 0;
    return el;
  };
  const rows = initialRows.map(row);
  const roster = new Element({ 'data-runtime': runtime });
  roster.children = rows.slice();
  rows.forEach((item) => { item.parentNode = roster; });
  const search = new Element();
  search.focus = () => {};
  const reset = new Element();
  const filter = new Element();
  filter.value = 'all';
  filter.options = ['all', 'enabled', 'disabled', 'online', 'offline']
    .map((value) => ({ value, disabled: runtime !== '1' && (value === 'online' || value === 'offline') }));
  const sort = new Element();
  sort.value = 'created-desc';
  sort.options = ['created-desc', 'created-asc', 'name-asc', 'name-desc', 'ip-asc', 'ip-desc',
    'handshake-asc', 'handshake-desc', 'rx-desc', 'rx-asc', 'tx-desc', 'tx-asc', 'traffic-desc']
    .map((value) => ({ value }));
  const count = new Element({ 'data-count-tpl': '%d shown of %d' });
  const selected = new Element({ 'data-count-tpl': '%d selected' });
  const noMatch = new Element();
  const selectAll = new Element();
  const selectVisible = new Element();
  selectVisible.hidden = true;
  const bulkForm = new Element();
  const bulkActions = new Element();
  const buttons = ['enable', 'disable', 'delete'].map(value => new Element({ name: 'action', value }));
  const deleteButton = buttons[2];
  deleteButton.attrs['data-confirm'] = 'Delete selected?';
  deleteButton.attrs['data-confirm-count'] = 'Delete %d selected?';
  bulkForm.querySelectorAll = () => buttons;
  const ids = {
    'clients-roster': roster, 'clients-search': search, 'clients-filter': filter,
    'clients-sort': sort, 'clients-count': count, 'clients-no-match': noMatch,
    'clients-all': selectAll, 'clients-bulk': bulkForm, 'clients-bulk-actions': bulkActions,
    'clients-select-visible': selectVisible, 'clients-reset': reset,
    'clients-selected': selected,
  };
  const management = {};
  rows.forEach(row => {
    const id = row.getAttribute('data-id');
    if (!id) return;
    const details = { open: false, closest() { return row; }, scrollIntoView() { this.scrolled = true; } };
    ids['manage-' + id] = details;
    management[id] = details;
  });
  // A server error re-render opens the source row's manage disclosure.
  if (options.openManageId && management[options.openManageId]) {
    management[options.openManageId].open = true;
  }
  const storageData = options.storage instanceof Map
    ? options.storage : new Map(Object.entries(options.storage || {}));
  const sessionStorage = {
    getItem(key) { return storageData.has(key) ? storageData.get(key) : null; },
    setItem(key, value) { storageData.set(key, String(value)); },
    removeItem(key) { storageData.delete(key); },
  };
  const listeners = {};
  const documentEvents = {};
  const forms = [];
  const panel = new Element({ 'data-unsaved-confirm': 'Discard unsaved changes?' });
  const document = {
    getElementById(id) { return ids[id] || null; },
    addEventListener(type, fn) { (documentEvents[type] ||= []).push(fn); },
    querySelector(selector) { return selector === '.clients-panel' ? panel : null; },
    querySelectorAll(selector) { return selector === 'form' ? forms : []; },
  };
  function dispatchDocument(type, target, submitter) {
    const ev = { target, submitter, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } };
    for (const fn of documentEvents[type] || []) fn(ev);
    return ev;
  }
  const location = { pathname: '/clients', ...initialLocation };
  const history = {
    state: { marker: 'keep' },
    replaceState(state, title, url) {
      this.state = state;
      const match = /^(.*?)(\?[^#]*)?(#.*)?$/.exec(url);
      location.pathname = match[1]; location.search = match[2] || ''; location.hash = match[3] || '';
    },
  };
  const prompts = [], submissions = [];
  let decision = false;
  function submit(form, submitter) {
    if (!dispatchDocument('submit', form, submitter).defaultPrevented) {
      submissions.push(form === bulkForm
        ? { action: submitter && submitter.getAttribute('value'), ids: rows.filter(r => r.checkbox.checked).map(r => r.getAttribute('data-name')) }
        : { action: 'row-delete' });
    }
  }
  bulkForm.setAttribute('method', 'post');
  bulkForm.setAttribute('action', '/clients/bulk');
  bulkForm.hasAttribute = name => bulkForm.getAttribute(name) !== null;
  bulkForm.requestSubmit = submitter => submit(bulkForm, submitter);
  forms.push(bulkForm);
  const rowForm = new Element({ 'data-confirm': 'Delete alice?', method: 'post', action: `/clients/${initialRows[0] && initialRows[0]['data-id'] || '0123456789abcdef'}/delete` });
  rowForm.tagName = 'FORM';
  rowForm.hasAttribute = name => rowForm.getAttribute(name) !== null;
  rowForm.requestSubmit = () => submit(rowForm);
  const rowFields = [];
  rowForm.querySelectorAll = selector => selector === 'input, textarea, select' ? rowFields : [];
  const createForm = new Element({ method: 'post', action: '/clients' });
  createForm.tagName = 'FORM';
  // Fields present at page load (the script snapshots their rendered values);
  // tests may still edit them afterwards to simulate a user edit.
  const createFields = (options.createFields || []).slice();
  createForm.querySelectorAll = selector => selector === 'input, textarea, select' ? createFields : [];
  forms.push(createForm, rowForm);
  const rowSummary = { parentElement: { querySelector: sel => sel === '.row-delete-form' ? rowForm : null } };
  const bulkSummary = { parentElement: { querySelector: sel => sel === 'button[name="action"][value="delete"]' ? deleteButton : null } };
  const click = (selector, node) => dispatchDocument('click', { closest: sel => sel === selector ? node : null });
  vm.runInNewContext(script, { document, window: {
    addEventListener(type, fn) { listeners[type] = fn; },
    setTimeout(fn) { fn(); return 1; },
    clearTimeout() {},
    confirm(message) { prompts.push(message); return decision; },
  }, navigator: {}, location, history, URLSearchParams, sessionStorage });
  return { rows, roster, search, reset, filter, sort, noMatch, selectAll, selectVisible, selected, buttons, sessionStorage,
    bulkActions, management, listeners, location, history, prompts, submissions,
    rowForm, rowSummary, bulkForm, bulkSummary, deleteButton, click, submit,
    createForm, createFields, rowFields,
    decide(value) { decision = value; } };
}

const record = (id, fields = {}) => ({
  'data-name': id, 'data-ip': '10.0.0.1', 'data-created': '1',
  'data-handshake': '-1', 'data-rx': '0', 'data-tx': '0',
  'data-enabled': '1', 'data-peer': '1', 'data-online': '1',
  'data-search': id, ...fields,
});
test('unknown traffic sorts last, including ascending and descending directions', () => {
  const h = harness([
    record('missing', { 'data-counters-ok': '0' }),
    record('zero', { 'data-counters-ok': '1' }),
    record('busy', { 'data-counters-ok': '1', 'data-rx': '10', 'data-tx': '20' }),
  ]);
  for (const key of ['rx', 'tx', 'traffic']) {
    h.sort.value = key + '-asc'; h.sort.dispatch('change');
    assert.deepEqual(h.roster.children.map(r => r.getAttribute('data-name')), ['zero', 'busy', 'missing']);
    h.sort.value = key + '-desc'; h.sort.dispatch('change');
    assert.deepEqual(h.roster.children.map(r => r.getAttribute('data-name')), ['busy', 'zero', 'missing']);
  }
});

// Fresh harness, desc FIRST: the asc-then-desc sequence above would still
// pass a desc-only unknown-traffic bug (stable ties keep the asc-established
// order). A stale-large unknown client (counters-ok=0) must never outrank a
// genuine zero when descending is the very first sort applied.
test('unknown traffic sorts last on a fresh descending-first sort', () => {
  for (const key of ['traffic', 'rx', 'tx']) {
    const h = harness([
      record('stale-large', { 'data-counters-ok': '0', 'data-rx': '999999', 'data-tx': '999999' }),
      record('zero', { 'data-counters-ok': '1' }),
      record('small', { 'data-counters-ok': '1', 'data-rx': '5', 'data-tx': '7' }),
    ]);
    h.sort.value = key + '-desc'; h.sort.dispatch('change');
    const order = h.roster.children.map(r => r.getAttribute('data-name'));
    assert.deepEqual(order, ['small', 'zero', 'stale-large'], `${key}-desc first: ${order.join(',')}`);
  }
});

const names = (h) => h.roster.children.map((r) => r.getAttribute('data-name'));
const sort = (h, value) => { h.sort.value = value; h.sort.dispatch('change'); };

test('native sort control exposes all legacy criteria and directions in RU and EN', () => {
  const expected = [
    'created-desc', 'created-asc', 'name-asc', 'name-desc', 'ip-asc', 'ip-desc',
    'handshake-asc', 'handshake-desc', 'rx-desc', 'rx-asc', 'tx-desc', 'tx-asc',
    'traffic-desc',
  ];
  const options = [...template.matchAll(/<option value="([^"]+)"([^>]*)>/g)];
  const sortOptions = options.filter(([, value]) => expected.includes(value));
  assert.deepEqual(sortOptions.map(([, value]) => value), expected);
  assert.match(sortOptions[0][0], /selected/);
  for (const catalog of [ru, en]) {
    for (const value of [
      'sort_created', 'sort_created_oldest', 'sort_name_asc', 'sort_name_desc',
      'sort_ip_asc', 'sort_ip_desc', 'sort_handshake', 'sort_handshake_oldest',
      'sort_rx_desc', 'sort_rx_asc', 'sort_tx_desc', 'sort_tx_asc', 'sort_traffic',
    ]) assert.match(catalog, new RegExp(`"clients\\.${value}"\\s*:`));
  }
  assert.match(ru, /RX \/ отправка/);
  assert.match(ru, /TX \/ получение/);
  assert.match(en, /RX \/ Upload/);
  assert.match(en, /TX \/ Download/);
});

test('actual sorter handles directions, numeric IPv4, zero/unknown handshake, RX/TX and stable ties', () => {
  const h = harness([
    record('n1', { 'data-ip': '10.0.0.10', 'data-created': '10', 'data-handshake': '0', 'data-rx': '2', 'data-tx': '80' }),
    record('n2', { 'data-ip': '10.0.0.2', 'data-created': '20', 'data-handshake': '5', 'data-rx': '10', 'data-tx': '1' }),
    record('n3', { 'data-ip': '10.0.0.2', 'data-created': '20', 'data-handshake': '-1', 'data-rx': '2', 'data-tx': '80' }),
  ]);
  sort(h, 'ip-asc'); assert.deepEqual(names(h), ['n2', 'n3', 'n1']);
  sort(h, 'ip-desc'); assert.deepEqual(names(h), ['n1', 'n2', 'n3']);
  sort(h, 'name-desc'); assert.deepEqual(names(h), ['n3', 'n2', 'n1']);
  sort(h, 'name-asc'); assert.deepEqual(names(h), ['n1', 'n2', 'n3']);
  sort(h, 'created-asc'); assert.deepEqual(names(h), ['n1', 'n2', 'n3']);
  sort(h, 'created-desc'); assert.deepEqual(names(h), ['n2', 'n3', 'n1']);
  sort(h, 'handshake-asc'); assert.deepEqual(names(h), ['n1', 'n2', 'n3']);
  sort(h, 'handshake-desc'); assert.deepEqual(names(h), ['n2', 'n1', 'n3']);
  sort(h, 'rx-desc'); assert.deepEqual(names(h), ['n2', 'n1', 'n3']);
  sort(h, 'rx-asc'); assert.deepEqual(names(h), ['n1', 'n3', 'n2']);
  sort(h, 'tx-desc'); assert.deepEqual(names(h), ['n1', 'n3', 'n2']);
  sort(h, 'tx-asc'); assert.deepEqual(names(h), ['n2', 'n1', 'n3']);
  sort(h, 'traffic-desc'); assert.deepEqual(names(h), ['n1', 'n3', 'n2']);
  // Equal values retain the currently established row order (no synthetic tie-break).
  sort(h, 'traffic-desc'); assert.deepEqual(names(h), ['n1', 'n3', 'n2']);
});

test('offline filter includes only enabled, peer-present offline clients and clears hidden selection', () => {
  const h = harness([
    record('eligible', { 'data-online': '0' }),
    record('disabled', { 'data-enabled': '0', 'data-online': '0' }),
    record('no-peer', { 'data-peer': '0', 'data-online': '0' }),
    record('online', { 'data-online': '1' }),
  ]);
  h.rows[1].checkbox.checked = true;
  h.filter.value = 'offline';
  h.filter.dispatch('change');
  assert.deepEqual(h.roster.children.filter((r) => !r.hidden).map((r) => r.getAttribute('data-name')), ['eligible']);
  assert.equal(h.rows[1].checkbox.checked, false);
  assert.equal(h.selected.textContent, '0 selected');
  h.selectAll.checked = true;
  h.selectAll.dispatch('change');
  assert.deepEqual(h.roster.children.filter((r) => r.checkbox.checked).map((r) => r.getAttribute('data-name')), ['eligible']);
  h.filter.value = 'enabled';
  h.filter.dispatch('change');
  assert.equal(h.rows[1].hidden, true);
  assert.equal(h.rows[1].checkbox.checked, false);
  h.filter.value = 'all';
  h.filter.dispatch('change');
  h.rows[1].checkbox.checked = true;
  h.search.value = 'eligible';
  h.search.dispatch('input');
  assert.deepEqual(h.roster.children.filter((r) => !r.hidden).map((r) => r.getAttribute('data-name')), ['eligible']);
  assert.equal(h.rows[1].checkbox.checked, false);
});

test('script-managed bulk selection controls appear with a truthful initial count', () => {
  const h = harness([record('one'), record('two')]);
  assert.equal(h.selectVisible.hidden, false);
  assert.equal(h.selected.hidden, false);
  assert.equal(h.selected.textContent, '0 selected');
  assert.equal(h.bulkActions.hidden, true);
  h.rows[1].checkbox.checked = true;
  h.roster.dispatch('change', h.rows[1].checkbox);
  assert.equal(h.selected.textContent, '1 selected');
  assert.equal(h.bulkActions.hidden, false);
  h.selectAll.checked = true;
  h.selectAll.dispatch('change');
  assert.deepEqual(h.roster.children.filter((r) => r.checkbox.checked).map((r) => r.getAttribute('data-name')), ['one', 'two']);
  assert.equal(h.selected.textContent, '2 selected');
  h.selectAll.checked = false;
  h.selectAll.dispatch('change');
  assert.equal(h.bulkActions.hidden, true);
});

test('runtime-off online/offline filters never claim unknown states are offline', () => {
  const h = harness([record('offline', { 'data-online': '0' })], '0');
  h.filter.value = 'offline';
  h.filter.dispatch('change');
  assert.equal(h.rows[0].hidden, true);
  h.filter.value = 'all';
  h.filter.dispatch('change');
  assert.equal(h.rows[0].hidden, false);
});


test('dashboard online link applies filter only when runtime is known', () => {
  const fixtures = [record('online'), record('offline', { 'data-online': '0' })];
  const h = harness(fixtures, '1', { hash: '', search: '?status=online' });
  assert.equal(h.filter.value, 'online');
  assert.equal(h.rows[0].hidden, false);
  assert.equal(h.rows[1].hidden, true);
  const unknown = harness(fixtures, '0', { hash: '', search: '?status=online' });
  assert.equal(unknown.filter.value, 'all');
  assert.equal(unknown.rows[1].hidden, false);
});

test('monitoring client links open the matching management disclosure', () => {
  const id = '0123456789abcdef';
  const h = harness([record('alice', { 'data-id': id, 'data-online': '0' }), record('bob')], '1',
    { hash: '#manage-' + id, search: '?status=online' });
  assert.equal(h.management[id].open, true);
  assert.equal(h.management[id].scrolled, true);
  assert.equal(h.rows[0].hidden, false);
  assert.equal(h.filter.value, 'all');
  h.location.hash = '';
  h.listeners.hashchange();
  assert.equal(h.management[id].open, false);
  h.location.hash = '#manage-' + id;
  h.listeners.hashchange();
  assert.equal(h.management[id].open, true);
});


test('single delete confirmation: cancellation and acceptance use the actual document handlers', () => {
  const h = harness([record('alice')]);
  h.decide(false);
  assert.equal(h.click('.row-delete-disclosure > summary', h.rowSummary).defaultPrevented, true);
  assert.deepEqual(h.prompts, ['Delete alice?']);
  assert.deepEqual(h.submissions, []);
  h.decide(true);
  assert.equal(h.click('.row-delete-disclosure > summary', h.rowSummary).defaultPrevented, true);
  assert.deepEqual(h.prompts, ['Delete alice?', 'Delete alice?']);
  assert.deepEqual(h.submissions, [{ action: 'row-delete' }]);
  // Browser without requestSubmit: let native disclosure open, then guard submit.
  h.rowForm.requestSubmit = undefined;
  assert.equal(h.click('.row-delete-disclosure > summary', h.rowSummary).defaultPrevented, false);
  h.decide(false);
  h.submit(h.rowForm);
  assert.equal(h.submissions.length, 1);
  assert.equal(h.prompts.length, 3);
});

test('bulk delete confirmation submits only selected IDs, once, and never on cancellation', () => {
  const h = harness([record('alice'), record('bob')]);
  assert.equal(h.deleteButton.disabled, true);
  assert.equal(h.click('.bulk-danger > summary', h.bulkSummary).defaultPrevented, false);
  assert.deepEqual(h.prompts, []);
  h.rows[1].checkbox.checked = true;
  h.roster.dispatch('change', h.rows[1].checkbox);
  assert.equal(h.deleteButton.disabled, false);
  h.decide(false);
  assert.equal(h.click('.bulk-danger > summary', h.bulkSummary).defaultPrevented, true);
  assert.deepEqual(h.prompts, ['Delete 1 selected?']);
  assert.deepEqual(h.submissions, []);
  h.decide(true);
  assert.equal(h.click('.bulk-danger > summary', h.bulkSummary).defaultPrevented, true);
  assert.deepEqual(h.prompts, ['Delete 1 selected?', 'Delete 1 selected?']);
  assert.deepEqual(h.submissions, [{ action: 'delete', ids: ['bob'] }]);
  // Native fallback uses the actual submit button's click guard.
  h.bulkForm.requestSubmit = undefined;
  assert.equal(h.click('.bulk-danger > summary', h.bulkSummary).defaultPrevented, false);
  h.decide(false);
  assert.equal(h.click('[data-confirm]', h.deleteButton).defaultPrevented, true);
  assert.equal(h.submissions.length, 1);
  h.decide(true);
  if (!h.click('[data-confirm]', h.deleteButton).defaultPrevented) h.submit(h.bulkForm, h.deleteButton);
  assert.equal(h.prompts.length, 4);
  assert.deepEqual(h.submissions[1], { action: 'delete', ids: ['bob'] });
});

test('hash navigation closes only previous hash target, including back to an empty hash', () => {
  const a = '0123456789abcdef', b = 'fedcba9876543210', c = '1111111111111111';
  const h = harness([record('alice', { 'data-id': a }), record('bob', { 'data-id': b }), record('carol', { 'data-id': c })],
    '1', { hash: '#manage-' + a, search: '' });
  h.management[c].open = true;
  h.location.hash = '#manage-' + b; h.listeners.hashchange();
  assert.equal(h.management[a].open, false);
  assert.equal(h.management[b].open, true);
  assert.equal(h.management[c].open, true);
  h.location.hash = '#manage-' + a; h.listeners.hashchange();
  assert.equal(h.management[b].open, false);
  assert.equal(h.management[a].open, true);
  h.location.hash = ''; h.listeners.hashchange();
  assert.equal(h.management[a].open, false);
  assert.equal(h.management[c].open, true);
});

test('clearing online filter removes only its query parameter and keeps hash/history state', () => {
  const id = '0123456789abcdef';
  const h = harness([record('alice', { 'data-id': id }), record('bob', { 'data-online': '0' })],
    '1', { hash: '#manage-' + id, search: '?status=online&keep=1' });
  assert.equal(h.filter.value, 'online');
  h.filter.value = 'all'; h.filter.dispatch('change');
  assert.equal(h.location.search, '?keep=1');
  assert.equal(h.location.hash, '#manage-' + id);
  assert.equal(h.history.state.marker, 'keep');
  h.filter.value = 'online'; h.filter.dispatch('change');
  assert.equal(new URLSearchParams(h.location.search).get('status'), 'online');
  h.reset.dispatch('click');
  assert.equal(h.location.search, '?keep=1');
  assert.equal(h.filter.value, 'all');
});


test('back/forward restores the URL filter, including query-only traversal', () => {
  const id = '0123456789abcdef';
  const h = harness([record('alice', { 'data-id': id }), record('bob', { 'data-online': '0' })],
    '1', { hash: '', search: '?status=online&keep=1' });
  assert.equal(h.filter.value, 'online');
  h.location.hash = '#manage-' + id; h.listeners.hashchange();
  h.filter.value = 'all'; h.filter.dispatch('change');
  assert.equal(h.location.search, '?keep=1');
  // Back to the original URL (popstate followed by hashchange).
  h.location.hash = ''; h.location.search = '?status=online&keep=1';
  h.listeners.popstate(); h.listeners.hashchange();
  assert.equal(h.filter.value, 'online');
  assert.equal(h.rows[1].hidden, true);
  assert.equal(h.management[id].open, false);
  // Forward restores the query and the disclosure.
  h.location.hash = '#manage-' + id; h.location.search = '?keep=1';
  h.listeners.popstate(); h.listeners.hashchange();
  assert.equal(h.filter.value, 'all');
  assert.equal(h.rows[1].hidden, false);
  assert.equal(h.management[id].open, true);
  // Query-only traversal has no hashchange event.
  h.location.search = '?status=online&keep=1'; h.listeners.popstate();
  assert.equal(h.filter.value, 'online');
  assert.equal(h.rows[1].hidden, true);
  h.location.search = '?keep=1'; h.listeners.popstate();
  assert.equal(h.filter.value, 'all');
  assert.equal(h.rows[1].hidden, false);
  assert.equal(h.history.state.marker, 'keep');
});

test('hash-only history preserves local filters not represented by the URL', () => {
  const id = '0123456789abcdef';
  const h = harness([record('alice', { 'data-id': id }), record('bob', { 'data-enabled': '0' })]);
  h.filter.value = 'enabled'; h.filter.dispatch('change');
  h.location.hash = '#manage-' + id; h.listeners.popstate(); h.listeners.hashchange();
  assert.equal(h.filter.value, 'enabled');
  assert.equal(h.rows[1].hidden, true);
  assert.equal(h.management[id].open, true);
  h.location.hash = ''; h.listeners.popstate(); h.listeners.hashchange();
  assert.equal(h.filter.value, 'enabled');
  assert.equal(h.rows[1].hidden, true);
  assert.equal(h.management[id].open, false);
});

test('management anchors preserve exact upper/mixed-case hexadecimal IDs', () => {
  for (const id of ['ABCDEF0123456789', 'aBcDeF0123456789']) {
    const h = harness([record('alice', { 'data-id': id })], '1',
      { hash: '#manage-' + id, search: '' });
    assert.equal(h.management[id].open, true);
    assert.equal(h.management[id].scrolled, true);
  }
  const invalid = 'G123456789abcdef';
  const h = harness([record('alice', { 'data-id': invalid })], '1',
    { hash: '#manage-' + invalid, search: '' });
  assert.equal(h.management[invalid].open, false);
});

test('history never asserts an online filter when runtime is unavailable', () => {
  const h = harness([record('alice', { 'data-online': '0' })], '0');
  h.location.search = '?status=online'; h.listeners.popstate();
  assert.equal(h.filter.value, 'all');
  assert.equal(h.rows[0].hidden, false);
});

// C02: a validation/operational error re-render is a 200 POST response, so
// there is no #manage- hash — but the browser keeps the POST URL and the
// template opens the source row's manage disclosure. The one-shot context
// written on submit must still restore search/filter/sort for that target.
test('error re-render restores mutation context, keeps target visible, never reopens a deleted row', () => {
  const key = 'amnezia.clients.mutation-context';
  const id = '0123456789abcdef';
  const saved = (overrides = {}) => JSON.stringify({
    id, search: 'ali', filter: 'enabled', sort: 'name-desc', ...overrides,
  });
  const rows = () => [
    record('alice', { 'data-id': id, 'data-enabled': '1', 'data-online': '0', 'data-created': '2' }),
    record('bob', { 'data-enabled': '1', 'data-online': '1', 'data-created': '1' }),
  ];

  // Error render for the target: POST URL retained, manage section server-open.
  const h = harness(rows(), '1',
    { hash: '', search: '', pathname: '/clients/' + id + '/metadata' },
    { storage: { [key]: saved() }, openManageId: id });
  assert.equal(h.search.value, 'ali');
  assert.equal(h.filter.value, 'enabled');
  assert.equal(h.sort.value, 'name-desc');
  assert.deepEqual(names(h), ['bob', 'alice']);
  assert.equal(h.rows[0].hidden, false);
  assert.equal(h.rows[1].hidden, true);
  assert.equal(h.management[id].open, true);
  assert.equal(h.sessionStorage.getItem(key), null);

  // Restored filters would hide the target: clear them (as the hash path
  // does) so the error target stays visible, but keep the restored sort.
  const hiding = harness(rows(), '1',
    { hash: '', search: '', pathname: '/clients/' + id + '/limits' },
    { storage: { [key]: saved({ filter: 'disabled', sort: 'name-asc' }) }, openManageId: id });
  assert.equal(hiding.search.value, '');
  assert.equal(hiding.filter.value, 'all');
  assert.equal(hiding.sort.value, 'name-asc');
  assert.equal(hiding.rows[0].hidden, false);
  assert.equal(hiding.management[id].open, true);

  // Deleted target: no row/disclosure to reopen and no context restore.
  const gone = 'fedcba9876543210';
  const deleted = harness(rows(), '1',
    { hash: '', search: '', pathname: '/clients/' + gone + '/metadata' },
    { storage: { [key]: saved({ id: gone }) } });
  assert.equal(deleted.search.value, '');
  assert.equal(deleted.filter.value, 'all');
  assert.equal(deleted.sort.value, 'created-desc');
  assert.equal(Object.values(deleted.management).every((d) => !d.open), true);
  assert.equal(deleted.sessionStorage.getItem(key), null);

  // No server signal (plain visit, or any landing without ?manage=): the
  // entry is discarded, never applied unconditionally. This pins the
  // heuristic-removal proof — arrival path alone no longer restores.
  const stale = harness(rows(), '1', { hash: '', search: '' },
    { storage: { [key]: saved() } });
  assert.equal(stale.search.value, '');
  assert.equal(stale.filter.value, 'all');
  assert.equal(stale.sort.value, 'created-desc');
  assert.equal(stale.management[id].open, false);

  // Operational enable/disable errors render the create-form _form (no
  // row disclosure is server-opened), but the POST URL still identifies
  // the target: context restores and the manage section opens.
  const enable = harness(rows(), '1',
    { hash: '', search: '', pathname: '/clients/' + id + '/enable' },
    { storage: { [key]: saved() } });
  assert.equal(enable.search.value, 'ali');
  assert.equal(enable.filter.value, 'enabled');
  assert.equal(enable.sort.value, 'name-desc');
  assert.equal(enable.rows[0].hidden, false);
  assert.equal(enable.management[id].open, true);

  // ErrNoConfig enable/disable: 303 -> /clients?manage=<id> with no hash
  // and no server-opened disclosure. The server signal deterministically
  // matches the saved entry: context restores, target opens, and the
  // signal is stripped (other query params preserved) so a reload is a
  // plain visit.
  const signalled = harness(rows(), '1',
    { hash: '', search: '?manage=' + id + '&keep=1', pathname: '/clients' },
    { storage: { [key]: saved() } });
  assert.equal(signalled.search.value, 'ali');
  assert.equal(signalled.filter.value, 'enabled');
  assert.equal(signalled.sort.value, 'name-desc');
  assert.equal(signalled.rows[0].hidden, false);
  assert.equal(signalled.management[id].open, true);
  assert.equal(signalled.sessionStorage.getItem(key), null);
  assert.equal(signalled.location.search, '?keep=1');

  // Signal for a deleted target: never matched/reopened; signal stripped.
  const signalGone = 'fedcba9876543210';
  const signalledDeleted = harness(rows(), '1',
    { hash: '', search: '?manage=' + signalGone, pathname: '/clients' },
    { storage: { [key]: saved({ id: signalGone }) } });
  assert.equal(signalledDeleted.search.value, '');
  assert.equal(signalledDeleted.filter.value, 'all');
  assert.equal(signalledDeleted.sort.value, 'created-desc');
  assert.equal(Object.values(signalledDeleted.management).every((d) => !d.open), true);
  assert.equal(signalledDeleted.sessionStorage.getItem(key), null);
  assert.equal(signalledDeleted.location.search, '');

  // Signal without a saved entry (e.g. a copied URL): stripped, no-op.
  const signalOnly = harness(rows(), '1',
    { hash: '', search: '?manage=' + id, pathname: '/clients' });
  assert.equal(signalOnly.management[id].open, false);
  assert.equal(signalOnly.location.search, '');

  // Preserved success path: hash redirect still restores the same context.
  const success = harness(rows(), '1',
    { hash: '#manage-' + id, search: '' },
    { storage: { [key]: saved() } });
  assert.equal(success.search.value, 'ali');
  assert.equal(success.filter.value, 'enabled');
  assert.equal(success.sort.value, 'name-desc');
  assert.equal(success.rows[0].hidden, false);
  assert.equal(success.rows[1].hidden, true);
  assert.equal(success.management[id].open, true);
});

// AWG-VIS-001: an ellipsized row name becomes focusable so keyboard focus and
// a touch tap reveal the full name; a name that already fits keeps no extra
// tab stop, and resizing re-evaluates both directions.
test('truncated row names are focusable, fitting names are not', () => {
  const h = harness([record('long-name'), record('short')]);
  const long = h.rows.find((r) => r.getAttribute('data-name') === 'long-name');
  const short = h.rows.find((r) => r.getAttribute('data-name') === 'short');

  // Initial sync ran with zero widths: nothing is marked.
  assert.equal(long.nameEl.getAttribute('tabindex'), null);

  // Narrow viewport: only the long name is ellipsized.
  long.nameEl.scrollWidth = 437; long.nameEl.clientWidth = 73;
  short.nameEl.scrollWidth = 40; short.nameEl.clientWidth = 73;
  h.listeners.resize();
  assert.equal(long.nameEl.getAttribute('tabindex'), '0');
  assert.equal(short.nameEl.getAttribute('tabindex'), null);

  // Wide viewport: the long name fits again, so its tab stop is removed.
  long.nameEl.scrollWidth = 73;
  h.listeners.resize();
  assert.equal(long.nameEl.getAttribute('tabindex'), null);

  // A filtered-out row (zero box) loses the tab stop; re-showing it restores
  // it on the next filter pass.
  long.nameEl.scrollWidth = 0; long.nameEl.clientWidth = 0;
  h.listeners.resize();
  assert.equal(long.nameEl.getAttribute('tabindex'), null);
  long.nameEl.scrollWidth = 437; long.nameEl.clientWidth = 73;
  h.filter.value = 'enabled';
  h.filter.dispatch('change');
  assert.equal(long.nameEl.getAttribute('tabindex'), '0');
});

// AWG-UX-004: create, delete and bulk all land on the plain /clients redirect.
// The one-shot context written on submit must restore search/filter/sort (and
// the chosen sort order) exactly once on the next clients page load.
const contextKey = 'amnezia.clients.mutation-context';

test('create, bulk and delete contexts restore search/filter/sort once on the next list', () => {
  const cases = [
    ['create', (h) => h.createForm, 'create'],
    ['bulk', (h) => h.bulkForm, 'bulk'],
    ['delete', (h) => h.rowForm, 'delete'],
  ];
  for (const [name, pick, kind] of cases) {
    const rows = () => [
      record('alice', { 'data-id': '0123456789abcdef', 'data-enabled': '1' }),
      record('bob', { 'data-id': 'fedcba9876543210', 'data-enabled': '0' }),
    ];
    const first = harness(rows());
    first.search.value = 'ali';
    first.filter.value = 'enabled';
    first.sort.value = 'name-desc';
    first.decide(true); // row delete goes through its confirmation
    first.submit(pick(first));

    const saved = JSON.parse(first.sessionStorage.getItem(contextKey));
    assert.equal(saved.kind, kind, name);
    assert.equal(saved.search, 'ali', name);
    assert.equal(saved.filter, 'enabled', name);
    assert.equal(saved.sort, 'name-desc', name);
    if (kind === 'delete') assert.equal(saved.id, '0123456789abcdef');

    const storage = new Map([[contextKey, JSON.stringify(saved)]]);
    const second = harness(rows(), '1', { hash: '', search: '' }, { storage });
    assert.equal(second.search.value, 'ali', name);
    assert.equal(second.filter.value, 'enabled', name);
    assert.equal(second.sort.value, 'name-desc', name);
    assert.deepEqual(second.roster.children.map((r) => r.getAttribute('data-name')), ['bob', 'alice'], name + ': sort applied');
    const byName = (h, n) => h.roster.children.find((r) => r.getAttribute('data-name') === n);
    assert.equal(byName(second, 'bob').hidden, true, name + ': filter hides non-matching rows');
    assert.equal(byName(second, 'alice').hidden, false, name + ': matching row stays visible');
    assert.equal(second.sessionStorage.getItem(contextKey), null, name + ': consumed once');
    if (kind === 'delete') {
      assert.equal(second.management['0123456789abcdef'].open, false, 'deleted target is never reopened');
    }

    const third = harness(rows(), '1', { hash: '', search: '' }, { storage });
    // Already consumed in the second load, so the third one starts clean.
    assert.equal(third.search.value, '', name + ': no second application');
    assert.equal(third.filter.value, 'all', name);
    assert.equal(third.sort.value, 'created-desc', name);
  }
});

test('deleting the last visible object keeps the filter and shows the no-match state', () => {
  const first = harness([
    record('alice', { 'data-id': '0123456789abcdef', 'data-enabled': '1' }),
    record('bob', { 'data-id': 'fedcba9876543210', 'data-enabled': '0' }),
  ]);
  first.filter.value = 'enabled';
  first.filter.dispatch('change');
  first.decide(true);
  first.submit(first.rowForm);
  const saved = JSON.parse(first.sessionStorage.getItem(contextKey));

  // The deleted row is gone from the redirect page; the filter now matches
  // nothing. Defined behavior: keep the filter, show the explicit no-match
  // state with its reset action instead of silently clearing the context.
  const second = harness([record('bob', { 'data-id': 'fedcba9876543210', 'data-enabled': '0' })],
    '1', { hash: '', search: '' }, { storage: { [contextKey]: JSON.stringify(saved) } });
  assert.equal(second.filter.value, 'enabled');
  assert.equal(second.noMatch.hidden, false);
  assert.equal(second.rows.every((r) => r.hidden), true);
  assert.equal(second.management['0123456789abcdef'], undefined);
});

test('an ordinary entry into the section never saves list context', () => {
  const h = harness([record('alice')]);
  h.search.value = 'ali'; h.search.dispatch('input');
  h.filter.value = 'enabled'; h.filter.dispatch('change');
  h.sort.value = 'name-asc'; h.sort.dispatch('change');
  assert.equal(h.sessionStorage.getItem(contextKey), null);
});

test('bulk submits only visible selections; filtering clears hidden checks', () => {
  const h = harness([
    record('alice', { 'data-enabled': '1' }),
    record('bob', { 'data-enabled': '0' }),
  ]);
  h.rows.forEach((r) => { r.checkbox.checked = true; });
  h.filter.value = 'enabled';
  h.filter.dispatch('change');
  assert.equal(h.rows[1].checkbox.checked, false, 'hidden selection was not cleared');
  h.submit(h.bulkForm, h.deleteButton);
  assert.deepEqual(h.submissions.at(-1), { action: 'delete', ids: ['alice'] });
  const saved = JSON.parse(h.sessionStorage.getItem(contextKey));
  assert.equal(saved.kind, 'bulk');
});

test('submitting while another form is dirty asks once; cancel keeps both, confirm proceeds', () => {
  const h = harness([record('alice')], '1', { hash: '', search: '' }, {
    createFields: [{ name: 'name', type: 'text', tagName: 'INPUT', disabled: false, value: '', defaultValue: '' }],
  });
  h.createFields[0].value = 'typed but unsaved';

  h.decide(false);
  h.submit(h.bulkForm, h.deleteButton);
  assert.deepEqual(h.prompts, ['Discard unsaved changes?']);
  assert.deepEqual(h.submissions, []);
  assert.equal(h.sessionStorage.getItem(contextKey), null, 'cancelled submit must not save context');

  h.decide(true);
  h.submit(h.bulkForm, h.deleteButton);
  assert.equal(h.prompts.length, 2);
  assert.equal(h.submissions.length, 1);
  assert.notEqual(h.sessionStorage.getItem(contextKey), null);
});

// The quota period select is rendered without any `selected` option when the
// client has no quota: the browser displays the first option while every
// defaultSelected flag stays false. That is not an edit.
test('a select with no selected option is not dirty until the user changes it', () => {
  const select = {
    name: 'period', type: 'select-one', tagName: 'SELECT', disabled: false,
    value: 'daily',
    options: [
      { value: 'daily', selected: true, defaultSelected: false },
      { value: 'monthly', selected: false, defaultSelected: false },
      { value: 'none', selected: false, defaultSelected: false },
    ],
  };
  const h = harness([record('alice')], '1', { hash: '', search: '' }, { createFields: [select] });

  // Fresh load: the rendered first option is the baseline, so a POST from
  // another form proceeds without a confirmation.
  h.decide(false);
  h.submit(h.bulkForm, h.deleteButton);
  assert.deepEqual(h.prompts, []);
  assert.equal(h.submissions.length, 1);

  // A real edit is reported exactly once; cancel keeps both forms usable.
  select.value = 'monthly';
  select.options[0].selected = false;
  select.options[1].selected = true;
  h.submit(h.bulkForm, h.deleteButton);
  assert.deepEqual(h.prompts, ['Discard unsaved changes?']);
  assert.equal(h.submissions.length, 1);
  h.decide(true);
  h.submit(h.bulkForm, h.deleteButton);
  assert.equal(h.prompts.length, 2);
  assert.equal(h.submissions.length, 2);

  // Returning the control to its rendered baseline clears the warning.
  select.value = 'daily';
  select.options[0].selected = true;
  select.options[1].selected = false;
  h.submit(h.bulkForm, h.deleteButton);
  assert.equal(h.prompts.length, 2);
  assert.equal(h.submissions.length, 3);
});

// AWG-UX-004 (server round-trip): a create/delete/bulk redirect carries the
// roster context as q/f/s. The controls are pre-filled by the server, applied
// once by the script, and the parameters are stripped so a reload is a plain
// visit; only whitelisted values ever come back.
test('server list context q/f/s applies once and is stripped from the URL', () => {
  const h = harness([
    record('alice', { 'data-enabled': '1' }),
    record('bob', { 'data-enabled': '0' }),
  ], '1', { hash: '', search: '?q=ali&f=enabled&s=name-desc' });
  assert.equal(h.search.value, 'ali');
  assert.equal(h.filter.value, 'enabled');
  assert.equal(h.sort.value, 'name-desc');
  assert.equal(h.location.search, '', 'context params are one-shot');
  assert.deepEqual(h.roster.children.map((r) => r.getAttribute('data-name')), ['bob', 'alice']);
  assert.equal(h.roster.children.find((r) => r.getAttribute('data-name') === 'bob').hidden, true);
  assert.equal(h.roster.children.find((r) => r.getAttribute('data-name') === 'alice').hidden, false);
});
