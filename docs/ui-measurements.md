# Замеры compact/simplification-вёрстки

**Статус:** implementation-local отчёт о compact/simplification-проходе, не
независимая сертификация. Числовые замеры ниже относятся к указанным в каждом
разделе историческим состояниям; они не являются новыми результатами проверки
текущего candidate. Свежие 1440px Dashboard/Monitoring synthetic captures
сняты на текущих шаблонах, CSS и JS 4 декабря 2026 года; детали — ниже и в §5.
Дополняет
[`ui-presentation-contract.md`](ui-presentation-contract.md); функциональная
истина остаётся в [`templates-contract.md`](templates-contract.md). Замеры
отражают последний simplification-проход: видимые подсказки Clients/Server
убраны, видимый флаг квоты заменён тоном полосы, удаление клиента — per-row,
bulk-popover — button-only, Dashboard — без карточки трафика, с полосой
ресурсов между статусной полосой и событиями.

### Candidate captures (4 декабря 2026)

Состояние источника: ветка `feat/compact-panel-resources`, HEAD
`2f50432e205fb8ced62356585953e99473be0d0b` плюс уже имеющиеся локальные правки
реализации. До этого docs/screenshot обновления tracked diff SHA был
`d67a74005e16db348c1f74887376c4733ad58b57d6d12996b1fc02957824c7ad`; four
pre-existing untracked file hashes были сверены до mutation и сохранены. Эти
кадры не доказывают работу production runtime. Для RU-фикстур
использованы существующие `sampleDashboard`, `sampleClients`, `sampleServer`,
`sampleMonitoring` и Settings fixture из
`internal/web/web_test.go` и текущие `web.Site.Render` шаблоны. Локальный
Chromium через Playwright снимал полные страницы 1440×900, 1024×900 и 390×900,
с текущими локальными CSS, шрифтами и JS. Все 15 сочетаний проверены: page
horizontal overflow = 0, нет ошибок страницы/консоли, неуспешных network
requests или сломанных видимых изображений. Controls не скрывались для кадра.
Dashboard показывает resource band; Monitoring chart отрисован из локально
отрендеренного polling fragment. Для Clients локальная подстановка ответа
`GET /clients/{id}/qr` отдала настоящий PNG QR, сгенерированный уже имеющейся
зависимостью `go-qrcode`; его synthetic payload не является `.conf` реального
клиента. В каждом viewport оба QR thumbnail загрузились как 320×320 PNG.
Это подтверждает только корректное изображение/рендер, не чтение или scan QR.

Данные страниц — тестовые фикстуры, CSS/JS и HTML — из текущего worktree;
никаких production данных или внешних сервисов. Это implementation-local
визуальное свидетельство, не независимая проверка, live AWG/E2E, production
authentication или runtime-installed `ip`. EN screenshots, другие браузеры,
screen reader/AT и фактический zoom не проверялись. Ниже сохранены исторические
замеры и результаты более ранней независимой проверки с отдельной идентичностью.

### Ранее опубликованная независимая проверка (3 декабря 2026)

Tester session `ses_dc5ac41ecffehk5fuxGm7D47hH` проверила ветку
`feat/compact-panel-resources`, HEAD
`6af2e8d142a4a3abc893ac4c3d3909c67d531329`, с tracked code diff из семи файлов
и SHA-256 `8d84391974c5fd3ec23f8b28360bad328161931a1e42cb27651ee2a861d5cce3`.
Визуальная RU-фикстура использовала `web.New()`, `RenderPage`, `RenderFragment` и
`Static`; в том worktree было 15 кадров (пять экранов × 1440/1024/390), EN
прошёл 15 render/layout combinations без EN screenshots. Во всех базовых кадрах
были проверены нулевой page overflow и отсутствие page errors. Эти бинарные
кадры впоследствии заменены текущими выше; результат остаётся historical
evidence для указанного SHA, не для текущего candidate.

В той проверке Dashboard polling каждые 10 секунд проверялся при HTTP 500,
transport abort и успешном recovery; прежний status content сохранялся, error
body не попадал в `#dash-status`, stale notice появлялся/сбрасывался. Также
проверялась недоступность метрик. Server missing-endpoint проверялся на 1024 и
RU/EN 1440/1024/390; сообщались текст 12px, один desktop-ряд 24/26px, две строки
на 390px без overflow. Тесты tester-а: `go test -race -count=1 ./...`,
`go vet ./...`, `go build ./...`, `node --check internal/web/static/js/panel.js`,
`node tests/clients-regression.test.cjs` и `git diff --check` — PASS. QR scan не
проверялся. A11y reviewer отдельно сообщал accessible link name/keyboard/focus
для RU/EN и 800px strip 39px; предшествующая Server проверка до 640px относилась
к предыдущему diff; tester `ses_dc5c8bb0effe03uxFB6y2Aj5Yv` также сообщил такую
Server проверку в том прежнем состоянии. Все эти результаты имеют только
приведённую историческую идентичность.

## 1. Состояние и методика

- **Историческое состояние замеров:** новые границы статуса/трафика (§2.8)
  сняты в рабочем дереве ветки `feat/compact-panel-resources` на базе HEAD
  `1556ad1`, вместе с тогдашними незакоммиченными правками (короткий
  peer-статус `нет peer`/`no peer`, компактное traffic-disclosure). Это
  описание исходного измеренного состояния, а не утверждение о замерах на
  последующем коммите. Остальные замеры относятся к предыдущим проходам этой
  ветки; их источник и время указаны в §5.
- **Инструмент:** локальный Chromium через Playwright (Node), full-page
  screenshots, локальные шрифты, `waitUntil: 'networkidle'`.
- **Viewport:** 1440×900, 1024×900, 861×900, 860×900, 800×900, 768×900,
  390×844. Пары 861/860 взяты намеренно: 861 — последняя ширина табличного
  ростера Clients, 860 — первая карточная. Row-delete и Dashboard-полоса
  измерены на всех ширинах; прежние manage/bulk/endpoint-замеры §2.5–2.6 сняты на
  1440/1024/390.
