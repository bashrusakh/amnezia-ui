# Замеры compact/simplification-вёрстки

**Статус:** implementation-local отчёт о compact/simplification-проходе, не
независимая сертификация. Числовые замеры ниже относятся к указанным в каждом
разделе историческим состояниям; они не являются новыми результатами проверки
текущего candidate. Свежие 1440px Dashboard/Monitoring synthetic captures
сняты на шаблонах, CSS и JS состояния `b9347fcd43c243235448583b328029b03a8a1a2a`
4 декабря 2026 года, до изменений видимого UI в `4ff4989…`; детали — ниже и в §5.
Дополняет
[`ui-presentation-contract.md`](ui-presentation-contract.md); функциональная
истина остаётся в [`templates-contract.md`](templates-contract.md). Замеры
отражают последний simplification-проход: видимые подсказки Clients/Server
убраны, видимый флаг квоты заменён тоном полосы, удаление клиента — per-row,
bulk-popover — button-only, Dashboard — без карточки трафика, с метриками
варианта A (строка диска + три карточки CPU/RAM/Network, §2.7).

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
Dashboard показывает историческую полосу ресурсов (заменена вариантом A, §2.7);
Monitoring chart отрисован из локально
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
кадры впоследствии заменены кадрами выше (коммит `b9347fc`); результат
остаётся historical evidence для указанного SHA, не для текущего candidate.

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
  390×844. Пара 861/860 размечала границу прежней раскладки (861 — последняя
  ширина табличного ростера Clients, 860 — первая карточная). После решения
  «Строка клиента на планшете» («Вариант 1: компактные строки до 768 px»)
  компактная семиколоночная строка действует на всех ширинах ≥768 (в 768–860 —
  с ужатыми треками), карточный режим остаётся только ≤767, и пара 861/860
  размечает границу ужатых треков; замеры нового band — §2.9. Row-delete и
  Dashboard-полоса измерены на всех ширинах; прежние manage/bulk/endpoint-замеры
  §2.5–2.6 сняты на 1440/1024/390.
