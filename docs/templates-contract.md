# Контракт шаблонов панели (пакет 2.2 → 2.3)

**Статус:** binding-контракт presentation-слоя Этапа 2. **Владельцы:** `internal/web` и `internal/i18n` созданы пакетом 2.2; пакет 2.3 монтирует маршруты, сессии, валидацию и бизнес-логику, используя только описанные здесь сущности. Мутации — только POST (GET ничего не меняет, ТЗ §7.3).

**Компаньон:** контракт презентации v2 после редизайна — [`ui-presentation-contract.md`](ui-presentation-contract.md): классы `panel.css`, словарь состояний, контракты экранов, адаптивность, доступность и no-JS. Он описывает только то, **как** выводится, и не авторизует функциональные изменения; функциональная истина (маршруты, методы, поля, редиректы/flash, auth/домен) — настоящий документ.

## 1. Go API

```go
site, err := web.New()                       // парсит все шаблоны; ошибка → старт запрещён
mux.Handle("GET /static/", http.StripPrefix("/static/", site.Static()))

site.RenderPage(w, status, page, lang, data)  // полная страница, буферизованный ответ
site.Render(w, page, lang, data)              // в произвольный io.Writer
site.RenderFragment(w, name, lang, data)      // HTML-фрагмент без layout (ответ HTMX)
```

- `page` — одна из констант `web.PageSetup|PageLogin|PageDashboard|PageClients|PageServer|PageMonitoring|PageSettings|PageError`; `name` фрагмента — `"dashboard-status"`. Неизвестное имя → ошибка, ответ не пишется. `PageError` — страница ошибки (§9), рендерится через `RenderPage` с `web.ErrorData` и корректным кодом ответа.
- `lang` нормализуется (`i18n.Normalize`): `"EN"`,`"en-GB"` → `en`; неизвестное → `ru` (дефолт).
- `Site` безопасен для параллельного рендера; создаётся один раз.

Данные страницы: `base := web.NewBase(page, lang, themeCookie)`, затем `base.Username`, `base.Flashes` — и структура страницы (§4). `web.NormalizeTheme(v)` → `light|dark|system` (дефолт `system`).

i18n: `i18n.T(lang, key, args...)` (fallback **lang → ru → en → ключ**, `args` — `fmt.Sprintf`), `i18n.TemplateFunc(lang)` даёт шаблонную функцию `{{t "key" args...}}`. Язык привязывается к набору шаблонов при старте — разделяемого состояния нет.

## 2. Имена шаблонов

| Файл | Роль |
|---|---|
| `templates/base.html` | Каркас (исполняется как `base.html`): `<html lang data-theme>`, head, sidebar-навигация, flash, `{{template "content" .}}` |
| `templates/partials/flash.html` | `{{define "flash"}}` — вывод `Base.Flashes` |
| `templates/{setup,login,dashboard,clients,server,monitoring,settings}.html` | Каждый задаёт `{{define "content"}}`; набор = base + partials + fragments + страница |
| `templates/fragments/dashboard-status.html` | `{{define "dashboard-status"}}` — содержимое `#dash-status` (тот же набор, что у dashboard, + отдельный фрагментный набор) |
| `templates/error.html` | `{{define "content"}}` — страница 404/500 (`Minimal`, без sidebar; текст выбирается по `ErrorData.Status`) |

## 3. Маршруты (ожидаемая разводка 2.3)

| Метод | Путь | Поля формы | Успех | Ошибка |
|---|---|---|---|---|
| GET | `/` | — | 303 → `/dashboard` (или отдать dashboard) | — |
| GET | `/setup` | — | 200 `SetupData` (только пока bootstrap не завершён) | после настройки → **404** (HTML/plain по Accept) |
| POST | `/setup` | `token`, `username`, `password`, `confirm` | **303 → `/dashboard`**: авто-вход с ротацией сессии + flash | ошибки полей/токена → 200 `SetupData` с `Errors`; повтор после настройки (гонка) → **409** plain text |
| GET | `/login` | — | 200 `LoginData` (`ShowSetupHint` = bootstrap не завершён) | — |
| POST | `/login` | `username`, `password` | 303 → `next` из сессии, иначе `/` (ротация сессии) | 200 `LoginData` с `Errors` |
| POST | `/logout` | — | 303 → `/login`, сессия инвалидирована | — |
| GET | `/dashboard` | — | 200 `DashboardData` | — |
| GET | `/dashboard/status` | — | 200 HTML-фрагмент `dashboard-status` (HTMX polling `every 10s` зашит в шаблон; GET только читает) | — |
| GET | `/clients` | — | 200 `ClientsData` (§11) | — |
| GET | `/server` | — | 200 `ServerData` (§12) | сбой store/чтения → 500 |
| GET | `/monitoring` | — | 200 `MonitoringData` (§14) | сбой store → 500 |
| GET | `/settings` | — | 200 `SettingsData` | — |
| POST | `/settings/password` | `current_password`, `new_password`, `confirm_password` | 303 → `/settings` + flash | 200 `SettingsData` с `Errors` |
| POST | `/settings/theme` | `theme` = `light\|dark\|system` | `Set-Cookie theme` + **303** → `/settings` (JS (`panel.js`) шлёт fetch и игнорирует тело; без JS — обычный redirect) | 303 с flash об ошибке |
| POST | `/settings/lang` | `lang` = `ru\|en` | `Set-Cookie lang` + 303 → `/settings` | 303 с flash |
| GET | `/static/*` | — | `StripPrefix` + `site.Static()` (листинг каталогов закрыт, `Cache-Control: public, max-age=300`) | 404 |

Уточнения решений владельца (обязательны для склейки):

- **Bootstrap-gate:** пока admin не создан, все пути уходят 303 → `/setup`, кроме самих `/setup`, `/static/*` и `/status` (последний — сохранение поведения Этапа 1).
- **`next`:** поля в форме login нет. `requireAuth` сохраняет валидный относительный путь в `/login?next=…`, обработчик `POST /login` переносит его в сессию и редиректит после входа; невалидные значения отбрасываются (анти open-redirect).
- **Rate limit входа — общий счётчик для /login и /setup:** ключевой лимит 5/мин считается по парному ключу `pair:sha256(clientIP ‖ 0x00 ‖ username)` (hex) — **один и тот же счётчик** для `POST /login` и `POST /setup`; плюс 20/мин по IP. 429 — plain text + `Retry-After`, без упоминания существования учётки.
- **Ошибки 404/500:** HTML-шаблон при `Accept`, содержащем `text/html`, иначе прежний plain text (см. §9).

## 4. Template data (структуры, поля, смысл)

Общая часть — `web.Base`: `Page` (активный пункт навигации), `Title` (перевод, из `NewBase`), `Lang`, `Theme`, `Username` (пусто на auth-страницах), `Minimal` (auth-страницы без sidebar, из `NewBase`), `Flashes []web.Flash`.

| Страница | Тип | Поля сверх Base |
|---|---|---|
| `/setup` | `SetupData` | `Token`, `Username` (остатки ввода; пароли не возвращаются), `Errors` |
| `/login` | `LoginData` | `Username`, `ShowSetupHint bool`, `Errors` |
| `/dashboard` | `DashboardData` | `Server ServerState{InterfaceUp, InterfaceKnown, Version, Uptime time.Duration, Endpoint, Port, Interface}` (`InterfaceKnown` — probe подтвердил наличие или отсутствие; false — unknown); `Traffic TrafficStats{RXBytes, TXBytes, RxBps, TxBps, CountersOK, TotalsKnown, RateAvailable, RateAt time.Time, At time.Time}` (скорость — бит/с; `CountersOK` — false: счётчики не опрашивались, нули не утверждают факту, шаблон рендерит «—» (§3.4); `TotalsKnown` — полный набор `transfer` подтверждён в снимке, false — суммы не утверждают факту; `RateAvailable` — скорость измерена окном runtime-счётчиков, false — нули не утверждают факту (§3.4); `RateAt` — время последнего измеренного окна скорости; `At` — время последнего успешного опроса счётчиков: ноль — опроса ещё не было, ненулевое при `CountersOK=false` — устаревший снимок); `Network NetworkStats{TrafficStats; History NetworkHistory{HistoryMeta{Points, LastAt}; AverageRxBps, PeakRxBps, AverageTxBps, PeakTxBps; RxBuckets, TxBuckets []ChartBucket}}` (текущие факты — те же, что у `Traffic`, для карточки; история — 50 бакетов старые→новые с общим пиком, текущее значение только при `RateAvailable`); `Clients ClientCounts{Total, Active, Online, RuntimeOK}` (`Total` — всего клиентов; `Active` — включённые (`store.Enabled`), это не «online»; `Online` — свежий handshake по `clients.List`, при `RuntimeOK=false` всегда 0; `RuntimeOK` — опрос `awg` был доступен; false — `Online` неизвестен, не «0 online»); `Events []EventItem{Ts, Severity(info\|warning\|error), Message}` (новые первыми, ~10); `System SystemStats{CPU CPUStats{Available, Percent, Cores, AveragePercent, PeakPercent, HistoryPoints, LastAt time.Time, Buckets []ChartBucket}, RAM RAMStats{Available, UsedBytes, TotalBytes, Percent, AverageBytes, PeakBytes, HistoryPoints, LastAt time.Time, Buckets []ChartBucket}, Disk DiskStats{Available, UsedBytes, TotalBytes, Percent}}` (Percent 0–100, 0 — измеренное значение; `Available=false` → «—» без meter/total; `ChartBucket{Available, Height}` — 50 точек старые→новые, `Available=false` — пропуск, `Available=true, Height=0` — измеренный ноль; `LastAt` карточки — самая новая доступная точка её истории, ноль — доступных точек нет; Disk — только текущее значение, без истории; `HistoryMeta` сети несёт только `Points`/`LastAt`, номинальное окно/интервал не передаются); `Message = i18n.T(lang, "event."+Type, Detail)` — `Event.Detail` хранит только нейтральные параметры события, полное предложение собирает каталог |
| `/clients` | `ClientsData` | Base + список клиентов, статусы и формы строки (состав — §11.1, §13.1) |
| `/server` | `ServerData` | Base + формы сервера и просмотр конфига (состав — §12.1) |
| `/monitoring` | `MonitoringData` | Base + состояние интерфейса, общие суммы/скорости, строки клиентов и история (состав — §14.1) |
| `/settings` | `SettingsData` | `PanelVersion`, `AWGVersion` (пусто → «—»), `Errors` |
| 404/500 (не маршрут) | `ErrorData` | `Status int`; `Base` — `NewBase(PageError, lang, theme)`, `Minimal=true`; `Username`/`Flashes` не заполняются |

