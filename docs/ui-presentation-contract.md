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

## 3. Shell, navigation and responsiveness

| Width | Navigation and layout |
|---|---|
| ≥1024 px | 240 px desktop sidebar, names visible; Settings and account actions below the primary sections |
| 640–1023 px | 72 px compact icon rail with accessible names |
| 520–639 px | Top brand/account row and five labeled tabs |
| ≤519 px | Same tabs, icons above readable labels; labels may wrap rather than disappear |
| ≤379 px | Account name may shorten; content may grow vertically |

Order: Dashboard, Clients, Server, Monitoring, Settings. Keep the active state and `aria-current="page"`. Auth/error pages have no sidebar. The content container remains at most 1180 px (auth 420 px). Avoid page horizontal scrolling; compact Clients rows at ≥768 px, mobile cards below; Monitoring cards at ≤639 px. Responsive heights may grow. Desktop limits and verification widths are in [ui-measurements.md](ui-measurements.md).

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

- Status strip: interface, online/total, rates and counter time; unknown runtime displays No polling. Online count links to Clients with the online filter when runtime is known.
- Keep the user-selected metrics composition: compact disk row, CPU/RAM/Network cards, sparklines and the event list. Warnings and errors have distinct text labels and visible emphasis. Port/endpoint and system facts remain in System details; endpoint has a direct edit link.
- The initial fragment works without JS. HTMX polls `/dashboard/status` every 10 s; preserve focus and open disclosures. Reject redirects, missing responses and unsuccessful swaps, preserve the last good fragment and show stale state.
- Do not add a separate traffic card.

### 6.2 Clients

- Create is the primary action, followed by secondary ZIP export, then search, status and sorting. Create uses an in-flow disclosure, open on empty list or errors. No overlay on the roster. Search and filters can wrap; filter/sort may share a mobile row.
- Keep all existing sort criteria and visible-only selection. Default sort is newest creation with JS. Offline requires enabled, present peer and known offline. Runtime unavailable disables online/offline choices. Filtering clears hidden selections.
- Select visible and the truthful count stay available; bulk action buttons appear after selection with JS. No-JS forms remain usable. A bulk delete confirms the operation, never deletes hidden selections.
- Rows retain client identity/IP, saved and runtime statuses, handshake, traffic, limits/quota, quick CONF/QR/VPN exports and one management disclosure. Management has a visible label on mobile and wide desktops, accessible name and tooltip on compact layouts.
- No trash action next to routine configuration exports. Management contains access/metadata, limits/quota, facts, and a separate last delete action. Confirmation uses the client name; no-JS disclosure shows the consequence and named submit button. Management opens on errors and on `#manage-ID` with JS.
- `/clients?status=online` initializes the online filter only with known runtime. An anchored client management link opens the requested row and clears filters only if that row would otherwise be hidden.
- Keep the seven-column ARIA roster at ≥768 px, cards below. Native traffic and quota disclosures keep full values accessible without covering neighboring cells. Rows may expand in flow. Mobile delivery and delete controls target 44×44 px.
- CONF/ZIP links validate response type and attachment with JS. QR/VPN dialogs preserve native link fallback; invalid or redirected responses never become exported files or clipboard text. Session expiry goes to Login; close/reopen invalidates obsolete requests.

### 6.3 Server

- Readiness chips group Config, Interface, Endpoint and Restart; display observed facts rather than claiming end-to-end availability. Endpoint edit links to its field. Below 768 px use a 2×2 layout.
- Basic settings group Publication and export (Endpoint, UDP port, DNS) and Interface (Address, MTU). Endpoint is first. Keep programmatically linked hints; **show UDP publication consequences visibly**. Address/MTU restart acknowledgement remains in the form, with stronger warning when needed.
- Advanced AWG is closed by default, opens on errors, and includes the server-side S1–S4/H1–H4 compatibility acknowledgement. The Basic and Advanced apply buttons explicitly identify their scope.
- HeaderProtectionKey has an independent disclosure below Advanced; the key-set status remains visible while the destructive form is collapsed. Open on errors. Keep the required confirmation, consequences and native/JS fallback. Never expose private keys or HPK in diagnostics.
- Diagnostics is last, closed by default; only the masked config and known version are shown.

### 6.4 Monitoring

- Current interface, online/total, rates/totals and freshness; keep counter timestamps separate from snapshot generation time.
- Network traffic graph: visible range, peak/latest, two distinguishable series, Mbps axis and accessible text summary. Technical point count and interval live in Chart details. Refresh is a recognizable secondary button.
- Client names link to their management disclosure; use stable IDs so polling preserves focused links. The table keeps status, handshake, traffic and speed; mobile cards preserve labels. 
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

All navigation, regular GET exports, forms, required fields, gates, native disclosures and initial server snapshots work without JS. Filtering, sorting, instant theme, dialogs, hash opening and polling are enhancements. No-JS navigation to a client reaches its management summary; the user can open it. Keep errors attached to their source form, echo safe values, and open the containing disclosure. Do not clear form inputs unnecessarily.

## 8. Data presentation

- Speeds: Mbps only, at most two decimals, nonzero below 0.01 shown as `<0.01 Mbps`; not false zero.
- Volumes: decimal MB/GB, at most two decimals. Clients header gives MB once, numeric row cells have no repeated unit; expanded values include MB.
- Client-relative arrows: ↑ upload/server RX, ↓ download/server TX. Use the same directions in rows, graph and limits. Keep accessible labels and no false traffic/speed values.
- `TrafficStats.At` is the last successful counter sample; `GeneratedAt` is snapshot generation time, not counter time. Endpoint is the public client export address, not the observed peer IP.
- Display only facts provided by the domain and preserve status distinctions.

## 9. Accessibility

Keep landmarks, skip link, focus indication, native keyboard behavior, reduced motion and semantic headings. Controls have accessible names; client-specific actions include the client name. Field errors use `aria-invalid` and linked descriptions. Statuses have text, not color alone. Verify contrast in both themes. Target ≥24×24 px controls and ≥44×44 px mobile export/delete actions. Do not hide navigation labels on narrow phones. Keep dialogs labeled with a native close action and fallbacks. Preserve focus during polling, and scroll positions during table replacement.

## 10. Verification

Run `go test -race -count=1 ./...`, `go vet ./...`, `go build ./...`, JS syntax checks, `node tests/clients-regression.test.cjs` and `git diff --check`. Render five pages with synthetic fixtures in RU/EN and both themes, at 1440/1024/861/860/800/768/639/520/519/390/320 px. Test long content, empty/error/loading states, selection, confirmation and cancellation, session expiry, direct client links, back/forward, focus, keyboard and no-JS behavior. Verify AWG changes separately with real runtime. Record source SHA, fixtures, viewport and actual observations; do not claim new measurements from prior screenshots.

## 11. Change boundaries

Preserve functional routes, fields, validation, security and translation parity. Any domain change belongs in the functional contract and requires its own tests. Keep screenshots and README evidence tied to their source revision; the existing gallery predates these interaction changes. Historical design measurements are in Git, not current acceptance results.