- **Что измерялось:** `getBoundingClientRect()` у реальных узлов
  (`.roster-head`, `.client-row`, `.row-delivery`, `.row-delete-form`,
  `.row-delete`, `.quota-bar`, `.server-chips`, `.mon-strip`,
  `.dash-status-strip`, `.dash-resources`, `.dash-resource`,
  `.dash-resource-meter`, `.dash-events`, `.system-details`,
  `.bulk-danger-body`, `.manage-body`, `.manage-block`, `#endpoint-field`,
  `.input`), `documentElement.scrollWidth - innerWidth` для горизонтального
  скролла.
- **Фикстура:** 3 клиента, 2 enabled, 1 online, `interface.peers = 2`;
  Dashboard и Monitoring показывают `ОНЛАЙН 1 / 3`. bob offline имеет
  `0 Mbps` (alice/server totals не менялись). Поле `interface.peers`
  остаётся в JSON/диагностике, но в UI не выводится: в полосе Monitoring —
  только порт. alice — quota `4.2 / 5 GB · 84%` (`quota-bar-warn`), carol —
  `2.24 / 1 MB · 223%`, `quota-bar-err` value capped at 100, статус «Отключён»; bob —
  без квоты. Видимого флага квоты нет. В manage-замерах открыто управление
  alice (IP клиента `203.0.113.7`, порт наблюдаемого endpoint — в `title`),
  в исторических bulk-замерах — `.bulk-danger` (body — одна кнопка); endpoint сервера —
  `vpn.example.org:55424`. Ресурсы в band-замерах: `ЦП 12% · Ядер: 8`,
  `ОЗУ 41% · 1.3 / 3.2 GB`, `Диск 62% · 18.4 / 29.8 GB`; worst-case 390 —
  `1850 / 2000 GB` при 92%.
- **Ограничение:** это Chromium/Playwright-замеры, не сертификация WCAG и не
  проверка скринридером. См. §6.

## 2. Жёсткие цели и замеры

### 2.1 Область жёстких numeric targets

Жёсткие цели относятся **только** к desktop/table-состояниям:

| Метрика | Hard target | Где действует |
|---|---:|---|
| Server readiness (`.server-chips`) | ≤40px | 1440/1024 |
| Monitoring now (`.mon-strip`) | ≤64px | 1440/1024 |
| Clients table row (`.client-row`) | ≤48px | ≥861, включая 861 |
| Dashboard strip (`.dash-status-strip`) | ≤64px | 1440/1024; 861 измерена 40px как table-reference |

Responsive-состояния 390/800/768 **намеренно не проверяются** по этим числам:
они wrap/stack. На 390px server chips — 52–53px (86px с export-fix link),
monitoring strip — 94.8px, clients cards — 129.1px (alice/carol) и 124.1px
(bob), dashboard strip — 48.19px. На 800/768 server chips — 24px normal /
58px с export-fix link, monitoring strip — 55px, dashboard strip — 40px,
clients cards — 129.1px (alice/carol) и 124.1px (bob). Горизонтального
скролла нет. Эти responsive-значения не являются доказательством того, что
мобильные состояния укладываются в desktop-цели; в частности, 94.8px
Monitoring на 390 — responsive-состояние, а не провал цели ≤64px.

### 2.2 Замеры по viewport

Высоты — px; прочерк в «Clients header» означает карточный режим. Таблица
фиксирует и desktop/table targets, и responsive-состояния; сравнивать с
hard target можно только строки 1440/1024 и Clients ≥861.

| Viewport | Clients header / row (alice) | Server chips, normal (с export-fix link) | Monitoring strip / client row (alice) | Dashboard strip / system top | hscroll |
|---|---:|---:|---:|---:|---:|
| 1440 | grid / 47.0† | 24.0 (30.0) | 40.0‡ / 44.0 | 40.0 / 379.6 | 0 |
| 1024 | grid / 47.0† | 24.0 (30.0) | 55.0‡ / 44.0 | 40.0 / 377.6 | 0 |
| 861 | grid / 47.0† | 24.0 (30.0) | 55.0‡ / 44.0 | 40.0 / 377.6 | 0 |
| 860 | — / 129.1 | 24.0 (30.0) | 55.0 / 44.0 | 40.0 / 401.6 | 0 |
| 800 | — / 129.1 | 24.0 (58.0) | 55.0 / 44.0 | 40.0 / 401.6 | 0 |
| 768 | — / 129.1 | 24.0 (58.0) | 55.0 / 44.0 | 40.0 / 401.6 | 0 |
| 390 | — / 130.09 | 52 (86.0) | 94.75‡ / 244.3 | 48.19 / 487.8 | 0 |

`†` Текущая implementation-local проверка после независимого enabled/runtime
статуса: закрытая строка с двумя вертикальными чипами измерена Chromium/
Playwright на реальном HTML `web.Render` и `panel.css`: 47px на 861/1024/1440,
390px — 125.1px responsive; горизонтальный overflow — 0 на всех ширинах.
Пограничный набор включал длинное имя, IP, handshake и отдельную строку с
квотой/лимитами и actions; status track не пересекается с handshake, квотой
или actions. Страница
проверена без JavaScript: server-rendered подписи остаются видимы. Это
измерение конкретной фикстуры, не сертификация WCAG и не утверждение обо всех
возможных строках. Предыдущая проверка RU/EN с квотой/без неё и разными rates
относится к прежнему состоянию; остальные ячейки таблицы — исторические
значения §1 и этой сессией не перемерены.