**Порядок `Events`.** `DashboardData.Events` — **новые первыми**, ~10. Dashboard
отображает события одним проходом в переданном порядке, независимо от severity;
каждое событие показывается один раз. Известные метки severity локализованы,
неожиданное значение severity также отображается.

**Примечание (редизайн):** `TrafficStats.At`, `ClientCounts.Online` и
`ClientCounts.RuntimeOK` — presentation-факты для правдивых подписей
(time-only `HH:MM`, `monitoring.no_poll` вместо «0 online»); маршруты, домен и
формы не меняются. `System` собирает `internal/sysinfo`: CPU — дельта
`/proc/stat` за ~2s, RAM — `/proc/meminfo` (used = total − MemAvailable),
Disk — `statfs` каталога состояния AWG (host volume, не overlay); снимок
обновляется ~2s, а в полосе Dashboard перерисовывается вместе с 10s-фрагментом
`dashboard-status`. `System.CPU`/`System.RAM` несут последние снимки (не более
`sysinfo.HistorySize`); `LastAt` каждой карточки — самая новая доступная точка
её истории, а не время общего снимка. `Network.History` — последние сохранённые
точки скорости; `Points` — число включённых сохранённых точек, `LastAt` — самая
новая. Сетевые сохранённые метрики — legacy numeric projection успешно
опрошенных тиков: per-point validity у них нет, текущие значения и их
пригодность определяют `RateAvailable`/`CountersOK`/`At`, а не история. Ни
`Window`, ни `Interval` в модели больше нет; UI не заявляет номинальное окно и
полные 5 минут при короткой серии. Сбой чтения истории сети не делает Dashboard
ошибкой: текущие факты и флаги остаются, история пустая. Правила вывода —
[`ui-presentation-contract.md`](ui-presentation-contract.md) (раздел
«Представление данных»).

Template-func: `t` (перевод), `bytes` (объём → **десятичные MB/GB adaptive**: `0 MB` только для нуля, `<0.01 MB` для ненулевого <0.01 MB, `1.05 MB`, `950 MB`, `5 GB`; max 2 знака), `clientMB` (unitless-ячейки MB для заголовка `Трафик, МБ`: `0`, `<0.01`, `1.05`, `5000`; max 2), `speed` (бит/с → **Mbps-only, не более 2 знаков**: `0 Mbps`, `<0.01 Mbps`, `1.2 Mbps`, `1240 Mbps`; nonzero <0.01 не превращается в ложный `0`, юнитов bps/kbps/Gbps нет), `quotaPair` (used / limit **UNIT**, unit from limit within **B/KB/MB/GB**; step-down preserves precision only while limit stays at most four digits, otherwise nonzero rounded-to-zero used is `<0.01`; exact byte values are available through the closed native Clients quota disclosure; not more than 2 decimals; `quota_gb` remains exact/editable, e.g. `0.001`), `uptime` (0 → `—`, иначе `1d 02h 03m`), `fieldError(.Errors, name)` (nil-safe), `gbnum` (лимит квоты → точное GB-значение для `value=` формы `quota_gb` без округления и хвостовых нулей: `0`, `5`, `1.5`, `0.001`), `clientIP` (наблюдаемый `Endpoint` → host без порта — значение `IP клиента`; без порта — как есть, полный endpoint — в `title`), `onlineCount` (число online-строк `[]MonitorRow` по свежести handshake ≤ порога; Monitoring выводит `onlineCount / len`), `coarseBuckets` (presentation-only 50→25 pairwise average: available+available — rounded mean, available+missing — available, missing+missing — missing; odd tail kept). Все отображаемые quantities — max 2 decimals; form values остаются точными; в traffic displays нет KB/KiB/MiB (quota `B` — отдельно). Пустые строковые факты рендерятся как `—`.

## 5. Flash и ошибки полей

- `Flash{Level, Message}`: `Level ∈ success|error|warning|info`; **`Message` уже переведена** вызывающей стороной (`i18n.T(lang, …)`) — шаблон не переводит данные. Рендер: partial `flash` (role `status`, у `error` — `alert`, закрытие `data-dismiss` без перезагрузки). Перенос flash через POST→303 — сессия (SCS, 2.3).
- `Errors map[string]string`: **ключ = `name` поля формы** (списки в §3), `"_form"` — сообщение над формой; значение — уже переведённая строка. Рекомендуемые ключи каталога: `err.required`, `err.credentials`, `err.mismatch`, `err.token_invalid`, `err.token_used`, `err.username_taken`, `err.password_weak`, `err.current_password`, `err.rate_limited`, `err.form`. Рендер: `aria-invalid` + `aria-describedby` + `.field-error` под полем.
- **Ошибки привязываются к форме-источнику**: если на странице несколько форм с одинаковыми именами полей, у каждой формы — своя карта (и свой echo введённых значений), иначе сообщение уходит не туда и ввод теряется. На `/clients` это `Errors` (форма создания) и `ClientsData.Meta` (форма метаданных строки, §11.1); прочие страницы имеют по одной форме и обходятся `Errors`.

## 6. Cookies и тема

| Cookie | Значения | Дефолт | Флаги |
|---|---|---|---|
| `theme` | `light\|dark\|system` | `system` | `path=/`, `SameSite=Lax`, **не HttpOnly** (пишет `panel.js`), `Secure` — по схеме/`SECURE_COOKIE` (2.3) |
| `lang` | `ru\|en` | `ru` | `path=/`, `SameSite=Lax`; HttpOnly допустим (пишет только сервер) |

Механика без FOUC: сервер рендерит `<html data-theme="{cookie}">`; `system` работает в CSS через `prefers-color-scheme` **без JS**; переключатель — `panel.js` (cookie + мгновенный атрибут + `aria-pressed`, затем fetch POST) с обычным формовым POST как fallback без JS. `panel.js` также закрывает flash.

## 7. i18n-дисциплина

Все вводимые строки — через `{{t "ключ"}}` **со строковым литералом** (тест запрещает динамические ключи: они выпадают из проверки паритета). Ключи: `internal/i18n/catalog_ru.go` ↔ `catalog_en.go`, паритет enforced тестом; `<html lang>` = `Base.Lang`. Тексты, приходящие из данных (`Flash.Message`, `EventItem.Message`), переводит 2.3 через `i18n.T`.

## 8. Провенанс ассетов (одноразовая загрузка 23.11.2026, без CDN в runtime)

| Ассет | Источник | SHA-256 | Размер |
|---|---|---|---|
| `static/vendor/htmx.min.js` — HTMX **4.0.2** | `https://unpkg.com/htmx.org@4.0.2/dist/htmx.min.js` | `fd25ba3fe5e44768756f23862a6daa4f928192199a121e825e882e719bc8aabd` (SRI sha384: `6NzMyCdh08UZ4b4M17SJJKQLdDijx4z2IqqKLKD0Q/PzCFQLpFuk3konY0WgqbTy`) | 37 477 B |
| `static/fonts/InterVariable.woff2` | `https://rsms.me/inter/font-files/InterVariable.woff2` | `693b77d4f32ee9b8bfc995589b5fad5e99adf2832738661f5402f9978429a8e3` | 352 240 B |
| `static/fonts/LICENSE-Inter.txt` (SIL OFL 1.1) | `https://raw.githubusercontent.com/rsms/inter/master/LICENSE.txt` | `262481e844521b326f5ecd053e59b98c8b2da78c8ee1bdbb6e8174305e54935a` | — |
| `static/fonts/JetBrainsMonoVariable.woff2` (переменный `[wght]`) | `https://cdn.jsdelivr.net/gh/JetBrains/JetBrainsMono@master/fonts/webfonts/JetBrainsMono[wght].woff2` | `31ec365b93e4bad6f202ce23352a56d01ca4462b2afc782ed2cf6fa42ca9ac0e` | 113 672 B |
| `static/fonts/LICENSE-JetBrainsMono.txt` (SIL OFL 1.1) | `https://raw.githubusercontent.com/JetBrains/JetBrainsMono/master/OFL.txt` | `a76abf002c49097d146e86740a3105a5d00450b1592e820a1109a8c5680cd697` | — |

Примечание: релизный тег JetBrains Mono по CDN отдал 404 на woff2 — взят файл `master`-ветки (хеш зафиксирован выше). Иконки `static/svg/*` — собственные SVG; `panel.css`/`panel.js` — собственные. HTMX-расширения не подключаются (ТЗ §2.2); из HTMX используются hx-get/hx-post, замена фрагментов и polling.

## 9. Ошибки 404/500

Отдаются централизованно: `notFound` (несуществующий путь mux; `GET /setup` после настройки) и `internalError`/`recoverPanics` (500).

- **Выбор формата:** `Accept` содержит `text/html` (браузер, HTMX) → страница `web.PageError` с настоящим кодом ответа 404/500; иначе — прежний plain text (`404 page not found` / `Internal Server Error`).
- **Данные шаблона:** `web.ErrorData{Base, Status}`; `Base = web.NewBase(web.PageError, lang, theme)` — язык/тема из контекста locale/theme с фолбэком на cookie, `Minimal=true` (без sidebar), `Username`/`Flashes` не заполняются. В шаблон уходят только `Status` и ключи i18n `error.page_title`, `error.404.*`, `error.500.*`, `error.back`; детали 500 не выводятся (ТЗ §13) и остаются в лог `slog`.
- Сбой рендеринга страницы ошибки деградирует в plain text с тем же кодом (ответ уходит в любом случае).
- Прочие ошибки остаются plain text: 409 (повтор `/setup`), 429 (rate limit), 403 (cross-origin).

## 10. Не покрыто пакетом 2.2 (зона 2.3)

