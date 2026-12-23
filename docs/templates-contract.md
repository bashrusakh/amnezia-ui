# Panel functional contract

**Scope:** routes, template data, validation, sessions and functional invariants. Mutations are POST only; GET does not change application state.

**Companion:** the active presentation contract — [`ui-presentation-contract.md`](ui-presentation-contract.md): `panel.css` classes, state vocabulary, screen contracts, responsiveness, accessibility and no-JS. It describes only **how** things are rendered and does not authorize functional changes; functional truth (routes, methods, fields, redirects/flash, auth/domain) is this document.

## 1. Go API

```go
site, err := web.New()                       // parses all templates; error → startup forbidden
mux.Handle("GET /static/", http.StripPrefix("/static/", site.Static()))

site.RenderPage(w, status, page, lang, data)  // full page, buffered response
site.Render(w, page, lang, data)              // into an arbitrary io.Writer
site.RenderFragment(w, name, lang, data)      // HTML fragment without layout (HTMX response)
```

- `page` is one of the constants `web.PageSetup|PageLogin|PageDashboard|PageClients|PageServer|PageMonitoring|PageSettings|PageError`; the fragment `name` is `"dashboard-status"`. An unknown name → error, no response is written. `PageError` is the error page (§9), rendered through `RenderPage` with `web.ErrorData` and the correct response code.
- `lang` is normalized (`i18n.Normalize`): `"EN"`,`"en-GB"` → `en`; unknown → `ru` (default).
- `Site` is safe for concurrent rendering; created once.

Page data: `base := web.NewBase(page, lang, themeCookie)`, then `base.Username`, `base.Flashes` — and the page structure (§4). `web.NormalizeTheme(v)` → `light|dark|system` (default `system`).

i18n: `i18n.T(lang, key, args...)` (fallback **lang → ru → en → key**, `args` — `fmt.Sprintf`), `i18n.TemplateFunc(lang)` provides the template function `{{t "key" args...}}`. The language is bound to the template set at startup — there is no shared state.

## 2. Template names

| File | Role |
|---|---|
| `templates/base.html` | Shell (executed as `base.html`): `<html lang data-theme>`, head, sidebar navigation, flash, `{{template "content" .}}` |
| `templates/partials/flash.html` | `{{define "flash"}}` — renders `Base.Flashes` |
| `templates/{setup,login,dashboard,clients,server,monitoring,settings}.html` | Each defines `{{define "content"}}`; the set = base + partials + fragments + page |
| `templates/fragments/dashboard-status.html` | `{{define "dashboard-status"}}` — contents of `#dash-status` (the same set as dashboard, plus a separate fragment set) |
| `templates/error.html` | `{{define "content"}}` — 404/500 page (`Minimal`, no sidebar; the text is selected by `ErrorData.Status`) |

## 3. Routes (expected wiring for 2.3)

| Method | Path | Form fields | Success | Error |
|---|---|---|---|---|
| GET | `/` | — | 303 → `/dashboard` (or render dashboard) | — |
| GET | `/setup` | — | 200 `SetupData` (only while bootstrap is not complete) | after setup → **404** (HTML/plain by Accept) |
| POST | `/setup` | `token`, `username`, `password`, `confirm` | **303 → `/dashboard`**: auto sign-in with session rotation + flash | field/token errors → 200 `SetupData` with `Errors`; repeat after setup (race) → **409** plain text |
| GET | `/login` | — | 200 `LoginData` (`ShowSetupHint` = bootstrap not complete) | — |
| POST | `/login` | `username`, `password` | 303 → `next` from the session, otherwise `/` (session rotation) | 200 `LoginData` with `Errors` |
| POST | `/logout` | — | 303 → `/login`, session invalidated | — |
| GET | `/dashboard` | — | 200 `DashboardData` | — |
| GET | `/dashboard/status` | — | 200 HTML fragment `dashboard-status` (HTMX polling `every 10s` is hardcoded in the template; GET only reads) | — |
| GET | `/clients` | — | 200 `ClientsData` (§11) | — |
| GET | `/server` | — | 200 `ServerData` (§12) | store/read failure → 500 |
| GET | `/monitoring` | — | 200 `MonitoringData` (§14) | store failure → 500 |
| GET | `/settings` | — | 200 `SettingsData` | — |
| POST | `/settings/password` | `current_password`, `new_password`, `confirm_password` | 303 → `/settings` + flash | 200 `SettingsData` with `Errors` |
| POST | `/settings/theme` | `theme` = `light\|dark\|system` | `Set-Cookie theme` + **303** → `/settings` (JS (`panel.js`) sends fetch and ignores the body; without JS — a normal redirect) | 303 with an error flash |
| POST | `/settings/lang` | `lang` = `ru\|en` | `Set-Cookie lang` + 303 → `/settings` | 303 with a flash |
| GET | `/static/*` | — | `StripPrefix` + `site.Static()` (directory listing disabled, `Cache-Control: public, max-age=300`) | 404 |

Owner decision clarifications (mandatory for integration):

- **Bootstrap gate:** until an admin is created, all paths return 303 → `/setup`, except `/setup`, `/static/*` and `/status` themselves (the latter preserves Stage 1 behavior).
- **`next`:** there is no field in the login form. `requireAuth` saves a valid relative path in `/login?next=…`, the `POST /login` handler moves it into the session and redirects after sign-in; invalid values are discarded (anti open-redirect).
- **Login rate limit — a shared counter for /login and /setup:** the keyed limit of 5/min is calculated by the pair key `pair:sha256(clientIP ‖ 0x00 ‖ username)` (hex) — the **same counter** for `POST /login` and `POST /setup`; plus 20/min per IP. 429 — plain text + `Retry-After`, without revealing whether the account exists.
- **404/500 errors:** HTML template when `Accept` contains `text/html`, otherwise the previous plain text (see §9).

## 4. Template data (structures, fields, meaning)

The shared part — `web.Base`: `Page` (active navigation item), `Title` (translation, from `NewBase`), `Lang`, `Theme`, `Username` (empty on auth pages), `Minimal` (auth pages without a sidebar, from `NewBase`), `Flashes []web.Flash`.

