# Screenshot provenance

These are the current README screenshots: the Russian UI, captured from the real `internal/web` templates, bundled stylesheet, and JavaScript with synthetic demo data.

- **Capture date:** 9 December 2026.
- **Repository state:** `docs/public-readme` worktree based on `ec083aa94e467959f3ab7e79b817f7f0436018df` (`master`). The app/UI source is identical to that commit; this branch does not change app/UI source code.
- **Language:** Russian. Russian is the panel's default UI language; English is also supported.
- **Screens:** Dashboard, Clients, Server, Monitoring, Settings.
- **Desktop:** 1440 px wide, dark theme. Dashboard is a 1440×640 hero; the other four pages are 1440×900.
- **Mobile:** 390×844, light theme, all five pages.
- **Format:** JPEG, quality 92, no post-processing.

## Source hashes

SHA-256 of the template, CSS, and JavaScript sources used for the captures:

| Path | SHA-256 |
|---|---|
| `internal/web/templates/base.html` | `9ee477458507ef70b5fc02a30b4f9ef1b54d0cc48d1022bc96e7630019b27fdd` |
| `internal/web/templates/dashboard.html` | `3b981af20588411f86b901f3f73e784e213fcabaca760516b554532171ce3322` |
| `internal/web/templates/clients.html` | `d415e7536c65fd2ee35788e857161290f07e7e69ff57e6bc27e9f3eada4456a6` |
| `internal/web/templates/server.html` | `e92f3a050d2efb8e5f7207efdbcee8b8b0b937e3b98205595e91e29573dd6e2a` |
| `internal/web/templates/monitoring.html` | `7bba71ddbc7bd4cfdc9e2ac6302858916cd441848e9a40d06cfbf2aec6688c93` |
| `internal/web/templates/settings.html` | `e910ed17f1be96d7c2fdd69041721deee9bb1c4f68d5aae9469266524e79d999` |
| `internal/web/templates/fragments/dashboard-status.html` | `235af4304751e8aa230a84b746cae13043215e63044404d35b0e3d64ed5f1fb7` |
| `internal/web/templates/fragments/monitoring-status.html` | `9b1258aaee312456a74d2d6a033df295f162ffb2ab7531275ec58d4fbf70cf7c` |
| `internal/web/templates/partials/monitoring-live.html` | `1b3bae27af61c183a55cc7b7861913825094760010de07bb13e87978fbf9fcdc` |
| `internal/web/static/css/panel.css` | `a4ebddaa651deeb179300ebaed13878643aa485a9c51a33833df4960f4190870` |
| `internal/web/static/js/panel.js` | `e56d1a21025c338400f5c45bd65d8710136ef0e7310abcbf77308053f458ab70` |
| `internal/web/static/js/clients.js` | `21717b5d3e7afd43fd7b8eae0c0a57dc79d9882c8f7b719360ffae873b7d6d56` |
| `internal/web/static/js/monitoring.js` | `beedb8c20f09d2bdd21bbda77e890bda2dddb676be71fc152a115a745919d55d` |
| `internal/web/static/js/server.js` | `c975b98fc0c75e7a06860717e697de956b5dabd01e2087d7df3fad064a724252` |

## Capture method

A temporary Go fixture server outside the repository rendered pages through the real `web.New` / `web.Site.Render` / `RenderFragment` path. It served the embedded static files and a real `monitoring-status` fragment; the page loaded that fragment through the actual `monitoring.js` polling code, which drew the 72-point SVG chart. Client QR thumbnails were served as real 320×320 PNGs generated with the project's existing `github.com/skip2/go-qrcode` dependency.

Playwright 1.60.0 with Chromium 148.0.7778.96 was used with `deviceScaleFactor: 1`, viewport screenshots at the exact sizes above, and JPEG quality 92. The browser locale was `ru-RU`.

Fixture facts:

- Four clients; one client (Anna Petrova) is at 85% of a 5 GB monthly quota, with the warning tone.
- Dashboard: 4 clients total, 3 enabled, 2 online; healthy `awg0` interface; CPU/RAM/Network metrics from the current dashboard variant; disk meter at 63%.
- Server: config found, interface available, endpoint set, restart not required — all readiness chips are green.
- Monitoring: 72 history points at a 10-second interval, 4 client rows, chart drawn by the bundled JavaScript.
- Settings: standard monitoring/retention values; panel 0.2.0; AWG runtime version shown.
- No error flashes, form errors, console errors, page errors, failed requests, horizontal page overflow, or broken visible images.

These captures are implementation-local visual evidence on synthetic data. They are not production data, not a live AWG/E2E test, not an authentication test, and not a WCAG certification. Only Chromium was used; screen readers, physical devices, QR scanning, and other browsers were not tested.

## Asset inventory

| Asset | Dimensions | SHA-256 |
|---|---|---|
| `dashboard-1440-dark.jpg` | 1440×640 | `a8ecf08fec0048b5575df34aa457c2089c9c192e1ce5bfdebd536c598894f997` |
| `clients-1440-dark.jpg` | 1440×900 | `204fb057216d7af71fb1cb6ad671456ab4a639f553906a86db10bfaf7dbf15b6` |
| `server-1440-dark.jpg` | 1440×900 | `e1b9c32520809361b38a3e74fdad0420e2fc8385107fc2fdc236f38df7c8842c` |
| `monitoring-1440-dark.jpg` | 1440×900 | `8f40e44995858cef783998d4bd790c2c8409df023e6c4241fb10b79bbb64f16d` |
| `settings-1440-dark.jpg` | 1440×900 | `e839cffc576b43e325feae13284b47530930bb6a6d9af7c07babc36156d82d4a` |
| `dashboard-390-light.jpg` | 390×844 | `1828b91481640b1446cf2fc34c366065d64f57008411ef813f3af81d6f9ae515` |
| `clients-390-light.jpg` | 390×844 | `56e993ceac523570cce8c2689523114f2edcdfc13d52dc13975d5db03d2737ea` |
| `server-390-light.jpg` | 390×844 | `f1db215be5b36c7f03fc4a6f785cab19137f2e0a21fc44ca70f8ba9ab1a75f41` |
| `monitoring-390-light.jpg` | 390×844 | `4a7e4acf62c3b932271f45243b2b2e162ff4b802d688edd134c486be0a8bb14e` |
| `settings-390-light.jpg` | 390×844 | `81f1a98ba6bbfac8079e159043bcb29e891cb8bf15e896387baea40d18d44264` |
