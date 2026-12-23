# UI presentation contract

This is the active user-facing interaction and layout contract. The [functional contract](templates-contract.md) owns routes, fields, validation, sessions and domain behavior. [Verification](ui-measurements.md) records evidence; screenshots and measurements must identify their source revision. The earlier detailed design iterations are preserved in [Git at 8d79d5b](https://github.com/bashrusakh/amnezia-ui/blob/8d79d5b06a77da10f0459056b59e0b3ac9b48bab/docs/ui-presentation-contract.md), not active layout requirements.

## 1. Scope and authority

Keep the existing Go templates, local CSS, vanilla JS and vendored HTMX. Use native HTML forms and disclosures. Do not introduce frameworks, a second design system or new dependencies to rearrange controls. Palette, typography and geometry come from the shared token block in `panel.css` (§4); component-level requirements are in [ui-component-rules.md](ui-component-rules.md).

## 2. Product model and principles

- A calm, compact operations console: one purpose per page, clear state, then relevant actions.
- One primary action per page or independent form; frequent actions immediately available, rare actions disclosed, destructive actions separated from delivery and ordinary edits.
- One explicit confirmation for destructive actions with JS. Without JS, use a disclosure with a named action and visible consequence, or a required server-side acknowledgement. Keep server gates even when JS enhances them.
- Use concise wording about what an action does. Never remove critical consequences just to fit a height target. Avoid repeated labels, nested frames, and empty decoration.
- Preserve focus, input and context when possible. A direct link from a detected problem should lead to its management action.
- Compactness must not defeat readability or touch interaction.

### Tone and wording

Describe each entity, state or action by what it is or does, in both languages. Do not define it by negation ("Client IP is not the public address"). Say "Client IP — the client address from the latest AWG handshake". Negation is appropriate only for actual negative facts: validation errors, unavailable/disabled states, missing data or destructive consequences. Explain Endpoint changes positively: new exports use the new address, downloaded files remain snapshots and current sessions continue. Keep language-specific accessible names understandable; use the visible label as part of the accessible name.

## 3. Shell, navigation and responsiveness

| Width | Navigation and layout |
|---|---|
| ≥1024 px | 240 px desktop sidebar, names visible; Settings and account actions below the primary sections |
| 640–1023 px | 72 px compact icon rail with accessible names |
| 520–639 px | Top brand/account row and five labeled tabs |
| ≤519 px | Same tabs, icons above readable labels; labels may wrap rather than disappear |
| ≤379 px | Account name may shorten; content may grow vertically |

Order: Dashboard, Clients, Server, Monitoring, Settings. Keep the active state and `aria-current="page"`. Auth/error pages have no sidebar. The content container remains at most 1240 px (auth 420 px). In the authenticated shell the content column is left-aligned, not centered as a whole page. The page heading appears once: one h1 per page, never repeated in the shell or in a card. Avoid page horizontal scrolling; compact Clients rows at ≥768 px, mobile cards below; Monitoring cards at ≤639 px. Responsive heights may grow. The hard targets for collapsed desktop/table layouts are normative:

| Element | Target | Width |
|---|---:|---|
| Server readiness | ≤40 px | ≥768 px, one row |
| Dashboard status strip | ≤64 px | 1024 and 1440 px |
| Monitoring status strip | ≤64 px | 1024 and 1440 px |
| Clients table row | ≤48 px | ≥768 px |

Below 768 px, wrapped chips/cards are exempt from these height targets; no page horizontal overflow. Server Basic keeps the two-field grid only in the 720–767 px band; at ≥768 px each field is one row with a ~220 px label column and a field column capped at 360 px; below 768 px the label sits above its field. HPK is one column below 768 px. Settings has two top sections at ≥1024 px; password fields use three columns at ≥1280, two at 1024–1279 and one below. Measurements are evidence, not new requirements: see [ui-measurements.md](ui-measurements.md).

The Clients row target applies to an ordinary row. A row with an exceptional status (quota warning or autodisabled client) may exceed 48 px when the visible warning reason and progress bar justify the height, as long as the warning stays readable and prominent; ordinary rows remain ≤48 px.

## 4. Tokens and primitives

Use the shared token block in `panel.css` for color, type and geometry; page CSS consumes it through the existing class vocabulary. Component-level rules are in [ui-component-rules.md](ui-component-rules.md). Preserve the light, dark and system themes; the system theme follows `prefers-color-scheme`, and the dark token block is isolated so the whole dark theme can be rolled back with one change. Use existing primary, secondary, ghost and destructive buttons, native inputs, segmented controls, status dots with text, field errors and dialogs. No new visual token family for a single page.

Text scale: 24 / 16 / 14 / 13 px (the former 12 px and 20 px steps are replaced). Page title 24, section heading 16, body and controls 14, secondary text, table headers and metadata 13. Geometry: controls 24 / 32 / 40 px (compact / default / large), icons 16 px, control radius 10 px, spacing 4 / 8 / 12 / 16 / 24 px, table row 44 px. The ordinary Clients row keeps its ≤48 px cap (§3); an exceptional row may grow for a visible warning.

| Token | Light | Dark |
|---|---|---|
| Background | `#edf2f8` | `#0b1020` |
| Surface | `#ffffff` | `#111a2c` |
| Surface 2 | `#f3f6fb` | `#18243a` |
| Border | `#d5dfeb` | `#2c3d58` |
| Text | `#111827` | `#e6ecf5` |
| Secondary | `#566479` | `#9fb0c8` |
| Accent | `#2563eb` | `#60a5fa` |

Semantic text and soft-background pairs for ok, warn, error and neutral follow the approved mockup and keep at least 4.5:1 contrast for normal text in both themes. Inter carries text and numbers; JetBrains Mono is reserved for identifiers and diagnostics (IP, ID, `vpn://` link, keys, config, version, `dd` facts). Numbers (traffic, speed, quota, percentages, time) use Inter with `font-variant-numeric: tabular-nums`; a numeric `dd` value is a number, not an identifier. Secondary values use the secondary text token.

### 4.1 Framing around text

Preserve the two user-approved framed-text formats:

| Element | Format |
|---|---|
| Status pill (.server-chip, .badge) | 1 px border, 999 px radius, 2 px × 8 px padding, minimum 24 px, 13 px text |
| Callout, flash, field/form error, empty state | 1 px semantic border, 3 px accent stripe, small radius token, 7 px × 10 px padding |

The pill format stays with its existing owners: `.server-chip` and `.badge` (including the HPK status). The framed-message format stays with callout/flash, empty state and field/form errors. A client status (D7) is a dot with text in §6.2 and is not a framed pill. A framed text element has one enclosing frame. Remove the external container border when it would surround an already framed message; keep surfaces, padding and section separators. Do not change the palette, pill padding or semantics to force a numeric height. The Dashboard disk row is not a framed pill.

## 5. State vocabulary and truthfulness

| State | Meaning |
|---|---|
| ok | Confirmed normal/online/available |
| degraded | Confirmed problem, e.g. missing peer or required restart |
| unknown | Poll unavailable; not offline |
| absent | Checked and absent |
| stale | Last good snapshot retained; current data unavailable or expired |
| partial | Incomplete observation |
| unconfigured | Required configuration absent |
| offline | Confirmed enabled peer with old handshake |
| disabled | Saved disabled state |
| no-data | No usable sample |

Keep a visible text label; color alone is insufficient. Saved enabled/disabled and observed runtime state are independent. If runtime is unavailable, do not report offline or zero online. A missing peer has priority over offline/online for enabled records. A valid zero-second handshake renders `0 s`. Unknown values display a reason; no false zeros. A configured quota uses a progress bar capped at 100%, while the real percentage may exceed 100. Unconfigured quota has no bar. Warning and auto-disable reasons must remain accessible. 

## 6. Screen contracts

### 6.1 Dashboard

- Status strip: interface, online/total, rates and counter time; unknown runtime displays No polling. Online count links to Clients with the online filter when runtime is known and JS is enabled; without JS it is plain count text, not a link promising a filter.
- Keep the user-selected metrics composition: compact disk row, CPU/RAM/Network cards, sparklines and the event list. Warnings and errors have distinct text labels and visible emphasis. Port/endpoint and system facts remain in System details; endpoint has a direct edit link.
- Metrics layout is three columns at ≥1000 px, two at 640–999 px (Network spans both), one below 640 px. Charts are 28 px high; 50 bars at full density (3 px base, 2 px gap, 6 px cap), switching to 25 pairwise-averaged bars at the 248 px container breakpoint. Missing samples are invisible, measured zero is a visible 1 px bar. CPU and network RX use accent, RAM and network TX use ok; network directions share a peak and are distinguished by arrows as well as color. Disk is an unframed, labeled 40×6 progress meter with no meter or totals when unavailable. Keep `TestPanelCSSDashboardMetrics`-family and `coarseBuckets` checks as implementation-level guards.
- The initial fragment works without JS. HTMX polls `/dashboard/status` every 10 s; preserve focus and open disclosures. Reject redirects, missing responses and unsuccessful swaps, preserve the last good fragment and show stale state.
- Do not add a separate traffic card.

### 6.2 Clients

- The roster toolbar is one line at desktop widths: Create (primary), ZIP export (ghost), search, status, sorting, then the result counter on the right. Create, ZIP and the other roster actions are not repeated in the page header. Search and filters may wrap; filter and sort may share a mobile row.
- Create is a native `<dialog>` opened by JS. Without JS the same form stays in the page flow at the `#create` anchor. The dialog or in-flow form opens on an empty list and on errors, echoes entered values and keeps field errors attached to their fields. Dialog actions sit under the fields on the left: Create, then Cancel; Escape closes the dialog.
- Keep all existing sort criteria and visible-only selection. Default sort is newest creation with JS. Offline requires enabled, present peer and known offline. Runtime unavailable disables online/offline choices. Filtering clears hidden selections.
- A permanent bulk-action row sits under the toolbar: Select visible · Selected: N · Delete selected. That named row is the minimal set; the existing bulk enable and disable actions remain available beside it. The row stays visible without a selection and its actions are disabled while nothing is selected. The selected count is `aria-live="polite"`. Bulk delete confirms the operation and never deletes hidden selections; no-JS forms remain usable.
- The ≥768 px roster is a seven-column ARIA table in this order: selection → Client → Actions → Status → Handshake → Traffic → Quota. The Client cell has the name link and the IP below it in mono; row actions (QR, `.conf`, `vpn://` link, ⋯) sit immediately after the name in the Actions column, left-aligned, not at the right edge of the row. Handshake is not hidden: below 1360 px it moves as a secondary line into the status cell, and at 1280 px the roster has no horizontal scrolling. Traffic shows ↑/↓ per §8 and keeps the full value in `aria-label`/`title`. Quota is a meter with used/limit; a warning and the auto-disable reason stay visible. Exceptional rows (quota warning, autodisabled) may grow beyond the ordinary row height.
- Management opens as a right-side `<aside>` panel with sections Access, Speed and quota, Details and Danger zone. It is opened by the client name, by a click on the row and by ⋯ → Manage…, and the `#manage-ID` link opens the same panel; hash, filters and back/forward keep their behavior below. Its trigger keeps a visible label on mobile and wide desktops and an accessible name plus tooltip on compact layouts; `aria-owns` links the panel to the row actions. The panel opens on errors; without JS it is reached by `:target` at `#manage-ID`. With JS the selected row is highlighted, Escape and click-outside close the panel, focus moves into the panel on open and is restored on close. The panel's right edge aligns with the content column, not the viewport edge on ultra-wide screens. Speed limits are not a separate column: a set limit appears only as a secondary line in the quota cell, and all limit and quota editing lives in the panel (D6).
- The ⋯ menu is a native `<details>` menu that works without JS: Manage…, Disable/Enable, a separator, then Delete… (danger). JS adds closing on Escape and click-outside and moves focus to the first item.
- Delete is a native `<dialog>` naming the client and the consequence; without JS it is a disclosure with the same visible consequence and a named submit button (no `window.confirm`), and the server-side POST remains the gate (§7). Its actions sit under the fields on the left: the named confirm button, then Cancel; Escape closes it. No trash action sits next to routine configuration exports.
- Status is a dot plus text, never a colored pill; saved and runtime state stay distinct and the text carries the meaning so color is not the only signal.
- `/clients?status=online` initializes the online filter only with known runtime. An anchored client management link opens the requested row and clears filters only if that row would otherwise be hidden. A change of hash closes the previous hash-target disclosure without closing independently opened rows. Clearing/changing the online filter removes its query parameter; selecting online adds it without adding a history entry. Back/Forward restores changes in the URL's online filter before opening the hash target; hash-only navigation retains unrelated local filters. Accept both cases of hexadecimal client IDs and look up the exact ID.
- Mobile cards below 768 px keep the contract structure (labels, statuses, actions) and use the same tokens. Rows may expand in flow. Native traffic and quota disclosures keep full values accessible without covering neighboring cells; delivery and delete controls target 44×44 px.
- CONF/ZIP links validate response type and attachment with JS. QR/VPN dialogs preserve native link fallback; invalid or redirected responses never become exported files or clipboard text. Session expiry goes to Login; close/reopen invalidates obsolete requests.

**Unsaved neighbour.** With JS, submitting any POST form on the Clients page while another form on the page has unsaved changes asks for one confirmation (localized `clients.unsaved_neighbor`). Cancelling does not submit and leaves the form usable; confirming submits, and a reload loses the other form's edits. The baseline is the rendered state at load: file, checkbox, radio, submit, button and hidden fields, disabled fields and unnamed fields do not count; controls inserted after load have no baseline and are never dirty. Without JS the ordinary reload behavior remains.

**Last visible object.** After a delete, a mutation or a filter hides all rows, the active search/filter/sort is kept and an explicit no-match state with a reset action is shown instead of silently clearing context. The management target of a deleted client is not reopened; deleting the only object yields the definite empty state without a roster or a dangling `#manage-ID`, not an error page. Bulk actions apply only to visible rows; filtering drops hidden selections.

### 6.3 Server

- Readiness chips for Config, Interface, Endpoint and Restart sit in one line next to the page heading; below 768 px they use a 2×2 layout. They display observed facts rather than claiming end-to-end availability. Endpoint edit links to its field.
- Server state card: the interface state is stated truthfully from the probe — present → Running (ok), confirmed absent → Stopped (neutral wording, not a failure), probe unavailable → unknown with no claim. The interface name, address and port (when known) sit beside it as facts. One action follows the state: danger "Stop interface" when present, primary "Start interface" when confirmed absent, none while the state is unknown. Stopping is confirmed by a native `<dialog>`; its JS path names the consequence (the VPN stops accepting connections, the panel keeps running, clients are kept), and without JS the same visible consequence is a named disclosure with a named submit. Starting needs no confirmation. The panel stays available while the VPN interface is down.
- Forms use a label-left (~220 px) plus field (≤360 px) grid. InfoHint carries only secondary help; a decision-critical warning stays visible in the form.
- Basic settings group Publication and export (Endpoint, UDP port, DNS) and Interface (Address, MTU). Endpoint is first. Keep programmatically linked hints and **show UDP publication consequences visibly** when the port changes. Address/MTU restart acknowledgement remains in the form, with stronger warning when needed.
- Apply buttons sit under the fields, aligned with the field column (~190 px), not in the card header, and name their scope (Basic or Advanced). The field→Apply/Save distance target (≤220 px) is measured from the nearest field in the button's column, which the button is aligned with, not from any field of the form.
- Advanced AWG 3.x is closed by default: the whole header is the expand control with an arrow to the left of the title; it opens on errors and includes the server-side S1–S4/H1–H4 compatibility acknowledgement.
- HeaderProtectionKey is a named section with a real h2 outside its independent disclosure below Advanced; the key-set status remains visible while the destructive form is collapsed. Open on errors. Keep the required confirmation, consequences and native/JS fallback. Never expose private keys or HPK in diagnostics.
- Diagnostics is last, closed by default; only the masked config and known version are shown.

### 6.4 Monitoring

- Current interface, online/total, rates/totals. The header update clock («Обновлено <time>», absolute time with its zone per §7) is the single freshness indicator: there is no separate freshness pill in the status strip. Keep counter timestamps separate from snapshot generation time.
- Network traffic graph: visible range, peak/latest, two distinguishable series, Mbps axis and accessible text summary. Technical point count and interval live in Chart details. The page refreshes automatically while JS is enabled; without JS the header keeps a GET refresh link.
- Client names link to their management disclosure; use stable IDs so polling preserves focused links. The server-rendered table keeps status, handshake, traffic and speed; mobile cards preserve labels. Polling replaces the same server fragment, with no separate client-side row template. 
- Poll `GET /monitoring/fragment` at 5–15 s; at most two active requests, 45 s deadline with abort/XHR fallback. Reject old or invalid fragments and keep the last good values and header update clock. Keep focus and both page/table scroll. Parse server HTML safely; do not inject response text with innerHTML.
- Without JS, show the initial server snapshot and text chart summary; the header refresh link is a regular GET.

### 6.5 Settings

- One page; Appearance and language first, Account and security second, then Monitoring/data retention, Backup/Restore and version information.
- Theme is a segmented control (Light / Dark / System) that applies immediately with a single cookie write in JS; the native POST fallback remains. Language is a select with an adjacent Apply button in its own form. "Change password…" sits next to the login value.
- Password form and restore form use native disclosures, closed when not needed and open on validation errors. Backup download sits directly under the archive warning; restore is framed as danger with a visible consequence, the file field and "Restore…" stay together, and the server confirmation remains.
- Retention fields show their unit on the right; Save sits under the fields. Ranges and defaults stay available in InfoHint (do not drop a range from the contract). Preserve explicit save scope and the localized ranges/units.
- No new navigation level or card for every small setting.

### 6.6 Auth, setup and errors

Minimal centered form; clear error and recovery action. Never show secrets in error pages. Keep bootstrap/session/password functional invariants and accessible labels.

## 7. Progressive enhancement and no-JS contract

All navigation, regular GET exports, forms, required fields, gates, native disclosures and initial server snapshots work without JS. Filtering, sorting, instant theme, dialogs, hash opening and polling are enhancements.

POST forms opt into the submit-pending guard with `data-submit-pending` (the localized pending label). The guard runs after validation and confirmation listeners, so a cancelled confirmation leaves the form usable; it never disables a named submitter (its name/value belongs to the POST), and back/forward restores the form. It does not forbid a retry after an error: an error response re-renders the page.

Clock times name their zone: without JS the server zone is shown with its label; with JS the page shows the browser zone with an explicit GMT offset. The original ISO timestamp stays in `datetime`/`data-*` attributes, and the no-JS text remains readable. No-JS navigation to a client reaches its management summary; the user can open it. Keep errors attached to their source form, echo safe values, and open the containing disclosure. Do not clear form inputs unnecessarily. Without JS: logout and mutations remain native POSTs; export links lead directly to their GET responses; flash messages remain visible (dismissal is a JS enhancement); system theme uses CSS; chart summary and live data are a server snapshot. Required mutation fields are present in HTML: create name, bulk action/id, restart_ack, compatibility_ack, confirm=regenerate and confirm=restore. Delete disclosures include a visible consequence and named submit button; no-JS does not provide window.confirm. With JS, QR/VPN dialogs and clipboard fallback are enhancements, not replacements for the underlying links. Runtime-unavailable online/offline filters never claim unknown clients are offline.

## 8. Data presentation

- Speeds: Mbps only, at most two decimals, nonzero below 0.01 shown as `<0.01 Mbps`; not false zero.
- Volumes: decimal MB/GB, adapting the unit within a value (`1.2 GB`, `120 MB`, `<0.01 MB` for a nonzero small value), at most two decimals. The Clients traffic header carries no unit; numeric row cells have no repeated unit; expanded values include the unit. Confirmed D2 replaces the MB-only Clients header: the header no longer carries a unit and the row shows adaptive MB/GB. This presentation-only maintainer decision overrides the former `Traffic, MB` header and `clientMB` formulation in the [functional contract](templates-contract.md); the RU/EN header string and the pinned test are updated in the implementing PR2 together with the markup. Domain behavior, fields and routes do not change.
- Technical values: the same numbers in the Monitoring strip, the monitoring table and the Clients roster use Inter with `font-variant-numeric: tabular-nums` in the secondary text token. JetBrains Mono is only for identifiers and diagnostics (IP, ID, `vpn://` link, keys, config, version, `dd` facts).
- Client-relative arrows: ↑ upload/server RX, ↓ download/server TX. Use the same directions in rows, graph and limits. Keep accessible labels and no false traffic/speed values.
- `TrafficStats.At` is the last successful counter sample; `GeneratedAt` is snapshot generation time, not counter time. Endpoint is the public client export address, not the observed peer IP.
- Display only facts provided by the domain and preserve status distinctions.

## 9. Accessibility

Keep landmarks, skip link, focus indication, native keyboard behavior, reduced motion and semantic headings. Controls have accessible names; client-specific actions include the client name. Field errors use `aria-invalid` and linked descriptions. Statuses have text, not color alone. Verify contrast in both themes. Target ≥24×24 px controls and ≥44×44 px mobile export/delete actions. Do not hide navigation labels on narrow phones. Keep dialogs labeled with a native close action and fallbacks. Preserve focus during polling, and scroll positions during table replacement.

- Each page has one h1; named sections use h2 and aria-labelledby, nested groups h3. Main navigation is a named landmark, main has id=main and tabindex=-1; skip link comes first. Focus-visible uses the 2px accent outline and contrasting ring on primary controls.
- Form controls have visible labels, required gate checkboxes have a visible ack-row label, errors have unique IDs referenced by aria-describedby, and form errors use role=alert. Basic field hints remain programmatically linked. Distinguish disclosure and submit accessible names.
- Semantic text uses --text; semantic colors are conveyed through dots, borders or background tints. Links use accent-text (dark: accent-hover), primary fill uses accent-fill. Disabled buttons have visible disabled styling. Normal text contrast target ≥4.5:1; verify both themes and all relevant states.
- Flash uses role=status or alert for errors. Dialogs use aria-labelledby and native dialog close forms, with native link/form fallback. Chart has role=img with a descriptive label, aria-hidden SVG and text range/peak/latest. Totals remain accessible. Decorative arrows have sr-only upload/download labels.
- Monitoring table uses th scope=col and named, focusable table-wrap region. Clients uses seven columnheader/cell roles and aria-owns linking management to actions. Accessible names of row checkbox, quota, QR, delete and manage include client name; selected count is aria-live=polite. Forms are never nested.
- Respect prefers-reduced-motion. Preserve labels in mobile cards and accessible names in tablet icon-only navigation. Verify actual touch areas, not only CSS declarations.

## 10. Verification

Run `go test -race -count=1 ./...`, `go vet ./...`, `go build ./...`, JS syntax checks, `node tests/clients-regression.test.cjs` and `git diff --check`. Render five pages with synthetic fixtures in RU/EN and both themes, at 3440×1440, 1920×1080, 1440, 1280×800, 1024/861/860/800/768/639/520/519/390/320 px. Test long content, empty/error/loading states, selection, confirmation and cancellation, session expiry, direct client links, back/forward, focus, keyboard and no-JS behavior. Verify AWG changes separately with real runtime. Record source SHA, fixtures, viewport and actual observations; do not claim new measurements from prior screenshots.

## 11. Change boundaries

Preserve functional routes, fields, validation, security and translation parity. Any domain change belongs in the functional contract and requires its own tests. Keep screenshots and README evidence tied to their source revision; the existing gallery predates these interaction changes. Historical design measurements are in Git, not current acceptance results.