Маршрутизация `http.ServeMux`, сессии SCS, rate limiting входа, argon2-хеши, `http.CrossOriginProtection`, валидация полей, логика bootstrap/login/logout/смены пароля, сборка фактов Dashboard (probe `awg` + store → `DashboardData`/`EventItem`), flash через сессию, trusted proxy/`Secure` cookie, `log/slog`, логирование ошибок рендера (`RenderPage` вернёт ошибку — ответ не записан). Отдача 404/500 реализована (§9); шаблоны страниц и i18n-каталоги остаются зоной 2.2. Имена форм/маршрутов/cookie выше обязатели для склейки; изменение любого из них — возврат контракта владельцу (2.2).

## 11. Clients (Этап 3, пакет 3.1)

**Статус:** binding-контракт зоны 3.1 — доменный слой, HTTP-мутации и экспорт. Разделы §1–§10 не изменяются; настоящий раздел уточняет маршрут `/clients`, первоначально описанный в §3/§4 как заглушка: страница отдаёт `ClientsData` (HTML-шаблон и подписи колонок остаются зоной пакета 3.2). Мутации — только POST; экспорт — GET (только чтение); всё — за `requireAuth`.

### 11.1 Go API (данные страницы)

```go
web.ClientsData{ Base; Clients []web.ClientRow; RuntimeOK bool;
                 Name, Notes string;                    // echo формы создания
                 Errors map[string]string; Meta web.MetaForm }
web.ClientRow{ ID, Name, Notes, VPNIP string; Enabled bool; CreatedAt time.Time;
                PeerPresent, Online, HandshakeOK bool; LastHandshake time.Duration;
                Endpoint, AllowedIPs string; RXBytes, TXBytes uint64; CountersOK bool }
web.MetaForm{ ID, Name, Notes string; Errors map[string]string }
```

- `RuntimeOK=false` — опрос `awg show` недоступен: `Online` неизвестен и online не выводится (отсутствие опроса ≠ отсутствие подключений, §3.4). Сохранённое `Enabled` показывается независимо; неизвестный runtime показывается только для включённой записи. «Online» из store НЕ выводится: `Online = handshake ≤ порога` (порог `DefaultOnlineThreshold` = 180 s, переопределяется настройкой store `clients.online_threshold_seconds` в секундах).
- `RXBytes`/`TXBytes` — точные счётчики `awg show awg0 transfer`: **первое поле = received (получено интерфейсом awg0), второе = sent**. Направления подписаны с точки зрения интерфейса и НЕ перекраиваются в download/upload клиента — вопрос §16.4 остаётся открытым (upstream-парсер направления инвертирует; здесь этого нет).
- `Errors` — ключи полей формы **создания**: `name`, `notes`, `"_form"` (правила §5); значения уже переведены. `Name`/`Notes` — **echo** введённых значений формы создания после неудачного POST (ввод не теряется, ТЗ §9.3; при ошибке строки-действия — пустые). `Meta` (`MetaForm`) — состояние формы **метаданных** строки после неудачного `POST /clients/{id}/metadata`: `ID` — клиент-источник (пусто — состояние не задано), `Name`/`Notes` — введённые значения (echo: ввод не теряется, ТЗ §9.3), `Errors` — ключи полей этой же формы; шаблон рендерит их только в строке с `ID`, форме создания ничего не достаётся. Доменные лимиты: имя 1–64 символа без управляющих, заметки ≤1000 символов (`\n`/`\t` разрешены).
- Домен: `internal/clients.Service` (A7: запись conf → `awg syncconf` → commit store; сбой шага 1/2 → откат файла, сбой шага 3 → откат файла + повторный syncconf; непреодолимый остаток фиксируется реконсиляцией).
- Аллокация адреса (`Create`): кандидат считается занятым, если он есть в store **или** в `AllowedIPs` любой `[Peer]`-секции awg0.conf **или** (при успешном опросе) у живого peer интерфейса — занятый адрес СДВИГАЕТСЯ, легитимное создание не отклоняется (коллизия /32 молча уводит маршрут у чужого устройства, ТЗ §3.4/§4.1); недоступный опрос runtime созданию не мешает.
- Реконсиляция берёт тот же `confMu`, что и применение изменений, и держит его на чтении конфига, store и опроса интерфейса — сверка видит согласованный снимок и не пишет ложных `peer_*`-событий из переходного состояния A7.
- Статус строки сохраняет независимость сохранённого `Enabled` и runtime-фактов: при доступном runtime для включённой записи показывается peer-missing прежде offline/online; при недоступном runtime показывается «Нет опроса», а не offline. Для отключённой записи online показывается только при фактически подтверждённом свежем handshake; offline или peer-missing для неё не выводятся. Monitoring server render и polling используют одинаковый приоритет и подписи. Полные `clients.status.peer_missing` и `_hint` остаются в каталоге; короткая подпись — `clients.status.peer_missing_short`.

### 11.2 Маршруты

| Метод | Путь | Поля формы | Успех | Ошибка |
|---|---|---|---|---|
| GET | `/clients` | — | 200 `ClientsData` | — |
| POST | `/clients` | `name`, `notes` | **303 → `/clients`** + `flash.client_created` + заголовок ответа **`X-Client-Id: <16 hex>`** (ссылка на запись для HTMX) | ошибки полей → 200 `ClientsData` c `Errors` (echo `Name`/`Notes`); доменные отказы окружения → `_form` СВОИМ переведённым сообщением (`err.no_config`, `err.no_subnet`, `err.subnet_exhausted` — различимы, ТЗ §13); прочие известные операционные → `_form` = `err.apply_failed` |
| POST | `/clients/{id}/metadata` | `name`, `notes` | 303 + `flash.client_updated` | невалидный/неизвестный `id` → **404** (в т.ч. когда `id` не соответствует ни одной строке); ошибки полей → 200 с `Meta` (echo введённых `Name`/`Notes`, ошибка рендерится в форме этой строки); операционные (сбой commit store) → 200 с `Meta` (`_form` = `err.apply_failed`, echo сохраняется) |
| POST | `/clients/{id}/enable` | — | 303 + `flash.client_enabled` | 404; `err.no_config` → flash; прочие известные операционные → 200 `_form` = `err.apply_failed`; неожиданные → 500 |
| POST | `/clients/{id}/disable` | — | 303 + `flash.client_disabled` | как выше |
| POST | `/clients/{id}/delete` | — | 303 + `flash.client_deleted` | как выше |
| POST | `/clients/bulk` | `action` = `enable\|disable\|delete`, `id` (поле повторяется) | 303 + `flash.clients_bulk` (первое `%d` = выполнено, второе = запрошено); уровень flash: все ок → `success`, частично → `warning`, ни одного → `error`; `id` дедуплицируются и сортируются; при распознанном классе причины «интерфейс недоступен» у **всех** сбоев — вместо счётчиков причинное сообщение: `flash.clients_bulk_interface_unavailable` (ни одного выполненного: причина + «Изменения не применены» + счётчики `%d`/`%d`) либо `flash.clients_bulk_interface_unavailable_partial` (частичный успех: причина + счётчики, исход «Изменения не применены» не утверждается) | неизвестное `action` → `flash.error`; сбой отдельного элемента попадает в счётчики flash (частичный успех), не в 500; смешанные/нераспознанные причины сбоев остаются со счётчиками без имени причины (ложный класс не утверждается) |
| POST | `/clients/reconcile` | — | 303 + `flash.clients_reconcile` | `err.no_config` → flash; иначе 500 |
| GET | `/clients/{id}/conf` | — | 200 `text/plain; charset=utf-8`, `Content-Disposition: attachment; filename="amnezia_for_awg.conf"` | 404; `err.no_config`/`err.endpoint_unset` → **409** (перевод); иначе 500 |
| GET | `/clients/{id}/vpn` | — | 200 `text/plain; charset=utf-8`, тело = ссылка `vpn://…` (без trailing newline) | как выше |
| GET | `/clients/{id}/qr` | — | 200 `image/png`, `Content-Disposition: inline; filename="<id>.png"`; QR **кодирует полный текст клиентского `.conf`** (wg-quick INI), ECC Medium, 320×320 px, стандартная quiet-zone | как выше; переполнение ёмкости → 500 |
| GET | `/clients/zip` | — | 200 `application/zip`, `filename="amnezia-clients.zip"` | как выше |

`{id}` — 16 hex-символов (`^[a-f0-9]{16}$`); любой другой формат → 404.

Классы ошибок мутаций (единое правило для строк таблицы выше):

- **Валидационные** → 200 с картой `Errors`/`Meta.Errors` формы-источника; echo введённых значений сохраняется.
- **Известные операционные** — ровно те классы, которые домен возвращает типизированно: `ErrNoConfig`/`ErrNoSubnet`/`ErrSubnetExhausted` (собственные сообщения, см. строку create) и `ErrMutationFailed` — сбой применения A7 (запись конфига/`awg syncconf`/commit store) и сбой commit метаданных → **200 с `_form`** = переведённое сообщение (`err.apply_failed` для `ErrMutationFailed`). Для распознанного класса причины «интерфейс недоступен» (`clients.ErrInterfaceUnavailable`) сообщение называет КЛАСС причины и атомарный исход: `err.apply_failed_interface_unavailable_create` («Клиент не создан») на форме создания, `err.apply_failed_interface_unavailable` («Изменения не применены») на остальных путях, где проходит `failApply` (enable/disable/delete, restore-access из traffic); массовые операции несут тот же класс причин во flash — `flash.clients_bulk_interface_unavailable*` с сохранением счётчиков (строка `/clients/bulk`). Нераспознанные/непознаваемые причины сохраняют общий `err.apply_failed` — ложный класс не утверждается. Сырые детали (stderr команды, пути, содержимое) в ответ не попадают ни при каком классе: называется только класс причины, технические детали остаются в логе (ТЗ §13); введённые значения формы не теряются.
- **Неожиданные** (нетипизированные: битый формат `awg0.conf`, сбой чтения store, отказ генерации ключей/чтения файлов окружения до этапа применения) → **500**, детали в лог (ТЗ §13).

### 11.3 Экспорт: форматы и имена

