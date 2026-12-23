# Server readiness captures

Before/after captures for the Server readiness chip fix and the interface
stop/start control.

## Readiness chips

| Pair | Before | After |
| --- | --- | --- |
| `awg0` up | `Рестарт ● Неизвестно` | `Рестарт ● Не нужен` |
| `awg0` down | `Интерфейс ● Нет опроса` | `Интерфейс ● Не обнаружен` |

## Interface control

Driven through the real UI in the capture container: the card shows
`● Работает` with `Остановить интерфейс`; the confirmation dialog is opened,
confirmed, and the page afterwards shows the flash `Интерфейс awg0 остановлен`,
`● Остановлен` with `Запустить интерфейс`, and the chips as absent/unknown.

## Method

- Readiness before: image built from `a4c0673` (master at capture time);
  after: `7c0a21f`.
- Interface control: image built from `e3f8309` (the stop control styled as a button).
- Viewport 1440x900, headless Chromium (Playwright), RU, light theme, fresh
  panel container with one synthetic interface (`awg0`, `Address 10.8.1.0/24`,
  no `MTU` line in `awg0.conf`, live MTU 1420).

## Limits

These are presentation captures from a local container render. They are not
live AWG client traffic, not cross-browser and not screen-reader evidence.