- **Что измерялось:** `getBoundingClientRect()` у реальных узлов
  (`.roster-head`, `.client-row`, `.row-delivery`, `.row-delete-form`,
  `.row-delete`, `.quota-bar`, `.server-chips`, `.mon-strip`,
  `.dash-status-strip`, `.dash-metrics`, `.dash-metric-card`,
  `.dash-disk-meter`, `.dash-chart`, `.dash-events`, `.system-details`,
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
| Server readiness (`.server-chips`) | ≤40px | 768/800/1024 (одна строка; ≤767 — перенос 2×2) |
| Monitoring now (`.mon-strip`) | ≤64px | 1440/1024 |
| Clients table row (`.client-row`) | ≤48px | ≥768, включая 768 (компактная строка; 768–860 — ужатые треки) |
| Dashboard strip (`.dash-status-strip`) | ≤64px | 1440/1024; 861 измерена 40px как table-reference |

Responsive-состояния ≤767 (включая 390) **намеренно не проверяются** по этим
числам: они wrap/stack. Server chips и monitoring strip перемерены 8 декабря
2026 повторно, **после** введения единого формата рамок `2px 8px` и
сокращённых подписей чипов (§4.1 presentation-контракта; источник и
идентичность — §2.2, вечерний прогон): на 390px server chips — 52px (58px с
export-fix link), monitoring strip — 99px, dashboard strip — 49.19px
(фикстура §2.7; прежний 48.19px — иная фикстура); clients cards —
129.1px (alice/carol) и 124.1px (bob) для фикстуры §1 и 129.19–136.19px для
фикстур §2.9. Server chips: цель ≤40px действует на 768/800/1024 — полоса
держит одну строку (24px normal / 30px с export-fix link, вечерний замер
8 декабря, включая 769/860/861/1440; состояния configured / missing-endpoint /
no-config и статусы чипа «Рестарт» «Не нужен»/«Требуется»/«Неизвестно»;
бывший containment-край RU 768/769 **устранён** сокращением подписей — §2.2);
ниже 768 (390–767) полоса
переносится 2×2 —
52px без ссылки / 58px со ссылкой. Monitoring strip (замер 8 декабря после
снятия внешних рамок контейнеров, §4.1): 58px на 768/800/860/861/1024 и 1440
(RU/EN; 1440 EN — 40px, держит min-height 40px); 640 — 78px RU / 57px EN;
`.freshness` — 269×24 RU / 216×24 EN. Промежуточные значения 60px (до снятия
рамок) — **stale** (−2px внешней рамки полосы; в EN на 640 снятие рамки убрало
и один перенос строки полосы — wrap-порог: 80 → 57px, пересечений нет).
Прежние значения server chips — 52px
(54px с link) на 390 и 24px / 26px с link, monitoring strip — 57.59px на
768–1440 RU / 77.59px (640) / 98.59px (390), а также 52–53px (86px с link) на
390 и 24px / 58px на 800/768 и 55px на 800/768/1024/861/860, 94.8px на 390 и
40px на 1440 (RU/EN) — **stale** (иная реализация полос/отступления `0 2px`
чипа и иная фикстура); история — в §2.2. Dashboard strip на 800/768 — 40px
(прежняя фикстура, не перемерялся).
Прежние clients cards — 129.1px
(alice/carol) и 124.1px (bob) на 800/768 — **stale**: при текущей раскладке эти
ширины держат компактную строку (§2.9: 47px, цель ≤48px выполнена).
Горизонтального скролла нет (8 декабря подтверждено на 390–1024, включая
519/640–767, RU/EN, все состояния `/server`, и повторно вечерним прогоном на
390/640/700/767 × все страницы, RU/EN). Эти responsive-значения не являются
доказательством того, что мобильные состояния укладываются в desktop-цели; в
частности, 99px Monitoring на 390 — responsive-состояние, а не провал цели
≤64px.

### 2.2 Замеры по viewport

Высоты — px; прочерк в «Clients header» означает карточный режим (текущая
раскладка: только ≤767). Строки 860/800/768 сняты до решения о компактной
строке: их числа остаются историческыми замерами прежней фикстуры, а режим
Clients (карточка `— / 129.1`) для этих ширин теперь **stale** — новые замеры
§2.9. Таблица фиксирует и desktop/table targets, и responsive-состояния;
сравнивать с hard target можно строки 1440/1024, колонку Server chips также на
768/800 (цель ≤40px действует от 768) и Clients ≥768.

**Источник обновлённых значений Server chips / Monitoring strip (8 декабря
2026):** ветка `feat/compact-panel-resources`, HEAD
`b9347fcd43c243235448583b328029b03a8a1a2a` плюс незакоммиченные правки worktree,
включая исправление переполнения полосы готовности в band 640–740 (≤767 —
перенос 2×2, см. примечание «Server chips»). Синтетическая фикстура (alice,
имя на 64 символа, carol, dave) через реальные шаблоны `internal/web` и
встроенный `panel.css`; локальный Chromium/Playwright; RU/EN; ширины
390/519/640/656/672/700/720/740/767/768/800/860/861/1024, для полос также
1440. Состояния `/server`: configured / missing-endpoint (с export-fix link) /
no-config. Горизонтальный overflow = 0 на всех перечисленных ширинах и на всех
страницах (390). Значения этих двух колонок в таблице — сначала из этого
прогона; они **stale** начиная с вечернего прогона ниже (`57.59` / `24.0
(26.0)` / `52 (54.0)` / `44.0` / `244.3` не воспроизводятся после type-scale и
framed-text правок), история сохранена в примечаниях.

**Прогон снятия внешних рамок (8 декабря 2026, вечерний; значения таблицы).**
Правка «Б»
(§4.1 presentation-контракта, карточка «Рамка в рамке: оставшиеся случаи»):
внешние рамки контейнеров вокруг текста в рамке сняты (`.mon-strip`,
`.auth-card`, HPK-диалог, `.diag-details`, `.server-basic`, `.adv-details`,
`.create-client[open]`, `.danger-zone`/restore), текст в рамке сохраняет
свой формат. Отчёты: `/tmp/opencode/ui-fix-harness/report2-post2.json`
(SHA256
`ca9150087adde96506fa0fd1f2e7f09196ff90a7e6ac03776ecbefe3494b2c17` —
матрица готовности 108 кейсов, бюджеты, композиция, hscroll-свип),
`report3-pre.json` (SHA256
`d8487c1cfca826f91289f8ea07a4c222657fef26a0a0a4d9301692d00ada0d11`) и
`report3-post.json` (SHA256
`75a341f178930636010d2cd7697f30ba682b1e42a29b559abb6b1965fb80a054` —
8 контейнерных случаев до/после, скриншоты `shots3-pre`/`shots3-post`:
390/768/1024/1440 × light/dark, computed-рамки и контраст сообщений);
fixture-бинарь — SHA256
`8296b2f0ae61c2afeea1e8e7acb7e8e3aa65ade48fe87e9b200c41e44a6d430c`;
`panel.css` — SHA256
`434ff2b49988c0e0c79d86cd3281d9d108485dde1e8dc62c1271bc429b3dce90`.
Матрица готовности **байт-в-байт идентична** до/после (полоса чипов не
тронута); клиентские и dashboard-бюджеты не изменились; Monitoring strip —
58px (60px до снятия рамок — **stale**). Форма создания (in-flow) сохранила
композицию без наложений: gap до тулбара 19px, общая левая кромка
композиции, ширина формы 380px (338px на 390), hscroll = 0; связь блока со
списком держат фон `--surface` и padding 12px — без рамки. Контраст текста
сообщений в тонированных блоках (минимум по текстовым узлам, WCAG-метод §4):
`.form-error`/`.callout` — 16.2–16.57 light / 8.5–9.29 dark, `.freshness` и
`.empty-state` — 4.76 light / 6.4 dark.

**Предыдущий прогон (8 декабря 2026, вечерний: единый формат рамок `2px 8px`
и подписи чипов).** Та же ветка `feat/compact-panel-resources`, HEAD
`a573c5fe55ac1d1ffced5600c2dccd86ed67940a` плюс незакоммиченные правки
worktree: единый формат рамок `2px 8px` (отступление чипа `0 2px` снято),
сокращённые подписи чипов и снятие внешней рамки `.ack-block` (§4.1
presentation-контракта). Та же синтетическая фикстура (alice, имя на 64
символа, carol, dave) через реальные шаблоны `internal/web` и встроенный
`panel.css` (SHA256
`ab2cb6ab1a5775781303697f3cee4f8a6fc1e0860e17f581598c7e6e52545a87`;
`catalog_ru.go` — SHA256
`535c6350b3c50aef97efffff00477d63380ed71b4ca47c45145a6c350b4485b8`);
локальный Chromium/Playwright; RU/EN; ширины
390/519/640/700/740/767/768/769/800/860/861/1024/1440; состояния `/server` —
configured / missing-endpoint (с export-fix link) / no-config × перезапуск
«Не нужен»/«Требуется»/«Неизвестно» (матрица 108 кейсов + бюджетные и
композиционные прогоны). Отчёты: `/tmp/opencode/ui-fix-harness/
report2-post.json` (SHA256
`ec73fb5b0eabd4133b7584db614cffaa7cbc0539d1c10fc23312b07b2465fd04`) и
`report2-pre.json` (SHA256
`e375b23eb7f3fdca8a7fd85029e1af0628707bd5d910f00f832180fd39c466ed` —
состояние до правок); fixture-бинарь — SHA256
`7124c6a8d2e89f90106bb9692423bfa1fc0c61fa69027cedcc756473b20e7b38`.
Колонки Server chips и Monitoring strip в таблице — из этого прогона (позже
перемерены прогоном снятия внешних рамок выше); колонка
client row Monitoring (`44.0` / `244.3`) остаётся историческим значением
прежнего прогона/фикстуры (spot-замер текущего состояния даёт 47px для
desktop-строк и 259.5px для карточки alice в 4-строчной фикстуре harness — не
строго сопоставимо с фикстурой §1); Clients — исторические значения прежних
прогонов (†, §2.9); Dashboard strip/system top на 1440/1024/768/390 обновлены
в §2.7, на 861/860/800 после замены band на метрики не перемерялись.
Горизонтальный overflow = 0 на всех перечисленных ширинах и страницах.

| Viewport | Clients header / row (alice) | Server chips, normal (с export-fix link) | Monitoring strip / client row (alice) | Dashboard strip / system top | hscroll |
|---|---:|---:|---:|---:|---:|
| 1440 | grid / 47.0† | 24.0 (30.0) | 58.0‡ / 44.0 | 40.0 / 495.36 | 0 |
| 1024 | grid / 47.0† | 24.0 (30.0) | 58.0‡ / 44.0 | 40.0 / 491.06 | 0 |
| 861 | grid / 47.0† | 24.0 (30.0) | 58.0‡ / 44.0 | 40.0 / —†† | 0 |
| 860 | grid / 47.0 (§2.9) | 24.0 (30.0) | 58.0 / 44.0 | 40.0 / —†† | 0 |
| 800 | grid / 47.0 (§2.9) | 24.0 (30.0) | 58.0 / 44.0 | 40.0 / —†† | 0 |
| 768 | grid / 47.0 (§2.9) | 24.0 (30.0) | 58.0 / 44.0 | 40.0 / 647.55 | 0 |
| 390 | — / 130.09 | 52 (58.0) | 99.0‡ / 244.3 | 49.19 / 866.92 | 0 |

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

`††` Dashboard system top на 861/860/800 после замены ресурсной band на
метрики варианта A не перемерялся; прежние 377.6 / 401.6 / 401.6 описывают
старую композицию. Актуальные 1440/1024/768/390 — в §2.7.

`‡` Текущая проверка Monitoring: реальный HTML `web.Render`/шаблона для RU/EN
с текущим встроенным `panel.css`, локальный Chromium/Playwright. Полоса
измерена в состояниях со свежими данными, с первым неполученным опросом
счётчиков, с устаревшим снимком и при недоступном runtime. Высоты
`present / unpolled / stale / runtime-off` соответственно: 861 —
`55 / 60 / 60 / 60px`; 1024 — `55 / 60 / 60 / 60px`; 1440 —
`40 / 41 / 41 / 41px`. Весь этот набор — **stale** (прежняя реализация
полосы; 55/40 не воспроизводятся): состояние `present` перемерено 8 декабря
2026 и **перемерено повторно вечером** (источники — выше, включая прогон
снятия внешних рамок контейнеров): RU `58px` на
861/1024/1440, EN `58px` на 861/1024 и `40px` на 1440 (промежуточные
значения `60px` и `57.59px` — **stale**); иные
три состояния не перемерялись. Прежнее
«результаты одинаковы в RU и EN» для 1440 также **stale** (RU/EN расходятся).
Горизонтальный overflow в `present`-состоянии равен нулю (подтверждено 8
декабря на 390–1440); для трёх иных состояний это остаётся утверждением того
замера. На 390px overflow также 0; высота
остаётся responsive и не сравнивается с desktop-целью. Видимое сообщение
«Счётчики ещё не опрошены» / “Counters have not been polled yet”, no-poll
статус и неданные значения остаются в DOM; stale-состояние сохраняет время
последней успешной выборки. Это implementation-local браузерное измерение,
не независимая сертификация и не утверждение о всех возможных данных.
Измерялись актуальные содержимое шаблона и встроенный CSS на текущем worktree.

Примечания:

- **Hard targets:** server readiness ≤40px, monitoring now ≤64px, dashboard
  strip ≤64px и clients table row ≤48px относятся к desktop/table-состояниям
  (1440/1024; Clients ≥768 и server readiness 768/800/1024 — см. §2.1 и
  §2.9). 861 измерена 40px для dashboard
  strip как table-reference, не отдельное расширение hard-target scope.
  Значения 390 (и иных ≤767) ниже — измеренное responsive-поведение, а не
  проверка этих порогов; для monitoring/dashboard полос 800/768 также остаются
  responsive-значениями (server readiness на 768/800 входит в цель ≤40px,
  замер 8 декабря), а цель clients row ≤48px на 800/768 проверена фикстурами
  §2.9 (47px).
- **Clients:** от 768px включительно — семиколоночная ARIA-таблица с видимой
  шапкой (в 768–860 — ужатые треки); закрытая строка — 47px на
  768/800/860/861/1024/1440 (RU/EN; §2.9 и †), что укладывается в цель ≤48px.
  Предыдущее измерение
  `be9fc2b` до CSS-исправления давало 57.25px на 1440px и является историческим.
  Карточная строка — только ≤767: на 390 alice/carol
  129.1px, bob 124.1px (фикстура §1) и 129.19–136.19px (фикстуры §2.9);
  карточные числа для 860/800/768 — **stale** (эти ширины больше не карточные).
  Колонка действий — 156px (≥861) и 152px в 768–860, внутри неё per-row delete
  24×24 (28×24 в карточке); см. §2.5. Заголовок трафика — `Трафик, МБ` / `Traffic, MB`, ячейки
  unitless decimal MB: `0`, `<0.01`, `1.05`, `5000`; max 2, без KB/KiB/MiB;
  лимиты — `↓ 20 / ↑ 5 Mbps`, пропуск направления — `—`, «Без лимита» только
  когда оба не заданы; квота — adaptive `used / limit UNIT` (полное правило
  §2.4), в фикстуре одновременно `4.2 / 5 GB · 84%` и `2.24 / 1 MB · 223%`.
  В карточках ≤767 верхние края текста лимита и квоты совпадают
  (`0.00px` на 390, было `-2.50px`; замер 860 относится к прежнему карточному
  режиму и stale); progress-bar сохранился. Горизонтального
  скролла нет ни в одном режиме. Границы статуса и трафика — §2.8.
- **Server chips** (вечерний замер 8 декабря 2026 после единого формата рамок
  `2px 8px` и сокращённых подписей чипов, источник — §2.2): 24px в обычном
  состоянии, 30px с ссылкой «Задать» / “Set” (чип экспорта) на всех ширинах;
  полоса — одна строка 24/30px на 768/769/800/860/861/1024/1440. Покрытие
  состояний: RU/EN × configured / missing-endpoint (с export-fix link) /
  no-config × статусы чипа «Рестарт» «Не нужен»/«Требуется»/«Неизвестно» —
  матрица 108 кейсов: высота 24/30px, одна строка и **escape 0px** (включая
  бывший containment-край RU 768/769) держатся во всех сочетаниях. Цель ≤40px
  действует на 768/800/1024 и выполняется;
  ниже 768 (390–767) полоса переносится 2×2 — 52px без ссылки / 58px со
  ссылкой (замерены 390/519/640/700/740/767). Прежние значения 24px / 26px с
  ссылкой, 30px (широкие экраны), 58px (800/768), 52–53px /
  86px (390), 52/54px в band 390–767 — **stale** (отступление чипа `0 2px`,
  прежние подписи и фикстура).
- **Containment-край полосы готовности (устранён 8 декабря 2026):** в RU
  комбинации missing-endpoint (чип «Endpoint — Не задан» + ссылка «Задать» /
  “Set”) и статуса чипа «Рестарт» «Неизвестно» / “Unknown” на ширине ровно
  **768** четвёртый чип горизонтально выходил за правую
  границу box полосы `.server-chips` на **2px** (на **769** — на **1px**; на
  770 и шире, в EN и в прочих сочетаниях состояний/статусов на 768/769 — 0);
  при введении единого формата `2px 8px` без сокращений подписей вылет был бы
  **50px** при page hscroll 28px. Сокращение подписей чипов (§4.1
  presentation-контракта, решение владельца «Д») устраняет край: **escape
  0px** на 768/769 и во всех прочих сочетаниях (матрица 108 кейсов, вечерний
  прогон — §2.2). История края (принятый прежде косметический край 2px/1px)
  воспроизводилась кейсом `oneline-rs-ru-768-fix-unknown` harness
  `/tmp/opencode/chips-band-harness`
  (`report-after.json`, SHA256
  `7348b402e5e4253bf435bac0e4f83946c312f872f87c4f83789ad9afd0e17799`) и
  независимой перепроверкой (2px/1px). Геометрия кейса байт-в-байт одинакова в
  `report-before.json` (SHA256
  `901d3ebeb22ada9af99aaf96828c35306951ea6a1082644b450b9e39cdddd2b5`) и
  `report-after.json`, то есть край существовал **до** исправления переполнения
  полосы в band 640–740; эти записи и SHA — исторические для прежней геометрии
  подписей.
- **Monitoring** (полоса перемерена после снятия внешних рамок контейнеров
  8 декабря 2026, источник — §2.2): 58px на 768/800/860/861/1024 и 1440
  (RU/EN; цель ≤64px), 1440 EN — 40px (держит min-height 40px),
  640 — 78px RU / 57px EN; на 390px — 99px. `.freshness` — **269×24 RU / 216×24 EN**
  (постоянно на 390–1440; состояние `is-stale` с подписью и возрастом).
  Прежние 60px (до снятия рамок — **stale**; в EN на 640 — 80px до
  wrap-порога: снятие 2px рамки убрало один перенос строки полосы, стало
  57px), 57.59px (768–1440 RU) / 77.59px (640) / 98.59px (390), а также 40px
  (1440) / 55px
  (1024/861/860/800/768) / 94.8px (390) — **stale**. Строка таблицы Monitoring
  (44px — историческое значение прежнего прогона; spot-замер текущего
  состояния — 47px); карточки 390px — alice/bob 244.3px, carol 189.3px.
  В карточном режиме `.client-ip` на `--surface-2` даёт контраст **15.89:1
  light / 11.2:1 dark** (desktop 4.76:1 не менялся). 98.59px — responsive-
  значение, не повод сравнивать его с ≤64px. В полосе виден только порт
  (`55424`), не `peers`; все скорости — Mbps-only, трафик клиентов — decimal
  MB/GB (`5.4 MB`, `1.05 MB`), без KB/KiB/MiB.
- **Сообщения (framed text, класс «сообщения»)** (замер 8 декабря 2026 после
  унификации формата, §4.1 presentation-контракта, карточка «Единый формат
  рамок: область», выбор «1: два класса, единый формат в каждом»): единый
  computed-формат всех размещений — padding `7px 10px`, радиус **6px**
  (`--radius-sm`; в решении «8px» — фактическое значение токена, оставлен
  токен ради неизменности эталона `.form-error`/`.callout`), граница
  `1px solid` + **3px** акцентная полоса слева
  (`7px 10px|6px|1px/1/1/3px|solid`) — у `.form-error` (10 размещений:
  create/meta/limits/quota/settings-password/settings-restore/basic/advanced/
  setup/QR), `.flash` (success/error/warning/info), `.callout` (login warn,
  login info, HPK-диалог, блок перезапуска, runtime-off) и `.empty-state`
  (пустой список Clients, диагностика без конфига): 21 размещение ×
  390/768/1024/1440 × light/dark. Прежние отступления — **stale**: `.flash`
  `11px 13px`, `.ack-block .callout` `5px 7px` (скрытый пятый стиль),
  `.empty-state` — пунктир `1px dashed` + `--radius-md` (10px) + `18px 14px`.
  Акценты по семантике типа: error `--err`, warn `--warn`, success `--ok`,
  info/нейтральное `--accent`; `.empty-state` несёт **`--accent`**
  (информативное «пока нет данных», тот же токен, что у `.flash-info`/
  `.callout-info`). Контраст текста (минимум по текстовым узлам, метод §4) —
  **без изменений** против состояния до правки: `.form-error` 16.2 light /
  9.29 dark, `.callout` 16.57 / 8.5, `.flash` 4.76 / 6.4, `.empty-state`
  5.17 / 10.91 — все ≥ 4.5. Перенос длинных RU/EN-строк (~200 символов):
  self-overflow 0 и hscroll 0 на 390/768 во всех четырёх классах. Источник:
  fixture-прогон `/tmp/opencode/ui-fix-harness/report5-pre.json` (SHA256
  `a9135ac28127c08c9945f9f240dbd587827a830e44cb9f22a93ca53b93e337db`) и
  `report5-post.json` (SHA256
  `01b651d1993deb53b149fa990768579f0dd478e6e6ffd5e9e10c437ef5dbc184`);
  скриншоты `shots5-pre`/`shots5-post` (168 каждый); fixture-бинарь — SHA256
  `8e6f743e58cdb3a6c0a7b0aca9721264a0031b4f2afaccf0bc6f870d3652cb13`;
  `panel.css` — SHA256
  `ec4adc325f60d348491117c9da9a9f48a42c3141fd96e310e622bd273865a340`.
  У `.empty-state` высота упала с прежних 18×14-отступов до формата класса
  (пустой список Clients — заголовок + строка действия). Контрольный прогон
  бюджетной матрицы (203 кейса, тот же fixture) — 0 провалов: чип-матрица
  готовности **108/108 байт-в-байт идентична**, Dashboard 40px, Monitoring
  58px, строки Clients 47px ≥768, карточки 390 — 130.19–136.19px, hscroll 0,
  композиция create-формы (открытое состояние) без наложений, потоки
  удаления сохранены.
- **Dashboard:** статусная полоса 40px на 1440/1024/768 (цель ≤64px);
  на 390px — 49.19px (responsive-значение фикстуры §2.7). Метрики варианта A
  (unframed строка диска + три карточки) — **154.77 / 152.47 / 284.95 /
  284.95 / 284.95 / 415.14px** на 1440/1024/861/800/768/390; события шириной
  **1124 / 740 / 745 / 684 / 652 / 362px** начинаются на **288.77 / 284.47 /
  416.95 / 440.95 / 440.95 / 660.33px** и начинаются above the fold на
  900/900/900/900/900/844. Отдельной карточки трафика нет; в полосе одна
  строка скоростей. Прежние значения полосы `.dash-resources` (51.58px,
  Δ событий 65.58px) относятся к предыдущей band-версии и заменены §2.7;
  860 в этом прогоне не перемерялся. Суммы RX/TX — decimal MB/GB (`5.4 MB`,
  `1.05 MB`), без KB/KiB/MiB. Детали метрик — §2.7.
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
normal-case, 600; `.group-legend` — 12px uppercase, letter-spacing 0.05em,
margin 11px 0 5px; `.field-label` — 12px. Зазоры title→label 10px,
label→input 4px, input→hint 4px, hint→legend 9px, legend→label 5px.
Отдельной legend `СТАТУС ONLINE` нет; поле называется `Порог online`, а
единственная group legend в monitoring — `ХРАНЕНИЕ ДАННЫХ`. Шрифтовые
значения — rendered-замер 8 декабря 2026 (fixture-прогон
`/tmp/opencode/docs-fix-probe/report-docs-fix.json`, SHA256
`8cc27498b50f811d2bfeeb8f2ad4ad0ed96323a8beb79aac71ea1f52c6ca3558`:
синтетические страницы через реальные шаблоны и bundled `panel.css` — SHA256
`4c74ed69967dbd6563cf4749a36387b097f327eec168283ef02b73889a8377c7`;
состояние HEAD `4e5bb9b90e59c1f31d4263bd80f8b453cfd6949b` + worktree-дельта
`f6e77ff154540d7262f0675126ddf5e7b0e0d005f71e9232675fdf14b09fd874`):
`.group-legend` — 12px uppercase (0.05em) в Settings и на Server,
`.field-label` — 12px во всех контекстах (`.settings-section`, `.manage-block`,
обычная форма), `.quota-nums`/`.quota-percent` — 12px. Прежние `.group-legend`
10px / `.field-label` 11px — **stale** (до type-scale-нормализации).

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
- **Ритм:** `.manage-title` — 12px/600/normal-case; `.field-label` — 12px
  (исторические 11px в этих замерах — **stale** после type-scale-нормализации,
  §2.3); inputs и select — 32px; textarea `rows=2` — 50px; кнопки — 24px;
  `.field-hint` — 12px (исторические 10px — **stale**), но в текущем manage-теле
  их **0**. Пары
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
  строке); пересечений действий и шеврона нет, hscroll = 0. Открытое
  подтверждение удаления на 64-символьном имени остаётся в потоке: строка —
  **152.5px** на 1440/1024, карточка — **213.69px** на 390 (fixture-замер
  8 декабря 2026; идентичность прогона, полная таблица высот и история — §2.9).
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