- **`.conf`** — рендер из `upstream/awg/template.conf` (вшитая копия байт-в-байт, тест дрейфта) с семантикой `scripts/replace-vars.sh`: литеральная подстановка `$KEY`, неизвестные ключи не трогаются, строки с пустым значением выбрасываются (как `createConfig` официального клиента). Источники: клиентские ключи (store), серверный публичный ключ/PSK (файлы `*.key`), все AWG 3.x-параметры и `HeaderProtectionKey` из серверного `[Interface]` (закомментированный `I1` — по ключу `"# I1"`), адрес клиента **`Address = <ip>/32`** (подстановка `$WIREGUARD_CLIENT_IP`; `AllowedIPs` в клиентском `.conf` — литерал upstream-шаблона `0.0.0.0/0, ::/0`, байт-в-байт, закреплён `awg/export_test.go`), `Endpoint = host:port`, `PersistentKeepalive` по правилу upstream (`25-35` при AWG3-маркерах, иначе `25`), DNS — `8.8.8.8`/`8.8.4.4` (дефолты официального клиента; override — вместе с настройками сервера, Этап 4). Имя файла — официальное **`amnezia_for_awg.conf`** («AmneziaWG native format», docs.amnezia.org, share-connection).
- **`vpn://`** — отдельный текстовый экспорт для поля вставки AmneziaVPN: payload = JSON `{format_version:1, hostName, description, dns1, dns2, defaultContainer:"amnezia-awg2", containers:[{container:"amnezia-awg2", awg:{…AWG-параметры…, last_config:"<compact-JSON клиентской конфигурации, включая текст .conf>", port, subnet_address, protocol_version:"3.1"}}]}`; кодирование `vpn://` + base64url **без padding** от `qCompress(json, 8)` = BE32(длина) + zlib-поток уровня 8. Имена ключей — **`last_config`/`subnet_address`** (дословно `configKeys.h`; camelCase-имена C++-полей в JSON не попадают). `last_config` — строка compact-JSON клиентской конфигурации (`config`, `client_priv_key`, `server_pub_key`, `psk_key`, `clientId`, `allowed_ips`, `persistent_keep_alive` + AWG-параметры); `mtu` не сериализуется — клиент подставляет платформенный дефолт.
- **QR** — payload = **плоский текст того же `.conf`**, НЕ `vpn://`: QR-парсер официального клиента (`extractConfigFromQr`) не содержит ветки для префикс `vpn://`, а wg-quick INI принимают оба приложения. QR отдаётся отдельным GET (§11.2); `vpn://` остаётся отдельным текстовым экспортом. Ёмкость: типичный `.conf` ~780 байт → QR version 22 @ Medium (предел — version 40 / 2331 байт, тест держит версию ≤40 и равенство PNG кодированию текста конфига). Подписной профиль `AMNEZIA_CONFIG_SIGNATURE` (apiUtils.cpp) не реализуется — для self-hosted неприменим.
- **ZIP** — `amnezia-clients.zip`, записи `<slug>-<id8>-amnezia_for_awg.conf` (slug: `[A-Za-z0-9._-]`, прочие символы → `-`, ≤40 символов, пусто → `client`), сортировка по `client_id`, `Modified = CreatedAt` ⇒ детерминированные байты.
- **`SERVER_ENDPOINT`** (`config.Config.ServerEndpoint`) — `host[:port]` публичный адрес VPN-сервера: обязателен для любого экспорта (409 без него); `host:port` переопределяет порт (сценарий DNAT), иначе порт = `ListenPort` серверного конфига.

### 11.4 События (связка с i18n)