`‡` Текущая проверка Monitoring: реальный HTML `web.Render`/шаблона для RU/EN
с текущим встроенным `panel.css`, локальный Chromium/Playwright. Полоса
измерена в состояниях со свежими данными, с первым неполученным опросом
счётчиков, с устаревшим снимком и при недоступном runtime. Высоты
`present / unpolled / stale / runtime-off` соответственно: 861 —
`55 / 60 / 60 / 60px`; 1024 — `55 / 60 / 60 / 60px`; 1440 —
`40 / 41 / 41 / 41px`. Результаты одинаковы в RU и EN; горизонтальный
overflow равен нулю во всех состояниях. На 390px overflow также 0; высота
остаётся responsive и не сравнивается с desktop-целью. Видимое сообщение
«Счётчики ещё не опрошены» / “Counters have not been polled yet”, no-poll
статус и неданные значения остаются в DOM; stale-состояние сохраняет время
последней успешной выборки. Это implementation-local браузерное измерение,
не независимая сертификация и не утверждение о всех возможных данных.
Измерялись актуальные содержимое шаблона и встроенный CSS на текущем worktree.

Примечания:

- **Hard targets:** server readiness ≤40px, monitoring now ≤64px, dashboard
  strip ≤64px и clients table row ≤48px относятся к desktop/table-состояниям
  (1440/1024; Clients ≥861). 861 измерена 40px для dashboard strip как
  table-reference, не отдельное расширение hard-target scope. Значения
  390/800/768 ниже — измеренное responsive-поведение, а не проверка этих
  порогов.
- **Clients:** до 861px включительно — семиколоночная ARIA-таблица с видимой
  шапкой; текущая независимая проверка закрытой строки — 47px на 861/1024/1440
  (RU/EN, условия см. †), что укладывается в цель ≤48px. Предыдущее измерение
  `be9fc2b` до CSS-исправления давало 57.25px на 1440px и является историческим.
  С 860px — карточная строка: alice/carol
  129.1px, bob 124.1px. Колонка действий — 156px, внутри неё per-row delete
  24×24 (28×24 в карточке); см. §2.5. Заголовок трафика — `Трафик, МБ` / `Traffic, MB`, ячейки
  unitless decimal MB: `0`, `<0.01`, `1.05`, `5000`; max 2, без KB/KiB/MiB;
  лимиты — `↓ 20 / ↑ 5 Mbps`, пропуск направления — `—`, «Без лимита» только
  когда оба не заданы; квота — adaptive `used / limit UNIT` (полное правило
  §2.4), в фикстуре одновременно `4.2 / 5 GB · 84%` и `2.24 / 1 MB · 223%`.
  В карточках 390/860 верхние края текста лимита и квоты совпадают
  (`0.00px`, было `-2.50px`); progress-bar сохранился. Горизонтального
  скролла нет ни в одном режиме. Границы статуса и трафика — §2.8.
- **Server chips:** 24px в обычном состоянии; добавление ссылки «Указать
  Endpoint» увеличивает чип до 30px на широких экранах и до 58px на 800/768,
  где контейнер переносится. На 390px контейнер занимает 52–53px без ссылки
  (одна-две строки) и 86px со ссылкой. Только 24–30px на 1440/1024 относятся к
  цели ≤40px.
- **Monitoring:** полоса 40px на 1440 и 55px на 1024 (цель ≤64px); 55px также
  измерено при 861/860/800/768; на 390px — 94.8px. Строка таблицы 44px до
  карточного режима; карточки 390px — alice/bob 244.3px, carol 189.3px.
  В карточном режиме `.client-ip` на `--surface-2` даёт контраст **15.89:1
  light / 11.2:1 dark** (desktop 4.76:1 не менялся). 94.8px — responsive-
  значение, не повод сравнивать его с ≤64px. В полосе виден только порт
  (`55424`), не `peers`; все скорости — Mbps-only, трафик клиентов — decimal
  MB/GB (`5.4 MB`, `1.05 MB`), без KB/KiB/MiB.
- **Dashboard:** статусная полоса 40px на 1440/1024 (цель ≤64px); 861 — 40px
  table-reference; на 390px — 48.19px, на 800/768 — 40px. Полоса ресурсов
  `.dash-resources` — **51.58px** на 1440/1024/390 (цель ≈50–52px, soft
  ≤56px), три колонки без stacking; она сдвигает события на **65.58px**
  (51.58 + gap 14). События идут на всю ширину — **1124 / 740 / 362px** на
  1440/1024/390 (861 — 745, 860 — 744, 800 — 684, 768 — 652), их низ теперь
  **365.58 / 363.58 / 473.77px** (Δ 65.58 от прежних 300 / 298 / 408.19);
  отдельной
  карточки трафика нет, в полосе одна строка скоростей. «Данные системы»
  начинаются на 379.6 / 377.6 / 377.6 / 401.6 / 401.6 / 401.6 / 487.8px для
  1440/1024/861/860/800/768/390 (прежние значения + 65.58 от полосы
  ресурсов). Это ориентир по фикстурным данным, а не жёсткая высота: длинный
  endpoint или иной текст может перенести строку. Суммы RX/TX — decimal
  MB/GB (`5.4 MB`, `1.05 MB`), без KB/KiB/MiB. Детали полосы ресурсов — §2.7.
- **hscroll = 0** на всех перечисленных ширинах для Dashboard, Clients,
  Server и Monitoring.

### 2.3 Settings compact layout

| Viewport | doc height | `.settings-row` | account fields | monitoring fields | input / file / btn / seg | hscroll |
|---|---:|---:|---:|---:|---:|---:|
| 1440 | 998 | 2 cols | 3 | 2 | 32 / 34 / 24 / 24 | 0 |
| 1024 | 1083 | 2 cols | 2 | 2 | 32 / 34 / 24 / 24 | 0 |
| 390 | 1667 | 1 col | 1 | 1 | 32 / 34 / 24 / 24 | 0 |

Section heights 1440: **account 130.1, appearance 132.2, monitoring 386.2,
backup 69, restore 210.9, versions 63.7**. Для полноты: 1024 —
195.6 / 132.2 / 400.2 / 69 / 224.9 / 63.7; 390 — 281.1 / 153.2 / 611.7 / 83 /
268.1 / 63.7. Секции плоские (`.settings-page`/`.settings-section`, без
`.card`), account+appearance — две колонки ≥1024, остальные — `.settings-span`;
restore — full-width `.danger-zone`, versions — inline `.kv`. Все
формы/поля/ids/ARIA сохранены; horizontal scroll = 0.