### 2.7 Dashboard metrics (вариант A)

Состояние источника: ветка `feat/dashboard-metrics`, HEAD
`33e1c15378a2a87729404b32abd62c06dbc011a4`; в worktree — незакоммиченные
backend-правки контракта метрик и UI/docs/test-правки (без коммита). Замеры
сняты с копии этого worktree после реализации варианта A (решение пользователя
2026-12-09: диск — unframed-строка в заголовке секции, ниже три карточки
CPU/RAM/Network) и повторены на финальных шаблонах/CSS. `panel.css` SHA256
`a4ebddaa651deeb179300ebaed13878643aa485a9c51a33833df4960f4190870`;
`templates/fragments/dashboard-status.html` SHA256
`235af4304751e8aa230a84b746cae13043215e63044404d35b0e3d64ed5f1fb7`;
отчёт `measure.json` SHA256
`d53abe12affc6df38d2236c971bbdb5afb63e4bd79904e54c80e08c5d3d82d43`
(JS enabled, scripts stripped; true JS-disabled flash numbers — separate
evidence below). Повторный прогон дал те же геометрические числа, что в
таблице ниже.

**Метод и команда.** Полная страница `/dashboard` рендерилась настоящими
`web.New` / `web.Render` из копии worktree; временный harness лежал вне
репозитория. Скрипты (`<script>`) удалены из HTML, но Chromium/Playwright
запускался с **JavaScript enabled**: страница не исполняет JS, однако это
server-rendered/scripts-stripped прогон, а не `<noscript>`-путь. Локальные
шрифты, `file://`, Chromium/Playwright (Python):

