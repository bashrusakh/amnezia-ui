# Monitoring header captures

Before/after of the Monitoring update indicator.

| State | Before | After |
| --- | --- | --- |
| Header | `Обновлено <time>` + `Обновить` | `Обновлено <time>` only |
| Strip | freshness pill `Обновлено · 0 с назад` | no pill |

## Method

- Before: image built from `a4c0673` (master at capture time).
- After: image built from `695fe93` (the change commit).
- Viewport 1440x900, headless Chromium (Playwright), RU, light theme, fresh
  panel container with one synthetic interface and no clients.

## Limits

Presentation captures from a local container render; the strip values are
the initial snapshot, not live client traffic. Not cross-browser or
screen-reader evidence.
