# UI verification and measurements

This file records the latest published screenshot evidence and the layout acceptance targets. It is not a functional or presentation contract: see [template contract](templates-contract.md) and [UI contract](ui-presentation-contract.md).

## 1. Method

Capture the five authenticated pages using synthetic fixtures in Chromium/Playwright at desktop, tablet and mobile widths, in both languages and themes. Record the source commit, viewport, fixture, screenshot hashes, horizontal overflow, failed requests and console errors. Exercise loading, empty, error, disabled, long-content and keyboard states separately. Never treat a screenshot as evidence of live VPN behavior or accessibility certification.

## 2. Layout targets

### 2.1 Scope of hard numeric targets

| Metric | Hard target | Where it applies |
|---|---:|---|
| Server readiness (`.server-chips`) | ≤40px | 768/800/1024 (one row; ≤767 — 2×2 wrap) |
| Monitoring now (`.mon-strip`) | ≤64px | 1440/1024 |
| Clients table row (`.client-row`, ordinary) | ≤48px (measured 47) | ≥768, including 768 (compact row; tightened tracks whenever the measured roster container is ≤849px — the roomy tracks need 850px, e.g. 768–860, or 861/1024 where the container is only ~745/740px); a quota-warning/autodisabled row may exceed it for the visible warning reason and progress bar |
| Dashboard strip (`.dash-status-strip`) | ≤64px | 1440/1024; 861 measured 40px as table-reference |

Mobile/card layouts may wrap and grow. A compact height must not override readability, truthful states, focus, touch targets or avoidance of horizontal page overflow.

### 2.2–2.9 Historical measurements

The detailed per-viewport measurements, Settings, quota, client rows, Dashboard, traffic and tablet experiments are preserved in the [historical report at 6441f6c](https://github.com/bashrusakh/amnezia-ui/blob/6441f6c22529ec6e73082cd1357091dc63bf0f70/docs/ui-measurements.md). References to former sections 2.2–2.9 in the presentation contract refer to that snapshot; its numbers are not current measurements.

## 3. Touch targets and accessibility

Use the presentation contract as the source of requirements. The [historical report](https://github.com/bashrusakh/amnezia-ui/blob/6441f6c22529ec6e73082cd1357091dc63bf0f70/docs/ui-measurements.md#3-touch-targets) records measured targets. Verify actual clickable areas, keyboard operation and focus after changes; no new touch-device or screen-reader verification is claimed.

## 4. Contrast

The [historical contrast report](https://github.com/bashrusakh/amnezia-ui/blob/6441f6c22529ec6e73082cd1357091dc63bf0f70/docs/ui-measurements.md#4-contrast) covers selected states only. Recheck both themes and interactive states after changing colors or typography.

## 5. Screenshots and assets

The README gallery was replaced on 9 December 2026 with current captures from
the real `internal/web` templates, bundled CSS/JS, and synthetic demo data.
The source app state is commit `ec083aa94e467959f3ab7e79b817f7f0436018df`
(`master`); this documentation branch does not change app/UI code.

Published assets live in `docs/assets/screenshots/`:

- five 1440 px desktop-dark JPEGs — `dashboard` (1440×640 hero), `clients`,
  `server`, `monitoring`, `settings` (1440×900);
- five 390×844 mobile-light JPEGs for the same screens.

The Russian UI is shown because Russian is the panel's default language. The
captures use four synthetic clients (one at 85% quota), a healthy server state,
72 monitoring points with the real JavaScript chart, and real 320×320 PNG QR
thumbnails with synthetic payloads. They have no error flash, console errors,
horizontal page overflow, or broken visible images; this is
implementation-local Chromium/Playwright evidence, not production data, live
AWG/E2E, QR-scan proof, or WCAG certification.

Capture method, source template/CSS/JS hashes, limitations, and per-file
SHA-256 checksums are in
[`assets/screenshots/README.md`](assets/screenshots/README.md). 


## 6. Evidence boundaries

The gallery is synthetic and predates later application changes. It is not a new verification of subsequent commits. Older regression observations and test names are available in the [historical report](https://github.com/bashrusakh/amnezia-ui/blob/6441f6c22529ec6e73082cd1357091dc63bf0f70/docs/ui-measurements.md#6-verified-properties-and-evidence-boundaries). No fresh browser run, real AWG test, QR scan, screen-reader test, zoom test or cross-browser test was performed for this documentation cleanup.
