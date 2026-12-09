# UI presentation contract v2 (redesign + compact/simplification passes)

**Status:** documentation contract for the presentation layer after the redesign
(P0–P4, polish), the compact pass ("dense operations console") and the
simplification pass (visible Clients/Server hints removed, the visible quota
flag replaced by bar tone, client deletion — per-row, bulk-popover —
button-only, Dashboard — no traffic card). Dashboard metrics — **variant A
(user decision 2026-12-09):** disk — a compact row in the section header,
below it three cards CPU / RAM / Network. **Zone owner:**
`internal/web/templates/*.html`,
`internal/web/static/css/panel.css`, `internal/web/static/js/*.js`.
The functional contract is [`templates-contract.md`](templates-contract.md)
(binding): routes, methods, field names, redirects/flash, auth/sessions, domain.
This document does not replace or change it. Compact-layout measurements and
evidence boundaries — [`ui-measurements.md`](ui-measurements.md).

## 1. Scope and authority

- Describes **only** the presentation layer and client-side behavior: page
  structure, `panel.css` classes, rules for rendering facts and states,
  responsiveness, accessibility and the role of JS as an enhancement over native HTML.
- **Does not authorize functional changes.** Routes, HTTP methods, the set and
  names of form fields, redirects and flash, auth/sessions, backend and domain
  behavior — unchanged; their truth remains in `templates-contract.md`. Any
  discrepancy between the two documents is resolved in favor of the functional contract.
- **Palette, fonts and themes — unchanged** (exact hex values are pinned by the
  `TestPaletteHexes` test, language parity — by `internal/i18n` tests).

## 2. Product model and principles

The direction is a "calm operations console" (fixed in the header of
`panel.css`). The principles apply to all screens:

- **One question per screen.** The heading `.page-head h1` and, where needed, a short
  lede (`.sub`/`.page-lede`): Dashboard — "what is happening and what needs attention",
  Clients — "who exists and what to do with a client", Server — "is export ready and
  which changes are safe", Monitoring — "what is happening now and what happened recently",
  Settings — "what do I manage".
- **Fact → interpretation → action.** Fact — `.dash-status-strip`,
  `.dash-metrics`, `.dash-metric-card`, `.mon-strip`, `.dash-strip-rates`,
  `.row-handshake`, `.row-traffic`,
  `.row-limits`, `.kv`; interpretation — `.status`, `.callout`, `.state-note`,
  `.hint`;
  action — `.btn` next to the fact that requires it (endpoint not configured
  → a "Configure" link in the same strip/row).