Ритм (computed, одинаковый на 1440/1024/390): `.section-title` — 12px,
normal-case, 600; `.group-legend` — 10px uppercase, letter-spacing 0.05em,
margin 11px 0 5px; `.field-label` — 11px. Зазоры title→label 10px,
label→input 4px, input→hint 4px, hint→legend 9px, legend→label 5px.
Отдельной legend `СТАТУС ONLINE` нет; поле называется `Порог online`, а
единственная group legend в monitoring — `ХРАНЕНИЕ ДАННЫХ`.

### 2.4 Quota tone and global max-2 decimals

**Quota:** `quotaPair` выбирает единицу от лимита — **GB** ≥1e9, **MB** ≥1e6,
**KB** ≥1e3, иначе **B**. Не более 2 знаков,
единица один раз, процент целый. Если ненулевой used после округления дал бы
`0`, единица шагает вниз, пока предел не длиннее четырёх цифр; иначе used
показывается как `<0.01`. Закрытое нативное disclosure открывает точные значения байтов.
Примеры пары: `(2_236_704, 1_000_000)` → `2.24 / 1 MB`;
`(4.2e9, 5e9)` → `4.2 / 5 GB`; `(0, 5e9)` → `0 / 5 GB`;
`(1_000_000, 5_000_000_000)` → `1 / 5000 MB`;
`(1, 1e15)` → `<0.01 / 1000000 GB`; `(0, 1)` → `0 / 1 B`;
`(1, 1)` → `1 / 1 B`; `(99, 100)` → `99 / 100 B`. Форма `quota_gb` остаётся
точной: 1 MB → `0.001`.

**Quota tone:** видимого флага нет; состояние несёт только `.quota-bar` в
`<progress>`. Normal — `class="quota-bar"` (accent; тестовый кейс
`value="84"`); alice в фикстуре — `quota-bar-warn` (янтарный, `Warned` при
≥80%), `value="84"`; carol — `quota-bar-err` (красный, `AutoDisabled`), статус
остаётся «Отключён». Значение progress отражает отображаемый процент и
ограничено 100; при rollover и usage=0 красная обводка остаётся видимой при
нулевом заполнении и accessible value 0. Процент и `used / limit` —
обычный текст `--text`, без цветового флага. Полные byte values открываются
с клавиатуры, touch и мышью через summary; постоянной подсказки нет. Причины — sr-only «Близко к
лимиту» / «Автоотключён»; у строки без квоты видимого значения и полосы
нет, причина — sr-only «Квота не задана». Проверки: `TestClientsQuotaTone`.

**Global display rule:** отображаемые quantities — не более **2 decimals**;
скорости — Mbps-only (`0 Mbps`, `<0.01 Mbps`, `1.2 Mbps`, `1240 Mbps`);
nonzero <0.01 → `<0.01 Mbps`; объёмы — MB/GB adaptive (`0 MB` только для нуля,
`<0.01 MB` для ненулевого <0.01 MB, `1.05 MB`, `950 MB`, `5 GB`), без
KB/KiB/MiB в traffic displays; проценты, порты и uptime — целые; IP, версии и
timestamps не округляются; редактируемые form values остаются точными.
Сквозной скан этих областей на 1440/1024/390 (Clients `.row-traffic`,
Dashboard `.dash-strip-rates`/`.dash-status-strip`, Monitoring
`.mon-strip`/`.mon-table`) не нашёл KiB/MiB/GiB/KB и чисел с более чем
2 decimals. Проверки: `TestQuotaPairDisplay`,
`TestDisplayQuantitiesMaxTwoDecimals`, `TestHumanBytesMBGB`, `TestClientMB`,
`TestMonitoringBytesFormattingMB`, обновлённые speed-тесты и
`TestSettingsCompactLayout`.

### 2.5 Clients: управление строкой, per-row delete и bulk

Ниже приведённые замеры открытого `.row-manage` первой строки (alice), per-row
delete и `.bulk-danger` относятся к историческому состоянию предыдущих
проходов, не к текущему позиционированию popover. Высоты — px.

| Viewport | `.manage-body` | колонки | row delete (w×h) | `.bulk-bar` | bulk body (w×h) | Δy строки / grid | hscroll |
|---|---:|---:|---:|---:|---:|---:|---:|
| 1440 | 212.19 | 3 | 24×24 | 28 | 460×38 | 0 / 0 | 0 |
| 1024 | 301.91 | 2 (+Сведения на всю ширину) | 24×24 | 28 | 460×38 | 0 / 0 | 0 |
| 390 | 504.91 | 1 | 28×24 | 56 | 362×38 | 0 / 0 | 0 |

Примечания:

- **Колонки:** 1440 — три равные колонки по ~365.3px (Доступ / Ограничения /
  Сведения); 1024 — две по 363px, `.manage-facts-block` идёт на всю ширину
  740px; 390 — одна 362px. Блоки — только Доступ / Ограничения / Сведения;
  опасной зоны в управлении нет (`danger 0`). При 390 блоки: Доступ 191px,
  Ограничения 197.19px, Сведения 77.72px.
- **Ритм:** `.manage-title` — 12px/600/normal-case; `.field-label` — 11px;
  inputs и select — 32px; textarea `rows=2` — 50px; кнопки — 24px;
  `.field-hint` — 10px, но в текущем manage-теле их **0**. Пары
  Download/Upload и «Лимит, ГБ»/«Период сброса» остаются двумя колонками
  `.manage-fields` и на 390.
- **Доступные имена:** формы manage — `Доступ`, `Ограничение скорости`,
  `Лимит трафика`; save-кнопки — `Сохранить доступ`,
  `Сохранить ограничение скорости`, `Сохранить лимит трафика` (EN:
  `Save access`, `Save rate limit`, `Save traffic limit`); видимый текст —
  `Сохранить`/`Save`. Видимые подзаголовки не возвращаются
  (`TestClientsManageSaveAccessibility`).