| Page | Type | Fields beyond Base |
|---|---|---|
| `/setup` | `SetupData` | `Token`, `Username` (input residue; passwords are not returned), `Errors` |
| `/login` | `LoginData` | `Username`, `ShowSetupHint bool`, `Errors` |
| `/dashboard` | `DashboardData` | `Server ServerState{InterfaceUp, InterfaceKnown, Version, Uptime time.Duration, Endpoint, Port, Interface}` (`InterfaceKnown` — the probe confirmed presence or absence; false — unknown); `Traffic TrafficStats{RXBytes, TXBytes, RxBps, TxBps, CountersOK, TotalsKnown, RateAvailable, RateAt time.Time, At time.Time}` (speed — bits/s; `CountersOK` = false: counters were not polled, zeros do not assert a fact, the template renders "—" (§3.4); `TotalsKnown` — the complete `transfer` set is confirmed in the snapshot, false — sums do not assert a fact; `RateAvailable` — the speed was measured over a runtime-counter window, false — zeros do not assert a fact (§3.4); `RateAt` — time of the last measured speed window; `At` — time of the last successful counter poll: zero — no poll yet, non-zero with `CountersOK=false` — a stale snapshot); `Network NetworkStats{TrafficStats; History NetworkHistory{HistoryMeta{Points, LastAt}; AverageRxBps, PeakRxBps, AverageTxBps, PeakTxBps; RxBuckets, TxBuckets []ChartBucket}}` (current facts are the same as `Traffic`, for the card; history — 50 buckets oldest→newest with a shared peak, the current value only when `RateAvailable`); `Clients ClientCounts{Total, Active, Online, RuntimeOK}` (`Total` — all clients; `Active` — enabled (`store.Enabled`), this is not "online"; `Online` — a fresh handshake according to `clients.List`, always 0 when `RuntimeOK=false`; `RuntimeOK` — the `awg` poll was available; false — `Online` is unknown, not "0 online"); `Events []EventItem{Ts, Severity(info\|warning\|error), Message}` (newest first, ~10); `System SystemStats{CPU CPUStats{Available, Percent, Cores, AveragePercent, PeakPercent, HistoryPoints, LastAt time.Time, Buckets []ChartBucket}, RAM RAMStats{Available, UsedBytes, TotalBytes, Percent, AverageBytes, PeakBytes, HistoryPoints, LastAt time.Time, Buckets []ChartBucket}, Disk DiskStats{Available, UsedBytes, TotalBytes, Percent}}` (Percent 0–100, 0 — a measured value; `Available=false` → "—" without meter/total; `ChartBucket{Available, Height}` — 50 points oldest→newest, `Available=false` — a gap, `Available=true, Height=0` — a measured zero; the card's `LastAt` is the newest available point of its history, zero — no available points; Disk — current value only, no history; network `HistoryMeta` carries only `Points`/`LastAt`, the nominal window/interval is not passed); `Message = i18n.T(lang, "event."+Type, Detail)` — `Event.Detail` stores only neutral event parameters, the full sentence is assembled by the catalog |
| `/clients` | `ClientsData` | Base + client list, statuses and row forms (composition — §11.1, §13.1) |
| `/server` | `ServerData` | Base + server forms and config view (composition — §12.1) |
| `/monitoring` | `MonitoringData` | Base + interface state, totals/speeds, client rows and history (composition — §14.1) |
| `/settings` | `SettingsData` | `PanelVersion`, `AWGVersion` (empty → "—"), `Errors` |
| 404/500 (not a route) | `ErrorData` | `Status int`; `Base` — `NewBase(PageError, lang, theme)`, `Minimal=true`; `Username`/`Flashes` are not populated |

**`Events` order.** `DashboardData.Events` — **newest first**, ~10. Dashboard
renders events in one pass in the supplied order, regardless of severity;
each event is shown once. Known severity labels are localized,
an unexpected severity value is also rendered.

**Note (redesign):** `TrafficStats.At`, `ClientCounts.Online` and
`ClientCounts.RuntimeOK` are presentation facts for truthful labels
(time-only `HH:MM`, `monitoring.no_poll` instead of "0 online"); routes, domain and
forms do not change. `System` is assembled by `internal/sysinfo`: CPU — a delta of
`/proc/stat` over ~2s, RAM — `/proc/meminfo` (used = total − MemAvailable),
Disk — `statfs` of the AWG state directory (host volume, not overlay); the snapshot
is refreshed ~2s, and in the Dashboard strip it is redrawn together with the 10s
`dashboard-status` fragment. `System.CPU`/`System.RAM` carry the latest snapshots (no more than
`sysinfo.HistorySize`); the `LastAt` of each card is the newest available point of
its history, not the time of the shared snapshot. `Network.History` — the last saved
speed points; `Points` — the number of enabled saved points, `LastAt` — the newest.
Network saved metrics are a legacy numeric projection of successfully
polled ticks: they have no per-point validity; current values and their
suitability are determined by `RateAvailable`/`CountersOK`/`At`, not by history. Neither
`Window` nor `Interval` exists in the model anymore; the UI does not claim a nominal window and
a full 5 minutes for a short series. A failure to read network history does not make Dashboard
an error: current facts and flags remain, history is empty. Rendering rules —
[`ui-presentation-contract.md`](ui-presentation-contract.md) (section
"Data presentation").

Template funcs: `t` (translation), `bytes` (volume → **decimal MB/GB adaptive**: `0 MB` only for zero, `<0.01 MB` for a non-zero <0.01 MB, `1.05 MB`, `950 MB`, `5 GB`; max 2 digits; the Clients traffic header `Traffic`/`Трафик` carries no unit, the ↑/↓ row cells use `bytes` with the adaptive MB/GB unit, and expanded values include the unit), `speed` (bits/s → **Mbps-only, no more than 2 digits**: `0 Mbps`, `<0.01 Mbps`, `1.2 Mbps`, `1240 Mbps`; non-zero <0.01 is not turned into a false `0`, there are no bps/kbps/Gbps units), `quotaPair` (used / limit **UNIT**, unit from limit within **B/KB/MB/GB**; step-down preserves precision only while limit stays at most four digits, otherwise a non-zero used rounded to zero is `<0.01`; exact byte values are available through the closed native Clients quota disclosure; not more than 2 decimals; `quota_gb` remains exact/editable, e.g. `0.001`), `uptime` (0 → `—`, otherwise `1d 02h 03m`), `fieldError(.Errors, name)` (nil-safe), `gbnum` (quota limit → exact GB value for the `quota_gb` form `value=` without rounding and trailing zeros: `0`, `5`, `1.5`, `0.001`), `clientIP` (observable `Endpoint` → host without the port — the `Client IP` value; without a port — as is, the full endpoint — in `title`), `onlineCount` (number of online rows `[]MonitorRow` by handshake freshness ≤ threshold; Monitoring renders `onlineCount / len`), `coarseBuckets` (presentation-only 50→25 pairwise average: available+available — rounded mean, available+missing — available, missing+missing — missing; odd tail kept). All displayed quantities are max 2 decimals; form values remain exact; there is no KB/KiB/MiB in traffic displays (quota `B` — separately). Empty string facts are rendered as `—`.

## 5. Flash and field errors

- `Flash{Level, Message}`: `Level ∈ success|error|warning|info`; **`Message` is already translated** by the caller (`i18n.T(lang, …)`) — the template does not translate data. Rendering: the `flash` partial (role `status`, for `error` — `alert`, closing via `data-dismiss` without a reload). Flash across POST→303 — the session (SCS, 2.3).
- `Errors map[string]string`: **the key = the form field `name`** (lists in §3), `"_form"` — a message above the form; the value is an already translated string. Recommended catalog keys: `err.required`, `err.credentials`, `err.mismatch`, `err.token_invalid`, `err.token_used`, `err.username_taken`, `err.password_weak`, `err.current_password`, `err.rate_limited`, `err.form`. Rendering: `aria-invalid` + `aria-describedby` + `.field-error` below the field.
- **Errors are bound to the source form:** if a page has several forms with the same field names, each form has its own map (and its own echo of entered values), otherwise the message goes to the wrong place and input is lost. On `/clients` these are `Errors` (the create form) and `ClientsData.Meta` (the row metadata form, §11.1); other pages have one form each and use `Errors`.

## 6. Cookies and theme

| Cookie | Values | Default | Flags |
|---|---|---|---|
| `theme` | `light\|dark\|system` | `system` | `path=/`, `SameSite=Lax`, **not HttpOnly** (written by `panel.js`), `Secure` — by scheme/`SECURE_COOKIE` (2.3) |
| `lang` | `ru\|en` | `ru` | `path=/`, `SameSite=Lax`; HttpOnly is acceptable (only the server writes it) |

FOUC-free mechanics: the server renders `<html data-theme="{cookie}">`; `system` works in CSS through `prefers-color-scheme` **without JS**; the switcher is `panel.js` (cookie + immediate attribute + `aria-pressed`; no duplicate network write) with a regular form POST as the no-JS fallback. `panel.js` also closes flash messages.

## 7. i18n discipline

All user-facing strings go through `{{t "key"}}` **with a string literal** (a test forbids dynamic keys: they fall out of parity checking). Keys: `internal/i18n/catalog_ru.go` ↔ `catalog_en.go`, parity enforced by a test; `<html lang>` = `Base.Lang`. Texts that come from data (`Flash.Message`, `EventItem.Message`) are translated by 2.3 via `i18n.T`.

## 8. Asset provenance (one-time download 23.11.2026, no CDN at runtime)

| Asset | Source | SHA-256 | Size |
|---|---|---|---|
| `static/vendor/htmx.min.js` — HTMX **4.0.2** | `https://unpkg.com/htmx.org@4.0.2/dist/htmx.min.js` | `fd25ba3fe5e44768756f23862a6daa4f928192199a121e825e882e719bc8aabd` (SRI sha384: `6NzMyCdh08UZ4b4M17SJJKQLdDijx4z2IqqKLKD0Q/PzCFQLpFuk3konY0WgqbTy`) | 37 477 B |
| `static/fonts/InterVariable.woff2` | `https://rsms.me/inter/font-files/InterVariable.woff2` | `693b77d4f32ee9b8bfc995589b5fad5e99adf2832738661f5402f9978429a8e3` | 352 240 B |
| `static/fonts/LICENSE-Inter.txt` (SIL OFL 1.1) | `https://raw.githubusercontent.com/rsms/inter/master/LICENSE.txt` | `262481e844521b326f5ecd053e59b98c8b2da78c8ee1bdbb6e8174305e54935a` | — |
| `static/fonts/JetBrainsMonoVariable.woff2` (variable `[wght]`) | `https://cdn.jsdelivr.net/gh/JetBrains/JetBrainsMono@master/fonts/webfonts/JetBrainsMono[wght].woff2` | `31ec365b93e4bad6f202ce23352a56d01ca4462b2afc782ed2cf6fa42ca9ac0e` | 113 672 B |
| `static/fonts/LICENSE-JetBrainsMono.txt` (SIL OFL 1.1) | `https://raw.githubusercontent.com/JetBrains/JetBrainsMono/master/OFL.txt` | `a76abf002c49097d146e86740a3105a5d00450b1592e820a1109a8c5680cd697` | — |

Note: the JetBrains Mono release tag served a 404 for the woff2 via CDN — the file from the `master` branch was taken (the hash is pinned above). Icons `static/svg/*` are our own SVGs; `panel.css`/`panel.js` are our own. HTMX extensions are not connected (technical specification §2.2); HTMX usage is limited to hx-get/hx-post, fragment replacement and polling.

## 9. 404/500 errors

Served centrally: `notFound` (a path missing from the mux; `GET /setup` after setup) and `internalError`/`recoverPanics` (500).

- **Format selection:** `Accept` contains `text/html` (browser, HTMX) → the `web.PageError` page with the real 404/500 response code; otherwise — the previous plain text (`404 page not found` / `Internal Server Error`).
- **Template data:** `web.ErrorData{Base, Status}`; `Base = web.NewBase(web.PageError, lang, theme)` — language/theme from the locale/theme context with a fallback to the cookie, `Minimal=true` (no sidebar), `Username`/`Flashes` are not populated. Only `Status` and the i18n keys `error.page_title`, `error.404.*`, `error.500.*`, `error.back` go to the template; 500 details are not exposed (technical specification §13) and remain in the `slog` log.
- A failure to render the error page degrades to plain text with the same code (a response is sent in any case).
- Other errors remain plain text: 409 (repeat `/setup`), 429 (rate limit), 403 (cross-origin).

## 10. HTTP integration

Authentication, sessions, routing, middleware, validation and error handling are owned by `internal/panel`; templates and translations by `internal/web` and `internal/i18n`. Preserve the route, form and cookie names when changing presentation.

## 11. Clients (Stage 3, package 3.1)

**Status:** binding contract for zone 3.1 — the domain layer, HTTP mutations and export. Sections §1–§10 are not changed; this section refines the `/clients` route originally described in §3/§4 as a stub: the page serves `ClientsData` (the HTML template and column labels remain zone 3.2). Mutations are POST only; export is GET (read-only); everything is behind `requireAuth`.

### 11.1 Go API (page data)

```go
web.ClientsData{ Base; Clients []web.ClientRow; RuntimeOK bool;
                 Name, Notes string;                    // create-form echo
                 Errors map[string]string; Meta web.MetaForm }
web.ClientRow{ ID, Name, Notes, VPNIP string; Enabled bool; CreatedAt time.Time;
                PeerPresent, Online, HandshakeOK bool; LastHandshake time.Duration;
                Endpoint, AllowedIPs string; RXBytes, TXBytes uint64; CountersOK bool }
web.MetaForm{ ID, Name, Notes string; Errors map[string]string }
```

- `RuntimeOK=false` — the `awg show` poll is unavailable: `Online` is unknown and online is not rendered (no poll ≠ no connections, §3.4). The saved `Enabled` is shown independently; an unknown runtime is shown only for an enabled record. "Online" is NOT derived from the store: `Online = handshake ≤ threshold` (threshold `DefaultOnlineThreshold` = 180 s, overridden by the store setting `clients.online_threshold_seconds` in seconds).
- `RXBytes`/`TXBytes` — exact counters from `awg show awg0 transfer`: **the first field = received (received by the awg0 interface), the second = sent**. The directions are labeled from the interface's point of view and are NOT remapped into client download/upload — question §16.4 remains open (the upstream parser inverts the direction; here it does not).
- `Errors` — field keys of the **create** form: `name`, `notes`, `"_form"` (rules §5); values are already translated. `Name`/`Notes` — the **echo** of entered values of the create form after a failed POST (input is not lost, technical specification §9.3; on a row-action error they are empty). `Meta` (`MetaForm`) — the state of the row **metadata** form after a failed `POST /clients/{id}/metadata`: `ID` — the source client (empty — state not set), `Name`/`Notes` — entered values (echo: input is not lost, technical specification §9.3), `Errors` — field keys of the same form; the template renders them only in the row with `ID`, the create form receives nothing. Domain limits: name 1–64 characters without control characters, notes ≤1000 characters (`\n`/`\t` allowed).
- Domain: `internal/clients.Service` (A7: write conf → `awg syncconf` → commit store; failure of step 1/2 → roll back the file, failure of step 3 → roll back the file + repeat syncconf; an insurmountable residue is recorded by reconciliation).
- Address allocation (`Create`): a candidate is considered occupied if it exists in the store **or** in `AllowedIPs` of any `[Peer]` section of awg0.conf **or** (when polling succeeded) on a live interface peer — an occupied address is SKIPPED, legitimate creation is not rejected (a /32 collision silently steals the route from someone else's device, technical specification §3.4/§4.1); an unavailable runtime poll does not block creation.
- Reconciliation takes the same `confMu` as applying changes and holds it while reading the config, store and interface poll — the check sees a consistent snapshot and does not write false `peer_*` events from an A7 transitional state.
- The row status preserves the independence of saved `Enabled` and runtime facts: when the runtime is available, an enabled record shows peer-missing before offline/online; when the runtime is unavailable it shows "No polling", not offline. For a disabled record, online is shown only when a fresh handshake is actually confirmed; offline or peer-missing are not rendered for it. Monitoring server render and polling use the same priority and labels. The full `clients.status.peer_missing` and `_hint` remain in the catalog; the short label is `clients.status.peer_missing_short`.

### 11.2 Routes

| Method | Path | Form fields | Success | Error |
|---|---|---|---|---|
| GET | `/clients` | — | 200 `ClientsData` | — |
| POST | `/clients` | `name`, `notes` | **303 → `/clients`** + `flash.client_created` + response header **`X-Client-Id: <16 hex>`** (record reference for HTMX) | field errors → 200 `ClientsData` with `Errors` (echo `Name`/`Notes`); domain environment refusals → `_form` with their OWN translated message (`err.no_config`, `err.no_subnet`, `err.subnet_exhausted` — distinguishable, technical specification §13); other known operational → `_form` = `err.apply_failed` |
| POST | `/clients/{id}/metadata` | `name`, `notes` | 303 + `flash.client_updated` | invalid/unknown `id` → **404** (including when `id` matches no row); field errors → 200 with `Meta` (echo entered `Name`/`Notes`, the error is rendered in that row's form); operational (store commit failure) → 200 with `Meta` (`_form` = `err.apply_failed`, echo preserved) |
| POST | `/clients/{id}/enable` | — | 303 + `flash.client_enabled` | 404; `err.no_config` → flash; other known operational → 200 `_form` = `err.apply_failed`; unexpected → 500 |
| POST | `/clients/{id}/disable` | — | 303 + `flash.client_disabled` | as above |
| POST | `/clients/{id}/delete` | — | 303 + `flash.client_deleted` | as above |
| POST | `/clients/bulk` | `action` = `enable\|disable\|delete`, `id` (field repeated) | 303 + `flash.clients_bulk` (the first `%d` = completed, the second = requested); flash level: all ok → `success`, partial → `warning`, none → `error`; `id`s are deduplicated and sorted; when the recognized cause class "interface unavailable" applies to **all** failures — instead of counters, a cause message: `flash.clients_bulk_interface_unavailable` (none completed: cause + "The changes were not applied" + `%d`/`%d` counters) or `flash.clients_bulk_interface_unavailable_partial` (partial success: cause + counters, the outcome "The changes were not applied" is not claimed) | unknown `action` → `flash.error`; a failure of an individual item goes into the flash counters (partial success), not 500; mixed/unrecognized failure causes keep the counters without a cause name (no false class is claimed) |
| POST | `/clients/reconcile` | — | 303 + `flash.clients_reconcile` | `err.no_config` → flash; otherwise 500 |
| GET | `/clients/{id}/conf` | — | 200 `text/plain; charset=utf-8`, `Content-Disposition: attachment; filename="amnezia_for_awg.conf"` | 404; `err.no_config`/`err.endpoint_unset` → **409** (translated); otherwise 500 |
| GET | `/clients/{id}/vpn` | — | 200 `text/plain; charset=utf-8`, body = `vpn://…` link (no trailing newline) | as above |
| GET | `/clients/{id}/qr` | — | 200 `image/png`, `Content-Disposition: inline; filename="<id>.png"`; the QR **encodes the full text of the client `.conf`** (wg-quick INI), ECC Medium, 320×320 px, standard quiet zone | as above; capacity overflow → 500 |
| GET | `/clients/zip` | — | 200 `application/zip`, `filename="amnezia-clients.zip"` | as above |

`{id}` — 16 hex characters (`^[a-f0-9]{16}$`); any other format → 404.

List context: `GET /clients` accepts the presentation-only query parameters `q` (search), `f` (status filter) and `s` (sort). The roster controls render them, and a successful create/delete/bulk POST echoes the same context (from the form's hidden `q`/`f`/`s` fields) back in its 303 `Location`, so the list returns as the user left it. Values are whitelisted server-side (unknown filter/sort and an over-long search are dropped) and are inert without JS; the row `manage` signal is unchanged.

Mutation error classes (a single rule for the table rows above):

- **Validation** → 200 with the `Errors`/`Meta.Errors` map of the source form; the echo of entered values is preserved.
- **Known operational** — exactly the classes the domain returns in a typed way: `ErrNoConfig`/`ErrNoSubnet`/`ErrSubnetExhausted` (their own messages, see the create row) and `ErrMutationFailed` — an A7 application failure (config write/`awg syncconf`/store commit) and a metadata commit failure → **200 with `_form`** = the translated message (`err.apply_failed` for `ErrMutationFailed`). For the recognized cause class "interface unavailable" (`clients.ErrInterfaceUnavailable`), the message names the CAUSE CLASS and the atomic outcome: `err.apply_failed_interface_unavailable_create` ("The client was not created") on the create form, `err.apply_failed_interface_unavailable` ("The changes were not applied") on the other paths that go through `failApply` (enable/disable/delete, restore-access from traffic); bulk operations carry the same cause class in the flash — `flash.clients_bulk_interface_unavailable*` while preserving the counters (`/clients/bulk` row). Unrecognized/unclassifiable causes keep the generic `err.apply_failed` — no false class is claimed. Raw details (command stderr, paths, contents) never enter the response for any class: only the cause class is named, technical details remain in the log (technical specification §13); entered form values are not lost.
- **Unexpected** (untyped: malformed `awg0.conf`, store read failure, key generation/environment file read failure before the application stage) → **500**, details in the log (technical specification §13).

### 11.3 Export: formats and names

- **`.conf`** — rendered from `upstream/awg/template.conf` (an embedded byte-for-byte copy, drift test) with `scripts/replace-vars.sh` semantics: literal `$KEY` substitution, unknown keys are left untouched, lines with an empty value are dropped (like the official client's `createConfig`). Sources: client keys (store), server public key/PSK (`*.key` files), all AWG 3.x parameters and `HeaderProtectionKey` from the server `[Interface]` (the commented `I1` — by the key `"# I1"`), client address **`Address = <ip>/32`** (substitution of `$WIREGUARD_CLIENT_IP`; `AllowedIPs` in the client `.conf` — the upstream template literal `0.0.0.0/0, ::/0`, byte-for-byte, pinned by `awg/export_test.go`), `Endpoint = host:port`, `PersistentKeepalive` by the upstream rule (`25-35` with AWG3 markers, otherwise `25`), DNS — `8.8.8.8`/`8.8.4.4` (official client defaults; override — together with server settings, Stage 4). The file name is the official **`amnezia_for_awg.conf`** ("AmneziaWG native format", docs.amnezia.org, share-connection).
- **`vpn://`** — a separate text export for the AmneziaVPN paste field: payload = JSON `{format_version:1, hostName, description, dns1, dns2, defaultContainer:"amnezia-awg2", containers:[{container:"amnezia-awg2", awg:{…AWG parameters…, last_config:"<compact JSON of the client configuration, including the .conf text>", port, subnet_address, protocol_version:"3.1"}}]}`; encoding `vpn://` + base64url **without padding** of `qCompress(json, 8)` = BE32(length) + zlib stream level 8. Key names — **`last_config`/`subnet_address`** (verbatim from `configKeys.h`; C++ camelCase field names do not enter the JSON). `last_config` — a compact-JSON string of the client configuration (`config`, `client_priv_key`, `server_pub_key`, `psk_key`, `clientId`, `allowed_ips`, `persistent_keep_alive` + AWG parameters); `mtu` is not serialized — the client substitutes the platform default.
- **QR** — payload = **the plain text of the same `.conf`**, NOT `vpn://`: the official client's QR parser (`extractConfigFromQr`) has no branch for the `vpn://` prefix, while wg-quick INI is accepted by both applications. The QR is served by a separate GET (§11.2); `vpn://` remains a separate text export. Capacity: a typical `.conf` ~780 bytes → QR version 22 @ Medium (limit — version 40 / 2331 bytes; the test keeps the version ≤40 and equality with PNG encoding of the config text). The signature profile `AMNEZIA_CONFIG_SIGNATURE` (apiUtils.cpp) is not implemented — it is not applicable to self-hosted.
- **ZIP** — `amnezia-clients.zip`, entries `<slug>-<id8>-amnezia_for_awg.conf` (slug: `[A-Za-z0-9._-]`, other characters → `-`, ≤40 characters, empty → `client`), sorted by `client_id`, `Modified = CreatedAt` ⇒ deterministic bytes.
- **`SERVER_ENDPOINT`** (`config.Config.ServerEndpoint`) — `host[:port]`, the public address of the VPN server: required for any export (409 without it); `host:port` overrides the port (DNAT scenario), otherwise the port = `ListenPort` of the server config.

### 11.4 Events (i18n linkage)

New types (registry `store.AllEventTypes`; the linkage "type ↔ `event.<Type>` key in BOTH catalogs, exactly one `%s`" is checked by a test): `client_updated`, `client_enabled`, `client_disabled`, `peer_orphan` (section without a record), `peer_missing` (enabled record without a section), `peer_runtime_drift` (peer in the interface without a section), `peer_not_applied` (section without a peer in the interface), `config_apply_failed` (application failure, detail = operation name; for the recognized cause class "interface unavailable" — `operation|interface_unavailable`: rendering selects the key `event.config_apply_failed_interface_unavailable` (also exactly one `%s` — the operation name) and names the cause class; a detail without the marker is rendered by the key `event.config_apply_failed` as before). Reconciliation writes events only for ITEMS that appeared compared to the previous check (snapshot — the store setting `clients.reconcile_drift`): a repeated start does not pollute the log.

### 11.5 Integration and verification

The Clients UI follows the presentation contract. Server settings and monitoring preferences are described in §12 and §14.3. Live import of `vpn://` in the official client requires separate verification.

## 12. Server (Stage 4, package 4.1)

**Status:** binding contract for zone 4.1 — the data model, validation, application and HTTP layer of server settings. Sections §1–§11 are not changed; the `/server` HTML template and field labels are zone 4.2. Mutations are POST only (GET changes nothing, technical specification §7.3), everything is behind `requireAuth`. Secrets (`PrivateKey`, `HeaderProtectionKey`) never enter responses, logs or error texts (§13).

### 12.1 Go API (page data)

```go
web.ServerData{ Base;
                Basic    web.ServerBasicForm;    // main parameters form
                Advanced web.ServerAdvancedForm; // Advanced AWG 3.x form
                HPK      web.ServerHPKForm;      // key regeneration form
                Init     web.ServerInitForm;     // initial server setup form
                Interface web.ServerInterfaceForm; // server state card (stop/start awg0)
                RestartRequired, RestartKnown, RuntimeOK, InterfaceKnown, InterfacePresent, ConfigOK, ExportEndpointSet, HPKSet bool;
                AWGVersion string;               // `awg --version`, empty → "—"
                Config string }                  // read-only [Interface] view

web.ServerInterfaceForm{ Name, Address, Port string;
                         Errors map[string]string }
web.ServerBasicForm{ ListenPort, Address, MTU, DNS, Endpoint string;
                     Errors map[string]string }
web.ServerAdvancedForm{ Jc, Jmin, Jmax, S1, S2, S3, S4,
                         H1, H2, H3, H4, I1, I2, I3, I4, I5,
                         ContentPaddingAddition,
                         RekeyAfterTime, RekeyTimeout, RejectAfterTime,
                         KeepaliveTimeout, MaxHandshakeAttempts,
                         RandomTrailers, DisableCookies string;
                         Errors map[string]string }
web.ServerHPKForm{ Confirm string; Errors map[string]string }
web.ServerInitForm{ ListenPort string; Errors map[string]string }
```

- Each form has its **own** `Errors` map (contract §5): validation of one form does not overwrite another. Field keys match the form field names (§12.2), `"_form"` — a message above the form.
- `Basic`/`Advanced` on GET contain the **effective** values (echo); after a failed POST the entered values are returned to the form — input is not lost (technical specification §9.3).
- `ExportEndpointSet` reflects only the presence of an effective non-empty Endpoint (store, otherwise `SERVER_ENDPOINT`); it is calculated independently of the echo of entered but unsaved values. In the export configuration chip this fact is shown only when `ConfigOK`; otherwise the status of the missing config is visible without an Endpoint link. This is not a guarantee that export will succeed: the operation additionally checks the config, endpoint/port, keys and client data.
- `HeaderProtectionKey` is absent from the form: input is forbidden, the key can only be regenerated (§12.5). `HPKSet=true` — the key is present in the config (for the "S1–S4 ≥ 12" warning).
- `Interface` is the server state card: `Name` is the managed interface name (`awg0`, always known), `Address` is the live IPv4 address while the interface is present (no invented value when the probe cannot read one) and the configured `Address` for a known-absent/unknown interface while the config exists, `Port` is the configured `ListenPort` (empty when unknown). `Errors` is its own map (§5): `"_form"` carries the refusal of a stop/start action. The state is read from `InterfaceKnown`/`InterfacePresent`: present → running (ok); known absent → stopped (neutral, not a failure); unknown → no claim and no action.
- `Config` — the `[Interface]` section as raw bytes, but with `PrivateKey = (hidden)` and `HeaderProtectionKey = (hidden)` lines (the same mask as `awg show`); `[Peer]` sections are not included in the view.
- `ConfigOK=false` — `awg0.conf` has not been created yet: the page is still rendered (200) and the initial-setup section (`Init`, rendered exactly when `!ConfigOK` or `Init.Errors` is non-empty) is the sole surface explaining it — the readiness chips, the init hint and the empty diagnostics state. `Basic` field values are empty and GET does **not** inject `err.no_config` into `Basic.Errors["_form"]`; that message appears in `Basic` only after a failed `POST /server/basic` (`ErrNoConfig` class, §12.2). `Init.ListenPort` is prefilled from the baked defaults (`AWG_SERVER_PORT` in `/opt/amnezia/awg-defaults.env`) only when `!ConfigOK`; `Basic` stays empty in that state.
- **`RestartRequired`** — a confirmed mismatch of `Address`/`MTU` with the live interface or a pending edit of these fields. A pending edit is shown regardless of the runtime probe; confirmed drift requires a successful probe and at least one actual mismatch.
- **`RestartKnown`** — the absence of drift can be confirmed only when a config exists, the probe succeeded, and the configured `Address`, the live `Address` and the live `MTU` are non-empty (`ip` reports the live MTU whenever the interface exists). If this basis is absent and the pending edit does not require a restart, the UI shows an unknown state, not "Not needed". A missing `MTU` in the config does not make the state unknown: MTU drift is compared only when the config sets an MTU, so a manually changed live MTU is not detected while the config has none (its awg-quick default is not inferred here).
- Domain: `internal/server.Service` — validation BEFORE application, then protocol A7: atomic write of `awg0.conf` → apply (`awg syncconf` or `awg-quick down/up`) → commit store (`settings`: `server.dns`, `server.endpoint`) **as one transaction for the whole batch** (A7 invariant: partial settings writes never happen); a step failure → roll back the file and compensate the runtime + event `server_apply_failed`. Config writes are serialized by a shared `sync.Locker` with the clients domain (read-modify-write of one file, §3.4).

### 12.2 Routes

| Method | Path | Form fields | Success | Error |
|---|---|---|---|---|
| GET | `/server` | — | 200 `ServerData` | store/read failure → 500 |
| POST | `/server/init` | `listen_port` | **303 → `/server`** + `flash.server_initialized`; a valid config with the interface already up → no-op `flash.server_initialized_already` (nothing is regenerated or rewritten); a valid config with the interface down → interface brought up only, `flash.server_initialized_interface_up` | validation → 200 `ServerData` with `Init.Errors` (echo of the entered port preserved); `ErrInitInconsistent` → 200 `Init.Errors["_form"] = err.init_inconsistent`; environment classes → 200 `_form` with their OWN translated message (`err.keygen`, `err.conf_format`, …); other known operational → `Init.Errors["_form"] = err.init_failed`; unexpected → 500 |
| POST | `/server/basic` | `listen_port`, `address`, `mtu`, `dns`, `endpoint`, `restart_ack` (`1`) | **303 → `/server`** + `flash.server_applied`; if a restart occurred — `flash.server_restarted` (level `success`) | validation → 200 `ServerData` with `Basic.Errors` (echo preserved); `ErrNoConfig` → 200 `_form` = `err.no_config`; `ErrMutationFailed` → 200 `_form` = `err.apply_failed`; unexpected → 500 |
| POST | `/server/advanced` | `Jc`, `Jmin`, `Jmax`, `S1`…`S4`, `H1`…`H4`, `I1`…`I5`, `ContentPaddingAddition`, `RekeyAfterTime`, `RekeyTimeout`, `RejectAfterTime`, `KeepaliveTimeout`, `MaxHandshakeAttempts`, `RandomTrailers`, `DisableCookies` | 303 + `flash.server_applied` | errors → `Advanced.Errors` (`_form` for operational), otherwise 500 |
| POST | `/server/hpk` | `confirm` = `regenerate` | 303 + `flash.hpk_regenerated` (level `warning`) | missing/wrong `confirm` → 200 `HPK.Errors["_form"] = err.hpk_confirm`; pre-validation refusal `S1–S4 ≥ 12` → 200 `HPK.Errors["_form"] = err.server.s_min` (the HPK form has no S1–S4 fields — the message goes to `_form`, §5); operational → `_form = err.apply_failed`; otherwise 500 |
| POST | `/server/interface/stop` | — | **303 → `/server`** + `flash.server_interface_stopped`; an interface already confirmed absent is a no-op with the same redirect | interface state unknown → 200 `Interface.Errors["_form"] = err.server.interface_unknown` (nothing is executed); `ErrMutationFailed` → 200 `_form = err.apply_failed`; unexpected → 500 |
| POST | `/server/interface/start` | — | **303 → `/server`** + `flash.server_interface_started`; an interface already confirmed present is a no-op with the same redirect | as above; the refusal stays attached to the card (200, no redirect) |

Rules/clarifications:

- **One validator, two forms.** Basic and Advanced are applied separately (two forms = two error maps and two independent echoes, §5), but both are validated against the COMBINED state "config + store + form values" — cross-checks (S1–S4 ≥ 12 when HPK is set, Jmin ≤ Jmax, H1–H4 overlap) apply regardless of which form was submitted.
- `restart_ack=1` is mandatory only when `Address`/`MTU` changed (class (b)); otherwise — a validation error `restart_ack` → `err.server.restart_ack`. Without confirmation the file is NOT touched.
- Unknown form fields are ignored. `protocol_version` and a separate "CPS" parameter **do not exist** as AWG config parameters (`protocol_version` is `vpn://` export metadata, §11.3; "CPS" is the value format of `I1`–`I5`): a POST with them changes nothing.
- Mutation order: validation → config write → application → store commit. A repeated POST without changes is a no-op (303, no application events).
- **Interface lifecycle:** `/server/interface/stop|start` reuse the official `awg-quick down/up` mechanisms of `internal/awg` (`InterfaceDown`/`InterfaceUp`, the same path as the controlled restart) under the shared `confMu` that serializes restarts and config writes; the firewall part of `start.sh` is never executed (the 8 official iptables rules are not duplicated, §12.3). The action follows the probe: present → stop, confirmed absent → start; an unavailable probe refuses it (no claim, no action, §3.4). While the VPN interface is down the panel keeps serving and client records/configuration are untouched. GET on these paths is 405 (POST-only patterns).
- **Port:** changing `ListenPort` is applied to the live interface, but does NOT change docker's `-p` publication — the new port must be published when the container starts (`AWG_SERVER_PORT=… scripts/run-container.sh`, deviation #10 in §2 of integration-decisions). The UI does not offer "restart the container" — this is an environment condition.
- **Initial setup (one channel):** `POST /server/init` is the main clean-install initialization path — it creates the server keys and `awg0.conf` from the baked image defaults (the `configure_container.sh` semantics mirrored in the panel, integration-decisions §1/§2) and brings `awg0` up in place, without a container restart. The entered `listen_port` must equal the published Docker UDP mapping (the same environment condition as deviation #10). `scripts/init-container.sh` on the host remains the fallback channel; a fresh install uses exactly one channel to create the state — never the host script and the button concurrently. Once a valid config exists (by either channel), `POST /server/init` never regenerates anything: already-up → no-op, down → interface-up only. Key files without a config, and a malformed config, are refused without overwrite. Migration scenario: `tests/e2e-stage7.sh`.

### 12.3 Parameter classification and application (as built, 24.11.2026)

| Class | Parameters | Mechanism |
|---|---|---|
| **(a) live** | `ListenPort`, `Jc/Jmin/Jmax`, `S1–S4`, `H1–H4`, `I1–I5`, `HeaderProtectionKey`, `ContentPaddingAddition`, `RekeyAfterTime`, `RekeyTimeout`, `RejectAfterTime`, `KeepaliveTimeout`, `MaxHandshakeAttempts`, `RandomTrailers`, `DisableCookies` | atomic write of `awg0.conf` → `awg syncconf awg0 <(awg-quick strip …)` → store commit; reflected in `awg show awg0` immediately |
| **(b) restart** | `Address`, `MTU` (awg-quick special keys: `awg-quick strip` drops them before setconf) | config write → **`awg-quick down` + `awg-quick up`** → store commit; event `interface_restarted`; warning in the data (`restart_ack`) |
| **(c) client-affecting** | `dns`, `endpoint` (they are NOT in the server `[Interface]`) | store `settings` commit only; affects future `.conf`/`qr`/`vpn://`/zip exports |

**Firewall idempotency:** a restart performs ONLY `awg-quick down/up` and does not touch `start.sh`/`iptables`. The official 8 rules (6 filter + 2 nat) remain identical and are not duplicated — `iptables -A` in the official `start.sh` is not idempotent, while `upstream/awg/*` is unchanged (byte-for-byte). Proof — e2e: 8 rules before and after an MTU change, client peers intact (`.conf` byte-for-byte).

**Traffic limits after restart:** `server.Options.AfterRestart` invokes `traffic.RestoreAfterRestart`; a hook failure does not roll back applied settings but writes `server_apply_failed` (detail `after_restart_hook`). See §13.3 for restoration behavior.

**Subnet policy:** changing the NETWORK/prefix length is rejected (`err.server.subnet_locked`): the container's firewall rules contain a subnet literal substituted at image build time (integration-decisions §2/§5), and `start.sh` cannot be changed/repeated. Only the server address can be changed **within the same subnet** (`10.8.1.0/24 → 10.8.1.1/24`) — the host part is excluded from allocation by the client allocator.

**Server address occupancy:** changing `Address` is rejected (`err.server.address_in_use`, field `address`) if the new address is occupied by any client — a store record, `AllowedIPs` of an awg0.conf `[Peer]` section, or (when polling succeeded) a live interface peer: a collision between the interface address and a peer route silently breaks the client (Stage 3 invariant, reverse direction M1). The check uses **the same mechanism as the allocator** (`clients.UsedIPs`, §11.1, including the boundary "an unavailable runtime poll does not add participants") — occupancy policy is not duplicated by a second owner. It triggers only on an actual `Address` change: occupancy of the effective address does not block editing other form fields. The config/store/poll snapshot is consistent under the shared `confMu` (as in `Create`/`Reconcile`, §3.4); a refusal — validation class (200 with `Errors`, §11.2), the file and interface are not touched.

### 12.4 Validation (before application; catalog keys in BOTH languages)

Changing a shared `S1`–`S4` or `H1`–`H4` parameter requires `compatibility_ack=1` in the Advanced form. The domain service rejects an unconfirmed change before writing configuration or calling `syncconf`. Existing clients must update their configuration. Other Advanced edits do not require this acknowledgement.

Field values are not substituted into error texts (§13). The code registry is `server.AllValidationCodes`; the linkage "code ↔ key in both catalogs" is checked by a test.

| Field | Rule | Code |
|---|---|---|
| `listen_port` | integer 1–65535 | `err.server.port` |
| `address` | IPv4 + prefix 1–30, format `a.b.c.d/n` | `err.server.address` |
| `address` | network/prefix are not changed (policy §12.3) | `err.server.subnet_locked` |
| `address` | on change: the address is not occupied by a client — store, `AllowedIPs` of a `[Peer]` conf section, or (when polling succeeded) a live peer; the same mechanism as the allocator (§11.1/§12.3) | `err.server.address_in_use` |
| `mtu` | empty (awg-quick default) or an integer 576–9000 | `err.server.mtu` |
| `dns` | empty or 1–2 IPs separated by commas | `err.server.dns` |
| `endpoint` | empty or `host[:port]` without a scheme (the same parsing as `SERVER_ENDPOINT`) | `err.server.endpoint` |
| `restart_ack` | mandatory when `Address`/`MTU` changes | `err.server.restart_ack` |
| `Jc` | integer 0–128 | `err.server.jc` |
| `Jmin`,`Jmax` | integer 0–1280 and `Jmin ≤ Jmax` | `err.server.junk_size` |
| `S1`…`S4` | integer 0–65535 (uint16) | `err.server.padding` |
| `S1`…`S4` | when HPK is set, ≥ 12 (for HPK regeneration — by the target state: check before key generation, §12.5) | `err.server.s_min` |
| `H1`…`H4` | `a` or `a-b` (uint32, a ≤ b); ranges do not overlap | `err.server.header` |
| `ContentPaddingAddition`, timing parameters | `a` or `a-b`, 0–65535 (uint16) | `err.server.range` |
| `RandomTrailers`, `DisableCookies` | `on` / `off` or empty (the form's "—" option = "not set"); an empty value is allowed only when the parameter is currently absent from the config (the general rule for any Advanced parameter below, `err.server.required`), a non-empty value is strictly `on`/`off` | `err.server.toggle` |
| `I1`…`I5` | empty or CPS tags `<b 0x..>`,`<r N>`,`<rd N>`,`<rc N>`,`<t>` without garbage, at most 65535 bytes in total | `err.server.cps` |
| any Advanced parameter | empty is not allowed if the parameter is currently set in the config (otherwise syncconf would leave the device's old value → conf↔runtime drift); exception — `I1`…`I5` (commented out server-side) | `err.server.required` |
| `confirm` (HPK form) | must be `regenerate` | `err.hpk_confirm` |

Boundary sources (primary sources): `amneziawg-tools src/config.c` (config parsing: uint16 parameters, `u16/u32_range_from_string`, `parse_key` = base64 32 bytes, booleans on/off, dropping `#` lines), `amneziawg-go device/uapi.go` (device parsing: H1–H4 overlap forbidden, S1–S4 ≥ 12 when HPK is set), the amneziawg-go README (CPS tags, `Jmin ≤ Jmax`, HPK = `awg genkey`), the AMG module/GL.iNet documentation (Jc ≤ 128, Jmin/Jmax ≤ 1280).

### 12.5 HeaderProtectionKey (§5.1, §16.9)

- **Initialization:** the key is generated by the official `awg genkey` during initial setup — either channel (the panel button `POST /server/init`, §12.2, or the fallback `scripts/init-container.sh`) — and lives in `[Interface]` of `awg0.conf`; it enters client `.conf`/QR/`vpn://` during export (§11.3) — both sides are synchronized by a shared source.
- **Regeneration** — only `POST /server/hpk` with confirmation `confirm=regenerate` (without confirmation — `ErrHPKConfirm`, the config is not changed): **pre-validation** of the effective state with `hpkPresent=true` (the same rules as §12.4 for the Advanced form: `S1–S4 ≥ 12`; refusal — validation class, error `err.server.s_min` on the `_form` field of the HPK form, nothing is generated or written) → `awg genkey` → write `[Interface]` → `syncconf` (applied live) → event `hpk_regenerated` (Detail — the number of clients needing reissue) + `flash.hpk_regenerated` (level `warning`). If counting clients is unavailable (store read failure), the key is still regenerated, and the event `hpk_regenerated_count_unknown` is written (Detail `—`, no numeric fact, §3.4) — "no data" ≠ "0".
- **UI-layer warning (mandatory):** HPK must match on both sides — after regeneration **all previously issued client configurations, QR codes and `vpn://` links become obsolete**; clients must fetch their configuration again. The regeneration form renders this warning next to the button; the key is not substituted into the warning text.
- There is no automatic "runtime ≠ store" synchronization for HPK: the source of truth is the config's `[Interface]`.

### 12.6 DNS/endpoint source for export (clarification to §11.3)

- `endpoint` — the panel setting `settings["server.endpoint"]` (`host[:port]`); if the key is absent — the initial value from the `SERVER_ENDPOINT` env; an empty value of the saved setting = export unavailable (409 `err.endpoint_unset`, §11.2). The port is still: override `endpoint:port`, otherwise `ListenPort`.
- `dns` — the panel setting `settings["server.dns"]` (`"ip1, ip2"`); empty/absent → the official client defaults `8.8.8.8`/`8.8.4.4` (§11.3). DNS is not written to `awg0.conf`.
- `mtu` — in the server config's `[Interface]` (class (b), §12.3); it is not carried into the client `.conf` (§11.3: `mtu` is not serialized in `vpn://`).

### 12.7 Events (i18n linkage)

New types (registry `store.AllEventTypes`; the linkage "type ↔ `event.<Type>` key in BOTH catalogs, exactly one `%s`" is checked by a test):

| Type | Severity | Detail (language-neutral) |
|---|---|---|
| `server_settings_applied` | info | list of applied parameters (`ListenPort,MTU,dns,endpoint`) |
| `hpk_regenerated` | warning | number of clients whose configs must be reissued |
| `hpk_regenerated_count_unknown` | warning | `—`: the key was regenerated but client counting is unavailable (no numeric fact, §3.4) |
| `interface_restarted` | warning | parameters that required a restart (`Address,MTU`) |
| `server_apply_failed` | error | operation name (`settings`, `advanced`, `hpk_apply`, `after_restart_hook`, …) |
| `server_initialized` | info | `listen_port` of the created config, or of the existing config for the interface-up-only path |

### 12.8 Deployment boundaries

The panel does not recreate the Docker container or change its published port. Initial setup (§12.2) likewise creates state in place in the data volume; the entered port must already match the publication. Shaping restoration is described in §13.3. See integration decisions for the subnet and firewall constraints.

## 13. Limits/Quota (Stage 5, package 5.1)

**Status:** binding contract for zone 5.1 — the limits domain (`internal/tc`,
`internal/traffic`), its store model and HTTP layer. Sections §1–§12 are not
changed; HTML page templates, labels and columns are zone 5.2
(the data model for them is fixed here). Mutations are POST only, everything is
behind `requireAuth`; GET changes nothing (technical specification §7.3).

### 13.1 Data model (Go API)

```go
web.ClientRow += DownMbps, UpMbps int            // speed limits, 0 = no limit (§6.1)
                + Quota web.QuotaInfo            // quota (§6.2)
                + UploadBytes, DownloadBytes uint64 // the same counters in client labeling
web.QuotaInfo{ Configured bool; LimitBytes, UsedBytes, RemainingBytes uint64;
               Percent int; Period string /* daily|monthly|none */;
               Warned, AutoDisabled, Restored bool }
web.LimitsForm{ ID, DownMbps, UpMbps string; Errors map[string]string }  // echo, §5
web.QuotaForm { ID, LimitGB, Period string;   Errors map[string]string } // echo, §5
web.TrafficStats += CountersOK bool             // false → zeros are not presented as fact (§3.4)
```

- **Directions (measured 24.11.2026):** `awg show <iface> transfer` — the first
  field `rx` = received from the peer = **client Upload**, the second `tx` = sent to
  the peer = **client Download**. `ClientRow.RXBytes/TXBytes` keep the
  interface labeling (for "RX/TX" templates), `UploadBytes/DownloadBytes` —
  the ready client labeling (Upload = rx, Download = tx): the UI must
  label columns truthfully, without inversion.
- `QuotaInfo.UsedBytes` — **the quota accounting base: used = rx + tx** (the total
  volume of transferred data, owner decision). Accounted bytes are the internal
  IP packet + 32–44 bytes/packet (bulk-TCP ≈ **+6.14 %** over application bytes;
  the external 28 bytes/packet are not included). `RemainingBytes` = 0 when exhausted
  (without overflow); `Percent` = floor(`used` × 100 / `limit`) when
  `Configured` (any `limit` > 0 — sub-GB limits are legal, no panic);
  it may exceed 100 — the template clamps the bar.
- `Warned` — the `store.QuotaWarnPercent` threshold (80 %) was reached, **at most one
  warning per period: when the limit is crossed in a single tick, warn is deliberately
  suppressed — only `quota_exceeded` is written, 0 warnings**;
  `AutoDisabled` — auto-disabled by quota;
  `Restored` — access was restored manually: repeated auto-disable is suppressed
  until the end of the period, and the counters were NOT reset.
- The `LimitsForm`/`QuotaForm` forms echo like `MetaForm` (§11.1):
  the template renders them only in the row with the matching `ID`, each form has its own `Errors`
  map, `"_form"` — a message above the form.

### 13.2 Domain and rules (§6)

- **Speed limits** (`store.Limits`): `down_mbps`/`up_mbps`, integer
  0..10000, 0/empty = no limit for that direction; directions are independent (§6,
  criterion 15.8); `enabled` = at least one limit is set; `class_id` — the minor
  of the HTB class (1..0xFFF), assigned once at the first limit and stored —
  the class/filter in the kernel is addressed by it (0 = not assigned, assigned at the first
  application). Changing a limit **does not recreate the client**: `.conf`,
  pubkey and peer are not touched — del+add of one client's class is applied
  (other classes and qdiscs are not changed).
- **Quota** (`store.Quota`): the limit is in **GB = 10^9 bytes**; the period is
  `daily|monthly|none`. Reset — its own time logic (§6.4),
  calendar day/month in the process locale (container TZ), performed
  INSIDE the `ApplyTick` transaction before accruing deltas and evaluated for
  **all** clients with a quota, not only those in the polling batch (a client without a
  peer — including an auto-disabled one — is reset by time in the same way; deltas
  are accrued only from an actual poll): used → 0, `warned`/
  `restored` are cleared, `period_start` = now, event `quota_reset` (only if
  there was something to reset); **`auto_disabled` is preserved on reset — access
  is restored manually** (§6.2). `none` — no reset.
- **Accumulation (§6.3):** in-memory counters are zeroed by `awg-quick
  down/up` and `docker restart`. The saved base is stored (`counters`), on
  each tick a delta is added: `delta = new − saved`, and when
  `new < saved` (reset) — `delta = new` (only traffic after the reset is considered new,
  the accumulated value is preserved). The first poll of a client is a baseline
  with no accrual. Peer disable: `used ≥ limit` without `restored` → one
  A4 transaction (`quota_exceeded` + flag), the actual disable — after
  commit (A7); the blocking condition is a STATE: while `used ≥ limit &&
  !restored && enabled`, the tick repeats the actual disable (retry after an
  application failure).
- **Warn — at most one per period; when the limit is crossed in a single tick, only `quota_exceeded` is written, warn is deliberately suppressed.**
- **Manual restore** (§6.2): clears `auto_disabled`, sets
  `restored` ONLY if the volume is still exhausted (otherwise it is an ordinary forced
  enable), returns the peer, writes `client_restored`; counters are not touched;
  a repeat without changes is a no-op. The same is done by an ORDINARY client enable
  in the auto-disabled state — the single path back (§6.2); bulk-enable — element by element.
- **Tick cadence — 5 s** (`traffic.DefaultInterval`): the minimum of the 5–15 s guideline;
  quota overshoot between polls ≤ rate×5 s (5 Mbit → ≈3.1 MB, 0.3 % of a
  1 GB quota); two exec series per tick ≈ 20 ms; the same tick samples history
  (5 s × 24 h = 17 280 points ≤ the 50 000 limit). Speed = delta/time.
- **Mutation errors** (§11.2): validation → `traffic.FieldErrors`
  (codes only from `AllValidationCodes` = `err.required`, `err.form`) → 200 with
  the source form's Errors (echo); unknown id → 404;
  `traffic.ErrMutationFailed` (store commit failure or tc application after
  repair) → 200 with `_form` = `err.apply_failed`; otherwise → 500.

### 13.3 tc chain (`internal/tc`, measured mechanics 24.11.2026)

| Direction | Chain |
|---|---|
| Download (`down_mbps`) | HTB root on awg0 (`handle 1:`) + u32 `match ip dst <ip>/32` → class `1:<minor>` |
| Upload (`up_mbps`) | ingress awg0 → per-client u32 `match ip src <ip>/32` → mirred redirect to IFB → HTB root on IFB + u32 src → class |

- Unclassified traffic goes to the HTB direct queue (`default 0`) and is NOT
  shaped — the "no limit" semantics; there is no catch-all class.
- IFB `awg0ifb0`: created in the application step, **txqueuelen=200 immediately after
  `ip link add`** (the default 32 drops packets); the step is self-contained — IFB survives
  `awg-quick down/up`, but not a container restart.
- Idempotency: all filters have an explicit handle `800::<minor>` (a duplicate is
  rejected by the kernel, not copied); `class add`/`qdisc add` refuse a duplicate → only
  **del+add** (`qdisc replace` does not work for HTB);
  the filter is deleted BEFORE the class (the class is "HTB class in use"); `del` of a missing
  object is ignored. Repeated application → exactly 1 qdisc / 1 class /
  1 filter per chain. `quantum 9000` is set explicitly (suppresses the sch_htb warning,
  quantum ≥ MTU); `burst` — iproute2 auto-calculation (verified on
  1 Mbit–10 Gbit: traffic passes).
- **Restoration (§6.4/§15.11):** (1) hook `server.Options.AfterRestart` →
  `traffic.RestoreAfterRestart` (events `tc_restored`/`tc_restore_failed`;
  a hook failure does not roll back settings; `server_apply_failed`
  detail=`after_restart_hook` is written by server); (2) the startup tick after
  reconciliation; (3) comparison on every tick: poll qdisc/class/filter and compare
  the set of minors with the expected one (enabled clients with limits) → a full
  Restore on mismatch (covers a manual `awg-quick down/up`, client enable/
  disable/delete and partial failures). An unavailable poll — no conclusions and no events. Enable/disable/delete is applied to the chain on the nearest tick (≤5 s); an explicit limit change is applied immediately.
- Events: a restore failure — exactly one `tc_restore_failed` per series
  (otherwise the tick would write it every 5 s); each actual restoration —
  `tc_restored` with the number of clients; a failed limit application —
  `tc_apply_failed` (Detail — the operation).

### 13.4 Routes

| Method | Path | Form fields | Success | Error |
|---|---|---|---|---|
| GET | `/clients` | — | 200 `ClientsData` (limits/quota columns are populated by the model) | — |
| POST | `/clients/{id}/limits` | `down_mbps`, `up_mbps` | **303 → `/clients`** + `flash.saved` | validation → 200 `Limits.Errors` (echo `DownMbps`/`UpMbps`); 404; `_form` = `err.apply_failed`; otherwise 500 |
| POST | `/clients/{id}/quota` | `quota_gb`, `period` | 303 + `flash.saved` | validation → 200 `Quota.Errors` (echo `LimitGB`/`Period`); 404; `_form`; 500 |
| POST | `/clients/{id}/quota/restore` | — | 303 + `flash.client_enabled` (without auto-disable — no-op, no event) | 404; `_form` = `err.apply_failed`; 500 |

`{id}` — 16 hex, otherwise 404 (as in §11.2).

### 13.5 Events (i18n linkage, registry `store.AllEventTypes`)

| Type | Severity | Detail (language-neutral) |
|---|---|---|
| `limits_changed` | info | `down/up` Mbit/s (`5/0`) |
| `quota_warned` | warning | `used/limit` bytes (existing type) |
| `quota_exceeded` | error | `used/limit` bytes — quota exhausted, auto-disable (**renamed** from `quota_auto_disabled`, the catalog key was replaced) |
| `quota_reset` | info | period name (`daily`/`monthly`) |
| `client_restored` | warning | `used/limit` bytes |
| `tc_apply_failed` | error | operation (`restore`/`apply`), `client_id` is set |
| `tc_restored` | info | number of clients |
| `tc_restore_failed` | error | operation (`after_restart`/`reconcile`/…) |

## 14. Monitoring (Stage 5, package 5.1)

**Status:** binding contract for zone 5.1 describing Monitoring data and retention
settings (§10). The current UI polling uses the protected HTML route
`/monitoring/fragment` (§14.2). Sections §1–§13 are not changed; the
`/monitoring` template and labels are zone 5.2.

### 14.1 Go API

```go
web.MonitoringData{ Base; RuntimeOK bool; Interface web.MonitorInterface;
                    Server web.TrafficStats; Clients []web.MonitorRow;
                    History []web.MetricPoint; HistoryInterval time.Duration;
                    OnlineThreshold time.Duration; GeneratedAt time.Time }
web.MonitorInterface{ Known bool; Present bool; Name, ListenPort string; Peers int }
web.MonitorRow{ ID, Name, VPNIP string; Enabled, PeerPresent, Online, HandshakeOK bool;
                LastHandshake time.Duration; UploadBytes, DownloadBytes uint64;
                UploadBps, DownloadBps uint64; CountersOK bool;
                RateAvailable bool; RuntimeUploadBps, RuntimeDownloadBps uint64 }
web.MetricPoint{ Ts time.Time; RxBps, TxBps uint64 }
web.SettingsMonitoringForm{ OnlineThresholdSeconds, MetricsRetentionHours,
                            MetricsMaxPoints, EventsRetentionHours,
                            EventsMaxItems string; Errors map[string]string }
```

- `Upload*/Download*` in rows — client labeling (§13.1); `Server`
  (`TrafficStats`) — interface rx/tx, `CountersOK=false` → "—".
- `MonitorInterface.Known` — the probe confirmed the interface's presence or absence
  (`Known=true, Present=false` — confirmed absence; `Known=false` —
  a probe error, state unknown).
- `MonitorRow.RateAvailable` — this client's own runtime-counter window
  allows calculating a speed; `RuntimeUploadBps`/`RuntimeDownloadBps` —
  measured speeds (client labeling, §13.1), unlike
  `UploadBps/DownloadBps` — speeds since the previous accounting tick.
- `OnlineThreshold` — the effective "online" threshold (§4.2), the setting
  `clients.online_threshold_seconds` (closing N2: the threshold is UI-accessible, §14.3).
- `History` — a short window: the last **720** points (1 h at a 5 s tick);
  the full storage volume is limited by retention settings (prune A5 in the store).
- `HistoryInterval` — the sampling cadence (chart time axis);
  `GeneratedAt` — assembly time (polling badge).

### 14.2 Routes

| Method | Path | Fields | Success | Error |
|---|---|---|---|---|
| GET | `/monitoring` | — | 200 `MonitoringData` (read-only) | store failure → 500 |
| GET | `/monitoring/fragment` | — | 200 HTML fragment for UI polling, `Cache-Control: no-store` | store/render failure → 500 |
| POST | `/settings/monitoring` | `online_threshold_seconds`, `metrics_retention_hours`, `metrics_max_points`, `events_retention_hours`, `events_max_items` | **303 → `/settings`** + `flash.saved` (`PutSettings` batch, one A7 transaction) | empty → 200 `Monitoring.Errors[field]` = `err.required`; out of range/not a number → `err.form` (echo preserved); otherwise 500 |

Both GET routes are protected by `requireAuth` and only read data. The page
remains a full server-rendered HTML page without JavaScript; with JavaScript,
polling uses a separate HTML fragment `/monitoring/fragment`.

### 14.3 Threshold and retention settings (§10, §15.12)

| Form field | settings key | Range | Default |
|---|---|---|---|
| `online_threshold_seconds` | `clients.online_threshold_seconds` | 5–86400 | 180 |
| `metrics_retention_hours` | `metrics.retention_hours` | 1–2160 | 24 |
| `metrics_max_points` | `metrics.max_points` | 60–500000 | 50000 |
| `events_retention_hours` | `events.retention_hours` | 1–8760 | 720 |
| `events_max_items` | `events.max_items` | 100–200000 | 5000 |

The defaults are the same variables the store applies in prune (A5: append + prune
in one transaction); an invalid setting value → the default (policy does not
break). Dashboard receives `TrafficStats` from the tick snapshot (`CountersOK` =
poll freshness, §14.1).

### 14.4 Presentation integration

The Monitoring page polls `GET /monitoring/fragment`. The Clients and Settings forms and localized UI states follow the presentation contract.

## 15. Backup (Stage 6, package 6.1c)

**Status:** binding contract for zone 6.1c — the HTTP layer for archive download and restore + integration (technical specification §11, §13, §15.13). Sections §1–§14 are not changed; existing sections are not edited. The archive format and the `Build/Validate/Restore` mechanics are described in the `internal/backup` code (packages 6.1a/6.1b); the backup/restore UI templates on `/settings` are zone 6.2.

### 15.1 Routes

| Method | Path | Form fields | Success | Error |
|---|---|---|---|---|
| GET | `/settings/backup` | — | **200 `application/zip`**, `Content-Disposition: attachment; filename="amnezia-backup-<TS>.zip"`; `<TS>` = UTC in the format `20060102T150405Z` (deterministically formattable); headers **`Cache-Control: no-store`** and **`Pragma: no-cache`** (SEC-3: the archive contains private keys; the same headers on client exports `.conf`/QR/`vpn://`/ZIP) | anonymous → 303 `/login?next=…` (requireAuth); environment file missing (`fs.ErrNotExist`: no `awg0.conf`/keys) → **409** + `err.no_config`; otherwise → 500 (details in the log) |
| POST | `/settings/restore` | `multipart/form-data`: `file` (ZIP), `confirm` (= `restore`) | **303 → `/login?restored=1`** (sessions terminated, flash unavailable) | validation refusals → **200 `SettingsData`** with `Backup.Restore.Errors["_form"]` (see §15.3); config application refusal → **303 → `/login?restored=1&apply_failed=1`** (see §15.5) |

- **Multipart choice** (rather than raw body): restore is a form on `/settings`,
  the browser must send the file and `confirm` in ONE post without JS
  (enctype=`multipart/form-data`, precedent `confirm=regenerate` for HPK,
  §12.5); raw body would require moving the flag into a header/query and separate
  client code, while `<form>` and `curl -F` with multipart work the same way.
- Request size limit — 64 MiB (archive) + 1 MiB multipart framing;
  exceeding it → validation refusal `err.restore_too_large` (before mutations).
- GET is read-only (invariant: the store fingerprint does not change, pinned by
  a test); POST is destructive, only behind `requireAuth`.
- Archive composition and contents are NOT logged on either GET or POST (technical specification §11/§13):
  logs contain only the operation, result, response size and error description
  (`backup` errors carry the operation/file name, but not file data).

### 15.2 Go API (page data, for package 6.2)

```go
web.SettingsData{ …; Backup web.BackupInfo }        // new field §15
web.BackupInfo{ DownloadPath string;                // "/settings/backup"
                Restore      web.RestoreForm }
web.RestoreForm{ Confirm bool;                      // checkbox echo (input is not lost)
                 Errors  map[string]string }        // key "_form" (§5)
web.LoginData{ …; Restored, ApplyFailed bool }      // query markers after 303 (§15.4)
```

- `Backup.DownloadPath` is always populated (the "Download backup" link is visible even without
  errors); the restore form template: `<form enctype="multipart/form-data"
  action="/settings/restore" method="post">`, the `file` field + the `confirm`
  checkbox value=`restore`, rendering `Restore.Errors["_form"]` by analogy with
  `fieldError` §5.
- **`confirm` semantics:** a checkbox with value `restore` (like `regenerate` for HPK,
  §12.5). Submitting without confirmation is a form validation refusal, no
  mutations; the `Confirm=true` echo is preserved on a refusal after confirmation.

### 15.3 Error classes of POST /settings/restore (three classes §11.2)

- **Validation** (refusal BEFORE any mutations, `Validate` phase): missing
  `confirm`; file not attached/empty; size limit exceeded; corrupted ZIP;
  unknown `format_version`; incompatible `schema_version`; violations
  of composition/paths/snapshot (classes of the `backup` package); **unpacking
  budget exceeded** — each `c.Size` ≤ **64 MiB** (`PerEntrySizeCap`) and the sum
  of `c.Size` ≤ **128 MiB** (`TotalSizeCap`), checked BEFORE reading components
  (the manifest is controlled by the loader — false sizes do not reach the
  memory read); **hook keys in the archive's `awg0.conf`** — `PreUp`/`PostUp`/`PreDown`/
  `PostDown` in any section (canonical parsing `Key = Value`, comments `#`
  are not counted as keys; SEC-1: `awg-quick` executes them as root — the check is at
  the archive trust boundary, the live config is not parsed by this rule) — the refusal
  carries the distinguishable class `backup.ErrHookKeys` and its own key
  `err.restore_hooks`. → **200** with the `/settings` page
  and `Backup.Restore.Errors["_form"]` — exactly ONE translated
  message (`err.restore_confirm` / `err.restore_no_file` /
  `err.restore_too_large` / `err.restore_invalid` / `err.restore_hooks`),
  **without leaky details** (technical specification §13: refusal details — log only). Invariant: the store and the state directory
  are **byte-for-byte** unchanged; sessions are alive.
- **Known operational:**
  - config application refusal after a successful `Restore` (`awg-quick up` failure) →
    **303 → `/login?restored=1&apply_failed=1`** + event
    `backup_apply_failed` + details in the log (see §15.5);
  - GET without environment files → 409 `err.no_config` (§15.1 table).
- **Unexpected** (file operation failure in the application phase, store failure) → 500,
  details in the log; residual window — see §15.6.

### 15.4 Operation order, exact set replacement, sessions, 303

Order of POST `/settings/restore` (behind `requireAuth`):

1. **Validation without mutations** — `backup.Validate`: full archive verification before
   any disk/store change (otherwise "corrupted archive → byte-for-byte" is impossible).
2. **Exact replacement of the managed set** (owner decision): under the shared
   `confLock` (the same read-modify-write mutex for `awg0.conf` as in clients/server,
   technical specification §3.4), files of the managed set
   (`awg0.conf` + `*.key`) that are **ABSENT from the archive** are removed from the state
   directory — extras first, then the archive is applied, so that no "foreign PSK"
   remains. Other files in the directory (metrics, bootstrap token, etc.) are not
   touched. Then `backup.Restore`: files (tmp+rename 0600) → `store.Replace` in one
   transaction.
3. **Cache/token consistency with the restored store** (S6-3): `Replace`
   recreates all buckets, including bootstrap, so immediately after a successful
   `backup.Restore` and BEFORE session invalidation the same sequence as on
   startup is performed (`cmd/panel/main.go` → `panel.New`): `EnsureBootstrapToken`
   (without admin — a new token in store+file; with admin — removal of file remnants)
   and recalculation of the `bootstrapped` cache from `hasAdmin`. Otherwise a snapshot without admin
   would leave the cache `true`: the gate would lead to `/login`, while `POST /setup` returned 500
   "record missing" until restart. A step failure — an honest 500 with live
   sessions, the repeat is idempotent.
4. **Invalidation of ALL sessions, including the current one** — replacing the in-memory store
   SCS (the `contextKey` context is preserved so that in-flight requests do not crash):
   all previously issued cookies are unknown to the new store → anonymous → `requireAuth`.
   **Flash after invalidation is unavailable** (session data is dead) — therefore
   success and partial refusal are answered with 303 carrying **query markers without secrets**;
   the static hint on `/login` is rendered from `LoginData.Restored` /
   `LoginData.ApplyFailed` (template zone — package 6.2):
   - success → **303 `/login?restored=1`**;
   - application refusal → **303 `/login?restored=1&apply_failed=1`**.
5. **Applying the restored config** by the standard protocol: a controlled
   `awg-quick down/up` (`awg.Runtime.RestartInterface`, under the same
   `confLock` — like `server.commit`), then the tc chain through the existing hook
   `traffic.RestoreAfterRestart` (no new tc logic; on its failure the chain
   is completed by the `ReconcileTC` tick, the `tc_restore_failed` event is written by the traffic domain).
6. **Peer ↔ config reconciliation** — `clients.Reconcile` (the existing
   mechanism; it takes the shared confMu itself — AFTER the lock is released; drift events are its
   authorship).
7. **Event `backup_restored`** (registry `store.AllEventTypes`, key
   `event.backup_restored` in BOTH catalogs): `Detail` — a language-neutral
   parameter, the number of clients in the restored state.
8. **303 → `/login?restored=1`** (see item 4).

### 15.5 Partiality: application refusal after a successful Restore

If `Restore` completed, sessions were terminated, but `awg-quick up` failed:

- **the store/files state is already new** — partiality is limited to applying the
  config, it is NOT rolled back;
- operational class: event **`backup_apply_failed`** (`Detail` — the step,
  `"restart"`), details in the log, response **303 →
  `/login?restored=1&apply_failed=1`** (not 500 — the refusal is known and
  observable, sessions are already terminated, the form is unavailable);
- reconciliation in this response is postponed until successful application (otherwise
  false drift: the config in the store is new, the runtime is old);
- **a repeated start is idempotent**: a repeated POST of the same archive after
  re-login does not change files/store (byte-for-byte) and, with the failure removed, completes
  normally (test).

### 15.6 Residual window (from packages 6.1a/6.1b + 6.1c integration)

- `backup.Restore`: rename is atomic per file; on failure the file set may
  become partially new, and on a `store.Replace` failure after successful files —
  files are new, the store is old (its tx rolls back entirely). Sessions at this
  stage are NOT yet terminated; the repeat is idempotent.
- Failure to delete extras — before the archive is applied: the store is untouched, some extras
  may have been deleted; sessions are alive; 500 with details in the log.
- Between session invalidation and successful config application, the store
  and files state is new, the interface still has the old configuration (see §15.5).
- The AWG kernel is not reloaded by `Restore` itself: application is a separate step
  (item 5 of §15.4); on failure — §15.5.

### 15.7 Events (i18n linkage)

New types in the `store.AllEventTypes` registry (linkage "type ↔ `event.<Type>` in
BOTH catalogs, exactly one `%s` — by a test): `backup_restored` (`Detail` —
number of clients), `backup_apply_failed` (`Detail` — operation step). Form keys:
`err.restore_confirm`, `err.restore_no_file`, `err.restore_too_large`,
`err.restore_invalid`, `err.restore_hooks` (distinguishable SEC-1 refusal:
hook lines in the archive config, class `backup.ErrHookKeys`) — in BOTH catalogs
(parity by test). The key
`err.restore_failed` is excluded from the contract and removed from both catalogs:
application refusal is post-redirect (§15.5: sessions terminated, form unavailable),
its UX is carried by `login.apply_failed_hint` via the query marker `apply_failed=1`, and
the key has no `_form` slot.

### 15.8 Verification

The Settings restore form uses `file` and `confirm` and displays `Restore.Errors["_form"]`; Login renders restored/apply-failed state. Migration scenario: `tests/e2e-stage6.sh`.