- **Hierarchy by consequences.** warning/error — at the top of the screen ("Needs
  attention"); irreversible — in `.danger-zone` or on a destructive button with
  confirmation (`.btn-destructive`, `data-confirm`) and explicit consequence
  text; rare — in `<details>`.
- **Progressive disclosure by frequency/risk.** Frequent — visible (Basic,
  row summary); rare — Advanced, diagnostics, "System details"; dangerous —
  disclosure or destructive button + confirmation (dialog, checkbox or
  `window.confirm`).
- **Truthfulness before polish.** "—" only with a reason (§5); absence of
  polling ≠ absence of state; zeros with `CountersOK=false` are not presented as
  traffic; an unavailable poll is not announced as a disconnection ("down").
- **Native HTML first.** Mutations — regular `<form method="post">`,
  disclosures — native `<details>`, export links — regular GET. Vanilla JS
  (no frameworks) only improves UX and does not replace the server contract (§7).

### Tone and wording

Describe a thing, state or action by **what it is or what it does**.
The rule applies to all user-facing panel texts in both languages.
Definition by negation — "this is not the server endpoint", "not the VPN IP", "not the
public address", "not X" — is forbidden: the purpose must be clear without
knowing what the object is not.

- Bad: "Client IP — not the server's public address."
- Good: "Client IP — the client address from the latest AWG handshake."
- Bad: "A new Endpoint does not require a restart."
- Good: "A new Endpoint applies to new exports; already downloaded files
  remain snapshots; the interface keeps working, current sessions
  are preserved."

Negation is allowed **only** when the negative fact is the message itself:
a validation error ("Passwords do not match."), unavailability or a
disabled state (illustrative examples: "Export unavailable: Endpoint not
set", "AWG polling unavailable"), the consequence of a dangerous action (confirmation
`Delete client “%s”? This cannot be undone.`), absence of data
("No polling"). Such messages are worded directly; the rule forbids defining an entity
through what it is not. Exact technical negative facts (for example "there are no partial
writes", "the route is absent") remain factual assertions.

## 3. Shell, navigation and responsiveness

Five sections/routes (`base.html`): **Dashboard** `/dashboard`, **Clients**
`/clients`, **Server** `/server`, **Monitoring** `/monitoring`, **Settings**
`/settings` (EN: Dashboard / Clients / Server / Monitoring / Settings).

- Markup: `.app` = a grid of `.app-sidebar` + `.app-main`; the brand (`.brand`)
  links to `/dashboard`; `.app-nav` contains `.nav-primary` (four items) and
  `.nav-settings` — **Settings is pinned** as a separate group at the bottom of navigation
  (`margin-top:auto` + a hairline above); below them `.app-foot` — the account
  name `.who` and the logout button (`POST /logout`).
- The active item is `.nav-item.is-active` and **exactly one**
  `aria-current="page"` per page (pinned by `TestShellStructure`); the order of
  items in the tree is fixed: Dashboard → Clients → Server → Monitoring →
  Settings.
- setup/login/error pages — `body.is-minimal`: no sidebar, a centered
  column.
- Skip link `.skip-link` ("Skip to content" / «Перейти к содержимому») →
  `<main id="main" tabindex="-1">`.

Responsiveness (`panel.css`):

| Width | Behavior |
|---|---|
| ≥1024 | expanded sidebar (`--sidebar-w` = 240px), labels visible |
| 640–1023 | **72px** rail: icons only; labels visually hidden (sr-only technique), they remain in the accessibility tree, item order is preserved |
| <640 | **top bar** in two rows: brand + account, then five tabs (`.nav-primary`/`.nav-settings` → `display:contents`); the active tab — an underline below |
| <520 | tabs **icons only**: labels visually hidden, accessible names preserved (below ~520px five labels would be clipped) |
| ≤379 | the account name narrows (`.who`) |

The content container is `.page-container`: `max-width` = **1180px**
(`--content-max`); auth/error — **420px** (`.auth`,
`body.is-minimal .page-container`). The compact layout reflows without
horizontal scrolling:

| Width | Content behavior |
|---|---|
| ≥1200 | Dashboard: status strip, metrics (disk row + three cards, network 16px) and events — full width, one outer column |
| 1000–1199 | the same single-column layout; metrics remain three cards (network 14px), Dashboard/Monitoring strips wrap |
| 640–999 | Dashboard metrics — two columns, Network full width; strips wrap |
| ≤639 | Dashboard metrics — one column |
| ≥768 | Clients — a seven-column roster table (`.roster-head` + collapsed rows 47px); at 768–860 columns tighten (gap 3px) |
| ≤860 | the page header is single-column; server chips move below `h1` |
| ≥640 | Monitoring — a native client table; ≤639 — row cards (244.3/189.3px at 390px) |
| ≥1024 | Settings: account + appearance in two columns; monitoring — 2 fields; below 1024 — one column |
| ≥1280 | Settings account/password — 3 fields in a row; 1024–1279 — 2; below — 1 |
| ≤767 | Clients — a card row (at 390px: alice/carol 129.1px, bob 124.1px), the column header is hidden, cell labels — `sr-only`/`data-label`; Server: `.hpk-row` in one column; forms/sections without side scrolling |
| ≤639 | Monitoring — cards; the Clients create form — a full-width block in flow (as at all widths, §6.2) |
| ≤519 | navigation tabs icons only; ≤379 — the account name narrows further |

Separately: Monitoring keeps the wide table only at ≥640px, while Clients keeps
the compact seven-column row at all widths ≥768 (at 768–860 columns
tighten inside the narrow icon rail) and switches to cards only at ≤767px —
by the user decision "compact rows down to 768px". Exact heights —
[`ui-measurements.md`](ui-measurements.md).

**Hard targets (desktop/table; Clients — ≥768):** server readiness
(`.server-chips`) ≤40px at 768/800/1024 and wider (one row; ≤767 — 2×2 wrap),
dashboard strip (`.dash-status-strip`) ≤64px at 1440/1024 (861 measured 40px as
table-reference; 768/800 — 40px previous fixture, not re-measured),
monitoring now (`.mon-strip`) ≤64px at 1440/1024, clients table row
(`.client-row`) ≤48px at all widths ≥768. Server chips are accepted at
768/800/1024 and wider; the monitoring and dashboard strips at 1440/1024 only (861 —
table-reference for the dashboard strip; the 768/800 dashboard value — a previous
fixture, not re-measured); the client row — at all widths ≥768, including the
tightened grid 768–860 (user decision: compact rows down to 768px); a collapsed
row on the synthetic fixture — 47px at 768/800/860/861/1024. The targets do **not**
extend to the wrap/stack states of chips and strips at 390 and below 768, nor to
the monitoring/dashboard strip values at 768/800/860/861 (measured, but not target
checks), and not to the Clients card mode below 768: there, only the absence of
page horizontal scrolling is required, their numbers are not compared with these
thresholds and are not considered a failure of the targets. At 390px server chips —
52px (58px with export-fix link), monitoring strip — 99px (a responsive value, not
a failure of the desktop target ≤64px), clients cards — 129.1px (alice/carol) and
124.1px (bob), dashboard strip — 49.19px; at 768/800 server chips — 24px normal /
30px with export-fix link, monitoring strip — 58px (measured, not a target check),
dashboard strip — 40px (previous fixture, not re-measured), clients row — 47px
(compact row, within the ≤48px target). There is no horizontal scrolling; mobile
chip and strip values are not claimed to meet the desktop targets.

## 4. Tokens and primitives (`panel.css`)

**Palette, fonts and themes — unchanged** (exact hex values are pinned by the
`TestPaletteHexes` test, language parity — by `internal/i18n` tests): light
`--bg #f5f7fb`, `--surface #ffffff`, `--surface-2 #eef3f8`,
`--border #d9e2ec`, `--text #111827`, `--text-2 #64748b`,
`--accent #2563eb`; dark `#0a0a0f`, `#1e1e2a`, `#12121a`, `#2a2a3a`,
`#c8c8d0`, `#a0a0b0`, `#6366f1`; `--ok #10b981`, `--warn #f59e0b`,
`--err #ef4444`; the gradient is used only by `.brand-mark`. Fonts: Inter (interface,
tabular-nums for numbers) and JetBrains Mono (`.mono` — IPs, ports, keys, versions,
config, tokens; local woff2, no CDN); themes `light|dark|system` (`system`
via `prefers-color-scheme` **without JS**); radii 6/10/16px; hairlines,
no shadows and no card-on-card.

**Dense scale:** the root `font-size` is **13px**; the scale is pinned by tokens
`--type-xs` 12px / `--type-sm` 13px / `--type-body` 14px / `--type-section`
16px / `--type-page` 20px / `--type-metric` 24px, and all semantic text
stays within 12–24px: a strip/column label and a hint — 12px, a regular
row/control — 14px, a section/card title — 16px, a page title —
20px, a large traffic number (`.metric-value`) — 24px (the error digit
`.error-code` — also 24px). Uppercase labels get `letter-spacing: 0.05em`.
This reduces the vertical rhythm but does not change `--text`/`--text-2` and does not introduce
new color roles; compact labels on `--bg`/`--surface-2` use
`--text` to keep contrast ≥ 4.5:1 (§9).

Primitives used (class groups; the source of truth is `panel.css` itself):

| Group | Classes |
|---|---|
| Shell | `.app`, `.app-sidebar`, `.app-main`, `.page-container`, `.brand`, `.brand-mark`, `.brand-name`, `.brand-center`, `.app-nav`, `.nav-primary`, `.nav-settings`, `.nav-item` (`.is-active`), `.nav-label`, `.app-foot`, `.who`, `.skip-link`, `.sr-only`, `.ic`/`.ic-*` (local SVG via mask) |
| Heading and sections | `.page-head`, `.sub`, `.page-lede`, `.page-actions`, `.section`, `.section-head`, `.section-title`, `.section-desc`, `.panel`, `.card`, `.card-title`, `.state-note`, `.hint`, `.empty` |
| Facts and metrics | `.dash-status-strip`, `.dash-strip-item`, `.dash-strip-label`, `.dash-strip-value`, `.dash-strip-muted`, `.dash-strip-rates`, `.dash-strip-when`; `.dash-metrics`, `.dash-metrics-head`, `.dash-metrics-title`, `.dash-disk*`, `.dash-metrics-grid`, `.dash-metric-card`, `.dash-metric-*`, `.dash-net-*`, `.dash-chart*`; `.mon-strip`, `.mon-strip-item`, `.mon-strip-label`, `.mon-strip-sub`, `.mon-strip-value`, `.mon-strip-total`, `.mon-strip-fresh`, `.mon-strip-note`; `.block-head`, `.block-title`, `.block-meta`, `.block-note`, `.metric`, `.metric-value`, `.kv` |
| States and badges | `.status` + variants `.status-ok`, `.status-degraded`, `.status-unknown`, `.status-absent`, `.status-stale`, `.status-partial`, `.status-unconfigured`, `.status-offline`, `.status-disabled`, `.status-no-data`; `.badge` (`-ok`, `-warn`, `-err`, `-off`) |
| Tables and events | `.table-wrap`, `.table`, `.num`, `.events`, `.event-list`, `.event` (`.event-info/warning/error`), `.event-time`, `.event-sev`, `.event-msg` |
| Buttons | `.btn`, `.btn-primary`, `.btn-secondary`, `.btn-ghost`, `.btn-destructive`/`.btn-danger`, `.btn-sm`, `.btn-block`; `.segmented`, `.seg-btn` (`aria-pressed`), `.seg-field` |
| Forms | `.form`, `.form-grid`, `.form-row`, `.form-actions`, `.form-group`, `.group-legend`, `.field`, `.field-label`, `.field-hint`, `.field-error`, `.field-wide`, `.input` (+`.mono`), `.input-unit`, `.input-unit-tag`, `.form-error`, `.ack-block` (`.is-required`, `.is-dirty`), `.ack-row`, `.adv-details`, `.adv-summary`, `.adv-group`, `.adv-grid` |
| Flash, callout, dangerous | `.flash` (`.flash-success/info/warning/error`), `.flash-close[data-dismiss]`, `.callout` (`.callout-info/success/warning/danger`), `.danger-zone` |
| Disclosure and dialogs | `.disclosure > summary` (chevron), `.create-client`, `.row-manage`, `.manage-*`, `dialog.modal`, `.dialog-actions`, `.qr-dialog`, `.vpn-dialog`, `.hpk-dialog` |
| Clients | `.clients-panel` (defines `--client-cols`), `.clients-grid`, `.roster-head`, `.col-check`, `.clients-toolbar`, `.clients-count`, `.bulk-bar`, `.bulk-check`, `.bulk-label`, `.bulk-selected`, `.bulk-danger`, `.bulk-danger-body`, `.roster`, `.client-row`, `.row-summary`, `.row-check`, `.row-identity`, `.row-name`, `.row-ip`, `.row-status`, `.row-handshake`, `.row-traffic`, `.row-limits`, `.limit-rate`, `.row-quota`, `.quota-disclosure`, `.quota-nums`, `.quota-full-value`, `.quota-bar` (`<progress>`) with `.quota-bar-warn`/`.quota-bar-err`, `.row-delivery`, `.qr-thumb`, `.row-delete-form`, `.row-delete`, `.ic-trash`, `.manage-body`, `.manage-block`, `.manage-block-head`, `.manage-title`, `.manage-facts`, `.manage-facts-block`, `.empty-state`, `.empty-state-title` |
| Dashboard | `.dash-stack`, `.dash-status-strip`, `.dash-metrics`, `.dash-metrics-head`, `.dash-metrics-title`, `.dash-disk`, `.dash-disk-label`, `.dash-disk-value`, `.dash-disk-meter` (`<progress>`), `.dash-disk-total`, `.dash-disk-na`, `.dash-metrics-grid`, `.dash-metric-card` (`.dash-metric-card--cpu`, `--ram`, `--network`), `.dash-metric-head`, `.dash-metric-icon`, `.dash-metric-label`, `.dash-metric-cap`, `.dash-metric-value` (`.dash-metric-value-net`, `.dash-metric-value-state`, `.dash-metric-na`), `.dash-metric-avg`, `.dash-net-avg`, `.dash-net-rate`, `.dash-net-sep`, `.dash-chart` (`.dash-chart-net`), `.dash-chart-row` (`.dash-chart-row-rx`/`-tx`), `.dash-chart-dir`, `.dash-chart-bars`, `.dash-chart-bar` (`.is-on`, `.is-zero`), `.dash-events`, `.block-head`, `.block-title`, `.event-list`, `.system-details`, `.system-facts`, `.system-hint` |
| Monitoring | `.mon-head`, `.mon-strip`, `.mon-strip-item`, `.mon-strip-label`, `.mon-strip-sub`, `.mon-strip-value`, `.mon-strip-total`, `.mon-strip-fresh`, `.mon-strip-note`, `.freshness` (`.is-stale`, `.is-offline`), `.freshness-age`, `.chart-panel`, `.chart`, `.chart-axis`, `.chart-grid`, `.chart-zero`, `.spark-rx`, `.spark-tx`, `.chart-legend`, `.legend-item`, `.legend-line`, `.legend-rx`, `.legend-tx`, `.chart-summary`, `.summary-label`, `.chart-meta`, `.mon-clients-panel`, `.mon-table-wrap`, `.mon-table`, `.client-cell`, `.client-name`, `.client-ip`, `.client-status`, `.mon-line` |
| Server / Settings | `.server-head`, `.server-chips`, `.server-chip`, `.server-chip-label`, `.server-basic`, `.adv-details`, `.adv-summary`, `.adv-group`, `.adv-grid`, `.hpk-row`, `.hpk-info`, `.hpk-head`, `.hpk-title`, `.hpk-risk`, `.hpk-action`, `.hpk-form`, `.diag-details`, `.config-pre`, `.settings-page`, `.settings-row`, `.settings-section`, `.settings-span`, `.settings-fields`, `.settings-account`, `.settings-appearance`, `.settings-monitoring`, `.settings-backup`, `.settings-restore`, `.settings-about`, `.settings-two`, `.settings-block`, `.restore-consequence` |
| Auth / Error | `.auth`, `.auth-card`, `.auth-head`, `.auth-title`, `.auth-foot`, `.error-card`, `.error-code`, `.code-line` |

Responsiveness edits within these groups: `.roster-head` is hidden and
`.row-summary` becomes a card grid at ≤767px, while at 768–860px
the seven-column grid tightens to a 3px gap (the compact row is preserved from
768px); Dashboard does not switch the
outer grid — the strip, metrics (their own 3/2/1-column grid: ≥1000 three,
640–999 two with Network full width, <640 one) and events remain one
column at all widths;
`.hpk-row` — one column at ≤767px; `.server-basic .form-grid`
and `.settings-monitoring .form-grid` — one column, two at ≥720px; the Monitoring
table at ≤639px becomes row cards (§6.4). Server chips
move below `h1` together with the single-column `.page-head` at ≤860px.

Note: `panel.css` still contains older rules that the current templates and
JS do not use — `.grid`/`.grid-stats`/`.grid-two`/`.grid-settings`,
`.stat*`, `.data-table`, `.stub-note`, `.fact-strip`, `.fact*`,
`.row-activity`, `.row-fact*`, `.row-notes`, `.quota-period`,
`.health-*`, `.traffic-panel`, `.traffic-when`, `.attention-*`,
`.events-block`, `.now-*`, `.server-readiness`, `.server-ready`,
`.hpk-block`, `.hpk-section`, `.config-details`, `.quota-cell`, `.swatch*`.
These are legacy, not active primitives; new edits must not rely on
these classes.

### 4.1 Framing around text (user rules 2026-12-08)

**Origin and status.** Two binding **user** rules, instruction
2026-12-08, based on live testing (the card "Framing format and error regressions" with
render mockups and a user note):
1. "the frame around text must have a single format across the whole project";
2. "text in a frame and then again inside a common frame … you can see two frames —
   a frame inside a frame" — if that is the case in production, it is wrong: text in a frame
   has exactly one frame (the outer pill strip around chips in the mockup was
   illustrative; the production audit of real placements is below). The full form —
   by the **user decision 2026-12-08**, card "Frame inside a frame:
   remaining cases" (render examples in the columns "now / B / C", **"B: remove external container frames"** was chosen).
Both are recorded here at the user's explicit request ("add to the md as a
rule and pin it"); deviation detection — the test
`TestPanelCSSFramedTextFormat`.

**Format — two framed text classes, each with a single format** (user
decision 2026-12-08, card "Single frame format: scope" with render examples of 4 current message
styles and two treatment options;
**"1: two classes, a single format in each"** was chosen; the previous scope conflict
"one format for all framed text" versus the message format is resolved by this
decision):

*The "pill" class* — `.server-chip`, `.badge`, `.freshness`:

| Parameter | Value |
|---|---|
| Border | `1px solid`; color — `--border`, for status variants — semantic (`--ok`/`--warn`/`--err` for `.badge-*`, warn/err for `.freshness.is-*`) |
| Radius | `999px` |
| Padding | `2px 8px` — the frame does not touch the text (8px + 1px border) |
| Min-height | `24px` |
| Typography | `--type-xs` (12px); the status value — 550, the label — regular weight; numbers — tabular |

*The "message" class* — `.form-error`, `.flash`, `.callout`, `.empty-state`:

| Parameter | Value |
|---|---|
| Border | `1px solid`; color — the semantic tone of the type (for `.form-error` — err tone, for the others — `--border`) |
| Accent stripe | `3px` on the left, by the type semantics: error — `--err`, warn — `--warn`, success — `--ok`, info/neutral — `--accent` (for `.empty-state` — `--accent`, since an empty state is informative: "no data yet", the same token as `.flash-info`/`.callout-info`) |
| Radius | `--radius-sm` (in the decision "8px" — the actual token value is 6px; the token was kept so that the format of the `.form-error`/`.callout` reference does not change) |
| Padding | `7px 10px` |
| Typography | the active scale (`--type-xs`); not part of the format |
| Background | preserved by type (err/warn tone, `--surface`, 55% `--surface` for `.empty-state`) |

The reference for the class is `.form-error`/`.callout` (they were `7px 10px` before the decision).
The Dashboard disk row (`.dash-disk`) is **not framed text**: no border,
background, padding or radius; a third framed-text class is not introduced.
Brought to the format: `.flash` (`11px 13px` → `7px 10px`; radius and
type accent for `.flash-success/-info/-warning/-error` already matched),
`.empty-state` (dashed `1px dashed` + `--radius-md` + `18px 14px` →
`1px solid` + `--radius-sm` + `7px 10px` + 3px accent), and also
`.ack-block .callout` (nested padding `5px 7px` — a hidden fifth style,
removed: the class format is the same in all placements, including the restart block).
There are no pill-messages or message-pills.

The format owners in CSS are two rules at the end of `panel.css`: "pills" —
`.server-chip, .badge, .freshness`, "messages" —
`.form-error, .flash, .callout, .empty-state`; there are no deviations from the formats
(the only previous deviation — the measured `0 2px` on `.server-chip` —
was removed by the owner decision ("D", below) and pinned by a test together with
the formats).

**Framed text audit** (the frame actually surrounds text): the "pill" class —
`.server-chip` (Server readiness chips ×4), `.badge` (HPK "Key set/not
set"), `.freshness` (freshness in the Monitoring strip); the "message" class —
`.form-error`, `.flash`, `.callout`, `.empty-state` in all their placements.
Quota/limits and status labels
(`.status`, `.quota-nums`, `.quota-percent`, `.limit-rate`) have no frame —
the rules do not apply to them; controls (`.btn`, `.input`,
`.segmented`) and surfaces (`.card`, `.code-line`, popover bodies) —
are not framed text.

**Measured `.server-chip` conflict (before the owner decision; history).** The chip
then had a `0 2px` deviation (text 3px from the border versus 9px for
`.freshness`) — it was **removed** by the owner decision below; the numbers are kept as
a history of the conflict. The format padding `2px 8px` did not fit the readiness strip into one
line ≤40px at **RU 768** in the combination missing-endpoint + restart
"Unknown" — the well-known containment boundary of 1–2px
([`ui-measurements.md`](ui-measurements.md) §2.2). Fixture measurement 8 December 2026
(real templates + `panel.css`): strip 652px, sum of chips 642px; with 8px —
strip box overflow **+36px** (with compensation of inter-chip gaps) and
**page hscroll 14px**; with 7px — +28px / hscroll 6px; full compensation
(gaps 0) — +25px / hscroll 3px with 8px. At 800/860/861/1024 and in EN the same
padding fits (overflow 0–4px). Owner decision options:
1. wrap the strip 2×2 at ≤771px (like ≤767) + 8px format everywhere — requires relaxing
   the "one line at 768" requirement to 800/861/1024;
2. a reduced common padding `2px 4px` + gap compensation — it fits
   (edge 4px versus the accepted 1–2px), but also tightens `.badge`/`.freshness`;
3. accept an overflow of 17–36px and hscroll in the RU 768 tight state — breaks zero
   horizontal scrolling, not recommended;
4. shorten RU chip labels (i18n, outside the presentation-contract zone).

**Owner decision: variant "D" (2026-12-08).** The user chose
**a single `2px 8px` format for chips as well** (the `0 2px` deviation removed) plus
**shortened chip labels** — budgets must be met by labels, not by
padding. The wording pairs are the implementer's proposal based on measurements,
**confirmed by the user** (card "Framing format and error regressions",
option "Confirm 4 pairs") and introduced in this confirmed form; the meaning is
preserved, "Unknown" was not
shortened — uncertainty remains visible:

| i18n key | RU before | RU after | EN |
|---|---|---|---|
| `server.ready.config` | Конфигурация | **Конфиг** | `Configuration` — unchanged (EN fits) |
| `server.ready.config_found` | Найдена | **Найден** (agreement with "Конфиг") | `Found` — unchanged |
| `server.ready.config_missing` | Не создана | **Не создан** (agreement) | `Not created` — unchanged |
| `server.ready.restart` | Перезапуск | **Рестарт** | `Restart` — unchanged |

EN was not shortened: with `2px 8px` its strip fits at all widths with a
margin of 30–92px (measurement below). The minimal alternative without "Рестарт" (only
"Конфиг"/"Найден") gives exactly 0px overflow in the RU 768 tight case with a total
margin of 6px; the accepted variant gives 0px overflow and a 30px margin — it was introduced.
Measurement after the edit (fixture 8 December 2026: real templates + `panel.css`,
Chromium; RU/EN × configured/missing-endpoint/no-config × restart
"Not needed"/"Required"/"Unknown" × 768/769/800/860/861/1024 = 108
cases): the strip is one line, **escape 0px in all cases** (it was 2px at
RU 768 and 1px at 769 in the tight combination), height 24px / 30px with the export link
(target ≤40px), page hscroll 0. The computed padding of all three classes became a single
`2px 8px` (chips had `0 2px`), text 9px from the border.

**Rule 2: text in a frame has exactly one frame.** Framed text (and any other
framed text message) does not sit inside someone else's frame. Full form
(user decision 2026-12-08, card "Frame inside a frame: remaining cases",
render examples in the columns "now / B / C", **"B: remove external container frames"**
was chosen): **text in a frame keeps its own frame (the format of its class —
above), the container that holds it loses its frame**; composition is held not by
a frame but by background tone, padding and alignment. The element's own frame is the only one.

Production placement audit (fixture 8 December 2026, walking ancestors by computed
`border*Width`; source — `/tmp/opencode/ui-fix-harness/report3-post.json`,
"before" — `report3-pre.json`):

| Framed text | Container | Before | After |
|---|---|---|---|
| `.server-chip` ×4 (`.status` values — inside the chip frame) | `.server-chips` → `.page-head` | no frame | unchanged: clean from the start (the mockup pill strip is an illustration) |
| `.badge` (HPK "Key set/not set") | `.hpk-head` → `.hpk-row` | only `border-top` (separator) | unchanged: the separator does not surround text |
| `.callout` (restart block, `RestartRequired`) | `.ack-block` → `.card.server-basic` | `.ack-block` — 1px, wrapped the callout with a 6–9px gap | the `.ack-block` frame **removed** (first step of the rule); the `server-basic` card — the row below |
| `.callout` (Clients, runtime-off) | `.page-container` | no frame | unchanged |
| `.freshness` | `.mon-strip-item` → `.mon-strip` | `.mon-strip` — 1px, radius 10px | **the `.mon-strip` frame removed**; the `--surface` background, padding and strip layout remain |
| `.callout` (login: apply-failed/restored) and `.form-error` | `.auth-card.panel` | 1px, radius 10px | **frame removed** (login and setup — the same container) |
| `.form-error` (basic and Advanced forms) | `.card.server-basic`, `.card.adv-details` | 1px, radius 10px | **frames removed** |
| `.callout` (HPK dialog) | `dialog.modal.hpk-dialog` | 1px, radius 10px | **frame removed** (variant "B") |
| `.form-error` `#qr-error` (QR load error, `clients.js`) | `dialog.modal.qr-dialog` | 1px, radius 10px | **frame removed** (rule 2(b), user instruction 2026-12-08 — the same variant "B" as the HPK dialog: the `#qr-error` text keeps its frame, dialog separation is held by the `--surface` background and backdrop dimming) |
| `.empty-state` (diagnostics without a config) | `.card.diag-details` | 1px, radius 10px | **frame removed** |
| `.form-error` (client create form) | `.create-client[open]` | 1px, radius 10px | **frame removed**; the connection to the list is held by the `--surface` background, 12px padding, a shared left edge (no overlaps at all widths: 19px gap to the toolbar, left-edge alignment of the composition) |
| `.form-error` (restore from backup) | `.danger-zone` / `.settings-page .settings-restore` | 1px, err-tone border | **frame removed**; the err-tone background (`--err` 4%) remains |
| `.form-error` / `.flash` in other places | `.settings-section`, `.hpk-row`, `.row-manage`/`.manage-block`, `.clients-panel`, `.page-container` | only `border-top` separators or no frame | unchanged: there is no enclosing frame — nothing to remove (a separator does not surround text) |

The rule owner in CSS is one rule at the end of `panel.css` (`.mon-strip,
.auth-card, .modal.hpk-dialog, dialog.modal.qr-dialog, .diag-details,
.server-basic, .adv-details,
.create-client[open], .danger-zone, .settings-page .settings-restore {
border: 0; }`) next to the format owner; the background/radius/padding of the containers are
preserved.

**Outside the list — untouched** (containers that permanently or conditionally hold
framed text but were not part of the decision; expanding — only after asking the
user). The QR dialog previously listed here was **fixed** and is included in the
table above: the implementer's separate scope restriction was not user
acceptance; rule 2(b) applies (user instruction 2026-12-08).
- `dialog.modal.vpn-dialog` — a neighboring dialog without framed text; the frame remains;
- `.clients-panel` — holds `.empty-state` (`#clients-empty`,
  `#clients-no-match`) and `#export-error`; the container itself has no frame anyway;
- `.code-line` (initial setup screen) — its own code frame is preserved
  (the `.auth-card` container is fixed);
- `.qr-thumb` — a framed thumbnail link in the client row (a control, not
  text).

Rule pin — `TestPanelCSSFramedTextFormat` (both class formats without
deviations + frameless `.server-chips`, `.ack-block` and the container group
above + the create-form background as a non-frame composition link + preservation of the
message text's own frame `.form-error` + the `--accent` accent on `.empty-state`).

## 5. State vocabulary and truthfulness of output

The shared vocabulary is the `state.*` keys in both i18n catalogs + the visual dot
`.status-*::before` in `panel.css` (parity and dots are enforced by
`TestSharedStateVocabulary`):

| Key | Class | Dot | Meaning (usage examples) |
|---|---|---|---|
| `state.ok` | `.status-ok` | green | a confirmed fact is normal: the interface is up, the client is online, export is ready |
| `state.degraded` | `.status-degraded` | amber | a problem with confirmed polling: an enabled record without a peer in the interface (short label "no peer"), a restart is required |
| `state.unknown` | `.status-unknown` | gray | polling unavailable — state unknown ("No polling") |
| `state.absent` | `.status-absent` | gray | the fact was checked: the object is absent (the interface is not up, the config is not created) |
| `state.stale` | `.status-stale` | amber | a stale snapshot: Dashboard — non-zero `At` with `CountersOK=false`; Monitoring — the last successful response, the current poll failed |
| `state.partial` | `.status-partial` | amber | partiality; the variant is pinned by the vocabulary/test, current templates do not render it |
| `state.unconfigured` | `.status-unconfigured` | gray | not configured (export without an endpoint) |
| `state.offline` | `.status-offline` | gray | polling confirmed: enabled, but the handshake is older than the threshold |
| `state.disabled` | `.status-disabled` | gray | the record is disabled in the store |
| `state.no_data` | `.status-no-data` | gray | no data: `CountersOK=false`, version unknown |

Rules:

- **A text label is mandatory**; the dot only reinforces — color is not the only
  channel. Screens may render screen-specific labels for the same state
  (`monitoring.no_poll` = "No polling", `clients.status.*`, `server.ready.*`) —
  their visual channel is shared (`.status-*`).
- **"—" requires a reason.** An empty fact is rendered as "—"
  (`templates-contract.md` §4) or not rendered at all (quota not set —
  sr-only reason only); where the reason is not obvious, it is given nearby:
  `title`/sr-only (quota not set), screen text instead of "—" (endpoint —
  "Not configured" + "Configure"; handshake — "No handshakes yet"),
  a state label (`state.no_data` + a hint for versions). "—" without a reason in
  the data is a presentation defect.
- **0 seconds is a handshake.** `HandshakeOK=true` and
  `LastHandshake == 0` are rendered as **"0 s"** in Clients and Monitoring, not as
  "—"/"No handshakes yet". The sorting sentinel `data-handshake="-1"` remains
  only on rows without a handshake, so a real 0 s does not move to the end.
- **Page freshness ≠ counter time.** `GeneratedAt` describes the success of the
  current Monitoring response/snapshot and is not the time of the last counter
  poll. Therefore Monitoring writes in the counter note: "Data is stale ·
  Last successful sample: HH:MM:SS" — the time comes from `TrafficStats.At`
  (last successful poll), not from `GeneratedAt`, and before the first successful
  poll — "Counters have not been polled yet". On Dashboard the counter time
  is allowed as time-only `HH:MM` (full — in `title`); when stale, the time
  of the last successful poll lives only in `title`, there is no separate stale-note and
  no visible "Data as of" label.
- **Flags are preserved and not substituted:**

| Flag | Consequence for output |
|---|---|
| `RuntimeOK=false` | runtime-dependent statuses/handshake/online — "No polling" (`state.unknown`); saved enabled/disabled remains visible independently. Online is unknown, not offline and not "0"; the Dashboard strip shows `ONLINE` + `monitoring.no_poll` "No polling", the warning `monitoring.runtime_off` matches the current runtime |
| `CountersOK=false` | zeros are not shown. Dashboard: non-zero `At` → `state.stale` "Data is stale", the time of the last successful poll — in `title`, past values are not rendered; zero `At` → `.dash-strip-muted` "Traffic unavailable" with `title` "Counters have not been polled yet", without a false `0 Mbps`. Monitoring: non-zero `At` → "Data is stale · Last successful sample: HH:MM:SS" (time — `TrafficStats.At`); zero → "Counters have not been polled yet" |
| `ConfigOK=false` | readiness — "Not created" (`state.absent`); diagnostics — an empty state, `Config` is not shown |
| `HandshakeOK=false` | the handshake time is not drawn ("—" or "No handshakes yet") |
| `PeerPresent=false` | an enabled row with an available runtime — `state.degraded` "no peer" (`clients.status.peer_missing_short`; EN "no peer"), **not** offline; not rendered for disabled ones. The `Enabled` fact remains visible separately from the runtime state |
| `Quota.Configured=false` | the bar and percentage are not drawn; there is no visible value, the reason is sr-only "No quota set" |

- **No false "down".** Absence of polling ≠ disconnection: the reason on Dashboard
  is worded with a caveat ("The interface is down **or** the check is
  unavailable"), no-poll readiness chips — `state.unknown`, and the test
  `TestServerReadinessStates` explicitly forbids "down" when polling is unavailable.
  `disabled` ≠ `offline`; `offline` — only with successful polling.

## 6. Screen contracts

### 6.1 Dashboard

- Header: h1 + exactly one ghost link to Monitoring
  (`TestDashboardSingleMonitoringLink`).
- **HTMX contract:** the `#dash-status` container carries
  `hx-get="/dashboard/status" hx-trigger="every 10s" hx-swap="innerHTML"`;
  the response is the `dashboard-status` HTML fragment without layout
  (`RenderFragment`). The initial render already contains the fragment, so the page is
  readable without JS/HTMX — polling only updates it.
- **The swap does not break interaction with the fragment:** the 10-second `innerHTML` swap
  preserves focus inside `#dash-status` and open `<details>`: `panel.js` on
  `beforeSwap` remembers the active element's path and the flags of open disclosures
  (for "System details" the anchor is a stable `id="dash-system-summary"`), and on
  `afterSwap` restores them with `focus({preventScroll: true})`. Polling is not
  paused, the page does not scroll and does not "jump".
- **Status strip** `.dash-status-strip` (`role="group"`,
  `aria-label` = `dash.status`): one hairline surface, inside — the interface's
  string `.status` (`%s detected` / `%s not detected`; the reason for absence
  — `title` `dash.iface_cause`), then:
  - **Online** — `ONLINE` and the value **`1 / 3`** (online / total); the full
    total/enabled pair lives in `title` (`dash.clients_total_enabled`, e.g.
    "Total 3 · enabled 2"). When `RuntimeOK=false` — `monitoring.no_poll`
    "No polling", not "0 / 3".
  - **Speeds** — ↑ RX · ↓ TX, always **Mbps-only, max 2** (`speed`:
    `0 Mbps`, `<0.01 Mbps`, `1.2 Mbps`; non-zero <0.01 → `<0.01 Mbps`, without
    bps/kbps/Gbps, never a false zero). When `!CountersOK` — `status-stale`
    "Data is stale" or `.dash-strip-muted` "Traffic unavailable".
  - **Time** — only `HH:MM` on the right (`.dash-strip-when`,
    `TrafficStats.At`); full `HH:MM:SS` — in `title`/`datetime`.
  - **Strip composition:** interface, online, rates and time; the port and endpoint
    live in "System details" (below). The old `.health-band`/`.fact-strip` and
    `.health-cause` were replaced by this strip.
- **Metrics (variant A, user decision 2026-12-09).** Immediately below the
  status strip — `.dash-metrics` (`role="group"`,
  `aria-labelledby="dash-metrics-title"`). `.dash-metrics-head` is not a card:
  no border/background; on the left a visible label `dash.resources`
  (`.dash-metrics-title`, 12px uppercase, `--text` on `--bg`), on the right an
  **unframed** row `.dash-disk` without border/background/padding/radius:
  `Disk`, percentage, a 40×6
  `<progress class="dash-disk-meter" max="100" aria-labelledby="dash-disk-label">`
  and `quotaPair used/total` (12px). The row text — `--text` on `--bg`;
  a third framed-text class is not introduced. `Disk.Available=false` → "—" with
  `title` and sr-only `dash.resources.unavailable`, **without meter/totals**.
- **Three cards** `.dash-metrics-grid` → CPU, RAM, Network
  (`.dash-metric-card` with modifiers `--cpu`, `--ram`, `--network`). Header:
  a decorative inline SVG (`aria-hidden`), a label (12px uppercase) and capacity
  on the right (`Cores: N` / `quotaPair` / interface name). Value — 20px (network
  16px; 14px in the narrow 3-column strip 1000–1199px), tabular-nums;
  `Available`/`RateAvailable` — the only source of the current value,
  `0%`/`0 Mbps` — a measured zero. Otherwise — "—" / `dash.traffic_stale` /
  `dash.traffic_unavailable` with `At`, without passing history off as current.
  Below — `avg … · pk …` (12px) only from available history
  (CPU/RAM — the card's own `HistoryPoints`; network —
  `Network.History.Points` of saved points), otherwise "—" + sr-only
  `dash.resources.no_history`;
  network has two rows by direction (↑ RX/Upload, ↓ TX/Download) with sr-only
  labels. RAM capacity — `quotaPair` without ellipsis (long values wrap),
  network with `TotalsKnown` — RX/TX sums in `title`.
- **Metric colors:** icons and bars — CPU `--accent`, RAM `--ok`, Network
  icon/RX `--accent`, TX `--ok`; labels, capacity and avg/pk remain
  neutral `--text-2`/`--text`. No new colors, shadows or reduced text
  contrast.
- **Charts:** server-rendered, no-JS, `aria-hidden`; Dozzle geometry:
  a dense grid — 50 bars (`Buckets`, oldest → newest) for a card with a
  content width ≥248px (50×3px + 49×2px); base bar width 3px,
  `gap: 2px`, cap `max-width: 6px`, `flex: 1 1 0; min-width: 0;`, container
  `justify-content: space-between` — on a wide card the bars grow to
  6px, the remainder goes into the gaps. At a content width <248px the CSS container
  query `@container (max-width: 248px)` on `.dash-metric-card`
  (`container-type: inline-size`) hides dense and shows coarse:
  25 bars, pairwise averaged from 50 (available+available — rounded
  average, available+missing — available, missing+missing — missing;
  a measured zero remains `is-zero`); both grids are in the DOM, one is visible.
  `.dash-chart` — 28px; a missing bucket — an invisible placeholder, a measured
  zero — a visible 1px; CPU auto-scales to the observed peak, RAM — to 0–100%;
  network — two series Rx/Tx with a shared peak, separate rows and arrows (the difference
  is not only by color).
  Title for avg/pk: CPU/RAM — `dash.resources.samples` ("Available samples", their own
  `HistoryPoints`) + `dash.resources.last_point` (their own `LastAt`); network —
  `dash.resources.stored_samples` ("Stored samples",
  `Network.History.Points`) + `dash.resources.last_point`
  (`Network.History.LastAt`). Network — a legacy numeric projection of successfully
  polled ticks without per-point validity: current values and their suitability
  are determined by `RateAvailable`/`CountersOK`/`At`, not by history. A failure to read
  network history does not substitute the current values: history remains empty, facts and
  flags are preserved. The nominal window/interval are not rendered
  (`Window`/`Interval` are absent from the model), a full 5 minutes are not claimed
  for a short series.
- **A11y and typography:** group + labelled cards; charts/icons `aria-hidden`;
  disk `<progress>` non-focusable with an accessible label; `aria-live` and new tab
  stops are absent; visible text ≥12px; `.dash-metrics-title` and the
  disk-row text — `--text` on `--bg` for contrast; tokens `--surface`,
  `--border`, `--radius-md`, `--text`, `--text-2`, `--accent`, `--ok`; without
  shadows, thresholds and a new palette.
- **Events** (`.dash-events`): a full-width card; one `.event-list` list —
  events are rendered **newest first** in the supplied order,
  regardless of severity, without duplication (`TestDashboardEventsPreserveOrder`);
  known severity labels are localized, unexpected values are not discarded;
  empty — "No events yet." There are no separate `.attention-block`/`.events-block`
  anymore.
  There is no separate traffic card: speeds remain only in
  `.dash-strip-rates` of the status strip.
- **System details** — `<details class="disclosure system-details">` (without
  `.card`; header — `<summary id="dash-system-summary">`): AWG version, "Panel
  is running" (panel uptime, with the hint "panel process uptime, not the
  interface"), interface, port and **endpoint** — the effective address + an
  **"Edit"** link (`a.system-edit` → `/server#endpoint-field`), or
  "Not configured" + **"Configure"** (`/server`); empty — "—". This is
  `ServerState.Endpoint` (the server's public address); the observed client
  address is rendered in the row management "Details" (`Client IP`).
- **Layout:** one outer column at all widths — status strip,
  metrics (their own grid: 3 columns ≥1000px, 2 with Network full width
  640–999px, 1 <640px), then events full width
  (1124 / 740 / 745 / 684 / 652 / 362px at 1440/1024/861/800/768/390), below —
  "System details". There is no separate Dashboard grid; heights — in
  `ui-measurements.md`. Status strip — 40px at 1440/1024 (target ≤64px), 40px
  at 768/800 (previous fixture, not re-measured), 49.19px at 390 — a responsive
  value, not a desktop-target check. Metrics —
  154.77 / 152.47 / 284.95 / 284.95 / 284.95 / 415.14px at
  1440/1024/861/800/768/390; events start at 288.77 / 284.47 / 416.95 /
  440.95 / 440.95 / 660.33px (above the fold at 900/900/900/900/900/844; at
  390 the card continues below the fold and is accessible by scrolling); there is no horizontal
  scrolling. Long RAM/Disk values remain visible; at 390 a long
  disk row remains one line (header 15.59px), without hscroll.

### 6.2 Clients

- Header: h1 + a **ZIP link** in `.page-actions`; at ≤860px the page header
  is single-column. The **create disclosure** `.create-client` is the first block
  of the list composition (`.clients-panel`, immediately above the toolbar):
  `summary.btn.btn-primary.btn-sm` "Create client" with a chevron; the server
  opens it on create errors or an empty list. The open form is a
  bounded block in flow (`.create-client[open]`: 1px `--border`, radius
  10px, padding 12px, width `min(100%, 404px)`) on a shared left edge with the
  toolbar and roster: the create form and the list are one composition, there is no overlap
  at any width (the popover form ≥640px was removed based on live-testing
  feedback 2026-12-08: "the list and the create field overlap each
  other and look ugly"). The create fields and behavior are unchanged.
- When `RuntimeOK=false` — a callout "AWG polling is unavailable: status, handshake and traffic will appear when polling recovers.";
  the saved `Enabled` is visible independently.
  For an enabled record the row separately shows "No polling"; an unknown
  runtime is not turned into offline.
- The `.clients-panel` section (flat, without `.section.panel`/a card):
  - `<noscript>` with `clients.no_js`: without JS all forms and links work; search,
    filter, sorting and confirmations require JavaScript.
  - Toolbar `.clients-toolbar`: search (`type=search`), the "Status" filter
    (All/Enabled/Disabled/Online/Offline; when `RuntimeOK=false` the
    online/offline options are **disabled**; "Offline" — only enabled clients
    with a present peer and confirmed offline), sorting (created,
    name, numeric IPv4, handshake, RX/Upload, TX/Download — each in both
    directions; also total traffic descending), the counter "Showing X of Y"
    (`data-count-tpl`). **ZIP of all clients** (`/clients/zip`, `download`) —
    exactly one link, in the page header, not in the toolbar.
  - **Default sorting:** `<option value="created-desc" selected>` — this is the
    selected label "Created: newest → oldest", not a guarantee of server-side
    order.
    Without JS the server returns the store order (by `client_id`); with JS
    `applySort('created-desc')` sorts by `data-created` descending on load.
    Search/filter do not re-sort the row.
  - Export error — `#export-error.form-error[role=alert]` (with JS the server's text,
    e.g. 409 without an endpoint, or `data-fallback`).
  - Bulk actions `.bulk-bar` (`POST /clients/bulk` form): "Select
    visible" / `#clients-all` acts **only on visible** rows,
    indeterminate state on partial selection; rows hidden by the filter
    are removed from selection (`clearHiddenSelections`), the counter "Selected: N" —
    `aria-live="polite"`, bulk buttons disabled at zero. **Deletion is behind
    a separate danger disclosure** `.bulk-danger`: the body is **only a button**
    "Delete" with `data-confirm` (there is no separate consequence text in the popover;
    the confirmation text lives in `data-confirm` and is shown by
    `window.confirm` with JS). `.bulk-danger-body` is an **absolute popover**
    (`position:absolute`, `z-index:10`), positioned relative to the right
    edge of `.bulk-bar`: the body lives outside the flow, the height of `.bulk-bar` is preserved,
    the roster position is preserved (**Δy = 0** for the first row and `.clients-grid`).
    It is drawn over the content (overlay) and remains inside the viewport without
    horizontal scrolling. Previous alignment measurements and exact sizes from older
    passes are listed as historical in [`ui-measurements.md`](ui-measurements.md)
    §2.5. A separate browser check of the current worktree, including measured
    widths and placement at 390/639/640/1024/1440, is recorded there as well.
- **Roster ARIA table:** `.clients-grid#clients-table` — `role="table"` with
  `aria-label`; `.roster-head` — `role="row"` of seven `role="columnheader"`
  (the first — sr-only "Select"); `.roster#clients-roster` — `role="rowgroup"`;
  `.client-row` — `role="row"`, inside `.row-summary` seven `role="cell"`.
  The header is visible ≥768px and hidden ≤767px; cell labels are duplicated by
  `sr-only` prefixes. The actions cell `.row-delivery` carries
  `aria-label="Actions <name>"` and `aria-owns="manage-<id>"`; the
  `<details class="row-manage">` itself remains a child of `role="row"` and
  is bound to the actions via `aria-owns`. The manage summary has the
  accessible name "Manage <name>", the visual label/chevron is decorative.
- The `.client-row` row (hairlines, no cards; height 47px ≥768px —
  the collapsed row measured 47px at 768/800/860/861/1024 of the synthetic fixture and
  fits the hard target ≤48px, effective at all widths ≥768;
  alice/carol cards 129.1px, bob 124.1px at 390px ≤767px —
  a responsive state and not compared with this threshold):
  - `.row-check` — a 24×24 label with a checkbox `form="clients-bulk"`,
    `aria-label="Select client <name>"`;
  - `.row-identity` — name and `.mono` IP; notes live in `title`,
    `data-search` and sr-only text;
  - `.row-status` — compact independent labels: first the saved
    `Enabled`/`Disabled` (`Включён`/`Отключён`), then only the confirmed runtime state.
    For an enabled client this is `No polling`, `no peer` (degraded;
    `clients.status.peer_missing_short`, EN `no peer`), `online` (ok) or
    `offline` (offline); peer-missing keeps priority over offline/online.
    For a disabled client, additionally only confirmed online is shown;
    offline is not rendered for it. The two chips are arranged vertically and do not
    increase the collapsed desktop/table row beyond 48px;
  - `.row-handshake` — `0 s` for a valid zero handshake; seconds <60 —
    `N s`; otherwise `uptime`; without a handshake — "—" with `title`/sr-only
    "No handshakes yet"; without polling — "No polling";
  - `.row-traffic` — the **`Traffic, MB`** column (EN) / `Трафик, МБ` (RU):
    the unit once in the header, cells contain only the number — `0`, `<0.01`,
    `1.05`, `5000`. The value is decimal MB (`clientMB`, max 2; non-zero <0.01 →
    `<0.01`); there is no KB/KiB/MiB in traffic displays. When `!CountersOK` — "No polling" or
    "No data" (`state.no_data`). In the table the cell occupies 112px (in the tightened
    grid 768–860 — 102px); in the card
    `max-width:112px` applies (for 1 TB the actual width is 112px). The
    `↑ <up> · ↓ <down>` row does not wrap, and is clipped on overflow
    (the summary uses `overflow:hidden; text-overflow:ellipsis`); when `CountersOK`
    a native
    `<details class="traffic-disclosure">` provides a focusable summary with the
    full accessible name and expandable visible Upload/Download values
    (decimal MB). Keyboard open/close and touching the summary use the
    native disclosure; in all layouts the disclosure remains in the row flow:
    in the table it increases the row height, in the card — the card height. Neighboring
    quota data and actions are not overlapped. Direction icons
    are decorative. Example 1 TB:
    `↑ 1000000 · ↓ 1000000` (157px with indicator) is clipped in the 112px summary; when
    expanded both `1000000 MB` are visible. The table row grows in height,
    without overlapping quota/actions; in the card limits and actions shift down.
    There is no page
    horizontal scroll at 861/1024/1440/390;
  - `.row-limits` — direction limits **`↓ X / ↑ Y Mbps`** (the unit `Mbps`
    once per pair); a missing direction — `—` (e.g.
    `↓ — / ↑ 10 Mbps`), "No limit" — only when both directions are unset.
    `.row-quota`: adaptive `used / limit UNIT`, unit once per pair;
    `UNIT` starts from the limit — **GB** ≥1e9,
    **MB** ≥1e6, **KB** ≥1e3, otherwise **B**; no more than 2 digits, the percentage is an integer.
    If a non-zero used rounded to `0`, the unit steps down while
    the limit remains at most four digits; otherwise used is rendered as `<0.01`.
    There is no false zero. The closed native `<details>` shows full values
    in bytes when the summary is activated (mouse, touch, keyboard and AT); there is no
    permanent hint. Examples:
    `2.24 / 1 MB`, `4.2 / 5 GB`, `0 / 5 GB`,
    `1 / 5000 MB`, `<0.01 / 1000000 GB`, `0 / 1 B`, `1 / 1 B`, `99 / 100 B`. The `quota_gb` form
    remains exact (`0.001` for 1 MB). Tone is carried only by `.quota-bar` in
    `<progress>`: normal `--accent`, `.quota-bar-warn` — amber when
    `Warned` (threshold ≥80%), `.quota-bar-err` — red when `AutoDisabled`
    (the value reflects the current percentage and is clamped to 100). At zero usage
    after rollover the red bar outline remains visible without fill:
    progress and its accessible value remain equal to 0, not depicting full
    usage. The percentage text remains normal (`--text`), there is no visible
    flag. Reasons — sr-only "Near the limit" / "Auto-disabled"; the status of an
    auto-disabled row remains "Disabled". Without a quota there is no visible value
    or bar, the reason is sr-only "No quota set". The limit and
    quota rows — one compact 12px scale (`--type-xs`);
  - `.row-delivery` — the actions column **156px** (in the tightened grid 768–860 —
    152px); `.conf` (a link with
    `download`), a QR thumbnail (without JS — navigation to the image), `vpn://` and
    **per-row delete** `.row-delete-form` (POST `/clients/{id}/delete`):
    the `.row-delete` button 24×24 ≥768px / 28×24 in the card (≥24), the `.ic-trash` icon
    (SVG via mask), `aria-label`/`title` "Delete <name>",
    `data-confirm` on the form. Visible `conf`/`vpn` are decorative, accessible
    names include the client name. RX/TX labels are explained by the traffic header
    `title` (`clients.rx_note`), not by a bottom footnote.
  - Data for JS: `data-search/data-name/data-ip/data-enabled/data-online/
    data-peer/data-created/data-handshake/data-rx/tx`; the offline filter requires
    `enabled=1`, `peer=1`, `online=0`. For an unknown handshake — the sentinel
    `-1` (remains last in both directions), for a real 0 s — `0`.
- **One** expandable management section per row — `<details class="row-
  manage disclosure">`, opened by the server when this row's form received errors
  (metadata/limits/quota). Blocks: **Access** (enable/disable + metadata
  form), **Limits** (limits form, quota form, "Restore access" when
  `AutoDisabled`), **Details** (`kv`: created, **`Client IP`** —
  the client IP address from the latest AWG handshake (host of the observed endpoint;
  full endpoint — in `title`), AllowedIPs). Deletion is not part of management:
  it is a separate per-row `.row-delete` button in `.row-delivery`.
  `.manage-body` — **3 columns ≥1440px** (Access / Limits / Details),
  **2 columns at 1024–1439px** (Details — full width), **1 column
  <1024px**. The open body on the fixture — **212.2px / 301.9px / 504.9px** for
  1440/1024/390 (height depends on text and errors; measurements —
  `ui-measurements.md`). Paired fields
  sit side by side in `.manage-fields` (two columns): Download/Upload and
  "Limit, GB"/"Reset period" — including at 390px. Rhythm: block headings
  12px normal-case 600, labels 12px, inputs 32px, textarea `rows=2`,
  buttons 24px, hints 12px (not rendered in the current manage body).
- **Accessible manage names.** The three forms are named `Access`,
  `Rate limit`, `Traffic limit` (`Доступ`, `Ограничение скорости`,
  `Лимит трафика`); their save buttons — `Save access`,
  `Save rate limit`, `Save traffic limit` (`Сохранить доступ`,
  `Сохранить ограничение скорости`, `Сохранить лимит трафика`), the visible text
  remains `Save`/`Сохранить`. The visible label is part of the accessible name,
  the three saves are distinguishable for AT; the visible subheadings
  `Rate limit`/`Traffic limit` are not returning
  (`TestClientsManageSaveAccessibility`).
- **768–860px** — a compact seven-column row with tightened columns
  (`--client-cols: 24px minmax(58px, 1fr) 76px 81px 102px minmax(126px, 1.2fr)
  152px`, gap 3px): the collapsed row is 47px — within the hard target ≤48px,
  effective at all widths ≥768 (user decision: compact rows down to
  768px).
- **≤767px** — a card row: at 390px alice/carol 129.1px, bob 124.1px
  (`.roster-head { display:none }`, `.row-summary` — `24px | 1fr | auto` with
  areas `check identity status / . handshake traffic / . limits limits /
  . actions actions`; `.manage-label` becomes visible again, management — a static
  24px row with a visible label). In cards (measurement at 390px) the top edges of the
  limit and quota text coincide (`0.00px`, previously `-2.50px`); the progress bar
  is preserved. Below 768 only the absence of page horizontal scrolling is
  required (it is absent); card heights are not compared with ≤48px.
- Without a list — `.empty-state` with a leading button "Create client"
  (`data-open-create`); when all rows are hidden by the filter —
  `#clients-no-match` + reset filters.

### 6.3 Server

- **Readiness chips in the header** `.server-chips` (`role="list"`,
  `aria-label` = `server.ready.title`), not the `.server-readiness` /
  `.fact-strip.server-ready` strip: Config (`ConfigOK` → ok "Found" /
  absent "Not created"), Interface (`RuntimeOK` → ok "Available" / unknown "No
  polling"), Export shows only concrete input facts: with `ConfigOK`
  — Endpoint "Set" / "Missing" (link `#endpoint-field` "Set", aria-label
  "Set Endpoint", only when the config is available); without a config —
  "Config missing" without a wrong link.
  This is not a complete check of export capability. Restart
  (`RestartRequired` → degraded "Required" / ok "Not needed", otherwise
  "Unknown"). Chip labels were shortened by the user decision 2026-12-08
  (wording pairs — §4.1). Chips are framed text of a single format (§4.1:
  `2px 8px` for chips too, the `0 2px` deviation is gone; the only frame —
  rule 2 §4.1). A chip is 24px,
  with the export link — 30px; these are desktop/table values within the hard target
  ≤40px (768/800/1024 and wider). At ≤860px chips move below `h1`, at ≤767 — wrap
  2×2: 52px without the link / 58px with the link at 390–767 (measurement 8 December 2026;
  the previous 52–53px / 86px at 390 and 58px at 800/768 — stale fixture);
  responsive heights are not compared with ≤40px. There is no horizontal
  scrolling. Exact heights — `ui-measurements.md`.
- **Basic settings** `#server-basic` (`POST /server/basic` form),
  grouped by fieldsets: "Publication and export" (Endpoint — full
  width `.field-wide`, `listen_port`, DNS) and "Interface" (`address`, `mtu`);
  grid: one column <720px, two ≥720px. The Endpoint field carries a hint
  **only in `title` and the sr-only hint** `hint-basic-endpoint`: the server's public
  address in host or host:port format, used when exporting client
  configs, empty — export disabled; there is no visible `.field-hint` under the input.
  The field wrapper is 52.5px, the input — 32px (1440/1024/390). The setting is saved
  in the store; the restart gate applies only to
  Address/MTU, and restart confirmation is still required to change them.
  **Field hints** — `title` for the pointer plus a
  programmatically linked `aria-describedby` on the `sr-only` hint
  (`hint-basic-<field>`); a field error is added to the same `aria-describedby`
  (`err-basic-<field>`) and `aria-invalid="true"`
  (`TestServerBasicHintsAccessible`). **The restart block is always in the form**:
  a quiet hint "only needed when changing Address or MTU" by default;
  `.is-required` + a callout with the consequence when `RestartRequired` or a
  `restart_ack` error; the checkbox `name="restart_ack" value="1"` is always present
  (works without JS too). JS additionally highlights the `.is-dirty` block when
  Address/MTU is edited — a visual accent, not a replacement for the server-side
  warning.
- **Advanced AWG 3.x** — `<details class="card adv-details"
  id="server-advanced">`, closed by default, **opened by the server on errors
  in its fields**; groups: Junk and padding (`Jc`, `Jmin`, `Jmax`, `S1–S4`,
  `ContentPaddingAddition`), Headers (`H1–H4`), Client CPS strings
  (`I1–I5`), Timing parameters, Flags (`RandomTrailers`, `DisableCookies` —
  `on`/`off` or the option "— not set —"); when `HPKSet` — the hint
  "S1–S4 ≥ 12". Summary — 24px, chevron — CSS, `summary` remains native.
- **HeaderProtectionKey** — a separate **visible** `.hpk-row` section
  `#hpk-section` below Advanced (not inside `<details>`; the order is enforced by
  `TestServerHPKSeparateSection`): `.hpk-head` with the badge "Key set/not set";
  risk-disclosure "Consequences of changing the key" with a warning about reissuing
  all client configs/QR/`vpn://` and a prohibition on entering the key manually;
  the `POST /server/hpk` form with an **always present** visible checkbox
  `input type="checkbox" name="confirm" value="regenerate" required`
  (label `server.hpk.confirm_ack`). `.hpk-row` — two columns, one at ≤767px.
  With JS, submission is intercepted by a confirmation dialog (its button checks
  the checkbox); without JS a regular POST is sent and requires the checkmark.
- **Diagnostics** — `<details class="disclosure card diag-details">` at the bottom:
  the AWG version ("—" when empty) and the masked config `pre.config-pre`
  (`tabindex=0`, `PrivateKey`/`HeaderProtectionKey` = `(hidden)` per
  contract §12.1) or an empty state when `ConfigOK=false`.

### 6.4 Monitoring

- Header: h1 + a "Refresh" link (`.page-actions`): with JS `fetch`, without
  JS a regular `GET /monitoring`. When `RuntimeOK=false` — `.state-note`
  "AWG polling is unavailable: status and traffic are unknown." There is no
  freshness badge in the header anymore — it is inside the top strip.
- **Top strip "Now"** `.mon-strip` (`aria-label` = `monitoring.now`,
  58px at 1024/1440 (within the hard target ≤64px) and at 768/800/860/861
  (measured, not target checks); EN at 1440 — 40px (within the target); 78px
  at 640 RU / 57px EN and 99px at 390 — responsive state, not a target check;
  the previous 60px/80px/101px (and 40px/55px/94.8px) — stale, current
  measurements — `ui-measurements.md` §2.2):
  one flex-wrap row
  `.mon-strip-item`:
  - **Interface** — present → `status-ok` with the name + sub **port only**
    (`55424`); the peer count **is not rendered**. Absent with available
    polling → `status-absent` + reason in sr-only `#mon-iface-cause`; no
    polling → `status-unknown` "No polling" + reason. The runtime warning
    is updated on every successful fragment response; without JS the initial state
    matches the server snapshot. In the Monitoring snapshot `interface.peers`
    remains a diagnostic field and is not shown in the UI.
  - **Online** — `ONLINE` and `1 / 3` (online / total) or "No polling",
    sr-only hint "Fresh handshake ≤ threshold" with the current threshold.
  - **Upload (RX) ↑** and **Download (TX) ↓** — speed **Mbps-only** + the total
    sum (`.mon-strip-total` with sr-only "Total"); when `!CountersOK` —
    "No data". No bps/kbps/Gbps.
  - **Freshness** `.freshness` — "Updated HH:MM:SS" + age (JS) or
    "Data is stale"/"No connection". The live region is **only the label**
    `#mon-freshness-label` (`role="status" aria-live="polite"`); the time
    `#mon-updated` and age `#mon-age` are not live (an identical entry is not
    re-announced).
  - **Counter note** `.mon-strip-note` full width: after a successful
    counter — "Data is stale · Last successful sample: HH:MM:SS" (time —
    `TrafficStats.At`); before the first success — "Counters have not been polled yet".
    `generated_at` — page freshness, not counter
    time; it must not be substituted as "last poll"
    (`TestMonitoringJSStaleWordingTruthful`).
  Separate `.now-panel`/`.now-grid`/`.now-block` no longer exist. At 390px the strip
  occupies 99px — responsive; at 640 — 78px RU / 57px EN and at 768/800 — 58px,
  also not a separate acceptance claim (the previous 101px / 80px / 60px and
  94.8px / 55px — **stale**; exact measurements —
  `ui-measurements.md`).
- **Short history** — the `.card.chart-panel` card: a title + the range
  `Range: DD.MM HH:MM–DD.MM HH:MM` (first–last sample; empty
  history — "—"); the `.chart[role=img]` container with an `aria-label` of the range (or
  the empty-history text). **Without JS** — text only: "The chart is available with
  JavaScript." when history exists, "History will appear after the first measurements"
  without it; the "Peak"/"Latest" summary and the meta "Points: N · interval K s" are
  rendered by the server. **With JS** — SVG: grid and Y-axis labels **in Mbps**
  (Mbps-only "nice max", no bps→Gbps), X-axis — time HH:MM (first/middle/
  last labels), the RX series — solid `--accent`, TX — dashed `--ok`
  (the `.chart-legend` legend is rendered by the server); `svg` — `aria-hidden`,
  redrawn on resize (150 ms debounce). The compact chart height is 180px;
  peak/latest and ticks use the same Mbps precision.
- **Clients** — the `.card.mon-clients-panel` card with
  `.table.mon-table` (`th scope=col`: client, status, last handshake,
  traffic, speed; rows `data-mon-row` + `<template
  id="mon-row-template">` for clients that appeared, `data-mon-empty` — the empty
  table). Statuses convey the same independent facts as Clients (§6.2):
  Enabled/disabled is preserved under any runtime, unknown runtime is not
  displayed as offline, and confirmed online is visible even for a disabled
  record. For an enabled record, peer-missing keeps priority;
  server render and polling use the same online/offline label;
  the static peer badge —
  `clients.status.peer_missing_short` (`no peer`); JS redrawing
  preserves the same state and short label;
  `0 s` — a valid
  handshake; when `!CountersOK`, traffic/speed — "No data"; traffic —
  `bytes` (MB/GB adaptive, max 2), speed — `speed` (Mbps-only); the ↑/↓ arrows —
  `aria-hidden`, with sr-only Upload/Download next to them. The container
  `.table-wrap.mon-table-wrap` — `role="region" tabindex="0" aria-label`
  ("Clients"): a keyboard-scrollable region with a visible focus outline
  (`.mon-table-wrap:focus-visible`) where the table exceeds the width.
  The row is 47px ≥640px. **≤639px** the table becomes cards
  (alice/bob 244.3px, carol 189.3px at 390px): `thead` is hidden, the cell —
  "label: value" via `td::before { content: attr(data-label) }`, the client cell
  is the card header; `.client-ip` in the card — `var(--text)` on
  `--surface-2` (**15.89:1 light / 11.2:1 dark**; desktop 4.76:1 unchanged);
  there is no horizontal scrolling (the `.table-wrap` of wide tables is not
  clipped).
- **Polling** (`monitoring.js`): `GET /monitoring/fragment` returns an HTML fragment
  (`text/html; charset=utf-8`, `Cache-Control: no-store`); the cadence is
  `clamp(HistoryInterval, 5…15)` s, no more than two simultaneously active
  requests, `cache: no-store`. A request that does not complete within 45 s receives
  an `AbortController` signal if the API is available; without it the native
  `XMLHttpRequest` with a physical `abort()` is used. The slot is released after the
  transport completes, so physical pending requests do not exceed two. A response
  after the deadline is not applied. An older `generated_at` cannot replace the displayed one;
  with the same second timestamp only a request started later than the
  already accepted one is allowed. The start order alone does not determine freshness. Manual
  refresh uses the same bounded pool and is ignored if both
  slots are busy. The 45 s deadline is three maximum polling intervals: it
  allows reasonably slow responses while bounding the wait on a hang; successful
  responses before the deadline are not discarded by duration;
  on failure **only freshness changes** — past values remain in place,
  zeros are never substituted; a successful HTML response updates the visibility of the runtime warning;
  replacement of live sections preserves focus, page scroll and table scroll;
  without JS the server render remains the page's initial content. All server text
  comes from the HTML fragment parsed via `DOMParser`; `innerHTML` is not
  used (`TestMonitoringJSNoInnerHTML`).

### 6.5 Settings

A flat `.settings-page` without `.card`: `.settings-section` sections are separated by
hairlines; `.settings-row` — two columns ≥1024px (account +
appearance) and one below; monitoring/backup/restore/about go `.settings-span`
full width. Account/password fields — 3 columns ≥1280px, 2 at 1024–1279px,
1 below; monitoring — 2/1 (≥1024/<1024). Inputs 32px (file 34px), buttons and
segments 24px; restore — full-width `.danger-zone`, versions — inline `.kv`.
The order account → appearance → monitoring → backup → restore → versions and all
forms/fields/ids/ARIA are preserved.

**Rhythm and hierarchy.** `.section-title` — 12px, normal-case, 600 (not uppercase);
`.group-legend` — 12px uppercase, letter-spacing 0.05em, margin 11px 0 5px;
`.field-label` — 12px (the single `--type-xs` scale; values before
type-scale normalization — stale, see [`ui-measurements.md`](ui-measurements.md)
§2.3). Vertical gaps: title→label 10px, label→input 4px,
input→hint 4px, hint→legend 9px, legend→label 5px. There is no separate legend
`ONLINE STATUS`: the threshold is the `Online threshold` field (`.field-label`) outside the
fieldset; the only group legend in monitoring is `DATA RETENTION`. Uppercase
remains only for the group legend and the versions' `.kv dt`. Document height —
998/1083/1667px at 1440/1024/390, no horizontal scrolling (exact measurements
— [`ui-measurements.md`](ui-measurements.md) §2.3).

1. **Account and security** — the current user (a `kv` label,
   "—" when empty) + the password change form (`POST /settings/password`; fields
   `current_password`/`new_password`/`confirm_password`, matching `autocomplete`).
2. **Appearance and language** — the segmented theme switcher
   (`.segmented`, buttons `name="theme" value="light|dark|system"` with
   `aria-pressed`; with JS — immediate cookie + `data-theme` + fetch
   `POST /settings/theme`, without JS — a regular POST) and language selection
   (`POST /settings/lang`).
3. **Monitoring and retention** — `POST /settings/monitoring`: the
   `Online threshold` field (sec), history retention and max points, event retention
   and max records; units — to the right of the field (`.input-unit-tag`), ranges
   — in `.field-hint`. The threshold hint includes the boundary value: "A client
   counts as online when the last handshake age is within the threshold
   (≤)." (EN: "A client counts as online when the last handshake age is within
   the threshold (≤)."), i.e. online when `HandshakeAgo <= Threshold`.
   Note: "Old data is removed automatically; clients and their access
   remain intact."
4. **Backup** — the download link (`GET /settings/backup`) +
   a hint about contents/secrecy.
5. **Restore** — `.danger-zone` (the screen's only bounded dangerous
   surface): the consequence reads as a heading ("Replaces clients, settings and the
   account; ends all sessions"), a `multipart` form
   (`file` `accept=".zip"` + an **always present** checkbox
   `name="confirm" value="restore"`), details in small text, a
   `.btn-destructive` button.
6. **Versions** — `kv`: panel and AWG versions; empty —
   `.status.status-no-data` "No data" + reason (`.field-hint`).

### 6.6 Auth / Setup / Error

- Shared `body.is-minimal`: no sidebar, a `.auth` column (max 420px),
  a centered brand (`.brand-center`), an `.auth-card.panel` card.
- **Login:** h1 + lede; with restore markers — static callouts
  (`Restored` — info, `ApplyFailed` — warning); fields `username`
  (`autocomplete="username"`, `autofocus`) and `password`; in the footer — a hint about
  `/setup` while bootstrap is not complete.
- **Setup:** fields `token` (`.code-line` with the command
  `docker exec amnezia-ui /opt/amnezia/bin/awg-panel bootstrap-token`),
  `username`, `password`, `confirm`; passwords are not echoed.
- **Error (404/500):** `.error-code` (number, `aria-hidden`), text by status
  from i18n, a "Back to the panel" button to `/dashboard`; there are no 500 details.

## 7. Progressive disclosure and the no-JS contract

**Works without JS (native HTML):**

- all navigation and logout; all `method="post"` forms and their required fields;
- export — regular `GET` links (`.conf`, QR image, `vpn://`, ZIP):
  without JS they lead directly to the response;
- all disclosures — native `<details>`: client creation, row management,
  bulk delete, Advanced, diagnostics, "System details";
- `flash` rendering (closing with the cross — a JS enhancement); the `system` theme via
  `prefers-color-scheme`; the Monitoring page — a server snapshot with
  freshness, "Now", history summary and table; "Refresh" — a regular GET;
- gates: the bulk-delete danger disclosure (summary + button),
  per-row delete with `data-confirm`, the `restart_ack` checkbox,
  `confirm=regenerate`, `confirm=restore`;
- without JS deletion is available (the button submits the form), but there is no interactive
  confirmation: the consequence text is set in `data-confirm` and shown by
  `window.confirm` only with JS.

**Enhancements with JS (not the only path):**

- instant theme without a reload and flash closing (`panel.js`); Dashboard HTMX polling;
  search/filter/sorting/counters/indeterminate/bulk button blocking,
  per-row delete and `window.confirm` (`clients.js`); readable export
  errors, the QR dialog, the `vpn://` dialog with copying (clipboard + `execCommand`
  fallback for HTTP outside a secure context); the HPK confirmation dialog and dirty
  Address/MTU highlighting (`server.js`); polling and the SVG chart + freshness age
  (`monitoring.js`).

**Required-field rules:** any field required for a server mutation is present in the HTML
**regardless of JS** — `restart_ack` (a checkbox in the Basic form always),
`confirm=regenerate` (a checkbox in the HPK form always),
`confirm=restore` (a checkbox in the restore form always), `name="action"
value="…"` (bulk form buttons), the required create `name`. JS does not add
or remove required fields — it only wraps them in UX.

**`<details>` rules:** a disclosure is always a native element (keyboard and
no JS); the server opens it based on data (create — on error/an empty list,
Advanced — on errors in its fields, row management — on an error in that row's
form); `summary` is styled as a button/chevron but remains
`summary`.

**Known limitation of the JS enhancement:** without JS there is no status filter at all.
With JS, when `RuntimeOK=false`, the online/offline options are disabled both by the server
(`disabled`) and by a guard in `clients.js`; therefore the filter does not pass unknown
rows off as "offline". The status column remains truthful ("No polling").

## 8. Data presentation

- **`TrafficStats.At`** — the time of the last **successful** counter poll
  (`traffic.Rates().At`): zero — no poll yet (`state.no_data`);
  non-zero with `CountersOK=false` — a stale snapshot (`state.stale`; the time —
  in `title`, past values are not rendered). It feeds the time-only `HH:MM` in the
  Dashboard status strip (full `HH:MM:SS` — in `title`) and the stale `title`
  "Last successful sample: …"; there is no visible stale-note or "Data as of …"
  label. In Monitoring `At` is substituted directly into the note:
  "Data is stale · Last successful sample: HH:MM:SS"; `GeneratedAt` —
  only the freshness of the current response and is not substituted for counter time.
- **`ClientCounts.Online` / `ClientCounts.RuntimeOK`** — online counts fresh
  handshakes via `clients.List` (not the store); Dashboard shows
  `ONLINE online / total` (e.g. `1 / 3`), and keeps the full total/enabled pair
  in `title` (`dash.clients_total_enabled`).
  `RuntimeOK=false` → `monitoring.no_poll` "No polling", never "0".
  `Active` (enabled in the store) remains a separate fact; online counts
  only fresh handshakes.
- **Speeds — Mbps-only, max 2 digits.** `speed` shows `0 Mbps`,
  `<0.01 Mbps`, `1.2 Mbps`, `1240 Mbps`; non-zero <0.01 Mbps → `<0.01 Mbps`,
  never a false `0`; there are no bps/kbps/Gbps units in the UI — neither in the strip,
  nor in the table, nor on chart ticks/peak/last.
- **Global rule for displayed quantities.** No more than **2 decimals**;
  speeds — Mbps-only by the rule above; volumes — **MB/GB adaptive** (`bytes`,
  max 2): `0 MB` only for zero, `<0.01 MB` for a non-zero <0.01 MB, then
  `1.05 MB`, `950 MB`, `5 GB`; there is no KB/KiB/MiB in traffic displays (quota `B`
  for sub-KB — separately); percentages, ports and uptime — integers; IPs, versions and
  timestamps are not rounded. Editable form values remain exact:
  `quota_gb` for 1 MB — `0.001`, not a 2-digit limitation. The client
  traffic column is a separate MB column (`Traffic, MB`/`Трафик, МБ`), the unit
  only in the header.
- **Handshake 0 s** — a valid fact (`HandshakeOK=true`,
  `LastHandshake=0`), not missing data; the sorting sentinel `-1`
  remains only for an unknown handshake.
- **Endpoint (P0 linkage):** `ServerState.Endpoint` — the effective public
  endpoint: the store setting `server.endpoint`, otherwise the process's
  `SERVER_ENDPOINT`; empty → "Not configured" + action. In the UI it is in the Dashboard
  "System details" (when set — with an "Edit" link to
  `/server#endpoint-field`); the status strip shows interface, online,
  rates and time. `ClientRow.Endpoint` is a separate fact: the observed client
  address, in the UI — `Client IP` (host from the latest AWG handshake) in the
  row management "Details". Pinned by
  `TestDashboardEndpointEffectiveValue`.
- No **new domain facts** appear: the screens only visualize
  what probe/store/traffic tick already produce. Presentation fields (`At`,
  `Online`, `RuntimeOK`, the refined `Endpoint`) carry existing facts into the
  markup. Routes and backend behavior do not change (§1).

## 9. Accessibility contract

- **Landmarks:** `aside.app-sidebar` with `nav aria-label` ("Main
  navigation"/«Основная навигация»), `main#main`; each page — exactly one
  `h1` (on section pages — in `.page-head`, on auth/error — in
  `.auth-head`), sections — `section`/`card` with `aria-labelledby` on their `h2`,
  inside — `h3` (management blocks, strips, events, history, clients).
- **Skip link** first in the tree → `#main` (`tabindex="-1"`); focus
  `:focus-visible` — a 2px `--accent` outline, on the primary/active segment —
  a light outline with an accent ring.
- **Touch targets:** the minimum hit area is **24×24px** (WCAG 2.2 AA):
  `.btn-sm`, the `.row-check` label, `.bulk-check`, `.bulk-danger > summary`,
  `.qr-thumb`, `.row-delivery .btn` (conf/vpn), `.row-delete`,
  `.flash-close`, `.ack-row`, `.hpk-risk > summary`, `.adv-summary`, the link
  inside `.server-chip`. Native checkboxes remain 13–14px and sit inside the
  24px label; `.row-delivery .btn` in card mode — 38×24 / 32×24 (conf/vpn),
  `.row-delete` — 28×24 (≥24). This is measured in Chromium (`ui-measurements.md`), not
  assumed from CSS.
- **Forms:** a field is a control inside `label.field` with a visible
  label (`.field-label`); gating checkboxes — inside a visible `label.ack-row`;
  a field error — `aria-invalid="true"` + `aria-describedby` →
  `.field-error` with a unique id; a form error — `.form-error[role=alert]` above
  the form; `.input[aria-invalid]` gets a red border. Server Basic fields
  carry a programmatically linked `sr-only` hint (`hint-basic-*`) in the same
  `aria-describedby`; `title` remains the pointer hint.
- **Statuses:** `.status` = dot + **text**; the dot is decorative
  (`::before`, background), the meaning is carried by text — color is not the only
  channel; badges are text too.
- **Contrast and color roles:** semantic text is always `--text` (`.status`,
  badges, `.field-error`, `.event-sev`, `flash-error` text, destructive
  buttons); semantic color is carried by the dot, border or background tint
  (`.status-*::before`, badge and `.danger-zone` borders, callout/flash
  `color-mix` backgrounds), not by text. Links — `--accent-text` (in the dark theme —
  `--accent-hover`), the fill of the primary button and pressed segment —
  `--accent-fill`; the button in `.danger-zone` — outlined (transparent background,
  `--err` border, `--text` text); a disabled button has a visible
  state (`.btn:disabled` — 0.55 opacity, `cursor: not-allowed`).
  Field errors and event severity labels — text + a decorative dot.
  Compact labels on `--bg`/`--surface-2` are switched to `--text` to
  keep ≥4.5:1; the minimum contrast without brand-mark — 4.76 (light) and 5.41
  (dark) at 1440px. Quota text remains `--text` (16.54:1 on `--bg` in the
  fixture), quota tone is carried only by `.quota-bar`. Palette/hex unchanged.
- **Flash:** `role=status` (for `error` — `role=alert`), `error` text —
  `--text`; closing — a button with `aria-label`, hidden in `<noscript>`
  (`base.html`): without JS its action is unavailable.
- **Dialogs:** a native `<dialog class="modal">` with `aria-labelledby` and
  `showModal`; closing — `form method=dialog`; when `<dialog>` is not supported,
  links lead to the response directly (fallback §7). **HPK** — a visible
  required checkbox `confirm=regenerate` (server gate) plus a JS confirmation
  dialog (`server.js`) whose button checks the checkbox before submission.
- **Chart:** the `role=img` container + `aria-label` with the range; `svg`
  `aria-hidden`; the text summary (Peak/Latest, range, "Points: N")
  duplicates the chart's meaning in text. Traffic totals in `.mon-strip-total` are not
  `aria-hidden`, with sr-only "Total" next to them.
- **Tables and roster:** Monitoring — a native table `th scope="col"` +
  `.mon-table-wrap` as `role="region" tabindex="0"` with `aria-label` and a visible
  focus outline; at ≤639px cards preserve labels (`data-label`), no scrolling.
  Clients — an ARIA table `role="table"` (7 `columnheader`/7 `cell` per row),
  `aria-owns` binds the expandable management block (a child of the
  `role="row"` row) to the actions cell; accessible names of the row checkbox, quota,
  QR, per-row delete and management summary include the client name. The row
  delete form lives inside `.row-delivery` and outside the bulk form, so
  forms are not nested.
  The ↑/↓ arrows — `aria-hidden` next to sr-only Upload/Download; the selected
  counter — `aria-live="polite"`; "Select visible" is limited to visible
  rows.
- **Motion:** `prefers-reduced-motion: reduce` zeroes transition/animation.
- **Responsiveness:** navigation labels are visually hidden but remain in the
  accessibility tree; wide tables — scrolling in `.table-wrap`, the Clients roster card
  mode at ≤767px (only the absence of page horizontal
  scrolling is required) and mobile Monitoring cards at ≤639px — without
  horizontal scrolling.

## 10. Verification

- **Fresh automated check:** the independent tester reported PASS for
  `go test -race -count=1 ./...`, `go vet ./...`, `go build ./...`,
  `node --check` and `node --test` on the corrected dirty worktree. Key Go
  presentation checks:
  - `internal/web/web_test.go` — markup assertions: `TestShellStructure`
    (shell composition, navigation order, exactly one `aria-current`,
    minimal-shell), `TestSharedStateVocabulary` (`state.*` keys in both
    catalogs + `.status-*` dots in CSS), `TestDashboardTrafficTruthfulness`
    (fresh/stale/never-polled/clients-no-poll without false zeros),
    `TestDashboardDirectionFrame`, `TestDashboardEventsNotDuplicated`,
    `TestDashboardStatusStripCompact` (interface/online/rates/time only),
    `TestDashboardStatusStripNotFactBand` (compact strip instead of a band),
    `TestDashboardMetricsStructure` (variant A: strip → header with the disk →
    three cards CPU/RAM/Network → events; dense 50 + coarse 25 per series,
    RU/EN, fragment, no new tab stops),
    `TestDashboardMetricsStates` (measured zero ≠ missing, unavailable
    CPU/RAM/Disk, network stale/unpolled/baseline, no history),
    `TestCoarseBuckets` (pairwise averaging: available+available,
    available+missing, missing+missing, odd tail),
    `TestDashboardHistoryTitlesHonest` (per-card sample count and LastAt,
    network stored-samples key, no total snapshot count, no raw
    `5m0s`/nominal window claim, RU/EN),
    `TestDashboardMetricsLongValuesRemainInRenderedText`,
    `TestPanelCSSDashboardMetrics` (3/2/1 columns, 28px chart, 3px base /
    6px cap / 2px gap, container-query coarse <248px, 1px zero bar,
    40×6 disk meter, ≥12px, wrapping without ellipsis),
    `TestHumanSpeedMbpsOnly` / `TestMonitoringSpeedFormattingMbps`
    (Mbps-only max-2 and `<0.01 Mbps`), `TestClientMB` (unitless MB cells),
    `TestClientsPeerMissingShortLabels` (short `нет peer`/`no peer`),
    `TestClientsTrafficDisclosure` (1 TB → visually expandable full
    values, the compact row does not widen the cell),
    `TestClientsQuotaTone` (bar tone normal/warn/err, no flag, sr-only
    reason), `TestQuotaPairDisplay` (adaptive unit/step-down/no false zero),
    `TestDisplayQuantitiesMaxTwoDecimals` (max-2), `TestSettingsCompactLayout`
    (flat sections/columns/order), `TestServerReadinessStates`
    (including the prohibition of "down" when no-poll),
    `TestServerHPKSeparateSection` (section order),
    `TestServerBasicHintsAccessible` (aria-describedby on Basic fields),
    `TestClientsMutationFormsArePost` / `TestServerMutationFormsArePost`
    (all mutations are POST), `TestClientsPageStates` (per-row delete form outside
    bulk, no dangerous management zone), `TestClientsRosterAccessibility`
    (role=table/rows/cells, aria-owns, names), `TestZeroSecondHandshake`
    (0 s ≠ absence), `TestMonitoringJSStaleWordingTruthful`
    (do not substitute `generated_at` as the counter time),
    `TestMonitoringTotalsExposed`, `TestPaletteHexes` (exact hex +
    `prefers-color-scheme`), `TestPanelCSSResponsiveNavAndCards`,
    `TestPanelCSSClientsRoster` (24px targets, ≤767px cards, compact row
    from 768px, contrast),
    `TestPanelCSSServerSettings` (CSS structure), `TestPanelCSSFramedTextFormat`
    (single frame format around text + the measured chip deviation, §4.1),
    `TestMonitoringJSNoInnerHTML`
    / `TestClientsJSNoInnerHTML` (no `innerHTML`), `TestAccessibilityFixes`
    (freshness live-region, table region, HPK gate), `TestTemplateKeysExist`
    (literal `{{t}}` keys only, catalog parity);
  - `internal/i18n/i18n_test.go` — `TestKeyParity` (RU ↔ EN keys),
    fallback and language normalization;
  - `internal/panel` — data facts and HTTP: `dashboard_facts_test.go`
    (effective endpoint, enabled ≠ online, `Traffic.At`), route tests,
    303/flash, form errors.
- **JavaScript:** production code remains vanilla JS without a framework. A separate
  Node regression harness `tests/clients-regression.test.cjs` executes the
  real `clients.js` in a minimal DOM mock and checks sorting, filtering,
  selection and markup/options/localization; this is not a browser and not a live E2E.
- **Historical browser checks:** results of an earlier state,
  including Dashboard polling/error recovery, Server missing-endpoint, EN
  render/layout and a11y-reviewer observations, are described in
  [`ui-measurements.md`](ui-measurements.md) with their historical SHAs and
  limitations. They are not an independent check of the current candidate.
  Current RU synthetic-fixture screenshots cover five screens ×
  1440/390; zero page overflow, images, Monitoring fragment responses
  and the synthetic PNG QR response for rendering Clients
  thumbnails were checked locally. This is implementation-local visual verification, not live AWG/E2E,
  production authentication or QR scanning, and not a full WCAG/screen-reader assessment.
  EN screenshots, other browsers and actual zoom were not checked.
- **Limits of automated tests:** Go/Node tests and the browser fixture do not
  prove live polling in production, operation with real AWG data,
  physical touch behavior or full WCAG compliance.
- **What Go/Node tests do not prove:** actual rendering at breakpoints,
  JS behavior in a real browser (polling, dialogs, chart, clipboard), real
  keyboard/focus experience and screen-reader operation, visual hierarchy and
  contrast — that is covered only by browser verification (and independent
  verification, if one is assigned).

## 11. Change boundaries and ownership

- **Monitoring routes:** the read-only `GET /monitoring/fragment` serves UI
  polling and is protected by auth in the same way as `/monitoring`. New routes and HTTP fields
  outside these contracts are not added. Dependencies are not added (JS — vanilla,
  HTMX vendored; CSS — our own), nor are palette/fonts/themes; i18n parity
  is preserved (keys — in BOTH catalogs, only literal `{{t}}`).
- Documents are a separate zone from code: an edit to `docs/*` only must not be
  accompanied by changes to templates/CSS/JS/tests, and vice versa.
- UI packages must preserve the functional contracts of
  `templates-contract.md` (routes, field names, error echo, flash,
  auth/sessions, export): this document describes **how** it is rendered,
  but does not change **what** is rendered and processed.
- README is the showcase: statements must match the candidate and actual
  captures. Documentation updates may change README and `docs/assets` without
  changing the application's functional contract.