- **Per-row delete:** колонка действий — **156px**; строка — 47px на
  1440/1024/861. Кнопка `.row-delete` — **24×24** на 1440/1024/861 и
  **28×24** в карточке 390 (hit-area ≥24×24), иконка `.ic-trash` 14×14.
  Форма `.row-delete-form` — POST `/clients/{id}/delete`, живёт в
  `.row-delivery` и вне bulk-формы; `aria-label`/`title` «Удалить <имя>»;
  подтверждение — `data-confirm`. Зазор delete→шеврон управления —
  **10.02 / 2 / 7px** на 1440/1024/861 (в карточке 390 шеврон на следующей
  строке); пересечений действий и шеврона нет, hscroll = 0.
- **Bulk-удаление (исторические замеры):** `.bulk-danger-body` —
  `position:absolute`, `z-index:10`, **button-only** (одна кнопка «Удалить»
  68×24, без текста последствия внутри). Размер — **460×38** на 1440/1024 и
  **362×38** на 390. Тогдашнее описание привязки к summary и alignment при
  1024/390 относится только к прежнему CSS и не описывает текущую геометрию.

**Текущая проверка bulk-popover** — независимый реальный browser run на
зафиксированном tested worktree: branch `feat/compact-panel-resources`,
`HEAD 3b82762759abe216965ad433d986c3975b2d8484` + unstaged state SHA256
`aa8b53fc456be5dc169bc175f242b02d9cebd7d0eda2bf43c46760846a467331`;
CSS `panel.css` SHA256
`499674bcfd8d648bc346b746eeee642155585e8161ea6806a78fb5810c0f1aa6`.
Проверена реальная цепочка `web.New` / `RenderPage` / CSS / JS в RU и EN.
Popover позиционируется относительно правого края `.bulk-bar`, вне потока;
горизонтального переполнения нет (`scrollWidth` равен ширине viewport).
Измеренные координаты `x … right`: 390 — `14…376`, 639 — `165…625`,
640 — `166…626`, 1024 — `542…1002`, 1440 — `942…1402`. Keyboard-поведение
проверено; отклонение нативного `confirm` не отправляет POST (0 запросов),
исходная no-JS form markup сохранена. Проверку HTTP CSS/JS hash и RU/EN на
390/639/640 независимо повторил a11y follow-up. Это свидетельство относится
только к указанному tested worktree/CSS, не к будущему коммиту. Скринридер и
физические устройства не проверялись.
- **Overhang:** на 1024/861 фиксированная колонка действий 156px выходит на
  8/3px в page padding; обрезки, пересечения и hscroll нет — это
  не-блокирующая особенность трека.
- **Сведения:** подпись **«IP клиента»**; значение — `203.0.113.7`
  (host наблюдаемого endpoint, полный endpoint — в `title`). Отдельной
  подсказки под значением нет (`hints 0`). Источник — `ClientRow.Endpoint`;
  публичный `ServerState.Endpoint` выводится в «Данных системы» Dashboard.

### 2.6 Server Endpoint field и Dashboard endpoint link

- **Server:** видимого `.field-hint` под Endpoint больше нет; остаётся только
  `title` и sr-only-hint `hint-basic-endpoint`. Поле-обёртка
  `#endpoint-field` — **52.5px** на 1440/1024/390, `input` — 32px;
  `aria-describedby` содержит ровно `hint-basic-endpoint`, hscroll = 0.
  Текст `server.hint.endpoint`: публичный адрес host/host:port, используется
  в экспорте клиентских конфигов; пусто — экспорт отключён.
- **Dashboard:** при заданном endpoint в «Данных системы» — значение
  `vpn.example.org` + ссылка **«Изменить»** (`a.system-edit`,
  `href="/server#endpoint-field"`). Источник проверки пустого состояния —
  `dashboard-status.html` (`dash.endpoint_unset` + `dash.configure` →
  `/server`). Раскрытие и полоса сохраняются; hscroll = 0.

### 2.7 Dashboard resource band

Полоса `.dash-resources` вставлена между статусной полосой и событиями внутри
`#dash-status`: без карточки и видимого заголовка, три колонки на всех
ширинах. Замеры — Chromium/Playwright, 1440×900 / 1024×900 / 390×844, рендер
`sampleDashboard` (5 клиентов, 3 online); геометрия полосы от содержимого
событий не зависит.

**Проверка длинных системных значений (2 декабря 2026):** CSS ellipsis удалён
с `.dash-resource-total`; текст теперь переносится, включая длинные числовые
токены, и не скрывается. Render-тест покрывает `1234.56 / 2199.02 GB`;
существующие renderer-тесты сохраняют измеренный ноль, недоступность, RU/EN
и fragment-render. Chromium с актуальным `panel.css` и репрезентативным DOM
ресурсной полосы измерен на 390/861/1024/1440: 3 колонки, page hscroll = 0,
значения целиком присутствуют в DOM и визуально переносятся; ресурсная полоса
на 390 выросла до 64.8px (с длинными примерами), на 861/1024/1440 осталась
51.6px. События остаются после полосы и не перекрываются. Это геометрическая
CSS-проба с репрезентативной разметкой, не браузерный запуск полной
`web.Render`-страницы; измеренные размеры зависят от шрифтов/данных.

**Независимые browser measurements (session `ses_dcd3844c7ffePot9gFwsniPir7`):**
проверена полная цепочка `web.New` / `RenderPage` / `RenderFragment` / `Static`
с CSS `panel.css` SHA256
`5216f3ac1d5665917900df22f5a4d1ca2333163fd5771d1874e36064374e8ed5`.
В Chromium проверены RU и EN на ширинах 390/861/1024/1440; состояния
включали дробные и целые значения, нули, недоступные ресурсы, `uint64` max
и максимальное значение числа CPU-ядер. Во всех проверенных вариантах полоса
сохраняет три колонки; текст виден целиком, не выходит за страницу и не
перекрывает соседнее содержимое. На 390px высота `.dash-resources` — 64.77px
для дробных значений и 77.95px для максимальных; на остальных измеренных
ширинах — 51.58px. В fixture проверены также no-JS рендер и htmx fragment
update. Это полоса ресурсов `.dash-resources`, расположенная между отдельной
desktop-target статусной полосой `.dash-status-strip` и событиями; её
мобильная высота не является desktop-целью статусной полосы. Chromium —
единственный проверенный браузер; физические устройства и реальный
скринридер не проверялись. Результат относится к указанному CSS-содержимому
и сессии измерения, а не к будущему SHA или неутверждённым скриншотам.