Новые типы (реестр `store.AllEventTypes`; связка «тип ↔ ключ `event.<Type>` в ОБОИХ каталогах, ровно один `%s» проверяется тестом): `client_updated`, `client_enabled`, `client_disabled`, `peer_orphan` (секция без записи), `peer_missing` (enabled-запись без секции), `peer_runtime_drift` (peer в интерфейсе без секции), `peer_not_applied` (секция без peer в интерфейсе), `config_apply_failed` (сбой применения, detail = имя операции; при распознанном классе причины «интерфейс недоступен» — `операция|interface_unavailable`: отрисовка выбирает ключ `event.config_apply_failed_interface_unavailable` (тоже ровно один `%s` — имя операции) и называет класс причины, detail без маркера рендерится ключом `event.config_apply_failed` как раньше). Реконсиляция пишет события только для ЭЛЕМЕНТОВ, появившихся против прошлой сверки (снимок — настройка store `clients.reconcile_drift`): повторный старт журнал не засоряет.

### 11.5 Не покрыто пакетом 3.1 (зона 3.2 / смежные этапы)

HTML-шаблон `/clients` (таблица, формы, кнопки QR/`.conf`/`vpn://`, рендер `Errors` и колонок) — пакет 3.2, включая QR-кнопку в UI. Настройки сервера и override DNS — Этап 4; порог online редактируется настройкой store, его UI-форма (вместе с политикой очистки истории/журнала) появилась в Этапе 5 — `POST /settings/monitoring`, §14.4. Live-импорт `vpn://` официальным клиентом остаётся открытым вопросом §16.8.

## 12. Server (Этап 4, пакет 4.1)

**Статус:** binding-контракт зоны 4.1 — модель данных, валидация, применение и HTTP-слой настроек сервера. Разделы §1–§11 не изменяются; HTML-шаблон `/server` и подписи полей — зона пакета 4.2. Мутации — только POST (GET ничего не меняет, ТЗ §7.3), всё — за `requireAuth`. Секреты (`PrivateKey`, `HeaderProtectionKey`) в ответы, логи и тексты ошибок не попадают (§13).

### 12.1 Go API (данные страницы)

```go
web.ServerData{ Base;
                Basic    web.ServerBasicForm;    // форма основных параметров
                Advanced web.ServerAdvancedForm; // форма Advanced AWG 3.x
                HPK      web.ServerHPKForm;      // форма регенерации ключа
                RestartRequired, RestartKnown, RuntimeOK, ConfigOK, ExportEndpointSet, HPKSet bool;
                AWGVersion string;               // `awg --version`, пусто → «—»
                Config string }                  // read-only просмотр [Interface]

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
```

- У каждой формы **своя** карта `Errors` (контракт §5): валидация одной формы не перетирает другую. Ключи полей совпадают с именами полей формы (§12.2), `"_form"` — сообщение над формой.
- `Basic`/`Advanced` при GET содержат **действующие** значения (echo); после неудачного POST в форму возвращаются введённые значения — ввод не теряется (ТЗ §9.3).
- `ExportEndpointSet` отражает только наличие действующего непустого Endpoint (store, иначе `SERVER_ENDPOINT`); рассчитывается независимо от echo введённых, но не сохранённых значений. В чипе экспортной конфигурации этот факт показывается только при `ConfigOK`; иначе виден статус отсутствующего конфига без ссылки на Endpoint. Это не гарантия успешности экспорта: операция дополнительно проверяет конфиг, endpoint/порт, ключи и данные клиента.
- `HeaderProtectionKey` в форме отсутствует: ввод запрещён, ключ только регенерируется (§12.5). `HPKSet=true` — ключ в конфиге есть (для предупреждения «S1–S4 ≥ 12»).
- `Config` — секция `[Interface]` исходными байтами, но со строками `PrivateKey = (hidden)` и `HeaderProtectionKey = (hidden)` (та же маска, что у `awg show`); `[Peer]`-секции в просмотр не входят.
- `ConfigOK=false` — `awg0.conf` ещё не создан: страница всё равно рендерится (200), причина — в `Basic.Errors["_form"] = err.no_config`; значения полей пустые.
- **`RestartRequired`** — подтверждённое расхождение `Address`/`MTU` с live-интерфейсом либо pending-правка этих полей. Pending-правка показывается независимо от runtime probe; подтверждённый drift требует успешного probe и хотя бы одного фактического несовпадения.
- **`RestartKnown`** — отсутствие drift можно подтвердить только при наличии конфига, успешном probe и непустых ожидаемых и фактических `Address` и `MTU`. Если этого основания нет и pending-правка не требует restart, UI показывает неизвестное состояние, а не «Не требуется». Пустой MTU в конфиге остаётся неизвестным: его awg-quick default здесь не выводится.
- Домен: `internal/server.Service` — валидация ДО применения, затем протокол A7: атомарная запись `awg0.conf` → применение (`awg syncconf` либо `awg-quick down/up`) → commit store (`settings`: `server.dns`, `server.endpoint`) **одной транзакцией на весь батч** (инвариант A7: частичной записи настроек не бывает); сбой шага → откат файла и компенсация runtime + событие `server_apply_failed`. Запись конфига сериализована общим `sync.Locker` с доменом клиентов (read-modify-write одного файла, §3.4).

### 12.2 Маршруты

| Метод | Путь | Поля формы | Успех | Ошибка |
|---|---|---|---|---|
| GET | `/server` | — | 200 `ServerData` | сбой store/чтения → 500 |
| POST | `/server/basic` | `listen_port`, `address`, `mtu`, `dns`, `endpoint`, `restart_ack` (`1`) | **303 → `/server`** + `flash.server_applied`; если был перезапуск — `flash.server_restarted` (level `success`) | валидация → 200 `ServerData` c `Basic.Errors` (echo сохраняется); `ErrNoConfig` → 200 `_form` = `err.no_config`; `ErrMutationFailed` → 200 `_form` = `err.apply_failed`; неожиданные → 500 |
| POST | `/server/advanced` | `Jc`, `Jmin`, `Jmax`, `S1`…`S4`, `H1`…`H4`, `I1`…`I5`, `ContentPaddingAddition`, `RekeyAfterTime`, `RekeyTimeout`, `RejectAfterTime`, `KeepaliveTimeout`, `MaxHandshakeAttempts`, `RandomTrailers`, `DisableCookies` | 303 + `flash.server_applied` | ошибки → `Advanced.Errors` (`_form` для операционных), иначе 500 |
| POST | `/server/hpk` | `confirm` = `regenerate` | 303 + `flash.hpk_regenerated` (level `warning`) | без/wrong `confirm` → 200 `HPK.Errors["_form"] = err.hpk_confirm`; отказ пред-валидации `S1–S4 ≥ 12` → 200 `HPK.Errors["_form"] = err.server.s_min` (полей S1–S4 у формы HPK нет — сообщение уходит в `_form`, §5); операционные → `_form = err.apply_failed`; иначе 500 |

Правила/уточнения:

- **Единый валидатор, две формы.** Основные и Advanced применяются раздельно (две формы = две карты ошибок и два независимых echo, §5), но обе проверяются на ОБЪЕДИНЁННОМ состоянии «конфиг + store + значения формы» — кросс-проверки (S1–S4 ≥ 12 при заданном HPK, Jmin ≤ Jmax, пересечение H1–H4) действуют независимо от того, какая форма отправлена.
- `restart_ack=1` обязателен, только когда изменились `Address`/`MTU` (класс (б)); иначе — валидационная ошибка `restart_ack` → `err.server.restart_ack`. Без подтверждения файл НЕ трогается.
- Неизвестные поля формы игнорируются. `protocol_version` и отдельный параметр «CPS» **не существуют** как параметры AWG-конфига (`protocol_version` — метаданные экспорта `vpn://`, §11.3; «CPS» — формат значений `I1`–`I5`): POST с ними не меняет ничего.
- Порядок мутаций: валидация → запись конфига → применение → commit store. Повторный POST без изменений — no-op (303, без событий применения).
- **Порт:** смена `ListenPort` применяется к интерфейсу живьём, но НЕ меняет публикацию `-p` docker'а — новый порт должен быть опубликован при запуске контейнера (`AWG_SERVER_PORT=… scripts/run-container.sh`, отклонение №10 §2 integration-decisions). UI не предлагает «перезапустить контейнер» — это условие среды.

### 12.3 Классификация параметров и применение (по факту, 24.11.2026)

| Класс | Параметры | Механизм |
|---|---|---|
| **(а) живьём** | `ListenPort`, `Jc/Jmin/Jmax`, `S1–S4`, `H1–H4`, `I1–I5`, `HeaderProtectionKey`, `ContentPaddingAddition`, `RekeyAfterTime`, `RekeyTimeout`, `RejectAfterTime`, `KeepaliveTimeout`, `MaxHandshakeAttempts`, `RandomTrailers`, `DisableCookies` | атомарная запись `awg0.conf` → `awg syncconf awg0 <(awg-quick strip …)` → commit store; отражается в `awg show awg0` сразу |
| **(б) перезапуск** | `Address`, `MTU` (awg-quick-специальные ключи: `awg-quick strip` выбрасывает их до setconf) | запись конфига → **`awg-quick down` + `awg-quick up`** → commit store; событие `interface_restarted`; предупреждение в данных (`restart_ack`) |
| **(в) клиенто-влияющие** | `dns`, `endpoint` (в серверном `[Interface]` их НЕТ) | только commit store `settings`; влияют на будущие экспорты `.conf`/`qr`/`vpn://`/zip |

**Идемпотентность firewall:** перезапуск выполняет ТОЛЬКО `awg-quick down/up` и не трогает `start.sh`/`iptables`. Официальные 8 правил (6 filter + 2 nat) остаются идентичными и не дублируются — `iptables -A` официального `start.sh` не идемпотентен, а `upstream/awg/*` неизменны (байт-в-байт). Доказательство — e2e: 8 правил до и после смены MTU, клиентские peer целы (`.conf` байт-в-байт).

**Hook Этапа 5 (§16.7):** `server.Options.AfterRestart` — пустая точка вызова после успешного пересоздания интерфейса (сейчас `nil`, `tc` не реализуется); отказ hook'а не откатывает применённые настройки, но пишет событие `server_apply_failed` (detail `after_restart_hook`).

**Политика подсети:** смена СЕТИ/длины префикса отклоняется (`err.server.subnet_locked`): firewall-правила контейнера содержат литерал подсети, подставленный при сборке образа (integration-decisions §2/§5), а `start.sh` менять/повторять нельзя. Разрешена только смена адреса сервера **внутри той же подсети** (`10.8.1.0/24 → 10.8.1.1/24`) — host-часть исключается аллокатором клиентов из выдачи.

**Занятость адреса сервера:** смена `Address` отклоняется (`err.server.address_in_use`, поле `address`), если новый адрес занят любым клиентом — записью store, `AllowedIPs` секции `[Peer]` awg0.conf либо (при успешном опросе) живого peer интерфейса: коллизия интерфейсного адреса и peer-маршрута молча ломает клиента (инвариант Этапа 3, обратное направление M1). Проверка идёт **тем же механизмом, что аллокатор** (`clients.UsedIPs`, §11.1, включая границу «недоступный опрос runtime не добавляет участников») — политика занятости не дублируется вторым владельцем. Срабатывает только при реальной смене `Address`: занятость действующего адреса не блокирует правку остальных полей формы. Снимок конфига/store/опроса согласован общим `confMu` (как у `Create`/`Reconcile`, §3.4); отказ — валидационный класс (200 с `Errors`, §11.2), файл и интерфейс не трогаются.

### 12.4 Валидация (до применения; ключи каталога в ОБОИХ языках)

Значения полей в тексты ошибок не подставляются (§13). Реестр кодов — `server.AllValidationCodes`, связка «код ↔ ключ в обоих каталогах» проверяется тестом.

| Поле | Правило | Код |
|---|---|---|
| `listen_port` | целое 1–65535 | `err.server.port` |
| `address` | IPv4 + префикс 1–30, формат `a.b.c.d/n` | `err.server.address` |
| `address` | сеть/префикс не меняются (политика §12.3) | `err.server.subnet_locked` |
| `address` | при смене: адрес не занят клиентом — store, `AllowedIPs` `[Peer]` conf либо (при успешном опросе) живой peer; тот же механизм, что аллокатор (§11.1/§12.3) | `err.server.address_in_use` |
| `mtu` | пусто (дефолт awg-quick) либо целое 576–9000 | `err.server.mtu` |
| `dns` | пусто либо 1–2 IP через запятую | `err.server.dns` |
| `endpoint` | пусто либо `host[:port]` без схемы (тот же разбор, что `SERVER_ENDPOINT`) | `err.server.endpoint` |
| `restart_ack` | обязателен при изменении `Address`/`MTU` | `err.server.restart_ack` |
| `Jc` | целое 0–128 | `err.server.jc` |
| `Jmin`,`Jmax` | целое 0–1280 и `Jmin ≤ Jmax` | `err.server.junk_size` |
| `S1`…`S4` | целое 0–65535 (uint16) | `err.server.padding` |
| `S1`…`S4` | при заданном HPK ≥ 12 (для регенерации HPK — по целевому состоянию: проверка до генерации ключа, §12.5) | `err.server.s_min` |
| `H1`…`H4` | `a` либо `a-b` (uint32, a ≤ b); диапазоны не пересекаются | `err.server.header` |
| `ContentPaddingAddition`, timing-параметры | `a` либо `a-b`, 0–65535 (uint16) | `err.server.range` |
| `RandomTrailers`, `DisableCookies` | `on` / `off` либо пусто (опция «—» формы = «не задан»); пустое значение допустимо только когда параметра сейчас нет в конфиге (общее правило для любого Advanced-параметра ниже, `err.server.required`), непустое — строго `on`/`off` | `err.server.toggle` |
| `I1`…`I5` | пусто либо CPS-теги `<b 0x..>`,`<r N>`,`<rd N>`,`<rc N>`,`<t>` без мусора, суммарно ≤ 65535 байт | `err.server.cps` |
| любой Advanced-параметр | пусто недопустимо, если параметр сейчас задан в конфиге (иначе syncconf оставил бы старое значение устройства → дрейф conf↔runtime); исключение — `I1`…`I5` (сервер-side закомментированы) | `err.server.required` |
| `confirm` (форма HPK) | должно быть `regenerate` | `err.hpk_confirm` |

Источники границ (первочинники): `amneziawg-tools src/config.c` (разбор конфига: uint16-параметры, `u16/u32_range_from_string`, `parse_key` = base64 32 байта, booleans on/off, отбрасывание `#`-строк), `amneziawg-go device/uapi.go` (разбор устройства: запрет пересечения H1–H4, S1–S4 ≥ 12 при HPK), README amneziawg-go (CPS-теги, `Jmin ≤ Jmax`, HPK = `awg genkey`), документация AMG-модуля/GL.iNet (Jc ≤ 128, Jmin/Jmax ≤ 1280).

### 12.5 HeaderProtectionKey (§5.1, §16.9)

- **Инициализация:** ключ генерируется официальным `awg genkey` при первичной инициализации (`scripts/init-container.sh`) и живёт в `[Interface]` `awg0.conf`; в клиентские `.conf`/QR/`vpn://` он попадает при экспорте (§11.3) — синхронизация сторон обеспечена общим источником.
- **Регенерация** — только `POST /server/hpk` с подтверждением `confirm=regenerate` (без подтверждения — `ErrHPKConfirm`, конфиг не меняется): **пред-валидация** действующего состояния с `hpkPresent=true` (те же правила §12.4, что у Advanced-формы: `S1–S4 ≥ 12`; отказ — валидационный класс, ошибка `err.server.s_min` у поля `_form` формы HPK, ничего не сгенерировано и не записано) → `awg genkey` → запись `[Interface]` → `syncconf` (применяется живьём) → событие `hpk_regenerated` (Detail — число клиентов к перевыдаче) + `flash.hpk_regenerated` (level `warning`). Если подсчёт клиентов недоступен (сбой чтения store), ключ всё равно перевыпускается, а пишется событие `hpk_regenerated_count_unknown` (Detail `—`, без числового факта, §3.4) — «нет данных» ≠ «0».
- **Предупреждение UI-слою (обязательно):** HPK должен совпадать на сторонах — после регенерации **все ранее выданные клиентские конфиги, QR-коды и `vpn://`-ссылки устаревают**; клиенты обязаны переполучить конфигурацию. Форма регенерации рисует это предупреждение рядом с кнопкой; ключ в текст предупреждения не подставляется.
- Автосинхронизации «runtime ≠ store» для HPK нет: источник истины — `[Interface]` конфига.

### 12.6 Источник DNS/endpoint для экспорта (уточнение к §11.3)

- `endpoint` — настройка панели `settings["server.endpoint"]` (`host[:port]`); при отсутствии ключа — начальное значение из `SERVER_ENDPOINT` env; пустое значение сохранённой настройки = экспорт недоступен (409 `err.endpoint_unset`, §11.2). Порт по-прежнему: override `endpoint:port`, иначе `ListenPort`.
- `dns` — настройка панели `settings["server.dns"]` (`"ip1, ip2"`); пусто/отсутствует → дефолты официального клиента `8.8.8.8`/`8.8.4.4` (§11.3). В `awg0.conf` DNS не записывается.
- `mtu` — в `[Interface]` серверного конфига (класс (б), §12.3); в клиентский `.conf` не переносится (§11.3: `mtu` в `vpn://` не сериализуется).

### 12.7 События (связка с i18n)

Новые типы (реестр `store.AllEventTypes`; связка «тип ↔ ключ `event.<Type>` в ОБОИХ каталогах, ровно один `%s`» проверяется тестом):

| Тип | Severity | Detail (языко-нейтральный) |
|---|---|---|
| `server_settings_applied` | info | список применённых параметров (`ListenPort,MTU,dns,endpoint`) |
| `hpk_regenerated` | warning | число клиентов, которым нужна перевыдача конфигов |
| `hpk_regenerated_count_unknown` | warning | `—`: ключ перевыпущен, но подсчёт клиентов недоступен (числового факта нет, §3.4) |
| `interface_restarted` | warning | параметры, потребовавшие перезапуска (`Address,MTU`) |
| `server_apply_failed` | error | имя операции (`settings`, `advanced`, `hpk_apply`, `after_restart_hook`, …) |

### 12.8 Не покрыто пакетом 4.1 (зона 4.2 / Этап 5)

HTML-шаблон `/server` (формы Basic/Advanced, переключатель режимов §5.1, чекбокс `restart_ack`, предупреждение о регенерации HPK, блок просмотра `Config`, подписи полей) — пакет 4.2. Ограничения скорости/quota/`tc` (восстановление shaping после перезапуска — hook §12.3) — Этап 5. Пересоздание контейнера, публикация нового UDP-порта и regen `start.sh` при смене подсети — Этап 6/deploy.

## 13. Limits/Quota (Этап 5, пакет 5.1)

**Статус:** binding-контракт зоны 5.1 — домен ограничений (`internal/tc`,
`internal/traffic`), его store-модель и HTTP-слой. Разделы §1–§12 не
изменяются; HTML-шаблоны страниц, подписи и колонки — зона пакета 5.2
(модель данных для них фиксирована здесь). Мутации — только POST, всё за
`requireAuth`; GET ничего не меняет (ТЗ §7.3).

### 13.1 Модель данных (Go API)

```go
web.ClientRow += DownMbps, UpMbps int            // лимиты скорости, 0 = без лимита (§6.1)
                + Quota web.QuotaInfo            // квота (§6.2)
                + UploadBytes, DownloadBytes uint64 // те же счётчики в клиентской подписи
web.QuotaInfo{ Configured bool; LimitBytes, UsedBytes, RemainingBytes uint64;
               Percent int; Period string /* daily|monthly|none */;
               Warned, AutoDisabled, Restored bool }
web.LimitsForm{ ID, DownMbps, UpMbps string; Errors map[string]string }  // echo, §5
web.QuotaForm { ID, LimitGB, Period string;   Errors map[string]string } // echo, §5
web.TrafficStats += CountersOK bool             // false → нули не выдаются за факту (§3.4)
```

- **Направления (измерено 24.11.2026):** `awg show <iface> transfer` — первое
  поле `rx` = получено от peer = **Upload клиента**, второе `tx` = отправлено
  peer = **Download клиента**. `ClientRow.RXBytes/TXBytes` сохраняют
  интерфейсную подпись (для шаблонов «RX/TX»), `UploadBytes/DownloadBytes` —
  готовая клиентская подпись (Upload = rx, Download = tx): UI обязано
  подписывать колонки честно, без инверсии.
- `QuotaInfo.UsedBytes` — **учётная база квоты: used = rx + tx** (суммарный
  объём переданных данных, решение владельца). Учитываемые байты — внутренний
  IP-пакет + 32–44 байта/пакет (bulk-TCP ≈ **+6.14 %** к байтам приложения;
  внешние 28 байт/пакет не входят). `RemainingBytes` = 0 при исчерпании
  (без переполнения); `Percent` = floor(`used` × 100 / `limit`) при
  `Configured` (любой `limit` > 0 — суб-ГБ лимиты легальны, паники нет);
  может превышать 100 — шаблон ограничивает полосу).
