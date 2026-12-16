# UI presentation contract

This is the active user-facing interaction and layout contract. The [functional contract](templates-contract.md) owns routes, fields, validation, sessions and domain behavior. [Verification](ui-measurements.md) records evidence; screenshots and measurements must identify their source revision. The earlier detailed design iterations are preserved in [Git at 8d79d5b](https://github.com/bashrusakh/amnezia-ui/blob/8d79d5b06a77da10f0459056b59e0b3ac9b48bab/docs/ui-presentation-contract.md), not active layout requirements.

## 1. Scope and authority

Keep the existing Go templates, local CSS, vanilla JS, vendored HTMX, palette and fonts. Use native HTML forms and disclosures. Do not introduce frameworks, a second design system or new dependencies to rearrange controls.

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

Order: Dashboard, Clients, Server, Monitoring, Settings. Keep the active state and `aria-current="page"`. Auth/error pages have no sidebar. The content container remains at most 1180 px (auth 420 px). Avoid page horizontal scrolling; compact Clients rows at ≥768 px, mobile cards below; Monitoring cards at ≤639 px. Responsive heights may grow. The hard targets for collapsed desktop/table layouts are normative:

| Element | Target | Width |
|---|---:|---|
| Server readiness | ≤40 px | ≥768 px, one row |
| Dashboard status strip | ≤64 px | 1024 and 1440 px |
| Monitoring status strip | ≤64 px | 1024 and 1440 px |
| Clients table row | ≤48 px | ≥768 px |

Below 768 px, wrapped chips/cards are exempt from these height targets; no page horizontal overflow. Server Basic is two columns at ≥720 px; HPK is one column below 768 px. Settings has two top sections at ≥1024 px; password fields use three columns at ≥1280, two at 1024–1279 and one below. Measurements are evidence, not new requirements: see [ui-measurements.md](ui-measurements.md).

The Clients row target applies to an ordinary row. A row with an exceptional status (quota warning or autodisabled client) may exceed 48 px when the visible warning reason and progress bar justify the height, as long as the warning stays readable and prominent; ordinary rows remain ≤48 px.

## 4. Tokens and primitives

Use the shared palette and typography tokens in `panel.css` (12/13/14/16/20/24 px scale). Preserve the light, dark and system themes; the system theme follows `prefers-color-scheme`. Use existing primary, secondary, ghost and destructive buttons, native inputs, segmented controls, status dots with text, field errors and dialogs. No new visual token family for a single page.

### 4.1 Framing around text

Preserve the two user-approved framed-text formats:

| Element | Format |
|---|---|
| Status pill (.server-chip, .badge, .freshness) | 1 px border, 999 px radius, 2 px × 8 px padding, minimum 24 px, 12 px text |
| Callout, flash, field/form error, empty state | 1 px semantic border, 3 px accent stripe, small radius token, 7 px × 10 px padding |

A framed text element has one enclosing frame. Remove the external container border when it would surround an already framed message; keep surfaces, padding and section separators. Do not change the palette, pill padding or semantics to force a numeric height. The Dashboard disk row is not a framed pill.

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

- Create is the primary action, followed by secondary ZIP export, then search, status and sorting. Create uses an in-flow disclosure, open on empty list or errors. No overlay on the roster. Search and filters can wrap; filter/sort may share a mobile row.
- Keep all existing sort criteria and visible-only selection. Default sort is newest creation with JS. Offline requires enabled, present peer and known offline. Runtime unavailable disables online/offline choices. Filtering clears hidden selections.
- Select visible and the truthful count stay available; bulk action buttons appear after selection with JS. No-JS forms remain usable. A bulk delete confirms the operation, never deletes hidden selections.
- Rows retain client identity/IP, saved and runtime statuses, handshake, traffic, limits/quota, quick CONF/QR/VPN exports and one management disclosure. Management has a visible label on mobile and wide desktops, accessible name and tooltip on compact layouts.
- No trash action next to routine configuration exports. Management contains access/metadata, limits/quota, facts, and a separate last delete action. Confirmation uses the client name; no-JS disclosure shows the consequence and named submit button. Management opens on errors and on `#manage-ID` with JS.
- `/clients?status=online` initializes the online filter only with known runtime. An anchored client management link opens the requested row and clears filters only if that row would otherwise be hidden. A change of hash closes the previous hash-target disclosure without closing independently opened rows. Clearing/changing the online filter removes its query parameter; selecting online adds it without adding a history entry. Back/Forward restores changes in the URL's online filter before opening the hash target; hash-only navigation retains unrelated local filters. Accept both cases of hexadecimal client IDs and look up the exact ID.
- Keep the seven-column ARIA roster at ≥768 px, cards below. Native traffic and quota disclosures keep full values accessible without covering neighboring cells. Rows may expand in flow. Mobile delivery and delete controls target 44×44 px.
- CONF/ZIP links validate response type and attachment with JS. QR/VPN dialogs preserve native link fallback; invalid or redirected responses never become exported files or clipboard text. Session expiry goes to Login; close/reopen invalidates obsolete requests.

### 6.3 Server

- Readiness chips group Config, Interface, Endpoint and Restart; display observed facts rather than claiming end-to-end availability. Endpoint edit links to its field. Below 768 px use a 2×2 layout.
- Basic settings group Publication and export (Endpoint, UDP port, DNS) and Interface (Address, MTU). Endpoint is first. Keep programmatically linked hints; **show UDP publication consequences visibly**. Address/MTU restart acknowledgement remains in the form, with stronger warning when needed.
- Advanced AWG is closed by default, opens on errors, and includes the server-side S1–S4/H1–H4 compatibility acknowledgement. The Basic and Advanced apply buttons explicitly identify their scope.
- HeaderProtectionKey is a named section with a real h2 outside its independent disclosure below Advanced; the key-set status remains visible while the destructive form is collapsed. Open on errors. Keep the required confirmation, consequences and native/JS fallback. Never expose private keys or HPK in diagnostics.
- Diagnostics is last, closed by default; only the masked config and known version are shown.

### 6.4 Monitoring

- Current interface, online/total, rates/totals and freshness; keep counter timestamps separate from snapshot generation time.
- Network traffic graph: visible range, peak/latest, two distinguishable series, Mbps axis and accessible text summary. Technical point count and interval live in Chart details. Refresh is a recognizable secondary button.
- Client names link to their management disclosure; use stable IDs so polling preserves focused links. The server-rendered table keeps status, handshake, traffic and speed; mobile cards preserve labels. Polling replaces the same server fragment, with no separate client-side row template. 
- Poll `GET /monitoring/fragment` at 5–15 s; at most two active requests, 45 s deadline with abort/XHR fallback. Reject old or invalid fragments, keep last good values, and mark stale independently when age reaches twice the polling interval. Age updates while a request hangs. Keep focus and both page/table scroll. Parse server HTML safely; do not inject response text with innerHTML.
- Without JS, show the initial server snapshot and text chart summary. Refresh remains a regular GET.

### 6.5 Settings

- One page; Appearance and language first, Account and security second, then Monitoring/data retention, Backup/Restore and version information.
- Password form and restore form use native disclosures, closed when not needed, open on validation errors. The restore consequence stays visible and the form retains the server confirmation. Backup download stays directly available.
- Theme applies immediately with a single cookie write in JS; native POST fallback remains. Language uses its own form. Preserve explicit save scope and the localized ranges/units for retention.
- No new navigation level or card for every small setting.

### 6.6 Auth, setup and errors

Minimal centered form; clear error and recovery action. Never show secrets in error pages. Keep bootstrap/session/password functional invariants and accessible labels.

## 7. Progressive enhancement and no-JS contract

All navigation, regular GET exports, forms, required fields, gates, native disclosures and initial server snapshots work without JS. Filtering, sorting, instant theme, dialogs, hash opening and polling are enhancements.

POST forms opt into the submit-pending guard with `data-submit-pending` (the localized pending label). The guard runs after validation and confirmation listeners, so a cancelled confirmation leaves the form usable; it never disables a named submitter (its name/value belongs to the POST), and back/forward restores the form. It does not forbid a retry after an error: an error response re-renders the page.

Clock times name their zone: without JS the server zone is shown with its label; with JS the page shows the browser zone with an explicit GMT offset. The original ISO timestamp stays in `datetime`/`data-*` attributes, and the no-JS text remains readable. No-JS navigation to a client reaches its management summary; the user can open it. Keep errors attached to their source form, echo safe values, and open the containing disclosure. Do not clear form inputs unnecessarily. Without JS: logout and mutations remain native POSTs; export links lead directly to their GET responses; flash messages remain visible (dismissal is a JS enhancement); system theme uses CSS; chart summary and live data are a server snapshot. Required mutation fields are present in HTML: create name, bulk action/id, restart_ack, compatibility_ack, confirm=regenerate and confirm=restore. Delete disclosures include a visible consequence and named submit button; no-JS does not provide window.confirm. With JS, QR/VPN dialogs and clipboard fallback are enhancements, not replacements for the underlying links. Runtime-unavailable online/offline filters never claim unknown clients are offline.

## 8. Data presentation

- Speeds: Mbps only, at most two decimals, nonzero below 0.01 shown as `<0.01 Mbps`; not false zero.
- Volumes: decimal MB/GB, at most two decimals. Clients header gives MB once, numeric row cells have no repeated unit; expanded values include MB.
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

Run `go test -race -count=1 ./...`, `go vet ./...`, `go build ./...`, JS syntax checks, `node tests/clients-regression.test.cjs` and `git diff --check`. Render five pages with synthetic fixtures in RU/EN and both themes, at 1440/1024/861/860/800/768/639/520/519/390/320 px. Test long content, empty/error/loading states, selection, confirmation and cancellation, session expiry, direct client links, back/forward, focus, keyboard and no-JS behavior. Verify AWG changes separately with real runtime. Record source SHA, fixtures, viewport and actual observations; do not claim new measurements from prior screenshots.

## 11. Change boundaries

Preserve functional routes, fields, validation, security and translation parity. Any domain change belongs in the functional contract and requires its own tests. Keep screenshots and README evidence tied to their source revision; the existing gallery predates these interaction changes. Historical design measurements are in Git, not current acceptance results.