| Viewport | `.dash-resources` w×h | cells (w) | meter | events-top Δ | hscroll |
|---|---:|---:|---:|---:|---:|
| 1440 | 1124×51.58 | 3×356 | 3×4px | 65.58 | 0 |
| 1024 | 740×51.58 | 3×228 | 3×4px | 65.58 | 0 |
| 390 | 362×51.58 | 3×108.66 | 3×4px | 65.58 | 0 |
| 390 worst | 362×51.58 | 3×108.66 | 3×4px | 65.58 | 0 |

- **Высота и Δ:** 51.58px входит в цель ≈50–52px и soft ≤56px; события
  сдвигаются на 65.58px = высота полосы + один `.dash-stack` gap 14px.
  Padding по бокам — 12px на 1440/1024 и 10px на 390 (первая ячейка x=290
  при полосе x=278; 24 при 14).
- **Meters:** все три `<progress>` имеют height 4px и общий верх в каждом
  вьюпорте — y=221.58 на 1440, 219.58 на 1024, 329.77 на 390; track —
  `--surface-2`, value — `--accent`. В полосе нет заголовков, 0 focusable
  элементов, `progress.tabIndex = -1` — новых tab stops нет.
- **390 worst-case:** `1850 / 2000 GB` в ячейке 108.66px;
  `clientWidth == scrollWidth == 109`, ellipsis не срабатывает,
  `documentElement.scrollWidth - innerWidth = 0`. Обычная фикстура на 390:
  `1.3 / 3.2 GB` и `18.4 / 29.8 GB`; все вторые строки и метры на общей
  базовой линии.
- **Цвета:** фон полосы — `--surface` (`#ffffff` light / `#1e1e2a` dark),
  подписи и вторые строки — `--text-2` на нём: **4.76:1 light / 6.40:1 dark**;
  значения — `--text` (**17.74:1 / 9.91:1**); track — `--surface-2`,
  заполнение — `--accent` (**4.63:1 / 4.17:1** на track). Severity-цветов,
  подсказок и порогов нет. RU/EN-геометрия совпадает; EN — `CPU`, `RAM`,
  `Disk`, `Cores: 8`, `Server resources`.

### 2.8 Clients: статус и трафик в Candidate-дереве

Peer badge geometry — `/tmp/opencode/peer-traffic-harness/verify-final.json`
(Chromium/Playwright; 861/1024/1440/390, RU и EN на 861/1024/1440).
Traffic disclosure проверен на текущем дереве Chromium/Playwright live
harness: 861/1024/1440/390, RU/EN, обычные значения и 1 TB, с keyboard и
touch-equivalent open/close. Это boundary-проверки, **не** новые hard
targets: 861/1024/1440 — desktop/table, 390 — карточное responsive-состояние;
числа 390 не сравниваются с desktop-порогами.

| Viewport | RU badge | EN badge | gap до handshake, RU/EN | traffic box | traffic text | gap до limits | hscroll |
|---|---:|---:|---:|---:|---:|---:|---:|
| 861 | 60 | 53 | 25 / 32 | 112 | 157 | 9 | 0 |
| 1024 | 60 | 53 | 25 / 32 | 112 | 157 | 9 | 0 |
| 1440 | 60 | 53 | 25 / 32 | 112 | 157 | 9 | 0 |
| 390 | 60 | — | card: отдельные строки | 112 | 157 | limits ниже (3px) | 0 |

EN badge geometry на 390 в исходном прогоне не входила; RU/EN traffic
disclosure проверен на всех четырёх ширинах. Все числа — px.

- **Статус:** в табличном ростере трек `.row-status` — **76px** в
  `--client-cols`; бейдж `нет peer` занимает **60px** (RU) / **53px** (EN),
  пересечения с `.row-handshake` нет. На 861/1024/1440 зазор до handshake —
  **25/32px** (RU/EN). На 390 карточка переносит status и handshake в разные
  grid-области, поэтому этот зазор к ней не применяется.
- **Трафик:** `.row-traffic` — **112px** на фикстуре 1 TB (`clientWidth` 112;
  в карточке summary ограничено `max-width`); текст `↑ 1000000 · ↓ 1000000` имеет
  `scrollWidth` **157** (включая indicator), summary обрезается через `overflow:hidden` и
  `text-overflow:ellipsis`; полные значения остаются в потоке строки.
  Нативный focusable `<details>` summary раскрывает оба полных значения
  (`1000000 MB`) видимо; summary содержит оба полных значения в accessible
  name. На всех ширинах открытое disclosure находится в потоке: табличная
  строка и карточка увеличиваются по высоте вместо перекрытия лимитов/квоты или
  hit-area действий. Зазор до `.row-limits` в закрытом состоянии — **9px** на
  861/1024/1440; на 390 limits идут следующей строкой карточки (вертикальный
  gap 3px). Страничного горизонтального скролла нет на всех четырёх ширинах.
- **Границы:** это регрессионные границы компактной строки, а не расширение
  §2.1; monitoring strip 94.8px на 390 остаётся responsive-значением.

## 3. Цели касания

Минимальная hit-area — 24×24px. Нативные `input[type=checkbox]` остаются
13–14px; 24px даёт окружающий `label`/контейнер, а не сам глиф.

