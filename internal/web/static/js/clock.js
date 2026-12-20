/* AmneziaWG panel — clock times in the browser's zone, shared by Dashboard
   and Monitoring. The server renders every clock time in its own zone with an
   explicit zone label and keeps the ISO timestamp in datetime/data attributes;
   this script rewrites the same elements locally with the same shapes and an
   explicit GMT offset. Without JavaScript the server text stays untouched. */
(function () {
  'use strict';

  function p2(n) { return (n < 10 ? '0' : '') + n; }

  // Offset of d in its own zone, DST applied for that date.
  function zone(d) {
    var off = -d.getTimezoneOffset();
    if (off === 0) return 'UTC';
    var sign = off < 0 ? '-' : '+';
    var abs = Math.abs(off);
    var h = Math.floor(abs / 60);
    var m = abs % 60;
    return 'GMT' + sign + h + (m ? ':' + p2(m) : '');
  }

  function label(d) { return ' (' + zone(d) + ')'; }
  function hm(d) { return p2(d.getHours()) + ':' + p2(d.getMinutes()); }
  function hms(d) { return hm(d) + ':' + p2(d.getSeconds()); }
  function stamp(d) { return p2(d.getDate()) + '.' + p2(d.getMonth() + 1) + ' ' + hm(d); }

  function format(kind, d) {
    if (kind === 'hms') return hms(d);
    if (kind === 'stamp') return stamp(d);
    return hm(d);
  }

  function fill2(tpl, a, b) {
    return tpl.replace('%s', a).replace('%s', b);
  }

  // Visible range label: one zone label covers both endpoints.
  function range(from, to, tpl) {
    var text = tpl ? fill2(tpl, stamp(from), stamp(to)) : stamp(from) + '–' + stamp(to);
    return text + label(to);
  }

  // Aria summary of a chart: the same range text and zone label as the visible
  // range, written to aria-label. The element carries its template in data-aria;
  // callers pass either the server ISO attributes or freshly polled dates.
  function ariaRange(el, from, to) {
    if (!el || !el.setAttribute) return;
    var tpl = attr(el, 'data-aria');
    if (!tpl || !from || !to) return;
    el.setAttribute('aria-label', range(from, to, tpl));
  }

  function parse(value) {
    if (!value) return null;
    var d = new Date(value);
    return isNaN(d.getTime()) ? null : d;
  }

  function attr(el, name) { return el.getAttribute ? el.getAttribute(name) : null; }
  function at(el) { return parse(attr(el, 'data-clock-at') || attr(el, 'datetime')); }

  function all(root, selector) {
    var scope = root && root.querySelectorAll ? root : document;
    var nodes = Array.prototype.slice.call(scope.querySelectorAll(selector));
    if (root && root.matches && root.matches(selector)) nodes.unshift(root);
    return nodes;
  }

  // Rewrites server-rendered clock elements under root into the browser zone.
  // Idempotent: polling can call it again on the same subtree.
  function localize(root) {
    all(root, '[data-clock]').forEach(function (el) {
      var d = at(el);
      if (!d) return;
      el.textContent = format(attr(el, 'data-clock') || 'hm', d) + label(d);
      var titleKind = attr(el, 'data-clock-title');
      if (titleKind) {
        el.title = format(titleKind, d) + label(d);
      } else {
        var hint = attr(el, 'data-local-hint');
        if (hint) el.title = hint;
      }
    });
    all(root, '[data-clock-range]').forEach(function (el) {
      var from = parse(attr(el, 'data-range-from'));
      var to = parse(attr(el, 'data-range-to'));
      if (!from || !to) return;
      el.textContent = range(from, to, attr(el, 'data-range'));
      var hint = attr(el, 'data-local-hint');
      if (hint) el.title = hint;
    });
    all(root, '[data-clock-aria-range]').forEach(function (el) {
      ariaRange(el, parse(attr(el, 'data-range-from')), parse(attr(el, 'data-range-to')));
    });
    all(root, '[data-clock-title-at]').forEach(function (el) {
      var d = parse(attr(el, 'data-clock-title-at'));
      if (!d) return;
      var prefix = attr(el, 'data-clock-title-prefix');
      var tpl = attr(el, 'data-clock-title-template') || '%s';
      el.title = (prefix ? prefix + ' · ' : '') + tpl.replace('%s', hms(d) + label(d));
    });
  }

  window.PanelClock = {
    zone: zone, hm: hm, hms: hms, stamp: stamp, range: range, ariaRange: ariaRange,
    localize: localize
  };

  localize(document);

  // Dashboard polls replace #dash-status; relabel the fresh subtree. Both
  // naming styles are registered because htmx 4 renamed its events.
  ['htmx:afterSwap', 'htmx:after:swap'].forEach(function (type) {
    document.addEventListener(type, function () { localize(document); });
  });
})();