```
MEASURE_OUT=/tmp/opencode/an-ui-metrics-measure/out \
  go test ./internal/web -run TestZZMeasurePages -count=1
python3 /tmp/opencode/an-ui-metrics-measure/measure.py
```

**Фикстура.** `sampleDashboard`: 5 клиентов, 3 online, скорости
`1.24 Mbps` / `0.76 Mbps`, 37 доступных точек системы (13 правых бакетов
CPU/RAM) и 37 сохранённых точек сети (31 правый бакет Rx/Tx), по 50 бакетов
на серию; coarse-сетки — попарное усреднение тех же 50 бакетов в 25.
RU и EN, dark на 1440×900 / 1024×900 / 861×900 / 800×900 / 768×900 /
639×900 / 390×844. Light проверен на 1440/390; long-values (RAM
`1234.56 / 2199.02 GB`, диск `1850 / 2000 GB`, 92%) — на 1440/390 RU и
390 EN. В measurement fixture `Flashes` **очищается** (`data.Flashes=nil`),
потому что сам `sampleDashboard` несёт flash: все числа ниже — flash-free.

**Flash provenance (не входит в основную таблицу).** Independent tester,
**true JS disabled** (`java_script_enabled=False`, срабатывает
`<noscript>.flash-close{display:none}</noscript>`): `.flash` — **35px**;
events top растёт на **+49px** на 1440 и на **+47px** на 390; page height на
390 — **977px**. Прогон выше — **JS enabled, scripts stripped**: `.flash` —
**40px** (24×24 `.flash-close` не скрыт), events top **+54px** на 1440 (40px +
14px gap; page height остаётся 900) и **+52px** на 390 (40px + 12px gap;
page height 930→982px); геометрия `.dash-metrics` (header/grid/cards) в обоих
режимах не меняется, flash сдвигает только содержимое ниже. Числа 40px/+54/+52
нельзя подписывать как JS-disabled. Поэтому таблицу нельзя воспроизводить из
flashed `sampleDashboard` без этой поправки.