| Элемент | Измеренная цель |
|---|---|
| `.btn-sm` | min-height 24px |
| `.row-check` (label) | 24×24; чекбокс 14×14 внутри |
| `.bulk-check` / «Выбрать видимых» | 110×24 (на 1440 и 390) |
| `.bulk-danger > summary` / body button | 83×24 / 68×24 |
| `.row-delivery .btn` (`conf`/`vpn`) | 34×24 / 28×24 (таблица), 38×24 / 32×24 (карточка) |
| `.row-delete` | 24×24 (1440/1024/861), 28×24 (карточка 390) |
| `.qr-thumb` | 24×24 (таблица), 26×26 (карточка) |
| `.row-manage > summary` | 24×46 (таблица), 79×24 (карточка) |
| `.server-chip a` | 88×24 |
| `.ack-row` | min-height 24 |
| `.hpk-risk > summary` | min-height 24 |
| `.adv-summary` | 24.3 high |
| `.flash-close` | 24×24 |

## 4. Контраст

Метод: обход видимых текстовых узлов при 1440px, вычисленный `color` и
скомпозитрованный фон предков, WCAG relative luminance; brand-mark исключён.
Порог для обычного текста (10–13px, не large) — **4.5:1**.

| Страница | Light floor | Dark floor |
|---|---:|---:|
| Dashboard | 4.76 | 6.40 |
| Clients | 4.82 | 5.87 |
| Server | 4.76 | 6.40 |
| Monitoring | 4.76 | 6.40 |
| Settings | 4.76 | 5.41 |
| Login | 5.17 | 9.91 |

Общий floor: **4.76 light / 5.41 dark без brand-mark**. Палитра и точные
hex не менялись (`TestPaletteHexes`); компактные подписи на
`--bg`/`--surface-2` переведены на `--text`, а не на новый цвет. Текст квоты
(`.quota-nums`) — `--text` на `--bg`: **16.54:1** в фикстуре; тон квоты
несёт только `.quota-bar`.

Отдельно для 390-карточек Monitoring: `.client-ip` теперь `var(--text)` на
`--surface-2` — **15.89:1 light / 11.2:1 dark** (было 4.26 light); desktop
`.client-ip` остаётся 4.76:1. Это card-only контрастный фикс, не изменение
палитры.

## 5. Скриншоты и ассеты

README показывает обновлённые RU synthetic-fixture captures:
1440×900 JPEG для пяти экранов; 390px/1024px PNG в
`docs/assets/current/` содержат соответствующие текущие captures для всех
пяти экранов. Все файлы сняты с текущих шаблонов/CSS/JS candidate. Monitoring
fixture fragment обслуживался локально; Clients QR endpoint отвечал локально
PNG с synthetic payload. Нет production config/credentials и внешнего сервиса.
EN screenshots не снимались.

`docs/assets/export.jpg` — исторический кадр старого Clients UI и не входит в
галерею. Текущий `clients.jpg` показывает рабочие PNG thumbnails, но их
synthetic payload не считается реальным конфигом или QR-scan доказательством.
Legacy `login.jpg` и `server-settings.jpg` не представлены как свежие кадры.

SHA-256 актуальных gallery-файлов (сверены после capture):

| Asset | SHA-256 |
|---|---|
| `docs/assets/dashboard.jpg` | `d08c810fa59b7ba5c52c687bcc814fa7dbad846cb111fdedf65908ec786b2c22` |
| `docs/assets/clients.jpg` | `1a6bbbac1c701099a773aa34f9ef6b785258ddb89c421a347e8a903efbc834cd` |
| `docs/assets/server.jpg` | `4995cdd65b6eb2b93f3d099c97df6bb908085685e7c81399450f076a458aa0a7` |
| `docs/assets/monitoring.jpg` | `f2fd9d2c41afac0fb9cb1262eb0ed6d87397cfc16bec7d95b023160f9bd0dcaf` |
| `docs/assets/settings.jpg` | `5db5281fdbcb6f712e312dfc735ae5f584ac420d8d58964572c6b9c023f57179` |
| `docs/assets/current/dashboard-390-ru.png` | `994a5bbf0e539b25c444f13363cf0e7a751139239892a7b677030b72ac347fd7` |
| `docs/assets/current/dashboard-1024-ru.png` | `c407d89b9ea395cb25085c372f37d0844190c2d6343134125080e64c86945f7f` |
| `docs/assets/current/clients-390-ru.png` | `49a2bd669edcf4809ef9fecd85a142a8830089c02f253d21e9d39bfd48124757` |
| `docs/assets/current/clients-1024-ru.png` | `c317ab8b126486acc5f5802ce972964e44ae3cdf880b593ab381d16924f2a491` |
| `docs/assets/current/server-390-ru.png` | `0174a386939b5a0b789897ba16c44986df19a9e7da8e78dc395c0838e99a3731` |
| `docs/assets/current/server-1024-ru.png` | `b56d61c3256eae4347bb521eff258505fb798bee7e9a3153e8cf0ce5b516522f` |
| `docs/assets/current/monitoring-390-ru.png` | `aae1995cb0e00726c8fd8115bba7a523adc6cb3bb6b5b34a007536d0862a01cc` |
| `docs/assets/current/monitoring-1024-ru.png` | `5e40228f47bc5356f1f396af7b76b66ec99a501938502f954d098cedb8d283b2` |
| `docs/assets/current/settings-390-ru.png` | `0211db5918e38f8a94841179c8f092fa2fcffbded907ee8eea6f4a6280596c09` |
| `docs/assets/current/settings-1024-ru.png` | `e9655c1ad77218b7f48110b439a8c40f749f470a0d4a8e57dc6b5c27aceb9af4` |

## 6. Проверенные свойства и границы доказательств

Проверено локально/по исходникам:

- **0 s handshake:** Clients и Monitoring рендерят `0 s` при
  `HandshakeOK=true, LastHandshake=0`; сортировочный сентинел `-1` остаётся
  только у неизвестного handshake (`TestZeroSecondHandshake`).
- **Правдивая устарелость:** после успешного счётчика и `CountersOK=false`
  Monitoring пишет «Данные устарели» без времени; `generated_at` не
  используется как время счётчика; до первого успеха — «Счётчики ещё не
  опрошены» (`TestMonitoringJSStaleWordingTruthful`, локальная
  Playwright-проба этого пакета).
