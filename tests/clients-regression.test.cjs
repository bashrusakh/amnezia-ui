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

// Minimal DOM-like element: enough structure (parent links, classes,
// attributes, descendant queries) for clients.js to run against it, while the
// assertions still read the same state the browser code reads.
class Element {
  constructor(tagName = 'div', attrs = {}) {
    this.tagName = String(tagName).toUpperCase();
    this.attrs = { ...attrs };
    this.handlers = {};
    this.hidden = false;
    this.checked = false;
    this.indeterminate = false;
    this.disabled = false;
    this.value = '';
    this.textContent = '';
    this.children = [];
    this.parentNode = null;
    const classes = new Set(String(attrs.class || '').split(/\s+/).filter(Boolean));
    this.classList = {
      add: (...values) => values.forEach((v) => classes.add(v)),
      remove: (...values) => values.forEach((v) => classes.delete(v)),
      contains: (v) => classes.has(v),
      toggle: (v, force) => {
        const on = force === undefined ? !classes.has(v) : force;
        if (on) classes.add(v); else classes.delete(v);
        return on;
      },
    };
  }
  get id() { return this.attrs.id || ''; }
  get name() { return this.attrs.name || ''; }
  get parentElement() { return this.parentNode; }
  // `open` is an attribute-backed property, like <details>/<dialog>.
  get open() { return Object.prototype.hasOwnProperty.call(this.attrs, 'open'); }
  set open(value) { if (value) this.attrs.open = ''; else delete this.attrs.open; }
  getAttribute(name) {
    return Object.prototype.hasOwnProperty.call(this.attrs, name) ? this.attrs[name] : null;
  }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  removeAttribute(name) { delete this.attrs[name]; }
  hasAttribute(name) { return Object.prototype.hasOwnProperty.call(this.attrs, name); }
  addEventListener(type, fn) { (this.handlers[type] ||= []).push(fn); }
  // Returns the event so callers can observe cancellation (defaultPrevented)
  // and pass key/init data to the same listeners a browser would invoke.
  dispatch(type, target = this, init = {}) {
    const ev = {
      target,
      ...init,
      defaultPrevented: false,
      preventDefault() { this.defaultPrevented = true; },
    };
    for (const fn of this.handlers[type] || []) fn(ev);
    return ev;
  }
  matches(selector) { return matchesSelector(this, selector); }
  closest(selector) {
    let node = this;
    while (node) {
      if (matchesSelector(node, selector)) return node;
      node = node.parentNode;
    }
    return null;
  }
  querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
  querySelectorAll(selector) {
    const found = [];
    const walk = (node) => {
      for (const child of node.children) {
        if (matchesSelector(child, selector)) found.push(child);
        walk(child);
      }
    };
    walk(this);
    return found;
  }
  appendChild(child) {
    if (child.parentNode) {
      child.parentNode.children = child.parentNode.children.filter((c) => c !== child);
    }
    this.children = this.children.filter((c) => c !== child);
    this.children.push(child);
    child.parentNode = this;
    return child;
  }
  contains(node) {
    if (node === this) return true;
    return this.children.some((child) => child.contains(node));
  }
  focus() {}
  scrollIntoView(options) { this.scrolled = options || true; }
}