| Viewport | `.dash-metrics` w×h | grid | card h (CPU/RAM/Net) | header | events top | hscroll |
|---|---:|---|---:|---:|---:|---:|
| 1440 | 1124×154.77 | 3×366.67 | 130.17 / 130.17 / 130.17 | 15.59 | 288.77 | 0 |
| 1024 | 740×152.47 | 3×238.67 | 127.88 / 127.88 / 127.88 | 15.59 | 284.47 | 0 |
| 861 | 745×284.95 | 2×366.5 + Network 745 | 118.19 / 118.19 / 130.17 | 15.59 | 416.95 | 0 |
| 800 | 684×284.95 | 2×336 + Network 684 | 118.19 / 118.19 / 130.17 | 15.59 | 440.95 | 0 |
| 768 | 652×284.95 | 2×320 + Network 652 | 118.19 / 118.19 / 130.17 | 15.59 | 440.95 | 0 |
| 639 | 611×415.14 | 1×611 | 118.19 / 118.19 / 130.17 | 15.59 | 654.03 | 0 |
| 390 | 362×415.14 | 1×362 | 118.19 / 118.19 / 130.17 | 15.59 | 660.33 | 0 |

Снятие рамки/фона/паддинга у disk-строки уменьшило header с 23.59 до
**15.59px** и events top на **8px**; card heights и grid не изменились.
Long-values на 390 больше не переносят disk-строку: header 15.59px, metrics
415.14px, events top 660.33px, hscroll 0.

- **Сетка:** три колонки на ≥1000px; на 1024 карточка — 238.67px (самая узкая
  из измеренных), поэтому сеть использует 14px и держит обе скорости в одной
  строке. 640–999 — две колонки, Network на всю ширину (861 — 745px,
  800 — 684px, 768 — 652px); <640 — одна колонка. Events top —
  288.77/284.47/416.95/440.95/440.95/654.03/660.33px на
  1440/1024/861/800/768/639/390; все начинаются above the fold на
  900/900/900/900/900/900/844. Страница на 390 — 930px, карточка событий
  начинается выше fold и доступна скроллом.
- **Строка диска:** header 15.59px; `.dash-disk` — **unframed** (без
  border/background/padding/radius), 200×15.59px RU / 195×15.59px EN,
  meter 40×6px, `progress.tabIndex = -1`; текст — `--text` на `--bg`.
  На 390 строка x=176..376 RU. Long-values на 390 — 210×15.59px,
  x=166..376, остаются в одну строку; header/metrics/events не растут,
  hscroll 0.
- **Типографика:** в metrics присутствуют только 12/14/16/20px; минимальный
  видимый текст — 12px (chart arrows/подписи), значения CPU/RAM — 20px, сеть
  — 16px (14px на 1024), avg/pk — 12px. Tabular-nums; header/labels uppercase
  12px. Light-тема даёт те же размеры.
- **Графики:** в DOM 300 серверных столбцов: dense 200 (50 CPU +
  50 RAM + 2×50 сеть) и coarse 100 (25 + 25 + 2×25), видима одна сетка.
  `.dash-chart` — 28px, `gap: 2px`, `aria-hidden`; база 3px, cap
  `max-width: 6px`; на широкой карточке столбцы растут, остаток уходит в
  промежутки. Измерено: dense 4.86px (1440/861), 4.23px (800), 3.92px (768),
  6px с промежутками ~5.82px (639), 4.77px (390). На 1024 content width
  карточки 212.66px <248px, поэтому видима coarse-сетка: 25 столбцов,
  6px, промежутки ~2.69px; dense скрыта. Измеренный ноль (`is-zero`, 1px) и
  невидимый missing-bucket проверены render/CSS-тестами
  (`TestDashboardMetricsStates`, `TestPanelCSSDashboardMetrics`,
  `TestCoarseBuckets`), не этой браузерной фикстурой.
- **Длинные значения:** RAM capacity `1234.56 / 2199.02 GB` — 129×15.59px,
  disk total `1850 / 2000 GB` — 93×15.59px; `scrollWidth == clientWidth`,
  `text-overflow: clip`, `white-space: normal`, `overflow-wrap: anywhere`,
  значения внутри карточек/строки, без ellipsis; hscroll 0 на 390/1440.
- **История:** title у CPU/RAM — `Доступных точек: 37 · последняя точка:
  21:05:00`, у сети — `Сохранённых точек: 37 · последняя точка: 21:05:00`
  (EN `Available samples: 37 · last point: 21:05:00` /
  `Stored samples: 37 · last point: 21:05:00`) на всех измеренных
  ширинах и в light; CPU/RAM используют собственные `HistoryPoints`/`LastAt`,
  сеть — `Network.History.Points`/`Network.History.LastAt`. Общий
  `System.History` и номинальное окно/`Window`/`Interval` в title не попадают
  (`TestDashboardHistoryTitlesHonest` различает per-card counts 12/34/56,
  сетевой stored-samples key и отсутствие `5m0s`).
- **A11y/цвета:** в metrics 0 focusable, 0 `aria-live`, 1 `<progress>`
  (tabIndex −1); графики/иконки `aria-hidden`. `.dash-metrics-title` и текст
  disk-строки — `--text` на `--bg`: **16.54:1 light / 11.88:1 dark** (не
  `--text-2` с 4.44:1); disk-строка не добавляет третий framed-text класс.
  Карточки — `--surface` (`#1e1e2a` dark / `#ffffff` light), border
  `--border`, radius 10px, shadow none. Иконки и столбцы: CPU/RX —
  `--accent` (`#6366f1` dark / `#2563eb` light), RAM/TX — `--ok`
  (`#10b981`); Network icon — accent; подписи, capacity и avg/pk —
  нейтральные `--text`/`--text-2`. RU/EN-геометрия совпадает.
- **Границы доказательств:** Chromium — единственный браузер; screen reader,
  физические устройства, реальный htmx-swap и production runtime не
  проверялись. Light проверен на 1440/390, EN light не снимался; flash
  проверен отдельными страницами 1440/390 RU и 1440 EN в контексте
  JS enabled / scripts stripped; true JS-disabled flash-числа — independent
  tester evidence выше; состояния unavailable/stale/unpolled/zero/no-history
  проверены render-тестами, не скриншотами. Числа относятся к указанному CSS
  SHA/worktree, а не к будущим изменениям.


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
  §2.1; monitoring strip 98.59px на 390 (замер 8 декабря; прежние 94.8px —
  stale) остаётся responsive-значением.

### 2.9 Планшетный band 768–860: компактная строка (решение «Строка клиента на планшете»)

Решение пользователя (карточка «Строка клиента на планшете», выбран «Вариант 1:
компактные строки до 768 px») оставляет компактную семиколоночную строку Clients
на **всех** ширинах ≥768; карточный режим остаётся только ≤767. В 768–860
действуют ужатые треки
`24px minmax(58px,1fr) 76px 81px 102px minmax(126px,1.2fr) 152px` (базовые
≥861 — `24px minmax(86px,1.4fr) 76px 82px 112px minmax(158px,1fr) 156px`).
Это решение плотности поверх комфорта touch-target в этом band;
задокументированный trade-off — усечение длинных значений (см. ниже).