- `Warned` — достигнут порог `store.QuotaWarnPercent` (80 %), **не более одного
  предупреждения за период: при прыжке через лимит в одном тике warn подавлен
  осознанно — пишется только `quota_exceeded`, 0 предупреждений**;
  `AutoDisabled` — автоотключён по квоте;
  `Restored` — доступ восстановлен вручную: повторное автоотключение подавлено
  до конца периода, счётчики при этом НЕ сбрасывались.
- Формы `LimitsForm`/`QuotaForm` echo ведут себя как `MetaForm` (§11.1):
  шаблон рендерит их только в строке с совпавшим `ID`, своя карта `Errors`
  на каждую форму, `"_form"` — сообщение над формой.

### 13.2 Домен и правила (§6)

- **Лимиты скорости** (`store.Limits`): `down_mbps`/`up_mbps`, целое
  0..10000, 0/пусто = без лимита направления; направления независимы (§6,
  критерий 15.8); `enabled` = задан хотя бы один лимит; `class_id` — minor
  HTB-класса (1..0xFFF), назначается один раз при первом лимите и хранится —
  класс/фильтр в ядре адресуются им (0 = не назначен, назначается при первом
  применении). Изменение лимита **не пересоздаёт клиента**: `.conf`,
  pubkey и peer не трогаются — применяется del+add класса одного клиента
  (чужие классы и qdisc не меняются).
- **Квота** (`store.Quota`): лимит в **GB = 10^9 байт**; период
  `daily|monthly|none`. Сброс — собственная временная логика (§6.4),
  календарные сутки/месяц в локали процесса (контейнерный TZ), выполняется
  ВНУТРИ транзакции `ApplyTick` до начисления дельт и оценивается для
  **всех** клиентов с квотой, а не только попавших в батч опроса (клиент без
  peer — в т.ч. автоотключённый — сбрасывается по времени так же; дельты
  при этом начисляются только по факту опроса): used → 0, `warned`/
  `restored` гасятся, `period_start` = now, событие `quota_reset` (только если
  было что сбрасывать); **`auto_disabled` при сбросе сохраняется — доступ
  восстанавливается вручную** (§6.2). `none` — без сброса.
- **Накопление (§6.3):** счётчики in-memory обнуляются при `awg-quick
  down/up` и `docker restart`. Хранится сохранённая база (`counters`), на
  каждом тике прибавляется дельта: `delta = new − saved`, а при
  `new < saved` (сброс) — `delta = new` (новой считается только переданное
  после сброса, накопленное сохраняется). Первый опрос клиента — baseline
  без начисления. Отключение peer: `used ≥ limit` без `restored` → одна
  транзакция A4 (`quota_exceeded` + флаг), фактическое отключение — после
  commit (A7); условие блокировки — СОСТОЯНИЕ: пока `used ≥ limit &&
  !restored && enabled`, тик повторяет фактическое отключение (retry после
  сбоя применения).
- **Warn — не более одного за период; при прыжке через лимит в одном тике пишется только `quota_exceeded`, warn подавляется осознанно.**
- **Ручное восстановление** (§6.2): снимает `auto_disabled`, выставляет
  `restored` ТОЛЬКО если объём всё ещё исчерпан (иначе обычное принудительное
  включение), возвращает peer, пишет `client_restored`; счётчики не трогаются;
  повтор без изменений — no-op. То же делает ОБЫЧНОЕ включение клиента в
  состоянии автоотключения — единый путь назад (§6.2); bulk-enable — поэлементно.
- **Каденс тика — 5 с** (`traffic.DefaultInterval`): минимум ориентира 5–15 с;
  превышение квоты между опросами ≤ rate×5 с (5 Mbit → ≈3.1 МБ, 0.3 % квоты
  1 ГБ); две exec-серии на тик ≈ 20 мс; тот же тик семплирует историю
  (5 с × 24 ч = 17 280 точек ≤ предела 50 000). Скорость = дельта/время.
- **Ошибки мутаций** (§11.2): валидация → `traffic.FieldErrors`
  (коды только из `AllValidationCodes` = `err.required`, `err.form`) → 200 с
  Errors формы-источника (echo); неизвестный id → 404;
  `traffic.ErrMutationFailed` (сбой commit store либо применение tc после
  ремонта) → 200 с `_form` = `err.apply_failed`; прочее → 500.

### 13.3 tc-цепочка (`internal/tc`, измеренная механика 24.11.2026)

| Направление | Цепочка |
|---|---|
| Download (`down_mbps`) | HTB root на awg0 (`handle 1:`) + u32 `match ip dst <ip>/32` → класс `1:<minor>` |
| Upload (`up_mbps`) | ingress awg0 → per-client u32 `match ip src <ip>/32` → mirred redirect на IFB → HTB root на IFB + u32 src → класс |

- Неклассифицированный трафик уходит в direct-очередь HTB (`default 0`) и НЕ
  шейпится — семантика «без лимита»; catch-all класса нет.
- IFB `awg0ifb0`: создаётся в шаге применения, **txqueuelen=200 сразу после
  `ip link add`** (дефолтные 32 дропают); шаг самодостаточен — IFB переживает
  `awg-quick down/up`, но не рестарт контейнера.
- Идемпотентность: все фильтры — с явным handle `800::<minor>` (дубль
  отклоняется ядром, а не копируется); `class add`/`qdisc add` на дубле
  отказывают → только **del+add** (`qdisc replace` для HTB не работает);
  фильтр удаляется ДО класса (класс «HTB class in use»); `del` отсутствующего
  объекта игнорируется. Повторное применение → ровно 1 qdisc / 1 класс /
  1 фильтр на цепочку. `quantum 9000` задан явно (гасит предупреждение
  sch_htb, квант ≥ MTU); `burst` — авто-расчёт iproute2 (проверен на
  1 Mbit–10 Gbit: трафик проходит).