// Selector support limited to the shapes clients.js actually uses:
// tag, #id, .class, [attr], [attr="value"], compounds and descendant chains.
function matchesCompound(el, compound) {
  const parts = compound.match(/^[a-zA-Z][\w-]*|[.#][\w-]+|\[[^\]]+\]|:[\w-]+/g) || [];
  for (const part of parts) {
    if (part[0] === '.') {
      if (!el.classList || !el.classList.contains(part.slice(1))) return false;
    } else if (part[0] === '#') {
      if (el.id !== part.slice(1)) return false;
    } else if (part[0] === '[') {
      const inner = part.slice(1, -1);
      const eq = inner.indexOf('=');
      if (eq === -1) {
        if (!el.hasAttribute(inner)) return false;
      } else {
        const name = inner.slice(0, eq);
        let value = inner.slice(eq + 1);
        if ((value[0] === '"' && value.endsWith('"')) ||
            (value[0] === "'" && value.endsWith("'"))) value = value.slice(1, -1);
        if (el.getAttribute(name) !== value) return false;
      }
    } else if (part[0] === ':') {
      if (part !== ':modal' || !el.matchesModal) return false;
    } else if (el.tagName !== part.toUpperCase()) {
      return false;
    }
  }
  return true;
}

function matchesSelector(el, selector) {
  return String(selector).split(',').some((part) => {
    const chain = part.trim().replace(/\s*>\s*/g, ' ').split(/\s+/).filter(Boolean);
    if (!chain.length || !matchesCompound(el, chain[chain.length - 1])) return false;
    let node = el;
    for (let i = chain.length - 2; i >= 0; i--) {
      node = node.parentNode;
      while (node && !matchesCompound(node, chain[i])) node = node.parentNode;
      if (!node) return false;
    }
    return true;
  });
}

function harness(initialRows, runtime = '1', initialLocation = { hash: '', search: '' }, options = {}) {
  const allNodes = [];
  const focusLog = [];
  let activeElement = null;
  function make(tagName, attrs = {}, parent = null) {
    const el = new Element(tagName, attrs);
    el.focus = () => { activeElement = el; focusLog.push(el); };
    if (parent) parent.appendChild(el);
    allNodes.push(el);
    return el;
  }
  const row = (data) => {
    const el = make('li', { 'data-client-row': '', ...data });
    el.checkbox = make('input', { name: 'id', value: data['data-id'] || data['data-name'] || '' }, el);
    const identity = make('div', { class: 'row-identity' }, el);
    const nameLink = make('a', {
      class: 'row-name-link',
      href: data['data-id'] ? '#manage-' + data['data-id'] : '#',
    }, identity);
    el.nameEl = make('strong', { class: 'row-name' }, nameLink);
    el.nameEl.scrollWidth = 0;
    el.nameEl.clientWidth = 0;
    el.nameLink = nameLink;
    const delivery = make('div', { class: 'row-delivery' }, el);
    el.menu = make('details', { class: 'row-actions-menu' }, delivery);
    el.menu.summary = make('summary', { class: 'row-action' }, el.menu);
    const menuBody = make('div', { class: 'row-actions-menu-body' }, el.menu);
    el.menu.firstItem = make('a', {
      class: 'row-actions-item',
      href: data['data-id'] ? '#manage-' + data['data-id'] : '#',
    }, menuBody);
    make('button', { class: 'row-actions-item', type: 'submit' }, menuBody);
    return el;
  };
  const rows = initialRows.map(row);
  const roster = make('ul', { id: 'clients-roster', 'data-runtime': runtime });
  rows.forEach((item) => roster.appendChild(item));
  const search = make('input', { id: 'clients-search' });
  const reset = make('button', { id: 'clients-reset' });
  const filter = make('select', { id: 'clients-filter' });
  filter.value = 'all';
  filter.options = ['all', 'enabled', 'disabled', 'online', 'offline']
    .map((value) => ({ value, disabled: runtime !== '1' && (value === 'online' || value === 'offline') }));
  const sort = make('select', { id: 'clients-sort' });
  sort.value = 'created-desc';
  sort.options = ['created-desc', 'created-asc', 'name-asc', 'name-desc', 'ip-asc', 'ip-desc',
    'handshake-asc', 'handshake-desc', 'rx-desc', 'rx-asc', 'tx-desc', 'tx-asc', 'traffic-desc']
    .map((value) => ({ value }));
  const count = make('p', { id: 'clients-count', 'data-count-tpl': '%d shown of %d' });
  const selected = make('span', { id: 'clients-selected', 'data-count-tpl': '%d selected' });
  const noMatch = make('div', { id: 'clients-no-match' });
  const selectAll = make('input', { id: 'clients-all', type: 'checkbox' });
  const selectVisible = make('label', { id: 'clients-select-visible' });
  selectVisible.hidden = true;
  const bulkForm = make('form', { id: 'clients-bulk', method: 'post', action: '/clients/bulk' });
  const bulkActions = make('div', { id: 'clients-bulk-actions' }, bulkForm);
  const enableButton = make('button', { name: 'action', value: 'enable', type: 'submit' }, bulkActions);
  const disableButton = make('button', { name: 'action', value: 'disable', type: 'submit' }, bulkActions);
  const bulkDanger = make('details', { class: 'bulk-danger' }, bulkActions);
  const bulkSummary = make('summary', {}, bulkDanger);
  const bulkDangerBody = make('div', { class: 'bulk-danger-body' }, bulkDanger);
  const deleteButton = make('button', {
    name: 'action', value: 'delete', type: 'submit',
    'data-confirm': 'Delete selected?', 'data-confirm-count': 'Delete %d selected?',
  }, bulkDangerBody);
  const buttons = [enableButton, disableButton, deleteButton];
  const panels = {};
  const menus = {};
  const deleteDialogs = {};
  const deleteOpeners = {};
  const deleteCancels = {};
  rows.forEach((rowEl) => {
    const id = rowEl.getAttribute('data-id');
    if (!id) return;
    menus[id] = rowEl.menu;
    const panel = make('aside', { class: 'manage-panel', id: 'manage-' + id, tabindex: '-1' }, rowEl);
    panels[id] = panel;
    make('h2', { class: 'manage-panel-title' }, panel);
    make('a', { class: 'manage-panel-close', href: '#clients-list-title' }, panel);
    const dialog = make('dialog', { class: 'modal delete-dialog', id: 'delete-' + id }, panel);
    dialog.matchesModal = false;
    dialog.showModal = () => { dialog.open = true; dialog.matchesModal = true; };
    dialog.close = () => {
      if (!dialog.open) return;
      dialog.open = false;
      dialog.matchesModal = false;
      dialog.dispatch('close');
    };
    dialog.requestClose = dialog.close;
    deleteDialogs[id] = dialog;
    deleteOpeners[id] = make('button', { commandfor: 'delete-' + id, command: 'show-modal', type: 'button' }, panel);
    deleteCancels[id] = make('button', { commandfor: 'delete-' + id, command: 'close', type: 'button' }, panel);
  });
  // A server error re-render renders the source row's panel open.
  if (options.openManageId && panels[options.openManageId]) {
    panels[options.openManageId].classList.add('is-open');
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
  const clientsPanel = make('section', { class: 'clients-panel', 'data-unsaved-confirm': 'Discard unsaved changes?' });
  clientsPanel.appendChild(roster);
  const outside = make('div', { class: 'page-area' }, clientsPanel);
  const document = {
    get activeElement() { return activeElement; },
    getElementById(id) { return allNodes.find((node) => node.id === id) || null; },
    addEventListener(type, fn) { (documentEvents[type] ||= []).push(fn); },
    querySelector(selector) { return allNodes.find((node) => matchesSelector(node, selector)) || null; },
    querySelectorAll(selector) { return allNodes.filter((node) => matchesSelector(node, selector)); },
    contains(node) { return allNodes.includes(node); },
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
  bulkForm.requestSubmit = (submitter) => submit(bulkForm, submitter);
  const firstId = (initialRows[0] && initialRows[0]['data-id']) || '0123456789abcdef';
  const rowForm = make('form', { method: 'post', action: `/clients/${firstId}/delete`, id: 'delete-form-' + firstId });
  rowForm.requestSubmit = () => submit(rowForm);
  const rowFields = [];
  rowForm.querySelectorAll = (selector) => selector === 'input, textarea, select' ? rowFields : [];
  // Fields present at page load (the script snapshots their rendered values);
  // tests may still edit them afterwards to simulate a user edit.
  const createForm = make('form', { method: 'post', action: '/clients', id: 'create-form' });
  const createFields = (options.createFields || []).slice();
  createForm.querySelectorAll = (selector) => selector === 'input, textarea, select' ? createFields : [];
  const createLink = make('a', { href: '#create', class: 'btn' }, clientsPanel);
  const createOpenLink = make('a', { href: '#create', class: 'btn', 'data-open-create': '' }, clientsPanel);
  // The server renders #create as a dialog in the ordinary state and as an
  // in-flow <section> on an empty list or with errors.
  const createInline = options.createInline === true;
  const createDialog = make(createInline ? 'section' : 'dialog',
    createInline ? { id: 'create', class: 'panel' } : { id: 'create', class: 'modal create-dialog' });
  if (!createInline) {
    createDialog.matchesModal = false;
    createDialog.showModal = () => { createDialog.open = true; createDialog.matchesModal = true; };
    createDialog.close = () => {
      if (!createDialog.open) return;
      createDialog.open = false;
      createDialog.matchesModal = false;
      createDialog.dispatch('close');
    };
  }
  make('input', { name: 'name', type: 'text' }, createDialog);

  function click(target, init = {}) {
    const ev = { target, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, ...init };
    for (const fn of documentEvents.click || []) fn(ev);
    return ev;
  }
  function keydown(key) {
    const ev = { key, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } };
    for (const fn of documentEvents.keydown || []) fn(ev);
    return ev;
  }
  vm.runInNewContext(script, { document, window: {
    addEventListener(type, fn) { listeners[type] = fn; },
    setTimeout(fn) { fn(); return 1; },
    clearTimeout() {},
    confirm(message) { prompts.push(message); return decision; },
  }, navigator: {}, location, history, URLSearchParams, sessionStorage });
  return { rows, roster, search, reset, filter, sort, noMatch, selectAll, selectVisible, selected, buttons, sessionStorage,
    bulkActions, bulkForm, bulkSummary, deleteButton, panels, menus, deleteDialogs, deleteOpeners, deleteCancels,
    listeners, location, history, prompts, submissions, rowForm, createForm, createFields, rowFields,
    outside, focusLog, click, keydown, submit, createDialog, createLink, createOpenLink,
    activeElement: () => activeElement,
    decide(value) { decision = value; } };
}

const record = (id, fields = {}) => ({
  'data-name': id, 'data-ip': '10.0.0.1', 'data-created': '1',
  'data-handshake': '-1', 'data-rx': '0', 'data-tx': '0',
  'data-enabled': '1', 'data-peer': '1', 'data-online': '1',
  'data-search': id, ...fields,
});
const isOpen = (h, id) => !!(h.panels[id] && h.panels[id].classList.contains('is-open'));
const contextKey = 'amnezia.clients.mutation-context';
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

test('bulk actions stay visible and disabled without a selection, enabled after selection', () => {
  const h = harness([record('one'), record('two')]);
  assert.equal(h.selectVisible.hidden, false);
  assert.equal(h.selected.hidden, false);
  assert.equal(h.selected.textContent, '0 selected');
  // §6.2: the permanent bulk row is never hidden; its actions are disabled.
  assert.equal(h.bulkActions.hidden, false);
  assert.deepEqual(h.buttons.map((b) => b.disabled), [true, true, true]);
  h.rows[1].checkbox.checked = true;
  h.roster.dispatch('change', h.rows[1].checkbox);
  assert.equal(h.selected.textContent, '1 selected');
  assert.equal(h.bulkActions.hidden, false);
  assert.deepEqual(h.buttons.map((b) => b.disabled), [false, false, false]);
  h.selectAll.checked = true;
  h.selectAll.dispatch('change');
  assert.deepEqual(h.roster.children.filter((r) => r.checkbox.checked).map((r) => r.getAttribute('data-name')), ['one', 'two']);
  assert.equal(h.selected.textContent, '2 selected');
  const danger = h.bulkForm.querySelector('details');
  danger.open = true;
  h.selectAll.checked = false;
  h.selectAll.dispatch('change');
  assert.equal(h.bulkActions.hidden, false);
  assert.deepEqual(h.buttons.map((b) => b.disabled), [true, true, true]);
  assert.equal(danger.open, false, 'the danger disclosure closes with the selection');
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

test('monitoring client links open the matching management panel', () => {
  const id = '0123456789abcdef';
  const h = harness([record('alice', { 'data-id': id, 'data-online': '0' }), record('bob')], '1',
    { hash: '#manage-' + id, search: '?status=online' });
  assert.equal(isOpen(h, id), true);
  assert.deepEqual(h.panels[id].scrolled, { block: 'nearest' });
  assert.equal(h.rows[0].hidden, false);
  assert.equal(h.filter.value, 'all');
  h.location.hash = '';
  h.listeners.hashchange();
  assert.equal(isOpen(h, id), false);
  h.location.hash = '#manage-' + id;
  h.listeners.hashchange();
  assert.equal(isOpen(h, id), true);
});


test('row delete dialog: opener shows it, cancel closes without confirm, dialog submit posts once', () => {
  const id = '0123456789abcdef';
  const h = harness([record('alice', { 'data-id': id })]);
  const opener = h.deleteOpeners[id];
  const dialog = h.deleteDialogs[id];
  h.click(opener);
  assert.equal(dialog.open, true);
  assert.deepEqual(h.prompts, []);
  h.click(h.deleteCancels[id]);
  assert.equal(dialog.open, false);
  assert.equal(h.activeElement(), opener);
  assert.deepEqual(h.submissions, []);
  // The dialog's submit button submits the one row form; no window.confirm.
  h.click(opener);
  h.submit(h.rowForm);
  assert.deepEqual(h.prompts, []);
  assert.deepEqual(h.submissions, [{ action: 'row-delete' }]);
  assert.equal(JSON.parse(h.sessionStorage.getItem(contextKey)).kind, 'delete');
});

test('bulk delete confirmation submits only selected IDs, once, and never on cancellation', () => {
  const h = harness([record('alice'), record('bob')]);
  assert.equal(h.deleteButton.disabled, true);
  assert.equal(h.click(h.bulkSummary).defaultPrevented, false);
  assert.deepEqual(h.prompts, []);
  h.rows[1].checkbox.checked = true;
  h.roster.dispatch('change', h.rows[1].checkbox);
  assert.equal(h.deleteButton.disabled, false);
  h.decide(false);
  assert.equal(h.click(h.bulkSummary).defaultPrevented, true);
  assert.deepEqual(h.prompts, ['Delete 1 selected?']);
  assert.deepEqual(h.submissions, []);
  h.decide(true);
  assert.equal(h.click(h.bulkSummary).defaultPrevented, true);
  assert.deepEqual(h.prompts, ['Delete 1 selected?', 'Delete 1 selected?']);
  assert.deepEqual(h.submissions, [{ action: 'delete', ids: ['bob'] }]);
  // Native fallback uses the actual submit button's click guard.
  h.bulkForm.requestSubmit = undefined;
  assert.equal(h.click(h.bulkSummary).defaultPrevented, false);
  h.decide(false);
  assert.equal(h.click(h.deleteButton).defaultPrevented, true);
  assert.equal(h.submissions.length, 1);
  h.decide(true);
  if (!h.click(h.deleteButton).defaultPrevented) h.submit(h.bulkForm, h.deleteButton);
  assert.equal(h.prompts.length, 4);
  assert.deepEqual(h.submissions[1], { action: 'delete', ids: ['bob'] });
});

// The danger disclosure's summary is an action: with nothing selected it is
// announced/styled unavailable, the native disclosure must not open on
// click/Enter/Space (its default is canceled), and the inner submit stays
// disabled. A selection lifts all of it; clearing it restores the state.
test('bulk delete disclosure blocks click/Enter/Space without a selection and restores with one', () => {
  const h = harness([record('alice'), record('bob')]);
  const danger = h.bulkSummary.parentElement;
  const press = (key) => h.bulkSummary.dispatch('keydown', h.bulkSummary, { key });

  assert.equal(danger.open, false);
  assert.equal(h.bulkSummary.getAttribute('aria-disabled'), 'true');
  assert.equal(h.bulkSummary.classList.contains('is-disabled'), true);
  assert.equal(h.deleteButton.disabled, true);

  // Without a selection the summary's own click is canceled (a native
  // disclosure would otherwise toggle) and an open menu is forced closed.
  danger.open = true;
  assert.equal(h.bulkSummary.dispatch('click').defaultPrevented, true);
  assert.equal(danger.open, false);
  assert.deepEqual(h.prompts, []);

  // Only the activation keys are canceled; other keys keep their behavior.
  for (const key of ['Enter', ' ', 'Spacebar']) {
    assert.equal(press(key).defaultPrevented, true, `activation key ${JSON.stringify(key)}`);
  }
  assert.equal(press('Tab').defaultPrevented, false);
  assert.equal(press('a').defaultPrevented, false);

  // A selection lifts the state and the previous confirmation path still works.
  h.rows[0].checkbox.checked = true;
  h.roster.dispatch('change', h.rows[0].checkbox);
  assert.equal(h.bulkSummary.getAttribute('aria-disabled'), null);
  assert.equal(h.bulkSummary.classList.contains('is-disabled'), false);
  assert.equal(h.deleteButton.disabled, false);
  assert.equal(h.bulkSummary.dispatch('click').defaultPrevented, false, 'summary guard is inactive');
  h.decide(false);
  assert.equal(h.click(h.bulkSummary).defaultPrevented, true);
  assert.deepEqual(h.prompts, ['Delete 1 selected?']);
  assert.deepEqual(h.submissions, []);
  h.decide(true);
  assert.equal(h.click(h.bulkSummary).defaultPrevented, true);
  assert.deepEqual(h.submissions, [{ action: 'delete', ids: ['alice'] }]);

  // Clearing the selection closes a menu left open and disables it again.
  danger.open = true;
  h.rows[0].checkbox.checked = false;
  h.roster.dispatch('change', h.rows[0].checkbox);
  assert.equal(danger.open, false, 'deselect closes the danger disclosure');
  assert.equal(h.bulkSummary.getAttribute('aria-disabled'), 'true');
  assert.equal(h.bulkSummary.classList.contains('is-disabled'), true);
  assert.equal(h.deleteButton.disabled, true);
  assert.equal(h.bulkSummary.dispatch('click').defaultPrevented, true);
  assert.equal(danger.open, false);
});

test('hash navigation closes only previous hash target, including back to an empty hash', () => {
  const a = '0123456789abcdef', b = 'fedcba9876543210', c = '1111111111111111';
  const h = harness([record('alice', { 'data-id': a }), record('bob', { 'data-id': b }), record('carol', { 'data-id': c })],
    '1', { hash: '#manage-' + a, search: '' });
  h.panels[c].classList.add('is-open');
  h.location.hash = '#manage-' + b; h.listeners.hashchange();
  assert.equal(isOpen(h, a), false);
  assert.equal(isOpen(h, b), true);
  assert.equal(isOpen(h, c), true);
  h.location.hash = '#manage-' + a; h.listeners.hashchange();
  assert.equal(isOpen(h, b), false);
  assert.equal(isOpen(h, a), true);
  h.location.hash = ''; h.listeners.hashchange();
  assert.equal(isOpen(h, a), false);
  assert.equal(isOpen(h, c), true);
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
  assert.equal(isOpen(h, id), false);
  // Forward restores the query and the disclosure.
  h.location.hash = '#manage-' + id; h.location.search = '?keep=1';
  h.listeners.popstate(); h.listeners.hashchange();
  assert.equal(h.filter.value, 'all');
  assert.equal(h.rows[1].hidden, false);
  assert.equal(isOpen(h, id), true);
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
  assert.equal(isOpen(h, id), true);
  h.location.hash = ''; h.listeners.popstate(); h.listeners.hashchange();
  assert.equal(h.filter.value, 'enabled');
  assert.equal(h.rows[1].hidden, true);
  assert.equal(isOpen(h, id), false);
});

test('management anchors preserve exact upper/mixed-case hexadecimal IDs', () => {
  for (const id of ['ABCDEF0123456789', 'aBcDeF0123456789']) {
    const h = harness([record('alice', { 'data-id': id })], '1',
      { hash: '#manage-' + id, search: '' });
    assert.equal(isOpen(h, id), true);
    assert.equal(h.panels[id].scrolled.block, 'nearest');
  }
  const invalid = 'G123456789abcdef';
  const h = harness([record('alice', { 'data-id': invalid })], '1',
    { hash: '#manage-' + invalid, search: '' });
  assert.equal(isOpen(h, invalid), false);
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
  assert.equal(isOpen(h, id), true);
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
  assert.equal(isOpen(hiding, id), true);

  // Deleted target: no row/disclosure to reopen and no context restore.
  const gone = 'fedcba9876543210';
  const deleted = harness(rows(), '1',
    { hash: '', search: '', pathname: '/clients/' + gone + '/metadata' },
    { storage: { [key]: saved({ id: gone }) } });
  assert.equal(deleted.search.value, '');
  assert.equal(deleted.filter.value, 'all');
  assert.equal(deleted.sort.value, 'created-desc');
  assert.equal(Object.values(deleted.panels).every((panel) => !panel.classList.contains('is-open')), true);
  assert.equal(deleted.sessionStorage.getItem(key), null);

  // No server signal (plain visit, or any landing without ?manage=): the
  // entry is discarded, never applied unconditionally. This pins the
  // heuristic-removal proof — arrival path alone no longer restores.
  const stale = harness(rows(), '1', { hash: '', search: '' },
    { storage: { [key]: saved() } });
  assert.equal(stale.search.value, '');
  assert.equal(stale.filter.value, 'all');
  assert.equal(stale.sort.value, 'created-desc');
  assert.equal(isOpen(stale, id), false);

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
  assert.equal(isOpen(enable, id), true);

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
  assert.equal(isOpen(signalled, id), true);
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
  assert.equal(Object.values(signalledDeleted.panels).every((panel) => !panel.classList.contains('is-open')), true);
  assert.equal(signalledDeleted.sessionStorage.getItem(key), null);
  assert.equal(signalledDeleted.location.search, '');

  // Signal without a saved entry (e.g. a copied URL): stripped, no-op.
  const signalOnly = harness(rows(), '1',
    { hash: '', search: '?manage=' + id, pathname: '/clients' });
  assert.equal(isOpen(signalOnly, id), false);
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
  assert.equal(isOpen(success, id), true);
});

// AWG-VIS-001: the management link is the single tab stop; an ellipsized name
// marks that link for the full-name overlay, a fitting name does not, and
// resizing re-evaluates both directions.
test('truncated row names mark the link, never a nested tab stop', () => {
  const h = harness([record('long-name'), record('short')]);
  const long = h.rows.find((r) => r.getAttribute('data-name') === 'long-name');
  const short = h.rows.find((r) => r.getAttribute('data-name') === 'short');

  // Initial sync ran with zero widths: nothing is marked.
  assert.equal(long.nameLink.classList.contains('is-truncated'), false);
  assert.equal(long.nameEl.getAttribute('tabindex'), null);

  // Narrow viewport: only the long name is ellipsized.
  long.nameEl.scrollWidth = 437; long.nameEl.clientWidth = 73;
  short.nameEl.scrollWidth = 40; short.nameEl.clientWidth = 73;
  h.listeners.resize();
  assert.equal(long.nameLink.classList.contains('is-truncated'), true);
  assert.equal(short.nameLink.classList.contains('is-truncated'), false);
  assert.equal(long.nameEl.getAttribute('tabindex'), null, 'no nested tab stop');

  // Wide viewport: the long name fits again, so the marker is removed.
  long.nameEl.scrollWidth = 73;
  h.listeners.resize();
  assert.equal(long.nameLink.classList.contains('is-truncated'), false);

  // A filtered-out row (zero box) loses the marker; re-showing it restores
  // it on the next filter pass.
  long.nameEl.scrollWidth = 0; long.nameEl.clientWidth = 0;
  h.listeners.resize();
  assert.equal(long.nameLink.classList.contains('is-truncated'), false);
  long.nameEl.scrollWidth = 437; long.nameEl.clientWidth = 73;
  h.filter.value = 'enabled';
  h.filter.dispatch('change');
  assert.equal(long.nameLink.classList.contains('is-truncated'), true);
});

// AWG-UX-004: create, delete and bulk all land on the plain /clients redirect.
// The one-shot context written on submit must restore search/filter/sort (and
// the chosen sort order) exactly once on the next clients page load.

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
      assert.equal(isOpen(second, '0123456789abcdef'), false, 'deleted target is never reopened');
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
  assert.equal(second.panels['0123456789abcdef'], undefined);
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

// PR2: the management disclosure became an <aside> panel driven by .is-open.
test('row click opens the management panel; Escape and click-outside close it and restore focus', () => {
  const id = '0123456789abcdef';
  const h = harness([record('alice', { 'data-id': id })]);
  h.click(h.rows[0]);
  assert.equal(isOpen(h, id), true);
  assert.equal(h.activeElement(), h.panels[id], 'focus moves into the panel');
  h.keydown('Escape');
  assert.equal(isOpen(h, id), false);
  assert.equal(h.activeElement(), h.rows[0].nameLink, 'focus returns to the row link');
  h.click(h.rows[0]);
  assert.equal(isOpen(h, id), true);
  h.click(h.outside);
  assert.equal(isOpen(h, id), false);
  assert.equal(h.activeElement(), h.rows[0].nameLink);
});

test('hashchange closes only the previous hash target, not a panel opened by a click', () => {
  const a = '0123456789abcdef', b = 'fedcba9876543210', c = '1111111111111111';
  const h = harness([record('alice', { 'data-id': a }), record('bob', { 'data-id': b }), record('carol', { 'data-id': c })],
    '1', { hash: '#manage-' + a, search: '' });
  assert.equal(isOpen(h, a), true);
  h.click(h.rows[2]);
  // The click closes the hash-held panel by leaving its fragment...
  assert.equal(h.location.hash, '');
  h.listeners.hashchange(); // ...and the browser then follows the cleared hash.
  assert.equal(isOpen(h, a), false);
  assert.equal(isOpen(h, c), true);
  h.location.hash = '#manage-' + b; h.listeners.hashchange();
  assert.equal(isOpen(h, b), true);
  assert.equal(isOpen(h, c), true, 'an independently opened panel survives a hash change');
});

test('Escape on a hash-held panel clears the hash, then hashchange hides it and restores focus', () => {
  const id = '0123456789abcdef';
  const h = harness([record('alice', { 'data-id': id })], '1', { hash: '#manage-' + id, search: '' });
  assert.equal(isOpen(h, id), true);
  assert.equal(h.activeElement(), h.panels[id]);
  h.keydown('Escape');
  assert.equal(h.location.hash, '');
  // :target keeps the panel displayed until the fragment navigation settles.
  assert.equal(isOpen(h, id), true);
  h.listeners.hashchange();
  assert.equal(isOpen(h, id), false);
  assert.equal(h.activeElement(), h.rows[0].nameLink);
});

test('?manage=<id> reopens the saved target once and is stripped; without context it stays inert', () => {
  const id = '0123456789abcdef';
  const rows = () => [record('alice', { 'data-id': id }), record('bob')];
  const saved = JSON.stringify({ kind: 'row', id, search: '', filter: 'all', sort: 'created-desc' });
  const restored = harness(rows(), '1', { hash: '', search: '?manage=' + id + '&keep=1' },
    { storage: { [contextKey]: saved } });
  assert.equal(isOpen(restored, id), true);
  assert.equal(restored.location.search, '?keep=1');
  assert.equal(restored.sessionStorage.getItem(contextKey), null);
  const inert = harness(rows(), '1', { hash: '', search: '?manage=' + id });
  assert.equal(isOpen(inert, id), false);
  assert.equal(inert.location.search, '');
});

test('row actions menu focuses its first item and closes on Escape, outside click and item activation', () => {
  const id = '0123456789abcdef';
  const h = harness([record('alice', { 'data-id': id })]);
  const menu = h.menus[id];
  menu.open = true; menu.dispatch('toggle');
  assert.equal(h.activeElement(), menu.firstItem);
  h.keydown('Escape');
  assert.equal(menu.open, false);
  assert.equal(h.activeElement(), menu.summary);
  menu.open = true; menu.dispatch('toggle');
  h.click(h.outside);
  assert.equal(menu.open, false);
  menu.open = true; menu.dispatch('toggle');
  h.click(menu.firstItem);
  assert.equal(menu.open, false);
});

test('create trigger opens the native dialog and focuses the name field', () => {
  const h = harness([record('alice')]);
  h.click(h.createLink);
  assert.equal(h.createDialog.open, true);
  assert.equal(h.activeElement(), h.createDialog.querySelector('input[name="name"]'));
  // A second click on an already modal dialog only moves focus, never closes it.
  h.click(h.createLink);
  assert.equal(h.createDialog.open, true);
});

// The server renders #create as an in-flow <section> on an empty list or with
// errors. There is no dialog API: the trigger keeps native fragment navigation
// (no showModal), and JS only moves focus into the first field.
test('inline create panel: trigger sets #create and focuses the name field without showModal', () => {
  const h = harness([record('alice')], '1', { hash: '', search: '' }, { createInline: true });
  assert.equal(h.createDialog.tagName, 'SECTION');
  assert.equal(typeof h.createDialog.showModal, 'undefined');
  h.click(h.createOpenLink);
  assert.equal(h.location.hash, '#create');
  assert.equal(h.activeElement(), h.createDialog.querySelector('input[name="name"]'));
  // The plain toolbar anchor takes the same in-flow path.
  h.location.hash = '';
  h.click(h.createLink);
  assert.equal(h.location.hash, '#create');
  assert.equal(h.activeElement(), h.createDialog.querySelector('input[name="name"]'));
  // Modified and non-primary clicks keep the browser's native anchor behavior.
  h.location.hash = '';
  assert.equal(h.click(h.createOpenLink, { metaKey: true }).defaultPrevented, false);
  assert.equal(h.location.hash, '');
  assert.equal(h.click(h.createOpenLink, { button: 1 }).defaultPrevented, false);
  assert.equal(h.location.hash, '');
});

// PR2-D2: node cannot execute the browser's no-JS state, so the no-JS path is
// pinned in the rendered markup: the bulk form stays a native POST, the create
// dialog keeps both cancel paths, and numeric management fields use the
// numeric input style instead of the mono face.
test('no-JS markup: bulk POST form, #create cancel path, numeric fields not mono', () => {
  const bulkFormTag = /<form id="clients-bulk"[^>]*>/.exec(template);
  assert.ok(bulkFormTag, 'bulk form present');
  assert.match(bulkFormTag[0], /method="post"/);
  assert.match(bulkFormTag[0], /action="\/clients\/bulk"/);
  const bulkActionsTag = /<div class="bulk-actions" id="clients-bulk-actions"[^>]*>/.exec(template);
  assert.ok(bulkActionsTag, 'bulk actions present');
  assert.doesNotMatch(bulkActionsTag[0], /\bhidden\b/);
  const bulkButtons = [...template.matchAll(/<button[^>]*name="action"[^>]*>/g)].map(([tag]) => tag);
  assert.equal(bulkButtons.length, 3);
  for (const tag of bulkButtons) {
    assert.match(tag, /type="submit"/);
    assert.doesNotMatch(tag, /\bdisabled\b/);
  }
  assert.doesNotMatch(template, /id="create-client"/);
  assert.match(template, /<a class="btn btn-primary" href="#create">/);
  assert.match(template, /<form class="form" id="create-form" method="post" action="\/clients"/);
  assert.match(template, /<form method="dialog" id="create-cancel"><\/form>/);
  assert.match(template, /<button class="btn create-cancel-dialog" type="submit" form="create-cancel">/);
  assert.match(template, /<a class="btn create-cancel-target" href="#clients-list-title">/);
  for (const name of ['down_mbps', 'up_mbps', 'quota_gb']) {
    const tag = new RegExp(`<input[^>]*name="${name}"[^>]*>`).exec(template);
    assert.ok(tag, name + ' field present');
    assert.match(tag[0], /input-numeric/);
    assert.doesNotMatch(tag[0], /\bmono\b/);
  }
});