Замеры — два независимых synthetic harness (Chromium/Playwright, реальные шаблоны
`internal/web` и `panel.css`, RU и EN):
`/tmp/opencode/compact-768-harness/report-final.json` (живая fixture-страница
на реальных шаблонах/встроенном CSS этого worktree; 4 строки, включая
64-символьное имя, `↓ 1000 / ↑ 1000 Mbps`, квоту `8499.15 / 9999 GB` и трафик
1 TB; SHA256 отчёта
`43f4a69abc9c7b4c17db2898dffba077d8c36d7154162ed8ee3e6d55c8ffc69a`) и
`/tmp/opencode/m1-measure.json` (статические страницы `/tmp/opencode/m1-pages/`,
отрендеренные шаблонами `clients.html`, `partials/monitoring-live.html`; SHA256
отчёта `9166be4905cbb2aa06e096b05ac1e339464135d3e55058e303df69420969d20d`).

**Идентичность и пины (пересмотрено 8 декабря 2026).** Оба прогона сняты в
рабочем дереве `feat/compact-panel-resources` на HEAD
`b9347fcd43c243235448583b328029b03a8a1a2a` плюс незакоммиченные правки того
момента — состояние **до** исправления переполнения полосы готовности в band
640–740 (не то же состояние, что у замеров §2.2 от 8 декабря). Идентичность
привязана к измеренным файлам и их SHA256, а не к хешу tracked diff: diff
этого worktree включает сам этот документ, поэтому такой пин самореферентен —
правка документа меняет его, и он не фиксирует, какие файлы измерялись.
Прежние маркеры `ce524a1b…` (tracked diff) и `f3b695dc…` (предшествующий diff)
остаются только историческими метками прогонов, не идентичностью. Измеренные
файлы m1 (сохранены в fixture, перехешированы при пересмотре):
`/tmp/opencode/m1-pages/static/css/panel.css` — SHA256
`2bd2fc14543bca869a7286e2d075fb4b328a1d269111b43d1b6373673d546b6a`,
`/tmp/opencode/m1-pages/clients-ru.html` — SHA256
`41d5a53aa7d7cba0ef27363ddbb961de10b28433c52e92217975f19216b44e81`,
`/tmp/opencode/m1-pages/clients-en.html` — SHA256
`cd5deafdac9c0494c5c6049294e518a0f490a84bb80d390d12d4efcfe65a0ab8`.
Этот CSS — состояние **до** chips-исправления; прежнее утверждение «`clients.html`,
`monitoring-live.html` и `panel.css` байт-в-байт совпадают с этим worktree» для
`panel.css` теперь **stale**: у текущего candidate (тот же HEAD + более поздние
локальные правки) `internal/web/static/css/panel.css` — SHA256
`97689b2ed459e096e236661d2c0e14244271ec066ffca5f818c743a6a247888f`. Для шаблонов
утверждение остаётся в силе и подтверждено байтовой сверкой с копиями,
встроенными в fixture-бинарь compact-768 (в нём — тот же измеренный CSS):
`internal/web/templates/clients.html` — SHA256
`5ea1f66122a40d7bcc2961ce90621c057474017952dab2a12d23ca454f56b9d9`,
`internal/web/templates/partials/monitoring-live.html` — SHA256
`1b3bae27af61c183a55cc7b7861913825094760010de07bb13e87978fbf9fcdc` (оба хеша —
текущие файлы worktree, вычислены 8 декабря 2026). compact-768 измерял
отрендеренные страницы, которых fixture не сохранил; его render-источники
зафиксированы fixture-бинарём `/tmp/opencode/compact-768-harness/fixture` —
SHA256 `b5cfe112e7e030b3c59f2365387bc0d70d513e3c844b3b6fefd080b8d3844356`.
Прогон `report-baseline.json` (SHA256
`4b1eaf873d2993c4f04845291ab3804d2e5b6de735924ca6076ba355b8ba8e90`) того же
harness снят на более раннем состоянии (маркер — предшествующий diff `f3b695dc…`)
**до** перехода на компактную строку: его карточные высоты для 768–860 —
136.19/136.19/135.19/130.19px и для текущего CSS **stale**. Оба harness —
fixture-свидетельство на синтетических данных, не production/runtime-замер и не
независимая сертификация.

**Open-delete envelope (перемерено 8 декабря 2026).** Высоты строк с открытым
подтверждением per-row delete ниже сняты fixture-прогонами на синтетических
строках (5 строк, имена 5/30/64 символов) через реальные шаблоны
`internal/web` и bundled `panel.css`, Chromium/Playwright, RU (EN сверен на
390/1024 — высоты идентичны): `/tmp/opencode/type-fix-harness/report-after.json`
(SHA256
`95b0905792e9f4fe8afce6de4c2f38672bdf3ec3fb4a92d2b6869267c3da0e39`;
390/768/860/1024) и `/tmp/opencode/docs-fix-probe/report-docs-fix.json`
(тот же прогон, что в §2.3; 768/800/860/861/1024/1440/390 — совпадающие ширины
дали те же значения). Состояние обоих: HEAD
`4e5bb9b90e59c1f31d4263bd80f8b453cfd6949b` + worktree-дельта
`f6e77ff154540d7262f0675126ddf5e7b0e0d005f71e9232675fdf14b09fd874`,
включая `.row-delivery .btn` 10→12px; измеренные файлы — `panel.css` SHA256
`4c74ed69967dbd6563cf4749a36387b097f327eec168283ef02b73889a8377c7` и
`clients.html` SHA256
`5ea1f66122a40d7bcc2961ce90621c057474017952dab2a12d23ca454f56b9d9`
(пины по измеренным файлам — по правилу выше; delta-хеш относится к дереву до
настоящих docs-правок). Состояние **до** `.row-delivery .btn` 10→12px снято тем
же harness в `/tmp/opencode/type-fix-harness/report-before.json` (SHA256
`410b2bc4c35223b26669daf847e3c034a10cdce46e409f74e6bfbf69a6961396`;
`panel.css` — SHA256
`586a94e900b9972b052bf9d49ca13014f332207533d1f602a022b3da5f217dc2`).
Render-источники зафиксированы fixture-бинарями
`/tmp/opencode/type-fix-harness/fixture` (SHA256
`05ad5a584d8dd071fbd4d5cf839443d83f4040d9bb187f52a0272c44c1446749`) и
`/tmp/opencode/docs-fix-probe/fixture` (SHA256
`b7587eb082b13c80606b82a995e63db4ecef053fa9369b13fbab7df0e6330a50`).
Это fixture-свидетельство на синтетических данных, не production/runtime-замер
и не независимая сертификация.

| Показатель, px | 768 | 800 | 860 | 861 | 1024 | 1440 |
|---|---:|---:|---:|---:|---:|---:|
| Закрытая `.client-row` | 47 | 47 | 47 | 47 | 47 | 47 |
| Строка с открытым per-row delete, короткое имя (в потоке) | 98.5 | 98.5 | 98.5 | 99.5 | 99.5 | не изм. |
| То же, 64-символьное имя (подпись «Удалить …» переносится) | 166.5 | 166.5 | 166.5 | 152.5 | 152.5 | 152.5 |
| hscroll страницы | 0 | 0 | 0 | 0 | 0 | 0 |

- **Высота строки:** высота закрытой строки (47px) измерена обеими фикстурами на
  768/800/860/861/1024/1440 в RU и EN (compact-768 — также в dark-теме на 768)
  и укладываются в жёсткую цель ≤48px, которая действует на всём band ≥768
  (§2.1). Подтверждение удаления остаётся в потоке строки: короткое имя даёт
  98.5px в 768–860 и 99.5px ≥861 (compact-768 на 768/800/860/861/1024;
  подтверждено type-fix-прогонами на всех ширинах); при
  64-символьном имени подпись кнопки «Удалить …» переносится — строка 166.5px в
  768–860 и 152.5px ≥861 (type-fix-фикстуры: `after` на 768/860/1024,
  `docs-fix-probe` на 768/800/860/861/1024/1440). Прежние 151.5px (768–860) /
  152.5px (≥861) из m1 (768/800/860/861/862/1024/1440) — **stale**: более раннее
  состояние; состояние до 12px-фикса давало 139px (768–860) / 127.5px (1024)
  (`report-before`). Пересечений
  строк и контролов нет, форма подтверждения в потоке и во вьюпорте,
  hscroll = 0 в обоих случаях.