- **Восстановление (§6.4/§15.11):** (1) hook `server.Options.AfterRestart` →
  `traffic.RestoreAfterRestart` (события `tc_restored`/`tc_restore_failed`;
  отказ hook'а не откатывает настройки, `server_apply_failed`
  detail=`after_restart_hook` пишет server); (2) стартовый тик после
  реконсиляции; (3) сверка на каждом тике: опрос qdisc/class/filter и сравнение
  множеств minor с ожидаемым (включённые клиенты с лимитами) → полное
  Restore при расхождении (закрывает ручной `awg-quick down/up`, включение/
  выключение/удаление клиента и частичные сбои). Недоступный опрос — без
  выводов и событий. Включение/выключение/удаление применяется к цепочке
  ближайшим тиком (≤5 с); явное изменение лимита применяется сразу.
- События: сбой восстановления — ровно одно `tc_restore_failed` на серию
  (иначе тик писал бы его каждые 5 с); каждое фактическое восстановление —
  `tc_restored` с числом клиентов; неудачное применение лимита —
  `tc_apply_failed` (Detail — операция).

### 13.4 Маршруты

| Метод | Путь | Поля формы | Успех | Ошибка |
|---|---|---|---|---|
| GET | `/clients` | — | 200 `ClientsData` (колонки limits/quota заполняются моделью) | — |
| POST | `/clients/{id}/limits` | `down_mbps`, `up_mbps` | **303 → `/clients`** + `flash.saved` | валидация → 200 `Limits.Errors` (echo `DownMbps`/`UpMbps`); 404; `_form` = `err.apply_failed`; иначе 500 |
| POST | `/clients/{id}/quota` | `quota_gb`, `period` | 303 + `flash.saved` | валидация → 200 `Quota.Errors` (echo `LimitGB`/`Period`); 404; `_form`; 500 |
| POST | `/clients/{id}/quota/restore` | — | 303 + `flash.client_enabled` (без автоотключения — no-op, без события) | 404; `_form` = `err.apply_failed`; 500 |

`{id}` — 16 hex, иначе 404 (как в §11.2).

### 13.5 События (связка с i18n, реестр `store.AllEventTypes`)

| Тип | Severity | Detail (языко-нейтральный) |
|---|---|---|
| `limits_changed` | info | `down/up` Мбит/с (`5/0`) |
| `quota_warned` | warning | `used/limit` байт (существующий тип) |
| `quota_exceeded` | error | `used/limit` байт — квота исчерпана, автоотключение (**переименован** из `quota_auto_disabled`, ключ каталога заменён) |
| `quota_reset` | info | имя периода (`daily`/`monthly`) |
| `client_restored` | warning | `used/limit` байт |
| `tc_apply_failed` | error | операция (`restore`/`apply`), `client_id` задан |
| `tc_restored` | info | число клиентов |
| `tc_restore_failed` | error | операция (`after_restart`/`reconcile`/…) |

## 14. Monitoring (Этап 5, пакет 5.1)

**Статус:** binding-контракт зоны 5.1 описывает данные Monitoring и настройки
очистки (§10); его JSON-маршрут сохраняется как отдельный контракт. Текущий UI
polling использует защищённый HTML-маршрут `/monitoring/fragment` (§14.2).
Разделы §1–§13 не изменяются; шаблон `/monitoring` и подписи — зона 5.2.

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

- `Upload*/Download*` в строках — клиентская подпись (§13.1); `Server`
  (`TrafficStats`) — rx/tx интерфейса, `CountersOK=false` → «—».
- `MonitorInterface.Known` — probe подтвердил наличие или отсутствие интерфейса
  (`Known=true, Present=false` — подтверждённое отсутствие; `Known=false` —
  ошибка пробы, состояние неизвестно).
- `MonitorRow.RateAvailable` — собственное окно runtime-счётчиков этого клиента
  позволяет считать скорость; `RuntimeUploadBps`/`RuntimeDownloadBps` —
  измеренные скорости (клиентская подпись, §13.1), в отличие от
  `UploadBps/DownloadBps` — скорости с прошлого тика учёта.
- `OnlineThreshold` — действующий порог «online» (§4.2), настройка
  `clients.online_threshold_seconds` (закрытие N2: порог UI-доступен, §14.3).
- `History` — короткое окно: последние **720** точек (1 ч при тике 5 с);
  полный объём хранения ограничен retention-настройками (prune A5 в store).
- `HistoryInterval` — каденс семплирования (ось времени графика);
  `GeneratedAt` — время сборки (polling-бейдж).

### 14.2 Маршруты

| Метод | Путь | Поля | Успех | Ошибка |
|---|---|---|---|---|
| GET | `/monitoring` | — | 200 `MonitoringData` (только чтение) | сбой store → 500 |
| GET | `/monitoring/fragment` | — | 200 HTML-фрагмент для UI polling, `Cache-Control: no-store` | сбой store/render → 500 |
| GET | `/monitoring/data` | — | 200 JSON (§14.3), `Cache-Control: no-store`; сохранённый контракт для существующих потребителей | 500 |
| POST | `/settings/monitoring` | `online_threshold_seconds`, `metrics_retention_hours`, `metrics_max_points`, `events_retention_hours`, `events_max_items` | **303 → `/settings`** + `flash.saved` (батч `PutSettings`, одна транзакция A7) | пусто → 200 `Monitoring.Errors[field]` = `err.required`; вне диапазона/не число → `err.form` (echo сохраняется); иначе 500 |

Все три GET-маршрута защищены `requireAuth` и только читают данные. Страница
остаётся полноценной серверной HTML-страницей без JavaScript; с JavaScript
polling использует отдельный HTML-фрагмент `/monitoring/fragment`. JSON
`/monitoring/data` остаётся отдельным read-only контрактом с прежней схемой
§14.3; UI-фрагмент не заменяет и не меняет его.

### 14.3 JSON `GET /monitoring/data`

```json
{ "generated_at": "RFC3339", "runtime_ok": true,
  "interface": {"present": true, "name": "awg0", "listen_port": "55424", "peers": 3},
  "totals": {"counters_ok": true, "rx_bytes": 0, "tx_bytes": 0, "rx_bps": 0, "tx_bps": 0},
  "clients": [{"id": "…16hex…", "name": "…", "vpn_ip": "…", "enabled": true,
               "peer_present": true, "online": true, "handshake_ok": true,
               "last_handshake_seconds": 5,
               "upload_bytes": 0, "download_bytes": 0,
               "upload_bps": 0, "download_bps": 0, "counters_ok": true}],
  "history": [{"ts": "RFC3339", "rx_bps": 0, "tx_bps": 0}],
  "history_interval_seconds": 5, "online_threshold_seconds": 180 }
```

Направления JSON: у сервера `rx/tx` (интерфейс), у клиентов
`upload/download` (клиентская подпись, §13.1).

### 14.4 Настройки порога и очистки (§10, §15.12)

| Поле формы | Ключ settings | Диапазон | Дефолт |
|---|---|---|---|
| `online_threshold_seconds` | `clients.online_threshold_seconds` | 5–86400 | 180 |
| `metrics_retention_hours` | `metrics.retention_hours` | 1–2160 | 24 |
| `metrics_max_points` | `metrics.max_points` | 60–500000 | 50000 |
| `events_retention_hours` | `events.retention_hours` | 1–8760 | 720 |
| `events_max_items` | `events.max_items` | 100–200000 | 5000 |

Дефолты — те же переменные, что применяет store в prune (A5: append + prune
одной транзакцией); невалидное значение настройки → дефолт (политика не
ломается). Dashboard получает `TrafficStats` из снимка тика (`CountersOK` =
свежесть опроса, §14.1).

### 14.5 Не покрыто пакетом 5.1 (зона 5.2)

HTML-шаблоны `/monitoring` и правка `/clients`/`/settings` под новые поля
модели (колонки limits/quota, бейдж `Percent`, бейджи `AutoDisabled`/`Warned`,
формы строк, формы настроек мониторинга), подписи/подсказки полей (UI-строки
Этапа 5 добавлены в ОБОИХ каталогах i18n — паритет и покрытие `{{t}}`-ключей
остаются тестами; устаревшие заглушки `clients.limits_stage5` и
`monitoring.stage` удалены, часть подписей переиспользует существующие
`clients.col.*`, `clients.status.*`, `monitoring.*`, `settings.*`, `field.*`),
график
истории и polling-скрипт. Текущий UI polling использует
`GET /monitoring/fragment`; JSON `GET /monitoring/data` остаётся отдельным
контрактом для потребителей, которым нужен JSON.

## 15. Backup (Этап 6, пакет 6.1c)

**Статус:** binding-контракт зоны 6.1c — HTTP-слой выдачи и восстановления
архива + интеграция (ТЗ §11, §13, §15.13). Разделы §1–§14 не изменяются;
существующие разделы не правятся. Формат архива и механика `Build/Validate/
Restore` описаны в коде `internal/backup` (пакеты 6.1a/6.1b); UI-шаблоны
секции backup/restore на `/settings` — зона пакета 6.2.

### 15.1 Маршруты

| Метод | Путь | Поля формы | Успех | Ошибка |
|---|---|---|---|---|
| GET | `/settings/backup` | — | **200 `application/zip`**, `Content-Disposition: attachment; filename="amnezia-backup-<TS>.zip"`; `<TS>` = UTC в формате `20060102T150405Z` (детерминированно форматируемо); заголовки **`Cache-Control: no-store`** и **`Pragma: no-cache`** (SEC-3: архив содержит приватные ключи; те же заголовки на клиентских экспортах `.conf`/QR/`vpn://`/ZIP) | аноним → 303 `/login?next=…` (requireAuth); отсутствует файл окружения (`fs.ErrNotExist`: нет `awg0.conf`/ключей) → **409** + `err.no_config`; прочее → 500 (детали в лог) |
| POST | `/settings/restore` | `multipart/form-data`: `file` (ZIP), `confirm` (= `restore`) | **303 → `/login?restored=1`** (сессии погашены, flash недоступен) | валидационные отказы → **200 `SettingsData`** c `Backup.Restore.Errors["_form"]` (см. §15.3); отказ применения конфига → **303 → `/login?restored=1&apply_failed=1`** (см. §15.5) |

- **Выбор multipart** (а не raw-body): восстановление — форма на `/settings`,
  браузер должен отправлять файл и `confirm` ОДНИМ постом без JS
  ( enctype=`multipart/form-data`, прецедент `confirm=regenerate` у HPK,
  §12.5); raw-body потребовал бы выноса флага в header/query и отдельного
  клиентского кода, а `<form>` и `curl -F` с multipart работают одинаково.
