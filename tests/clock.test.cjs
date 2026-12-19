const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const script = fs.readFileSync(path.join(__dirname, '../internal/web/static/js/clock.js'), 'utf8');

function element(attrs = {}, text = '') {
  return {
    attrs: { ...attrs }, textContent: text, title: '', hidden: false,
    getAttribute(name) { return this.attrs[name] ?? null; },
    setAttribute(name, value) { this.attrs[name] = value; },
    matches() { return false; },
    querySelectorAll() { return []; },
  };
}

// Runs clock.js with the process zone set before the initial localize call,
// the way a browser with that zone would execute it.
function boot(tz, nodes = []) {
  process.env.TZ = tz;
  const handlers = {};
  const document = {
    querySelectorAll(selector) {
      return nodes.filter((n) => (n.selectors || []).includes(selector));
    },
    addEventListener(type, fn) { (handlers[type] ||= []).push(fn); },
  };
  const window = {};
  vm.runInNewContext(script, { window, document });
  return { clock: window.PanelClock, handlers, document };
}

const marked = (attrs, selectors, text = '') => {
  const el = element(attrs, text);
  el.selectors = selectors;
  return el;
};

test('clock text uses the browser zone with an explicit offset label', () => {
  const updated = marked({ 'data-clock': 'hms', 'data-clock-at': '2026-12-16T12:44:27Z' }, ['[data-clock]']);
  const strip = marked({ 'data-clock': 'hm', 'data-clock-at': '2026-12-16T12:44:27Z' }, ['[data-clock]']);
  boot('Asia/Tokyo', [updated, strip]);
  assert.equal(updated.textContent, '21:44:27 (GMT+9)');
  assert.equal(strip.textContent, '21:44 (GMT+9)');
});

test('UTC keeps the server label shape, and half-hour offsets are exact', () => {
  const utc = marked({ 'data-clock': 'hms', 'data-clock-at': '2026-12-16T12:44:27Z' }, ['[data-clock]']);
  boot('UTC', [utc]);
  assert.equal(utc.textContent, '12:44:27 (UTC)');

  const kolkata = marked({ 'data-clock': 'hm', 'data-clock-at': '2026-12-16T12:44:27Z' }, ['[data-clock]']);
  boot('Asia/Kolkata', [kolkata]);
  assert.equal(kolkata.textContent, '18:14 (GMT+5:30)');
});

test('day rollover is the browser local date, not the server date', () => {
  const stamp = marked({ 'data-clock': 'stamp', 'data-clock-at': '2026-12-16T23:30:00Z' }, ['[data-clock]']);
  boot('Asia/Tokyo', [stamp]);
  assert.equal(stamp.textContent, '17.12 08:30 (GMT+9)');
});

test('DST offset is evaluated for the displayed date', () => {
  const winter = marked({ 'data-clock': 'hms', 'data-clock-at': '2026-01-15T12:00:00Z' }, ['[data-clock]']);
  const summer = marked({ 'data-clock': 'hms', 'data-clock-at': '2026-07-15T12:00:00Z' }, ['[data-clock]']);
  boot('America/New_York', [winter, summer]);
  assert.equal(winter.textContent, '07:00:00 (GMT-5)');
  assert.equal(summer.textContent, '08:00:00 (GMT-4)');
});

test('a <time datetime> is a valid source when data-clock-at is absent', () => {
  const time = marked({ 'data-clock': 'hm', datetime: '2026-12-16T12:44:27Z' }, ['[data-clock]']);
  boot('Asia/Tokyo', [time]);
  assert.equal(time.textContent, '21:44 (GMT+9)');
});

test('range keeps the template and labels the whole span once', () => {
  const range = marked({
    'data-clock-range': '', 'data-range': 'Range: %s–%s',
    'data-range-from': '2026-12-16T12:32:00Z', 'data-range-to': '2026-12-16T12:44:27Z',
  }, ['[data-clock-range]']);
  boot('Asia/Tokyo', [range]);
  // Both endpoints keep the existing server shape (date repeated); one zone
  // label covers the span.
  assert.equal(range.textContent, 'Range: 16.12 21:32–16.12 21:44 (GMT+9)');
});