- **Карточки ≤767:** единственный обязательный порог там — отсутствие
  горизонтального скролла страницы; он выполнен (hscroll = 0 на 390/519/640/767
  в RU/EN). Высоты карточек на 390 — 136.19/136.19/135.19/130.19 (compact-768:
  carol/alice/64-символьное имя/dave) и 136.19/136.19/134.19/129.19 (m1:
  alice/64-символьное имя/carol/bob); на 519/640/767 высоты те же (m1). Прежние
  карточные числа для 860/800/768 (§2.1/§2.2) описывают прекращённый режим —
  **stale**. С открытым подтверждением удаления на 64-символьном имени карточка
  390 растёт до **213.69px** (type-fix-фикстуры `after`/`docs-fix-probe`, RU и
  EN; до 12px-фикса — 208.69px, `before`); пересечений и hscroll нет.
- **Trade-off плотности (усечение):** в 768–860 узкие треки усекают длинные
  значения ellipsis-ом (замеры `clips-*` RU/EN на 768/800/860):
  `↓ 1000 / ↑ 1000 Mbps` и `8499.15 / 9999 GB` усечены на 768/800 (box 126/99
  против need 140/119) и на этой фикстуре помещаются на 860 (box 159/132);
  summary трафика `↑ 1000000 · ↓ 1000000` усечён на всех трёх ширинах
  (box 102, need 147); 64-символьное имя усекается внутри ячейки имени и
  остаётся в строке. Полные значения не теряются: весь текст остаётся в DOM и
  accessible name, трафик и квота раскрываются нативными `<details>`
  (`.traffic-disclosure` — оба полных значения, `.quota-disclosure` — точные
  байты), лимит скорости — в теле «Управление» (форма «Ограничение скорости»).
  Раскрытия идут в потоке и увеличивают высоту строки без перекрытий
  (открытый traffic-disclosure на 768 — 151px, `disclosure-open-768`).
- **Fit band:** при classic-scrollbar-прокси на 768 page hscroll = 0 и строки
  47px (`scrollbar-proxy-768`; контент-бокс ростера 637px);
  пересечений ячеек нет (`no-cell-collision-*`, RU/EN): 768/800 —
  `24px 73px 76px 81px 102px 126px 152px`, 860 — `24px 132.266px 76px 81px 102px
  158.719px 152px`, 861 — базовые `24px 86px 76px 82px 112px 158px 156px`.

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
| `.server-chip a` | 42×24 (RU «Задать», замер 8 декабря; 88×24 — **stale**) |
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

README показывает RU synthetic-fixture captures 4 декабря 2026:
1440×900 JPEG для пяти экранов; 390px/1024px PNG в
`docs/assets/current/` содержат соответствующие кадры для всех
пяти экранов. Все файлы сняты на состоянии раздела «Candidate captures» выше
(HEAD `2f50432…` плюс локальные правки реализации) и вошли в репозиторий
коммитом `b9347fcd43c243235448583b328029b03a8a1a2a`. Их видимый UI — **stale**
начиная с `4ff4989aec1b872a1118b027336a87b05813d327`: кадры предшествуют
**всем** изменениям видимого UI после фиксации — семи коммитам
`4ff4989`…`356fb2f`, перечисленным ниже по каждому коммиту (сверено по кадрам и
по `git log`/diff этих коммитов в затронутых файлах; полный список изменений
каждого коммита — в его истории). Monitoring fixture
fragment обслуживался локально; Clients QR endpoint отвечал локально
PNG с synthetic payload. Нет production config/credentials и внешнего сервиса.
EN screenshots не снимались.

Видимые отличия `4ff4989…` от кадров галереи:

- **Readiness-чипы Сервера** (`server.jpg`, `server-1024-ru.png`,
  `server-390-ru.png`): на кадрах `.server-chips` ещё
  `grid-template-columns: repeat(4, minmax(0, 1fr))` — чипы растянуты по
  колонкам (это видно на `server.jpg`); текущий CSS — `repeat(4, max-content)`
  с `justify-content: space-between` (чипы по содержимому), `.server-chip`
  без переноса, ниже 768px — сетка 2×2.
- **Удаление клиента** (`clients.jpg`, `clients-1024-ru.png`,
  `clients-390-ru.png`): на кадрах — прежняя прямая `.row-delete-form` с
  кнопкой-корзиной в «Действиях»; начиная с `4ff4989…` —
  `.row-delete-disclosure` (native `<details>` reveal с `.row-delete-confirm`),
  reveal на кадрах отсутствует.
- **Подписи осей графика** (`monitoring.jpg`, `monitoring-*-ru.png`):
  `.chart-axis text` — 11px на кадрах, 12px в текущем CSS.
- **Пустые состояния Мониторинга** (`monitoring.jpg`): на кадре у bob в
  колонке «Скорость» стоит «Нет данных»; текущий шаблон при недоступной
  скорости рисует «—» (условие `.RateAvailable`), totals полосы зависят от
  `.TotalsKnown`.
- **`.code-line`** — `font-size: 0.75rem` на кадрах → `max(12px, 0.75rem)`;
  класс используется только на экране первичной настройки (`setup.html`), в
  кадрах галереи его нет.
- **`.auth-card .brand-name`** — фикс раскладки имени бренда на экране входа;
  свежего кадра входа в галерее нет (только legacy `login.jpg`).
- **Скорости Dashboard при сбое опроса** (кадры не показывают этот сценарий):
  опрос фактов Dashboard перенаправлен через `traffic.InterfaceStatus`/
  `ClientStatus` (в `clients.ListResult` добавлен `Status` опроса), и при сбое
  request-time опроса (`!clients.RuntimeOK`) `RateAvailable` принудительно
  `false` — полоса скоростей больше не показывает последние измеренные
  скорости, а уходит в ветки «Данные устарели»/«Трафик недоступен»; кадры
  галереи показывают только fresh-состояние.
- **Условия показа live-метрик** (кадры не показывают эти сценарии): скорости
  выводятся только из подтверждённых неоднозначных окон учёта, при
  противоречии/неизвестном порядке окон — «—»; независимые peer и
  подтверждённый ноль скорости показываются по-прежнему (условие ячейки
  «Скорость» сузилось до `.RateAvailable`, было
  `and .RateAvailable .CountersOK .PeerPresent`); totals полосы не выдаются за
  свежие при противоречии набора `transfer` (`.TotalsKnown`, иначе «Нет
  данных»); битые и дублирующиеся строки `transfer` не дают ложных скоростей
  (`RateCountersOK`/`RatePeers` опроса).
- **Снимки Monitoring при гонке ответов** (кадры не показывают этот сценарий):
  `monitoring.js` отбрасывает ответ, пришедший вне порядка (id запроса не новее
  принятого — включая более новый `Ts` с устаревшим id, — и любой более старый
  `Ts`): показанный более новый снимок не откатывается устаревшим ответом.
- **Polling Monitoring и flash** (кадры не показывают этот сценарий): fragment
  `GET /monitoring/fragment` перестал рендерить `Base` — polling (в том числе в
  другой вкладке) больше не съедает flash после мутации (пин
  `TestMonitoringFragmentDoesNotConsumeSessionFlash`); прежний JSON
  `/monitoring/data` сохранён.

Прочие изменения `4ff4989…` в CSS мелкие (`line-height` `.mon-strip-note`,
зазоры `.dash-status-strip` ниже 768px, band 768–860 компактной строки) — см.
diff коммита.