- Лимит размера запроса — 64 MiB (архива) + 1 MiB обвязки multipart;
  превышение → валидационный отказ `err.restore_too_large` (до мутаций).
- GET — только чтение (инвариант: fingerprint store не меняется, закреплён
  тестом); POST — деструктивный, только за `requireAuth`.
- Состав и содержимое архива НЕ логируются ни на GET, ни на POST (ТЗ §11/§13):
  в логи попадают только операция, результат, размер ответа и описание ошибки
  (ошибки `backup` несут имя операции/файла, но не данные файлов).

### 15.2 Go API (данные страницы, для пакета 6.2)

```go
web.SettingsData{ …; Backup web.BackupInfo }        // новое поле §15
web.BackupInfo{ DownloadPath string;                // "/settings/backup"
                Restore      web.RestoreForm }
web.RestoreForm{ Confirm bool;                      // echo чекбокса (ввод не теряется)
                 Errors  map[string]string }        // ключ "_form" (§5)
web.LoginData{ …; Restored, ApplyFailed bool }      // маркеры query после 303 (§15.4)
```

- `Backup.DownloadPath` заполняется всегда (ссылка «Скачать» видна и без
  ошибок); шаблон формы восстановления: `<form enctype="multipart/form-data"
  action="/settings/restore" method="post">`, поле `file` + чекбокс
  `confirm` value=`restore`, рендер `Restore.Errors["_form"]` по аналогии с
  `fieldError` §5.
- **Семантика `confirm`:** чекбокс с value `restore` (как `regenerate` у HPK,
  §12.5). Отправка без подтверждения — валидационный отказ формы, никаких
  мутаций; echo `Confirm=true` сохраняется при отказе после подтверждения.

### 15.3 Классы ошибок POST /settings/restore (три класса §11.2)

- **Валидационные** (отказ ДО любых мутаций, фаза `Validate`): отсутствует
  `confirm`; файл не приложен/пуст; превышен лимит размера; битый ZIP;
  неизвестный `format_version`; несовместимый `schema_version`; нарушения
  состава/путей/снапшота (классы пакета `backup`); **превышен бюджет
  распаковки** — каждый `c.Size` ≤ **64 MiB** (`PerEntrySizeCap`) и сумма
  `c.Size` ≤ **128 MiB** (`TotalSizeCap`), проверка ДО чтения компонентов
  (манифест контролирует загрузчик — ложь размеров не доходит до чтения в
  память); **hook-ключи в `awg0.conf` архива** — `PreUp`/`PostUp`/`PreDown`/
  `PostDown` в любой секции (разбор канона `Key = Value`, комментарии `#`
  ключами не считаются; SEC-1: `awg-quick` исполняет их от root — проверка в
  границе доверия архива, живой конфиг не парсится этим правилом) — отказ
  несёт различимый класс `backup.ErrHookKeys` и свой ключ
  `err.restore_hooks`. → **200** со страницей
  `/settings` и `Backup.Restore.Errors["_form"]` — ровно ОДНО переведённое
  сообщение (`err.restore_confirm` / `err.restore_no_file` /
  `err.restore_too_large` / `err.restore_invalid` / `err.restore_hooks`),
  **без деталей-утечек** (ТЗ §13: детали отказа — только в лог). Инвариант: store и каталог
  состояния **байт-в-байт** не изменены; сессии живы.
- **Известные операционные:**
  - отказ применения конфига после успешного `Restore` (сбой `awg-quick up`) →
    **303 → `/login?restored=1&apply_failed=1`** + событие
    `backup_apply_failed` + детали в лог (см. §15.5);
  - GET без файлов окружения → 409 `err.no_config` (таблица §15.1).
- **Неожиданные** (сбой файловых операций фазы применения, сбой store) → 500,
  детали в лог; остаточное окно — см. §15.6.

### 15.4 Порядок операции, точная замена набора, сессии, 303

Порядок POST `/settings/restore` (за `requireAuth`):

1. **Валидация без мутаций** — `backup.Validate`: полная проверка архива до
   любого изменения диска/store (иначе «битый архив → байт-в-байт» невыполним).
2. **Точная замена управляемого набора** (решение владельца): под общим
   `confLock` (тот же мьютекс read-modify-write `awg0.conf` у clients/server,
   ТЗ §3.4) из каталога состояния удаляются файлы managed-набора
   (`awg0.conf` + `*.key`), **ОТСУТСТВУЮЩИЕ в архиве** — сначала extras,
   затем применяется архив, чтобы не осталось «чужого PSK». Прочие файлы
   каталога (метрики, bootstrap-токен и т.п.) не трогаются. Затем
   `backup.Restore`: файлы (tmp+rename 0600) → `store.Replace` одной
   транзакцией.
3. **Согласованность кэша/токена с восстановленным store** (S6-3): `Replace`
   пересоздаёт все bucket'ы, включая bootstrap, поэтому сразу после успешного
   `backup.Restore` и ДО инвалидации сессий выполняется та же связка, что на
   старте (`cmd/panel/main.go` → `panel.New`): `EnsureBootstrapToken`
   (без admin — новый токен в store+файл; с admin — удаление остатков файла)
   и пересчёт кэша `bootstrapped` от `hasAdmin`. Иначе снапшот без admin
   оставлял бы кэш `true`: гейт вёл на `/login`, а `POST /setup` отвечал 500
   «record missing» до перезапуска. Сбой шага — честный 500 при живых
   сессиях, повтор идемпотентен.
4. **Инвалидация ВСЕХ сессий, включая текущую** — подмена in-memory store
   SCS (контекст `contextKey` сохраняется, чтобы начатые запросы не падали):
   все ранее выданные cookie неизвестны новому store → аноним → `requireAuth`.
   **Flash после инвалидации недоступен** (данные сессии мертвы) — поэтому
   успех и частичный отказ отвечаются 303 с **query-маркерами без секретов**;
   статичная подсказка на `/login` рисуется по `LoginData.Restored` /
   `LoginData.ApplyFailed` (зона шаблона — пакет 6.2):
   - успех → **303 `/login?restored=1`**;
   - отказ применения → **303 `/login?restored=1&apply_failed=1`**.
5. **Применение восстановленного конфига** штатным протоколом: контролируемый
   `awg-quick down/up` (`awg.Runtime.RestartInterface`, под тем же
   `confLock` — как `server.commit`), затем tc-цепочка существующим хуком
   `traffic.RestoreAfterRestart` (новой tc-логики нет; при его отказе цепочку
   доделает тик `ReconcileTC`, событие `tc_restore_failed` пишет домен traffic).
6. **Реконсиляция peer ↔ конфиг** — `clients.Reconcile` (существующий
   механизм; берёт общий confMu сама — ПОСЛЕ снятия lock; дрейф-события её
   авторства).
7. **Событие `backup_restored`** (реестр `store.AllEventTypes`, ключ
   `event.backup_restored` в ОБОИХ каталогах): `Detail` — языко-нейтральный
   параметр, число клиентов восстановленного состояния.
8. **303 → `/login?restored=1`** (см. п. 4).

### 15.5 Частичность: отказ применения после успешного Restore

Если `Restore` завершён, сессии погашены, но `awg-quick up` не удался:

- **состояние store/файлов уже новое** — частичность ограничена применением
  конфига, она НЕ откатывается;
- операционный класс: событие **`backup_apply_failed`** (`Detail` — шаг,
  `"restart"`), детали в лог, ответ **303 →
  `/login?restored=1&apply_failed=1`** (не 500 — отказ известный и
  наблюдаемый, сессии уже погашены, форма недоступна);
- реконсиляция в этом ответе откладывается до успешного применения (иначе
  ложный дрейф: конфиг в store новый, runtime старый);
- **повторный запуск идемпотентен**: повторный POST того же архива после
  re-login не меняет файлы/store (байт-в-байт) и при снятом сбое завершается
  штатно (тест).

### 15.6 Остаточное окно (из пакетов 6.1a/6.1b + интеграция 6.1c)

- `backup.Restore`: rename атомарен пофайлово; при сбое набор файлов может
  стать частично новым, а при сбое `store.Replace` после успешных файлов —
  файлы новые, store старый (его tx откатывается целиком). Сессии на этом
  этапе ещё НЕ погашены; повтор идемпотентен.
- Сбой удаления extras — до применения архива: store не тронут, часть extras
  могла удалиться; сессии живы; 500 с деталями в лог.
- Между инвалидацией сессий и успешным применением конфига состояние store
  и файлов новое, интерфейс — ещё со старой конфигурацией (см. §15.5).
- Ядро AWG не перезагружается самим `Restore`: применение — отдельный шаг
  (п. 5 §15.4); при отказе — §15.5.

### 15.7 События (связка с i18n)

Новые типы в реестре `store.AllEventTypes` (связка «тип ↔ `event.<Type>` в
ОБОИХ каталогах, ровно один `%s` — тестом): `backup_restored` (`Detail` —
число клиентов), `backup_apply_failed` (`Detail` — шаг операции). Ключи
формы: `err.restore_confirm`, `err.restore_no_file`, `err.restore_too_large`,
`err.restore_invalid`, `err.restore_hooks` (различимый отказ SEC-1:
hook-строки в конфиге архива, класс `backup.ErrHookKeys`) — в ОБОИХ каталогах
(паритет тестом). Ключ
`err.restore_failed` исключён из контракта и удалён из обоих каталогов:
отказ применения — post-redirect (§15.5: сессии погашены, форма недоступна),
его UX несёт `login.apply_failed_hint` по query-маркеру `apply_failed=1`, а
`_form`-места у ключа нет.

### 15.8 Не покрыто пакетом 6.1c (зона 6.2 / 6.1d)

HTML-шаблоны секции backup/restore на `/settings` (кнопка скачивания,
multipart-форма с `file`+`confirm`, рендер `Restore.Errors["_form"]`) и
статичные подсказки на `/login` по `LoginData.Restored`/`ApplyFailed` —
пакет 6.2; типизация ошибок окружения шире 409 `err.no_config` и док-уборка —
пакет 6.1d. E2E-сценарий переноса на новый инстанс — `tests/e2e-stage6.sh`.
