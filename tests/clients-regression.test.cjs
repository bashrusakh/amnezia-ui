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
  addEventListener(type, fn) { (this.handlers[type] ||= []).push(fn); }
  dispatch(type, target = this) {
    for (const fn of this.handlers[type] || []) fn({ target, preventDefault() {} });
  }
  querySelector(selector) {
    if (selector === 'input[name="id"]') return this.checkbox;
    return null;
  }
  querySelectorAll(selector) {
    if (selector === '[data-client-row]') return this.children;
    return [];
  }
  appendChild(row) {
    this.children = this.children.filter((child) => child !== row);
    this.children.push(row);
    row.parentNode = this;
  }
}

function harness(initialRows, runtime = '1', initialLocation = { hash: '', search: '' }) {
  const row = (data) => {
    const el = new Element(data);
    el.checkbox = new Element();
    el.checkbox.name = 'id';
    el.checkbox.checked = false;
    return el;
  };
  const rows = initialRows.map(row);
  const roster = new Element({ 'data-runtime': runtime });
  roster.children = rows.slice();
  rows.forEach((item) => { item.parentNode = roster; });
  const search = new Element();
  const filter = new Element();
  filter.value = 'all';
  const sort = new Element();
  sort.value = 'created-desc';
  const count = new Element({ 'data-count-tpl': '%d shown of %d' });
  const selected = new Element({ 'data-count-tpl': '%d selected' });
  const noMatch = new Element();
  const selectAll = new Element();
  const selectVisible = new Element();
  selectVisible.hidden = true;
  const bulkForm = new Element();
  const bulkActions = new Element();
  const buttons = [new Element(), new Element()];
  buttons.forEach((btn) => { btn.attrs = { name: 'action' }; });
  bulkForm.querySelectorAll = () => buttons;
  const ids = {
    'clients-roster': roster, 'clients-search': search, 'clients-filter': filter,
    'clients-sort': sort, 'clients-count': count, 'clients-no-match': noMatch,
    'clients-all': selectAll, 'clients-bulk': bulkForm, 'clients-bulk-actions': bulkActions,
    'clients-select-visible': selectVisible,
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
  const listeners = {};
  const document = {
    getElementById(id) { return ids[id] || null; },
    addEventListener() {},
  };
  vm.runInNewContext(script, { document, window: { addEventListener(type, fn) { listeners[type] = fn; } }, navigator: {}, location: initialLocation, URLSearchParams });
  return { rows, roster, search, filter, sort, noMatch, selectAll, selectVisible, selected, buttons, bulkActions, management, listeners, location: initialLocation };
}

const record = (id, fields = {}) => ({
  'data-name': id, 'data-ip': '10.0.0.1', 'data-created': '1',
  'data-handshake': '-1', 'data-rx': '0', 'data-tx': '0',
  'data-enabled': '1', 'data-peer': '1', 'data-online': '1',
  'data-search': id, ...fields,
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
  assert.match(ru, /RX \/ Upload/);
  assert.match(ru, /TX \/ Download/);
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
  h.management[id].open = false;
  h.location.hash = '#manage-' + id;
  h.listeners.hashchange();
  assert.equal(h.management[id].open, true);
});