Видимые отличия `4e5bb9b…` от кадров галереи (после `4ff4989…`):

- **Шкала типографики 12–24px** (все пять экранов): `.flash`, `.sub`/`.page-lede`,
  `.auth-foot`, `.vpn-status`, `.empty-state` и подписи ячеек
  `#mon-clients td[data-label]::before` приведены к 12px, `.error-code` — 24px;
  на кадрах эти тексты прежних размеров (прежние значения — **stale**).
- **Устаревание счётчиков Dashboard/Monitoring:** время последнего успешного
  опроса берётся из `TrafficStats.At`, а не из `RateAt` (stale-ветка «Данные
  устарели» и `title` «Последний успешный опрос»). Кадры галереи этот сценарий
  не показывают (фикстура свежая), но stale-состояние candidate отличается от
  состояния кадров.

Видимые отличия `1ce2e54…` от кадров галереи:

- **Кнопки `.row-delivery`** (`clients.jpg`, `clients-1024-ru.png`,
  `clients-390-ru.png`): `.conf`/`vpn://` и per-row delete (включая подпись
  подтверждения «Удалить …») — 10px на кадрах → `var(--type-xs)` (12px) в
  candidate; прежние 10px и высоты раскрытого удаления до правки — **stale**
  (§2.9).

Видимые отличия `a573c5f…` от кадров галереи:

- **Форма создания клиента** (`clients.jpg`, `clients-1024-ru.png`,
  `clients-390-ru.png`): на кадрах `<details.create-client>` живёт в
  `.page-actions` шапки, а открытая форма ≥640px — popover поверх страницы; в
  candidate disclosure перенесён в композицию списка (первый блок над
  `.clients-toolbar`, общая левая кромка, открытая форма — блок в потоке без
  наложений).
- **Единый формат рамочного текста:** `.badge` (HPK) — `1px 7px` → `2px 8px`,
  `.freshness` — `5px 10px` → `2px 8px` (min-height 24px, 12px); прежние
  отступления на кадрах — **stale** (§4.1 presentation-контракта).
- **Причинные ошибки применения:** каталоги получили
  `err.apply_failed_interface_unavailable{,_create}` и
  `event.config_apply_failed_interface_unavailable` (распознанный класс причин
  «интерфейс недоступен»). Ошибок применения на кадрах нет, но тексты ошибок
  candidate называют причину и исход — галерея их не содержит.

Видимые отличия `7daa5fe…` от кадров галереи:

- **Подписи readiness-чипов Сервера** (`server.jpg`, `server-1024-ru.png`,
  `server-390-ru.png`): «Конфигурация»→**«Конфиг»**, «Найдена»→**«Найден»**,
  «Не создана»→**«Не создан»**, «Перезапуск»→**«Рестарт»** (EN без изменений);
  на кадрах — прежние подписи (прежние замеры полосы с ними — **stale**, §2.2).
- **Единый отступ чипа и правило одной рамки:** отступление `.server-chip`
  `0 2px` снято — весь framed text держит `2px 8px`; внешние рамки контейнеров
  вокруг текста в рамке сняты (`.ack-block`, `.mon-strip`, `.auth-card`,
  `.modal.hpk-dialog`, `.diag-details`, `.server-basic`, `.adv-details`,
  `.create-client[open]`, `.danger-zone`/`.settings-page .settings-restore`).
  На кадрах Monitoring (`.mon-strip`), Server (`.server-basic`/`.adv-details`)
  и Settings (danger-zone/restore) ещё видны внешние рамки — **stale**
  (правило 2(b), §4.1); свежего кадра входа в галерее нет.
- **Регрессии причинных сообщений** — только тесты, видимого UI не меняют.

Видимые отличия `cb14593…` от кадров галереи:

- **Диалог QR:** `dialog.modal.qr-dialog` снят с внешней рамки (та же группа
  `border: 0`; текст `#qr-error` сохраняет свою рамку, правило 2(b), §4.1). На
  кадрах галереи диалог закрыт — отличие относится к открытому состоянию
  диалога в candidate.

Видимые отличия `356fb2f…` от кадров галереи:

- **Формат класса «сообщения»** (решение пользователя, карточка «Единый формат
  рамок: область», вариант «1: два класса, единый формат в каждом»):
  `.form-error`, `.flash`, `.callout`, `.empty-state` закреплены одним форматом
  сообщений (1px solid + 3px акцентная полоса слева по типу, `--radius-sm`,
  `7px 10px`). Видимые изменения: `.flash` — `11px 13px` → **`7px 10px`** (flash
  на кадрах не показаны); `.empty-state` — пунктирная рамка `18px 14px`,
  radius-md → сплошная **`7px 10px`**, radius-sm + акцентная полоса (пустых
  состояний на кадрах нет); у callout блока перезапуска снято
  override-отступление **`5px 7px`** → `7px 10px` — это видно на кадрах Server
  (`server.jpg`, `server-1024-ru.png`, `server-390-ru.png`: callout «Изменение
  Address или MTU…» в блоке перезапуска). У `.form-error` и базового `.callout`
  формат уже был таким — видимых изменений нет. Прежние значения — **stale**.
- **Тексты массовых flash** `flash.clients_bulk_interface_unavailable` и
  `flash.clients_bulk_interface_unavailable_partial` (RU/EN) — причинные
  сообщения массовых операций (причина «интерфейс awg0 недоступен» + счётчики;
  `_partial` без «Изменения не применены» при частичном успехе). Flash на кадрах
  нет — UI-тексты, которых галерея не содержит.

Итого кадры галереи не отражают видимые изменения **всех семи коммитов**
`4ff4989…`–`356fb2f…`; списки выше — полный перечень видимых изменений
**отображения** этих семи коммитов по каждому коммиту: раскладка/форматы/шрифты,
выводимые тексты и правила показа значений, снимков и сообщений в любых
состояниях и сценариях (мелкие CSS-правки названы сводными записями; пункты,
которых кадры не показывают, помечены). В перечень не входят изменения
генерации данных и отказоустойчивости без собственных правил отображения
(`4ff4989`: порядок учёта квоты и записи истории при конкурентных тиках, фикс
паники `endRequestProbe`). Candidate на момент этой сверки —
`356fb2f0e2843f090bdb2d8aa15010b5a7dd0ee9`.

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
- **Dashboard без карточки трафика:** `.dash-events` —
  1124/740/745/684/652/362px на 1440/1024/861/800/768/390; отдельной карточки
  трафика нет; в `.dash-status-strip` одна строка скоростей
  (`.dash-strip-rates`), высота 40/40/40/40/40/49.19px. Метрики варианта A —
  `.dash-metrics` 154.77/152.47/284.95/284.95/284.95/415.14px, сетка
  3/3/2/2/2/1 колонки, disk meter 40×6, chart 28px с gap 2px; disk-строка
  unframed, title и её текст — `--text`; иконки и столбцы CPU/RX — accent,
  RAM/TX — ok; avg/pk title — число доступных/сохранённых точек и последняя
  точка без номинального окна; события начинаются на
  288.77/284.47/416.95/440.95/440.95/654.03/660.33px; hscroll 0; long values
  `1234.56 / 2199.02 GB` и `1850 / 2000 GB` видимы целиком, на 390
  disk-строка остаётся в одну строку (§2.7; `TestDashboardMetricsStructure`,
  `TestDashboardMetricsStates`, `TestDashboardHistoryTitlesHonest`,
  `TestCoarseBuckets`, `TestPanelCSSDashboardMetrics`).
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
  применяется только к 1440/1024 и Clients ≥768 (§2.1), responsive-значения
  полос 390/800/768 и карточные состояния ≤767 не являются acceptance против
  desktop-чисел;
- `docs/assets/export.jpg` — исторический кадр прежней spacious-вёрстки
  Clients + QR, не используемый в актуальной README gallery;
  `server-settings.jpg` — crop, а не отдельный снимок viewport.
