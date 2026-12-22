const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../internal/web/static/js/panel.js'), 'utf8');

// Минимальный DOM для focus-пути panel.js: элементы с id, children,
// parentElement и contains; getElementById ищет только смонтированные id.
function dashboardFocusHarness() {
  const handlers = {};
  const byId = new Map();
  let eventsSection = null;
  const contains = (root, node) => {
    for (let cur = node; cur; cur = cur.parentElement) if (cur === root) return true;
    return false;
  };
  const document = {
    activeElement: null,
    getElementById(id) { return byId.get(id) || null; },
    querySelector() { return null; },
    addEventListener(type, fn) { (handlers[type] ||= []).push(fn); },
  };
  const target = {
    id: 'dash-status', children: [], parentElement: null,
    querySelectorAll() { return []; },
    querySelector(sel) { return sel === '.dash-events' ? eventsSection : null; },
    contains(node) { return contains(target, node); },
  };
  byId.set('dash-status', target);

  function make(tag, id, parent) {
    const el = {
      tagName: tag.toUpperCase(), id: id || '', children: [], parentElement: parent || null,
      focusOptions: null,
      focus(opts) { this.focusOptions = opts; document.activeElement = this; },
      querySelector() { return null; },
      querySelectorAll() { return []; },
      contains(node) { return contains(el, node); },
    };
    if (id) byId.set(id, el);
    if (parent) parent.children.push(el);
    return el;
  }

  // mount пересобирает содержимое #dash-status, как innerHTML-swap htmx.
  function mount(ids) {
    target.children = [];
    for (const key of [...byId.keys()]) if (key !== 'dash-status') byId.delete(key);
    eventsSection = make('section', '', target);
    make('h2', 'dash-events-title', eventsSection);
    const list = make('ul', '', eventsSection);
    const links = {};
    for (const id of ids) {
      const li = make('li', 'event-' + id, list);
      links[id] = make('a', 'event-action-' + id, li);
    }
    return links;
  }

  function dispatch(type, detail) {
    const event = { detail, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } };
    for (const fn of handlers[type] || []) fn(event);
    return event;
  }

  return { target, document, mount, dispatch };
}

test('Dashboard focus follows the same event identity, never the row at the old position', () => {
  const h = dashboardFocusHarness();
  vm.runInNewContext(source, {
    document: h.document,
    window: { htmx: {}, setInterval() {} },
    Date: { now: () => 0 },
  });

  function swap(oldIds, focusedId, newIds) {
    const links = h.mount(oldIds);
    h.document.activeElement = links[focusedId];
    h.dispatch('htmx:before:swap', { elt: h.target });
    h.mount(newIds);
    h.dispatch('htmx:after:swap', { elt: h.target });
    return h.document.activeElement;
  }

  // Вставка события ВЫШЕ: фокус остаётся на том же событии, не на соседнем.
  let active = swap(['e1', 'e2'], 'e1', ['e0', 'e1', 'e2']);
  assert.equal(active.id, 'event-action-e1');
  assert.equal(active.focusOptions.preventScroll, true);

  // Перестановка: id важнее позиции.
  active = swap(['e1', 'e2', 'e3'], 'e2', ['e3', 'e2', 'e1']);
  assert.equal(active.id, 'event-action-e2');

  // Удаление сфокусированного события: предсказуемый fallback на заголовок
  // журнала, а не ссылка события, занявшего старую позицию.
  active = swap(['e1', 'e2'], 'e1', ['e2']);
  assert.equal(active.id, 'dash-events-title');

  // Фокус вне фрагмента не перехватывается опросом.
  const outside = { id: '', parentElement: null };
  h.mount(['e1']);
  h.document.activeElement = outside;
  h.dispatch('htmx:before:swap', { elt: h.target });
  h.mount(['e0', 'e1']);
  h.dispatch('htmx:after:swap', { elt: h.target });
  assert.equal(h.document.activeElement, outside);
});

test('Dashboard keeps a stale notice until a structurally valid response is swapped', () => {
  const handlers = {};
  const root = {classList: {contains: () => true}, querySelector: () => ({})};
  const notice = {hidden: true, textContent: 'Dashboard data may be out of date; refresh failed.'};
  const announcements = [];
  const live = {_text: ''};
  Object.defineProperty(live, 'textContent', {
    get() { return this._text; },
    set(value) { announcements.push(value); this._text = value; },
  });
  const target = {id: 'dash-status', querySelectorAll: () => []};
  let now = 0, tick;
  const document = {getElementById: (id) => id === 'live-status' ? live : target,
    querySelector: () => notice,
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
  assert.equal(live.textContent, notice.textContent, 'stale notice is announced once');
  assert.deepEqual(announcements, ['', notice.textContent], 'announcer resets before the message');
  assert.equal(dispatch('htmx:after:request', ctx('bad')).defaultPrevented, true);
  assert.equal(notice.hidden, false);
  assert.equal(dispatch('htmx:after:request', ctx('valid')).defaultPrevented, false);
  assert.equal(notice.hidden, false);
  assert.equal(announcements.length, 2, 'a still-stale notice is not re-announced');
  dispatch('htmx:after:swap', ctx('valid'));
  assert.equal(notice.hidden, true);
  assert.equal(live.textContent, '', 'recovering clears the announcer');
  now = 39999; tick(); assert.equal(notice.hidden, true);
  now = 40000; tick(); assert.equal(notice.hidden, false);
  assert.equal(live.textContent, notice.textContent, 'a new stale transition is announced again');
});