- **Server hints:** Basic-поля связаны с `sr-only`-hint через
  `aria-describedby`; ошибка добавляется в тот же список
  (`TestServerBasicHintsAccessible`). У Endpoint видимого `.field-hint` нет:
  только `title` и `hint-basic-endpoint` в `aria-describedby`; обёртка поля —
  52.5px, input — 32px (1440/1024/390).
- **IP клиента:** в «Сведениях» управления подпись `IP клиента`, значение —
  host наблюдаемого endpoint (порт остаётся в `title`); отдельной подсказки
  под значением нет. Это `ClientRow.Endpoint`, отображаемый через
  `clientIP`; публичный `ServerState.Endpoint` живёт в «Данных системы»
  Dashboard.
- **Bulk и manage:** прежние размеры/alignment bulk-body и `.manage-body` —
  исторические замеры предыдущего CSS; актуальное поведение bulk-popover
  см. §2.5. `.manage-body` —
  **212.19/301.91/504.91px** и **3/2/1** колонки; опасной зоны в управлении
  нет (`danger 0`), `.field-hint` в теле — 0; hscroll = 0 на 1440/1024/390.
- **Per-row delete:** `.row-delete-form` — POST `/clients/{id}/delete`
  внутри `.row-delivery`, вне bulk-формы; `.row-delete` — 24×24 на
  1440/1024/861, 28×24 в карточке 390; колонка действий — 156px; зазор до
  шеврона — 10.02/2/7px, пересечений нет. Исторические bulk размеры и
  alignment не описывают текущий CSS; актуальные browser measurements — §2.5.
- **Clients status/traffic boundaries:** `.row-status` — трек 76px; бейдж
  `нет peer`/`no peer` — 60/53px, зазор до handshake 25/32px на
  861/1024/1440. `.row-traffic` — 112px; 1 TB даёт
  `↑ 1000000 · ↓ 1000000` (`scrollWidth` 157) с ellipsis и раскрываемыми
  видимыми полными значениями;
  зазор до limits в закрытом состоянии — 9px на 861/1024/1440, на 390 limits
  идут следующей строкой карточки (3px вертикально); открытие в потоке
  увеличивает высоту строки/карточки; hscroll = 0 на всех четырёх ширинах.
  Источник — `verify-final.json`; это регрессионные границы, не новые hard
  targets (§2.8).
- **Dashboard без карточки:** `.dash-events` — 1124/740/362px на
  1440/1024/390 (низ 365.58/363.58/473.77), отдельной карточки трафика нет; в
  `.dash-status-strip` одна строка скоростей (`.dash-strip-rates`), высота
  40/40/48.19px. `.dash-resources` — 51.58px, 3 колонки, 4px meters,
  Δ событий 65.58px, hscroll 0 (в т.ч. worst-case 390 `1850 / 2000 GB`,
  §2.7; `TestDashboardResourceBand`, `TestPanelCSSDashboardResources`).
- **Quota tone:** alice — `quota-bar-warn` 84, carol — `quota-bar-err` (процент
  актуального usage, max 100; rollover/0 остаётся value 0 с красной обводкой),
  normal — `quota-bar`; видимого флага нет; процент — обычный текст,
  причины — sr-only «Близко к лимиту»/«Автоотключён»; статус carol остаётся
  «Отключён» (`TestClientsQuotaTone`).
- **Dashboard endpoint:** при заданном значении `a.system-edit` ведёт на
  `/server#endpoint-field` с текстом «Изменить»; пустое состояние —
  «Не настроен» + «Настроить» → `/server`.
- **Единицы и полосы:** скорости — Mbps-only (`TestHumanSpeedMbpsOnly`,
  `TestMonitoringSpeedFormattingMbps`); объёмы трафика — decimal MB/GB
  (`bytes`: `0 MB`, `<0.01 MB`, `1.05 MB`, `950 MB`, `5 GB`), без KB/KiB/MiB
  в traffic displays; клиентская колонка — `Трафик, МБ` / `Traffic, MB` с
  числом без единицы (`TestClientMB`); Dashboard-полоса содержит
  interface/online/rates/time, порт и endpoint — в «Данных системы»
  (`TestDashboardStatusStripCompact`).
- **Select-all:** «Выбрать видимых» меняет только не-скрытые строки; скрытые
  фильтром строки снимаются с выбора; счётчик выбранных — `aria-live`;
  bulk-кнопки disabled при нуле (`clients.js`).
- **Ворота:** `restart_ack`, `confirm=regenerate`, `confirm=restore` всегда
  присутствуют в HTML (не JS-only); это проверяют
  `TestServerRestartStates`, `TestServerErrorsAndHPK`,
  `TestAccessibilityFixes` и формы Settings.
- **Палитра:** hex не менялись; `TestPaletteHexes` зелёный (точечный прогон
  `go test ./internal/web` в этом пакете).

Не проверено / не доказано этим пакетом:

- только Chromium; Firefox/Safari/WebKit не измерялись;
- нет axe/WAVE-сканирования, сертификации скринридером и независимого
  клавиатурного/focus-аудита;
- контраст в основном измерен на 1440px; для 390px отдельно проверен
  card-mode `.client-ip` (15.89/11.2), но не все 390-состояния и не
  hover/disabled/ошибки/диалоги;
- нет проверки 200% zoom, text-spacing и реального touch-устройства;
- высоты полос зависят от контента (длина endpoint, имён, ошибок), поэтому
  таблица — измерения на фикстуре, а не константа вёрстки; hard target
  применяется только к 1440/1024 и Clients ≥861, responsive-значения
  390/800/768 не являются acceptance против desktop-чисел;
- `docs/assets/export.jpg` — исторический кадр прежней spacious-вёрстки
  Clients + QR, не используемый в актуальной README gallery;
  `server-settings.jpg` — crop, а не отдельный снимок viewport.