// The localized parts of any clock range text: both endpoints and exactly one
// zone label. Templates differ between the visible range and the chart
// summary, so agreement is checked on these parts, not on the whole string.
function localizedParts(text) {
  const span = text.match(/(\d{2}\.\d{2} \d{2}:\d{2})–(\d{2}\.\d{2} \d{2}:\d{2})/);
  const zones = text.match(/\((?:GMT[+-]\d+(?::\d{2})?|UTC)\)/g) || [];
  assert.ok(span, `no range in ${JSON.stringify(text)}`);
  assert.equal(zones.length, 1, `exactly one zone label in ${JSON.stringify(text)}`);
  return { from: span[1], to: span[2], zone: zones[0].slice(1, -1) };
}

test('chart aria range is localized by the same rule as the visible range', () => {
  const from = '2026-12-16T12:32:00Z', to = '2026-12-16T12:44:27Z';
  const range = marked({
    'data-clock-range': '', 'data-range': 'Range: %s–%s',
    'data-range-from': from, 'data-range-to': to,
  }, ['[data-clock-range]']);
  // Server-rendered aria-label is in the server zone (UTC); both nodes carry
  // the same ISO span and are relabeled in the browser zone on load.
  const chart = marked({
    'data-clock-aria-range': '', 'data-aria': 'Server speed chart, %s–%s, Upload/Download, Mbps',
    'data-range-from': from, 'data-range-to': to,
    'aria-label': 'Server speed chart, 16.12 12:32–16.12 12:44 (UTC)',
  }, ['[data-clock-aria-range]']);
  boot('Asia/Tokyo', [range, chart]);
  const want = { from: '16.12 21:32', to: '16.12 21:44', zone: 'GMT+9' };
  assert.deepEqual(localizedParts(range.textContent), want);
  assert.deepEqual(localizedParts(chart.attrs['aria-label']), want);
});

test('aria range keeps the server label when the span cannot be parsed', () => {
  const chart = marked({
    'data-clock-aria-range': '', 'data-aria': 'Chart %s–%s',
    'aria-label': 'History will appear after the first measurements',
  }, ['[data-clock-aria-range]']);
  boot('Asia/Tokyo', [chart]);
  assert.equal(chart.attrs['aria-label'], 'History will appear after the first measurements');
});

test('title-only times are rebuilt with prefix and zone', () => {
  const card = marked({
    'data-clock-title-at': '2026-12-16T12:44:27Z',
    'data-clock-title-prefix': '12 samples',
    'data-clock-title-template': 'last point %s',
  }, ['[data-clock-title-at]']);
  const stale = marked({
    'data-clock-title-at': '2026-12-16T12:44:27Z',
    'data-clock-title-template': 'Last sample %s',
  }, ['[data-clock-title-at]']);
  boot('Asia/Tokyo', [card, stale]);
  assert.equal(card.title, '12 samples · last point 21:44:27 (GMT+9)');
  assert.equal(stale.title, 'Last sample 21:44:27 (GMT+9)');
});

test('clock titles and hint titles are localized on the element itself', () => {
  const strip = marked({
    'data-clock': 'hm', 'data-clock-at': '2026-12-16T12:44:27Z', 'data-clock-title': 'hms',
  }, ['[data-clock]']);
  const hinted = marked({
    'data-clock': 'hms', 'data-clock-at': '2026-12-16T12:44:27Z', 'data-local-hint': 'Your browser time zone',
  }, ['[data-clock]']);
  boot('Asia/Tokyo', [strip, hinted]);
  assert.equal(strip.title, '21:44:27 (GMT+9)');
  assert.equal(hinted.title, 'Your browser time zone');
});

test('localize is idempotent and a subtree root can be relabeled directly', () => {
  const clockEl = marked({ 'data-clock': 'hms', 'data-clock-at': '2026-12-16T12:44:27Z' }, ['[data-clock]']);
  const h = boot('Asia/Tokyo', [clockEl]);
  h.clock.localize(h.document);
  assert.equal(clockEl.textContent, '21:44:27 (GMT+9)');
  clockEl.matches = (selector) => selector === '[data-clock]';
  h.clock.localize(clockEl);
  assert.equal(clockEl.textContent, '21:44:27 (GMT+9)');
});
