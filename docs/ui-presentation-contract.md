# Контракт презентации UI v2 (редизайн + compact/simplification-проходы)

**Статус:** документационный контракт presentation-слоя после редизайна
(P0–P4, polish), compact-прохода («плотная операторская консоль») и
simplification-прохода (видимые подсказки Clients/Server убраны, видимый флаг
квоты заменён тоном полосы, удаление клиента — per-row, bulk-popover —
button-only, Dashboard — без карточки трафика). Метрики Dashboard — **вариант A
(решение пользователя 2026-12-09):** диск — компактная строка в заголовке
секции, ниже три карточки CPU / RAM / Network. **Владелец зоны:**
`internal/web/templates/*.html`,
`internal/web/static/css/panel.css`, `internal/web/static/js/*.js`.
Функциональный контракт — [`templates-contract.md`](templates-contract.md)
(binding): маршруты, методы, имена полей, редиректы/flash, auth/сессии, домен.
Настоящий документ его не заменяет и не изменяет. Замеры compact-вёрстки и
границы доказательств — [`ui-measurements.md`](ui-measurements.md).

## 1. Область и полномочия

- Описывает **только** presentation-слой и клиентское поведение: структуру
  страниц, классы `panel.css`, правила вывода фактов и состояний,
  адаптивность, доступность и роль JS как улучшения поверх нативного HTML.
- **Не авторизует функциональные изменения.** Маршруты, HTTP-методы, набор и
  имена полей форм, редиректы и flash, auth/сессии, поведение бэкенда и домена —
  без изменений; их истина остаётся в `templates-contract.md`. Любое
  расхождение двух документов устраняется в пользу функционального контракта.
- **Палитра, шрифты и темы — без изменений** (точные hex закреплены тестом
  `TestPaletteHexes`, паритет языков — тестами `internal/i18n`).

## 2. Продуктовая модель и принципы

Направление — «спокойная операторская консоль» (зафиксировано в шапке
`panel.css`). Принципы применяются ко всем экранам:

- **Один вопрос на экран.** Заголовок `.page-head h1` и, где нужен, короткий
  lede (`.sub`/`.page-lede`): Обзор — «что происходит и что требует внимания»,
  Клиенты — «кто есть и что делать с клиентом», Сервер — «готов ли экспорт и
  какие изменения безопасны», Мониторинг — «что сейчас и как в последнее
  время», Настройки — «чем управляю».
- **Факт → интерпретация → действие.** Факт — `.dash-status-strip`,
  `.dash-metrics`, `.dash-metric-card`, `.mon-strip`, `.dash-strip-rates`,
  `.row-handshake`, `.row-traffic`,
  `.row-limits`, `.kv`; интерпретация — `.status`, `.callout`, `.state-note`,
  `.hint`;
  действие — `.btn` рядом с фактом, который его требует (endpoint не настроен
  → ссылка «Настроить» в той же полосе/строке).
- **Иерархия по последствиям.** warning/error — вверху экрана («Требует
  внимания»); необратимое — в `.danger-zone` или на destructive-кнопке с
  подтверждением (`.btn-destructive`, `data-confirm`) и явным текстом
  последствия; редкое — в `<details>`.
- **Прогрессивное раскрытие по частоте/риску.** Частое — на виду (Basic,
  сводка строки); редкое — Advanced, диагностика, «Данные системы»; опасное —
  disclosure или destructive-кнопка + подтверждение (диалог, чекбокс или
  `window.confirm`).
- **Правдивость раньше полировки.** «—» только с причиной (§5); отсутствие
  опроса ≠ отсутствие состояния; нули при `CountersOK=false` не выдаются за
  трафик; недоступный опрос не объявляется обрывом («down»).
- **Нативный HTML вперёд.** Мутации — обычные `<form method="post">`,
  раскрытия — нативный `<details>`, ссылки-экспорт — обычные GET. Vanilla JS
  (без фреймворков) только улучшает UX и не заменяет серверный контракт (§7).

### Тон и формулировки

Описывай вещь, состояние или действие тем, **что это или что оно делает**.
Правило действует для всех пользовательских текстов панели на обоих языках.
Определение через отрицание — «это не endpoint сервера», «не VPN IP», «не
публичный адрес», «не X» — запрещено: назначение должно быть понятно без
знания того, чем объект не является.

- Плохо: «IP клиента — не публичный адрес сервера».
- Хорошо: «IP клиента — адрес клиента из последнего handshake AWG».
- Плохо: «Новый Endpoint не требует перезапуска».
- Хорошо: «Новый Endpoint применяется к новым экспортам; уже скачанные файлы
  остаются снимками; интерфейс продолжает работать, текущие сессии
  сохраняются».

Отрицание допустимо **только** тогда, когда отрицательный факт — это и есть
сообщение: ошибка валидации («Пароли не совпадают»), недоступность или
отключённое состояние («Экспорт недоступен: Endpoint не задан», «Опрос AWG
недоступен»), последствие опасного действия (подтверждение
`Удалить клиента «%s»? Это действие необратимо.`), отсутствие данных
(«Нет опроса»). Такие сообщения
формулируются прямо; правило запрещает определять сущность через то, чем она
не является. Точные технические отрицательные факты (например, «частичных
записей нет», «маршрута нет») остаются фактическими утверждениями.

## 3. Оболочка, навигация и адаптивность

Пять секций/маршрутов (`base.html`): **Обзор** `/dashboard`, **Клиенты**
`/clients`, **Сервер** `/server`, **Мониторинг** `/monitoring`, **Настройки**
`/settings` (EN: Dashboard / Clients / Server / Monitoring / Settings).

- Разметка: `.app` = grid из `.app-sidebar` + `.app-main`; бренд (`.brand`)
  ведёт на `/dashboard`; `.app-nav` содержит `.nav-primary` (четыре пункта) и
  `.nav-settings` — **Настройки закреплены** отдельной группой внизу навигации
  (`margin-top:auto` + волосяная линия сверху); под ними `.app-foot` — имя
  аккаунта `.who` и кнопка выхода (`POST /logout`).
- Активный пункт — `.nav-item.is-active` и **ровно один**
  `aria-current="page"` на страницу (закреплено `TestShellStructure`); порядок
  пунктов в дереве фиксирован: Dashboard → Clients → Server → Monitoring →
  Settings.
- Страницы setup/login/error — `body.is-minimal`: без сайдбара, центрированная
  колонка.
- Skip-link `.skip-link` («Перейти к содержимому»/«Skip to content») →
  `<main id="main" tabindex="-1">`.

Адаптивность (`panel.css`):

| Ширина | Поведение |
|---|---|
| ≥1024 | развёрнутый сайдбар (`--sidebar-w` = 240px), подписи видимы |
| 640–1023 | рельс **72px**: только иконки; подписи визуально скрыты (sr-only-приём), остаются в дереве доступности, порядок пунктов сохраняется |
| <640 | **верхний бар** в два ряда: бренд + аккаунт, затем пять вкладок (`.nav-primary`/`.nav-settings` → `display:contents`); активная вкладка — подчёркивание снизу |
| <520 | вкладки **только с иконками**: подписи визуально скрыты, доступные имена сохраняются (ниже ~520px пять подписей обрезались бы) |
| ≤379 | имя аккаунта сжимается (`.who`) |

Контейнер контента — `.page-container`: `max-width` = **1180px**
(`--content-max`); auth/error — **420px** (`.auth`,
`body.is-minimal .page-container`). Компактная раскладка перестраивается без
горизонтального скролла:

| Ширина | Поведение контента |
|---|---|
| ≥1200 | Dashboard: статусная полоса, метрики (строка диска + три карточки, сеть 16px) и события — на всю ширину, одна внешняя колонка |
| 1000–1199 | та же одноколоночная раскладка; метрики остаются тремя карточками (сеть 14px), полосы Dashboard/Monitoring переносятся |
| 640–999 | метрики Dashboard — две колонки, Network на всю ширину; полосы переносятся |
| ≤639 | метрики Dashboard — одна колонка |
| ≥768 | Clients — семиколоночный ростер-таблица (`.roster-head` + закрытые строки 47px); на 768–860 колонки ужимаются (gap 3px) |
| ≤860 | шапка страницы одноколоночная; серверные чипы уходят под `h1` |
| ≥640 | Monitoring — нативная таблица клиентов; ≤639 — карточки строк (244.3/189.3px при 390px) |
| ≥1024 | Settings: account + appearance в две колонки; monitoring — 2 поля; ниже 1024 — одна колонка |
| ≥1280 | Settings account/password — 3 поля в строке; 1024–1279 — 2; ниже — 1 |
| ≤767 | Clients — карточная строка (при 390px: alice/carol 129.1px, bob 124.1px), шапка колонок скрыта, подписи ячеек — `sr-only`/`data-label`; Server: `.hpk-row` в одну колонку; формы/секции без бокового скролла |
| ≤639 | Monitoring — карточки; форма создания Clients — блок в потоке во всю ширину (как на всех ширинах, §6.2) |
| ≤519 | вкладки навигации только с иконками; ≤379 — уже имя аккаунта |

Отдельно: Monitoring сохраняет широкую таблицу только ≥640px, а Clients держит
компактную семиколоночную строку на всех ширинах ≥768 (на 768–860 колонки
ужимаются внутри узкого icon-rail) и переходит в карточки только ≤767px —
по пользовательскому решению «компактные строки до 768px». Точные высоты —
[`ui-measurements.md`](ui-measurements.md).

**Жёсткие цели (desktop/table, 1440/1024; Clients — ≥768):** server readiness
(`.server-chips`) ≤40px, dashboard strip (`.dash-status-strip`) ≤64px,
monitoring now (`.mon-strip`) ≤64px, clients table row (`.client-row`) ≤48px.
Чипы и полосы принимаются только для 1440/1024 (861 — table-reference для
dashboard strip); строка клиента — на всех ширинах ≥768, включая ужатую сетку
768–860 (решение пользователя: компактные строки до 768px); закрытая строка на
synthetic-фикстуре — 47px на 768/800/860/861/1024. Цели **не** распространяются
на wrap/stack-состояния чипов и полос на 390/800/768 и на карточный режим
Clients ниже 768: там требуется только отсутствие горизонтального скролла
страницы, их числа не сравниваются с этими порогами и не считаются провалом
целей. На 390px server chips — 52–53px (86px с export-fix link), monitoring
strip — 94.8px (responsive-значение, не провал desktop-цели ≤64px), clients
cards — 129.1px (alice/carol) и 124.1px (bob), dashboard strip — 48.2px; на
800/768 server chips — 24px normal / 58px с export-fix link, monitoring
strip — 55px, dashboard strip — 40px, clients row — 47px (компактная строка,
в пределах цели ≤48px). Горизонтального скролла нет; мобильные значения чипов
и полос не объявляются соответствующими desktop-целям.

## 4. Токены и примитивы (`panel.css`)

**Палитра, шрифты и темы — без изменений** (точные hex закреплены тестом
`TestPaletteHexes`, паритет языков — тестами `internal/i18n`): light
`--bg #f5f7fb`, `--surface #ffffff`, `--surface-2 #eef3f8`,
`--border #d9e2ec`, `--text #111827`, `--text-2 #64748b`,
`--accent #2563eb`; dark `#0a0a0f`, `#1e1e2a`, `#12121a`, `#2a2a3a`,
`#c8c8d0`, `#a0a0b0`, `#6366f1`; `--ok #10b981`, `--warn #f59e0b`,
`--err #ef4444`; градиент — только `.brand-mark`. Шрифты Inter (интерфейс,
tabular-nums у чисел) и JetBrains Mono (`.mono` — IP, порты, ключи, версии,
конфиг, токены; локальные woff2, без CDN); темы `light|dark|system` (`system`
через `prefers-color-scheme` **без JS**); радиусы 6/10/16px; волосяные
границы, без теней и card-on-card.

**Плотная шкала:** корневой `font-size` — **13px**; шкала закреплена токенами
`--type-xs` 12px / `--type-sm` 13px / `--type-body` 14px / `--type-section`
16px / `--type-page` 20px / `--type-metric` 24px, и весь смысловой текст
держится в 12–24px: метка полосы/колонки и подсказка — 12px, обычная
строка/контрол — 14px, заголовок секции/карточки — 16px, заголовок страницы —
20px, крупное число трафика (`.metric-value`) — 24px (цифра ошибки
`.error-code` — тоже 24px). Метки uppercase получают `letter-spacing: 0.05em`.
Это уменьшает вертикальный ритм, но не меняет `--text`/`--text-2` и не вводит
новых цветовых ролей; компактные подписи на `--bg`/`--surface-2` используют
`--text`, чтобы удержать контраст ≥ 4.5:1 (§9).

Используемые примитивы (группы классов; источник истины — сам `panel.css`):

| Группа | Классы |
|---|---|
| Оболочка | `.app`, `.app-sidebar`, `.app-main`, `.page-container`, `.brand`, `.brand-mark`, `.brand-name`, `.brand-center`, `.app-nav`, `.nav-primary`, `.nav-settings`, `.nav-item` (`.is-active`), `.nav-label`, `.app-foot`, `.who`, `.skip-link`, `.sr-only`, `.ic`/`.ic-*` (локальные SVG через mask) |
| Заголовок и секции | `.page-head`, `.sub`, `.page-lede`, `.page-actions`, `.section`, `.section-head`, `.section-title`, `.section-desc`, `.panel`, `.card`, `.card-title`, `.state-note`, `.hint`, `.empty` |
| Факты и метрики | `.dash-status-strip`, `.dash-strip-item`, `.dash-strip-label`, `.dash-strip-value`, `.dash-strip-muted`, `.dash-strip-rates`, `.dash-strip-when`; `.dash-metrics`, `.dash-metrics-head`, `.dash-metrics-title`, `.dash-disk*`, `.dash-metrics-grid`, `.dash-metric-card`, `.dash-metric-*`, `.dash-net-*`, `.dash-chart*`; `.mon-strip`, `.mon-strip-item`, `.mon-strip-label`, `.mon-strip-sub`, `.mon-strip-value`, `.mon-strip-total`, `.mon-strip-fresh`, `.mon-strip-note`; `.block-head`, `.block-title`, `.block-meta`, `.block-note`, `.metric`, `.metric-value`, `.kv` |
| Состояния и бейджи | `.status` + варианты `.status-ok`, `.status-degraded`, `.status-unknown`, `.status-absent`, `.status-stale`, `.status-partial`, `.status-unconfigured`, `.status-offline`, `.status-disabled`, `.status-no-data`; `.badge` (`-ok`, `-warn`, `-err`, `-off`) |
| Таблицы и события | `.table-wrap`, `.table`, `.num`, `.events`, `.event-list`, `.event` (`.event-info/warning/error`), `.event-time`, `.event-sev`, `.event-msg` |
| Кнопки | `.btn`, `.btn-primary`, `.btn-secondary`, `.btn-ghost`, `.btn-destructive`/`.btn-danger`, `.btn-sm`, `.btn-block`; `.segmented`, `.seg-btn` (`aria-pressed`), `.seg-field` |
| Формы | `.form`, `.form-grid`, `.form-row`, `.form-actions`, `.form-group`, `.group-legend`, `.field`, `.field-label`, `.field-hint`, `.field-error`, `.field-wide`, `.input` (+`.mono`), `.input-unit`, `.input-unit-tag`, `.form-error`, `.ack-block` (`.is-required`, `.is-dirty`), `.ack-row`, `.adv-details`, `.adv-summary`, `.adv-group`, `.adv-grid` |
| Flash, callout, опасное | `.flash` (`.flash-success/info/warning/error`), `.flash-close[data-dismiss]`, `.callout` (`.callout-info/success/warning/danger`), `.danger-zone` |
| Disclosure и диалоги | `.disclosure > summary` (шеврон), `.create-client`, `.row-manage`, `.manage-*`, `dialog.modal`, `.dialog-actions`, `.qr-dialog`, `.vpn-dialog`, `.hpk-dialog` |
| Clients | `.clients-panel` (задаёт `--client-cols`), `.clients-grid`, `.roster-head`, `.col-check`, `.clients-toolbar`, `.clients-count`, `.bulk-bar`, `.bulk-check`, `.bulk-label`, `.bulk-selected`, `.bulk-danger`, `.bulk-danger-body`, `.roster`, `.client-row`, `.row-summary`, `.row-check`, `.row-identity`, `.row-name`, `.row-ip`, `.row-status`, `.row-handshake`, `.row-traffic`, `.row-limits`, `.limit-rate`, `.row-quota`, `.quota-disclosure`, `.quota-nums`, `.quota-full-value`, `.quota-bar` (`<progress>`) с `.quota-bar-warn`/`.quota-bar-err`, `.row-delivery`, `.qr-thumb`, `.row-delete-form`, `.row-delete`, `.ic-trash`, `.manage-body`, `.manage-block`, `.manage-block-head`, `.manage-title`, `.manage-facts`, `.manage-facts-block`, `.empty-state`, `.empty-state-title` |
| Dashboard | `.dash-stack`, `.dash-status-strip`, `.dash-metrics`, `.dash-metrics-head`, `.dash-metrics-title`, `.dash-disk`, `.dash-disk-label`, `.dash-disk-value`, `.dash-disk-meter` (`<progress>`), `.dash-disk-total`, `.dash-disk-na`, `.dash-metrics-grid`, `.dash-metric-card` (`.dash-metric-card--cpu`, `--ram`, `--network`), `.dash-metric-head`, `.dash-metric-icon`, `.dash-metric-label`, `.dash-metric-cap`, `.dash-metric-value` (`.dash-metric-value-net`, `.dash-metric-value-state`, `.dash-metric-na`), `.dash-metric-avg`, `.dash-net-avg`, `.dash-net-rate`, `.dash-net-sep`, `.dash-chart` (`.dash-chart-net`), `.dash-chart-row` (`.dash-chart-row-rx`/`-tx`), `.dash-chart-dir`, `.dash-chart-bars`, `.dash-chart-bar` (`.is-on`, `.is-zero`), `.dash-events`, `.block-head`, `.block-title`, `.event-list`, `.system-details`, `.system-facts`, `.system-hint` |
| Monitoring | `.mon-head`, `.mon-strip`, `.mon-strip-item`, `.mon-strip-label`, `.mon-strip-sub`, `.mon-strip-value`, `.mon-strip-total`, `.mon-strip-fresh`, `.mon-strip-note`, `.freshness` (`.is-stale`, `.is-offline`), `.freshness-age`, `.chart-panel`, `.chart`, `.chart-axis`, `.chart-grid`, `.chart-zero`, `.spark-rx`, `.spark-tx`, `.chart-legend`, `.legend-item`, `.legend-line`, `.legend-rx`, `.legend-tx`, `.chart-summary`, `.summary-label`, `.chart-meta`, `.mon-clients-panel`, `.mon-table-wrap`, `.mon-table`, `.client-cell`, `.client-name`, `.client-ip`, `.client-status`, `.mon-line` |
| Server / Settings | `.server-head`, `.server-chips`, `.server-chip`, `.server-chip-label`, `.server-basic`, `.adv-details`, `.adv-summary`, `.adv-group`, `.adv-grid`, `.hpk-row`, `.hpk-info`, `.hpk-head`, `.hpk-title`, `.hpk-risk`, `.hpk-action`, `.hpk-form`, `.diag-details`, `.config-pre`, `.settings-page`, `.settings-row`, `.settings-section`, `.settings-span`, `.settings-fields`, `.settings-account`, `.settings-appearance`, `.settings-monitoring`, `.settings-backup`, `.settings-restore`, `.settings-about`, `.settings-two`, `.settings-block`, `.restore-consequence` |
| Auth / Error | `.auth`, `.auth-card`, `.auth-head`, `.auth-title`, `.auth-foot`, `.error-card`, `.error-code`, `.code-line` |

Правки адаптивности внутри этих групп: `.roster-head` скрывается и
`.row-summary` становится карточной сеткой ≤767px, а на 768–860px
семиколоночная сетка ужимается до 3px gap (компактная строка сохраняется от
768px); Dashboard не переключает
внешнюю сетку — полоса, метрики (собственная сетка 3/2/1 колонки: ≥1000 три,
640–999 две с Network на всю ширину, <640 одна) и события остаются одной
колонкой на всех ширинах;
`.hpk-row` — одна колонка ≤767px; `.server-basic .form-grid`
и `.settings-monitoring .form-grid` — одна колонка, две ≥720px; таблица
Monitoring ≤639px становится карточками строк (§6.4). Серверные чипы
переносятся под `h1` вместе с одноколоночным `.page-head` ≤860px.

Замечание: в `panel.css` остаются прежние правила, которые текущие шаблоны и
JS не используют — `.grid`/`.grid-stats`/`.grid-two`/`.grid-settings`,
`.stat*`, `.data-table`, `.stub-note`, `.fact-strip`, `.fact*`,
`.row-activity`, `.row-fact*`, `.row-notes`, `.quota-period`,
`.health-*`, `.traffic-panel`, `.traffic-when`, `.attention-*`,
`.events-block`, `.now-*`, `.server-readiness`, `.server-ready`,
`.hpk-block`, `.hpk-section`, `.config-details`, `.quota-cell`, `.swatch*`.
Это наследие, а не активные примитивы; новые правки не должны опираться на
эти классы.

### 4.1 Рамки вокруг текста (правила пользователя 2026-12-08)

**Происхождение и статус.** Два binding-правила **пользователя, инструкция
2026-12-08** по итогам live-тестирования (карточка «Формат рамок и регрессии
ошибок» с рендер-мокапами и заметкой пользователя):
1. «рамка вокруг текста должна быть единого формата во всем проекте»;
2. «текст в рамке и ещё потом снова в общей рамке … видно же две рамки —
   рамка внутри рамки» — если так в проде, то неверно: у текста в рамке
   ровно одна рамка (внешняя pill-полоса вокруг чипов на мокапе была
   иллюстративной; прод-аудит реальных размещений — ниже). Полная форма —
   по решению **пользователя 2026-12-08**, карточка «Рамка в рамке:
   оставшиеся случаи» (рендер-примеры колонок «сейчас / Б / В», выбрано
   **«Б: убрать внешние рамки контейнеров»**).
Оба фиксируются здесь по явному требованию пользователя («добавить в мд как
правило и зафиксировать»); отлов отклонений — тест
`TestPanelCSSFramedTextFormat`.

**Формат — два класса framed text, в каждом единый формат** (решение
пользователя 2026-12-08, карточка «Единый формат рамок: область» с
рендер-примерами 4 текущих стилей сообщений и двух вариантов лечения;
выбрано **«1: два класса, единый формат в каждом»**; прежний конфликт
scope «один формат для всего framed text» против формата сообщений этим
решением разрешён):

*Класс «пилюли»* — `.server-chip`, `.badge`, `.freshness`:

| Параметр | Значение |
|---|---|
| Граница | `1px solid`; цвет — `--border`, у статусных вариантов — семантический (`--ok`/`--warn`/`--err` у `.badge-*`, warn/err у `.freshness.is-*`) |
| Радиус | `999px` |
| Отступ | `2px 8px` — рамка не касается текста (8px + 1px границы) |
| Min-height | `24px` |
| Типографика | `--type-xs` (12px); значение статуса — 550, метка — обычный вес; числа — tabular |

*Класс «сообщения»* — `.form-error`, `.flash`, `.callout`, `.empty-state`:

| Параметр | Значение |
|---|---|
| Граница | `1px solid`; цвет — семантический тон типа (у `.form-error` — err-тон, у остальных — `--border`) |
| Акцентная полоса | `3px` слева, по семантике типа: error — `--err`, warn — `--warn`, success — `--ok`, info/нейтральное — `--accent` (у `.empty-state` — `--accent`, т.к. пустое состояние информативно: «пока нет данных», тот же токен, что у `.flash-info`/`.callout-info`) |
| Радиус | `--radius-sm` (в решении «8px» — фактическое значение токена 6px; оставлен токен, чтобы формат `.form-error`/`.callout`-эталона не изменился) |
| Отступ | `7px 10px` |
| Типографика | действующая шкала (`--type-xs`); в формат не входит |
| Фон | сохранён по типу (err/warn-тон, `--surface`, 55% `--surface` у `.empty-state`) |

Эталон класса — `.form-error`/`.callout` (были `7px 10px` до решения).
Строка диска Dashboard (`.dash-disk`) — **не framed text**: без границы,
фона, паддинга и радиуса; третий framed-text класс не вводится.
Приведены к формату: `.flash` (`11px 13px` → `7px 10px`; радиус и
акцент-по-типу у `.flash-success/-info/-warning/-error` уже соответствовали),
`.empty-state` (пунктир `1px dashed` + `--radius-md` + `18px 14px` →
`1px solid` + `--radius-sm` + `7px 10px` + 3px акцент), а также
`.ack-block .callout` (вложенный отступ `5px 7px` — скрытый пятый стиль,
снят: формат класса един во всех размещениях, включая блок перезапуска).
Пилюль-сообщений и сообщений-пилюли нет.

Владельцы формата в CSS — два правила в конце `panel.css`: «пилюли» —
`.server-chip, .badge, .freshness`, «сообщения» —
`.form-error, .flash, .callout, .empty-state`; отступлений от форматов нет
(единственное прежнее отступление — измеренное `0 2px` у `.server-chip` —
снято решением владельца («Д», ниже) и закреплено pin-тестом вместе с
форматами).

**Аудит framed text** (рамка действительно окружает текст): класс «пилюли» —
`.server-chip` (чипы готовности Server ×4), `.badge` (HPK «Ключ задан/не
задан»), `.freshness` (свежесть в полосе Monitoring); класс «сообщения» —
`.form-error`, `.flash`, `.callout`, `.empty-state` во всех их размещениях.
Квота/лимиты и статусные подписи
(`.status`, `.quota-nums`, `.quota-percent`, `.limit-rate`) рамки не имеют —
правила на них не распространяются; контролы (`.btn`, `.input`,
`.segmented`) и поверхности (`.card`, `.code-line`, popover-тела) —
не framed text.

**Измеренный конфликт `.server-chip` (до решения владельца; история).** Чип
тогда держал отступление `0 2px` (текст в 3px от границы против 9px у
`.freshness`) — оно **снято** решением владельца ниже; цифмы сохранены как
история конфликта. Отступ формата `2px 8px` не помещал полосу готовности в одну
строку ≤40px на **RU 768** в комбинации missing-endpoint + перезапуск
«Неизвестно» — та самая известная containment-граница 1–2px
([`ui-measurements.md`](ui-measurements.md) §2.2). Fixture-замер 8 декабря 2026
(реальные шаблоны + `panel.css`): полоса 652px, сумма чипов 642px; при 8px —
переполнение box полосы **+36px** (с компенсацией межчиповых зазоров) и
**page hscroll 14px**; при 7px — +28px / hscroll 6px; полная компенсация
(зазоры 0) — +25px / hscroll 3px при 8px. На 800/860/861/1024 и в EN тот же
отступ помещается (переполнение 0–4px). Варианты решения владельца:
1. перенос полосы 2×2 ≤771px (как ≤767) + формат 8px везде — требует ослабить
   требование «одна строка на 768» до 800/861/1024;
2. уменьшенный общий отступ `2px 4px` + компенсация зазоров — укладывается
   (край 4px против принятых 1–2px), но ужимает и `.badge`/`.freshness`;
3. принять вылет 17–36px и hscroll на RU 768 tight-состоянии — ломает нулевой
   горизонтальный скролл, не рекомендуется;
4. сократить RU-подписи чипов (i18n, вне зоны presentation-контракта).

**Решение владельца: вариант «Д» (2026-12-08).** Пользователь выбрал
**единый формат `2px 8px` и у чипов** (отступление `0 2px` снято) плюс
**сокращение подписей чипов** — бюджеты должны держаться подписями, а не
отступлением. Пары формулировок — предложение исполнителя по итогам замеров,
**подтверждено пользователем** (карточка «Формат рамок и регрессии ошибок»,
вариант «Подтвердить 4 пары») и введены в этом подтверждённом виде; смысл
сохранён, «Неизвестно» не
сокращалось — неизвестность остаётся видимой:

| Ключ i18n | RU было | RU стало | EN |
|---|---|---|---|
| `server.ready.config` | Конфигурация | **Конфиг** | `Configuration` — без изменений (EN помещается) |
| `server.ready.config_found` | Найдена | **Найден** (согласование с «Конфиг») | `Found` — без изменений |
| `server.ready.config_missing` | Не создана | **Не создан** (согласование) | `Not created` — без изменений |
| `server.ready.restart` | Перезапуск | **Рестарт** | `Restart` — без изменений |

EN не сокращался: при `2px 8px` его полоса помещается на всех ширинах с
запасом 30–92px (замер ниже). Минимальная альтернатива без «Рестарт» (только
«Конфиг»/«Найден») даёт на RU 768 tight-кейсе ровно 0px вылета с суммарным
запасом 6px; принятый вариант даёт 0px вылета и запас 30px — он и введён.
Замер после правки (fixture 8 декабря 2026: реальные шаблоны + `panel.css`,
Chromium; RU/EN × configured/missing-endpoint/no-config × перезапуск
«Не нужен»/«Требуется»/«Неизвестно» × 768/769/800/860/861/1024 = 108
кейсов): полоса — одна строка, **escape 0px во всех кейсах** (было 2px на
RU 768 и 1px на 769 в tight-комбинации), высота 24px / 30px с export-ссылкой
(цель ≤40px), page hscroll 0. Computed-отступ всех трёх классов стал единым
`2px 8px` (у чипов было `0 2px`), текст в 9px от границы.

**Правило 2: у текста в рамке ровно одна рамка.** Framed text (и иное
обрамлённое текстовое сообщение) не сидит внутри чужой рамки. Полная форма
(решение пользователя 2026-12-08, карточка «Рамка в рамке: оставшиеся случаи»,
рендер-примеры колонок «сейчас / Б / В», выбрано **«Б: убрать внешние рамки
контейнеров»**): **текст в рамке сохраняет свою рамку (формат своего класса —
выше), контейнер, который его вмещает, теряет рамку**; композиция держится не
рамкой, а тоном фона, отступами и выравниванием. Рамка самого элемента — единственная.

Прод-аудит размещений (fixture 8 декабря 2026, обход предков по computed
`border*Width`; источник — `/tmp/opencode/ui-fix-harness/report3-post.json`,
«до» — `report3-pre.json`):

| Framed text | Контейнер | Было | Стало |
|---|---|---|---|
| `.server-chip` ×4 (значения `.status` — внутри рамки чипа) | `.server-chips` → `.page-head` | без рамки | без изменений: чисто с самого начала (pill-полоса мокапа — иллюстрация) |
| `.badge` (HPK «Ключ задан/не задан») | `.hpk-head` → `.hpk-row` | только `border-top` (разделитель) | без изменений: разделитель не окружает текст |
| `.callout` (блок перезапуска, `RestartRequired`) | `.ack-block` → `.card.server-basic` | `.ack-block` — 1px, обнимал callout с зазором 6–9px | рамка `.ack-block` **снята** (первый шаг правила); карточка `server-basic` — строка ниже |
| `.callout` (Clients, runtime-off) | `.page-container` | без рамки | без изменений |
| `.freshness` | `.mon-strip-item` → `.mon-strip` | `.mon-strip` — 1px, radius 10px | **рамка `.mon-strip` снята**; фон `--surface`, padding и раскладка полосы остались |
| `.callout` (login: apply-failed/restored) и `.form-error` | `.auth-card.panel` | 1px, radius 10px | **рамка снята** (login и setup — тот же контейнер) |
| `.form-error` (основная и Advanced формы) | `.card.server-basic`, `.card.adv-details` | 1px, radius 10px | **рамки сняты** |
| `.callout` (HPK-диалог) | `dialog.modal.hpk-dialog` | 1px, radius 10px | **рамка снята** (вариант «Б») |
| `.form-error` `#qr-error` (ошибка загрузки QR, `clients.js`) | `dialog.modal.qr-dialog` | 1px, radius 10px | **рамка снята** (правило 2(b), инструкция пользователя 2026-12-08 — тот же вариант «Б», что у HPK-диалога: текст `#qr-error` сохраняет свою рамку, separation диалога держат фон `--surface` затемнение backdrop) |
| `.empty-state` (диагностика без конфига) | `.card.diag-details` | 1px, radius 10px | **рамка снята** |
| `.form-error` (форма создания клиента) | `.create-client[open]` | 1px, radius 10px | **рамка снята**; связь с списком — фон `--surface`, padding 12px, общая левая кромка (наложений нет на всех ширинах: gap до тулбара 19px, выравнивание по левой кромке композиции) |
| `.form-error` (восстановление из бэкапа) | `.danger-zone` / `.settings-page .settings-restore` | 1px, err-тон границы | **рамка снята**; err-тон фона (`--err` 4%) остался |
| `.form-error` / `.flash` в иных местах | `.settings-section`, `.hpk-row`, `.row-manage`/`.manage-block`, `.clients-panel`, `.page-container` | только `border-top`-разделители либо без рамки | без изменений: enclosing-рамки нет — снимать нечего (разделитель не окружает текст) |

Владелец правила в CSS — одно правило в конце `panel.css` (`.mon-strip,
.auth-card, .modal.hpk-dialog, dialog.modal.qr-dialog, .diag-details,
.server-basic, .adv-details,
.create-client[open], .danger-zone, .settings-page .settings-restore {
border: 0; }`) рядом с владельцем формата; фон/радиус/отступы контейнеров при
этом сохранены.

**Вне списка — не тронуто** (контейнеры, постоянно или условно вмещающие
framed text, но не входившие в решение; расширять — по вопросу к
пользователю). Ранее перечисленный здесь QR-диалог **исправлен** и приведён в
таблице выше: отдельное ограничение scope исполнителя не было принятием
пользователя; действует правило 2(b) (инструкция пользователя 2026-12-08).
- `dialog.modal.vpn-dialog` — соседний диалог без framed text; рамка осталась;
- `.clients-panel` — вмещает `.empty-state` (`#clients-empty`,
  `#clients-no-match`) и `#export-error`; сам контейнер и так без рамки;
- `.code-line` (экран первичной настройки) — собственная рамка кода сохранена
  (контейнер `.auth-card` исправлен);
- `.qr-thumb` — обрамлённая ссылка-миниатюра в строке клиента (контрол, не
  текст).

Pin правила — `TestPanelCSSFramedTextFormat` (оба классовых формата без
отступлений + безрамочные `.server-chips`, `.ack-block` и группа контейнеров
выше + фон
create-формы как не-рамочная связь композиции + сохранение рамки самого
текста сообщения `.form-error` + акцент `--accent` у `.empty-state`).

## 5. Словарь состояний и правдивость вывода

Общий словарь — ключи `state.*` в обоих каталогах i18n + визуальная точка
`.status-*::before` в `panel.css` (паритет и точки держит
`TestSharedStateVocabulary`):

| Ключ | Класс | Точка | Смысл (примеры использования) |
|---|---|---|---|
| `state.ok` | `.status-ok` | зелёная | подтверждённый факт в норме: интерфейс поднят, клиент online, экспорт готов |
| `state.degraded` | `.status-degraded` | янтарная | проблема при подтверждённом опросе: включённая запись без peer в интерфейсе (короткая подпись «нет peer»), требуется перезапуск |
| `state.unknown` | `.status-unknown` | серая | опрос недоступен — состояние неизвестно («Нет опроса») |
| `state.absent` | `.status-absent` | серая | факт проверен: объекта нет (интерфейс не поднят, конфиг не создан) |
| `state.stale` | `.status-stale` | янтарная | устаревший снимок: Dashboard — `At` ненулевое при `CountersOK=false`; Monitoring — последний успешный ответ, текущий опрос не удался |
| `state.partial` | `.status-partial` | янтарная | частичность; вариант закреплён словарём/тестом, текущие шаблоны его не выводят |
| `state.unconfigured` | `.status-unconfigured` | серая | не настроено (экспорт без endpoint) |
| `state.offline` | `.status-offline` | серая | опрос подтверждён: включён, но handshake старше порога |
| `state.disabled` | `.status-disabled` | серая | запись отключена в store |
| `state.no_data` | `.status-no-data` | серая | данных нет: `CountersOK=false`, версия неизвестна |

Правила:

- **Подпись текстом обязательна**; точка только усиливает — цвет не единственный
  канал. Экраны могут выводить экранные подписи того же состояния
  (`monitoring.no_poll` = «Нет опроса», `clients.status.*`, `server.ready.*`) —
  визуальный канал у них общий (`.status-*`).
- **«—» требует причины.** Пустой факт рендерится как «—»
  (`templates-contract.md` §4) либо не рендерится вовсе (квота не задана —
  только sr-only причина); там, где причина неочевидна, она дана рядом:
  `title`/sr-only (квота не задана), экранный текст вместо «—» (endpoint —
  «Не настроен» + «Настроить»; handshake — «Рукопожатий не было»),
  состояние-подпись (`state.no_data` + подсказка у версий). «—» без причины в
  данных — дефект презентации.
- **0 секунд — это рукопожатие.** `HandshakeOK=true` и
  `LastHandshake == 0` рендерятся как **«0 s»** в Clients и Monitoring, не как
  «—»/«Рукопожатий не было». Сентинел сортировки `data-handshake="-1"` остаётся
  только у строк без handshake, поэтому реальный 0 s не уезжает в конец.
- **Свежесть страницы ≠ время счётчиков.** `GeneratedAt` описывает успешность
  текущего ответа/снимка Monitoring и не является временем последнего опроса
  счётчиков. Поэтому Monitoring в заметке о счётчиках пишет «Данные устарели ·
  Последний успешный опрос: HH:MM:SS» — время берётся из `TrafficStats.At`
  (последний успешный опрос), а не из `GeneratedAt`, а до первого успешного
  опроса — «Счётчики ещё не опрошены». На Dashboard время счётчиков
  допустимо как time-only `HH:MM` (полное — в `title`); при stale время
  последнего успешного опроса живёт только в `title`, отдельной stale-note и
  видимой подписи «Данные на» нет.
- **Флаги сохраняются и не подменяются:**

| Флаг | Следствие для вывода |
|---|---|
| `RuntimeOK=false` | runtime-зависимые статусы/handshake/online — «Нет опроса» (`state.unknown`); сохранённый enabled/disabled остаётся видимым независимо. Online неизвестен, не offline и не «0»; Dashboard-полоса показывает `ОНЛАЙН` + `monitoring.no_poll` «Нет опроса», предупреждение `monitoring.runtime_off` соответствует текущему runtime |
| `CountersOK=false` | нули не показываются. Dashboard: ненулевое `At` → `state.stale` «Данные устарели», время последнего успешного опроса — в `title`, прошлые значения не выводятся; нулевой `At` → `.dash-strip-muted` «Трафик недоступен» с `title` «Счётчики ещё не опрошены», без ложного `0 Mbps`. Monitoring: ненулевой `At` → «Данные устарели · Последний успешный опрос: HH:MM:SS» (время — `TrafficStats.At`); нулевой → «Счётчики ещё не опрошены» |
| `ConfigOK=false` | готовность — «Не создана» (`state.absent`); диагностика — пустое состояние, `Config` не показывается |
| `HandshakeOK=false` | время handshake не рисуется («—» либо «Рукопожатий не было») |
| `PeerPresent=false` | enabled-строка при доступном runtime — `state.degraded` «нет peer» (`clients.status.peer_missing_short`; EN «no peer»), **не** offline; не выводится для отключённых. Факт `Enabled` остаётся видимым отдельно от runtime-состояния |
| `Quota.Configured=false` | полоса и процент не рисуются; видимого значения нет, причина — sr-only «Квота не задана» |

- **Ни одного ложного «down».** Отсутствие опроса ≠ обрыв: причина на Dashboard
  формулируется с оговоркой («Интерфейс не поднят **или** проверка
  недоступна»), no-poll чипы готовности — `state.unknown`, и тест
  `TestServerReadinessStates` прямо запрещает «down» при недоступном опросе.
  `disabled` ≠ `offline`; `offline` — только при успешном опросе.

## 6. Контракты экранов

### 6.1 Dashboard (Обзор)

- Шапка: h1 + ровно одна ghost-ссылка на Мониторинг
  (`TestDashboardSingleMonitoringLink`).
- **HTMX-контракт:** контейнер `#dash-status` несёт
  `hx-get="/dashboard/status" hx-trigger="every 10s" hx-swap="innerHTML"`;
  ответ — HTML-фрагмент `dashboard-status` без layout
  (`RenderFragment`). Первичный рендер уже содержит фрагмент, поэтому страница
  читаема и без JS/HTMX — polling только обновляет её.
- **Своп не ломает работу с фрагментом:** 10-секундный `innerHTML`-своп
  сохраняет фокус внутри `#dash-status` и открытые `<details>`: `panel.js` на
  `beforeSwap` запоминает путь активного элемента и флаги открытых раскрытий
  (у «Данные системы» опора — стабильный `id="dash-system-summary"`), на
  `afterSwap` возвращает их с `focus({preventScroll: true})`. Polling не
  ставится на паузу, страница не прокручивается и не «прыгает».
- **Статусная полоса** `.dash-status-strip` (`role="group"`,
  `aria-label` = `dash.status`): одна волосяная поверхность, внутри — строковой
  `.status` интерфейса (`%s обнаружен` / `%s не обнаружен`; причина отсутствия
  — `title` `dash.iface_cause`), затем:
  - **Онлайн** — `ОНЛАЙН` и значение **`1 / 3`** (online / total); полная
    пара total/enabled живёт в `title` (`dash.clients_total_enabled`, напр.
    «Всего 3 · включено 2»). При `RuntimeOK=false` — `monitoring.no_poll`
    «Нет опроса», не «0 / 3».
  - **Скорости** — ↑ RX · ↓ TX, всегда **Mbps-only, max 2** (`speed`:
    `0 Mbps`, `<0.01 Mbps`, `1.2 Mbps`; nonzero <0.01 → `<0.01 Mbps`, без
    bps/kbps/Gbps, никогда ложный ноль). При `!CountersOK` — `status-stale`
    «Данные устарели» или `.dash-strip-muted` «Трафик недоступен».
  - **Время** — только `HH:MM` справа (`.dash-strip-when`,
    `TrafficStats.At`); полное `HH:MM:SS` — в `title`/`datetime`.
  - **Состав полосы:** interface, online, rates и time; порт и endpoint
    живут в «Данных системы» (ниже). Старые `.health-band`/`.fact-strip` и
    `.health-cause` заменены этой полосой.
- **Метрики (вариант A, решение пользователя 2026-12-09).** Сразу под
  статусной полосой — `.dash-metrics` (`role="group"`,
  `aria-labelledby="dash-metrics-title"`). `.dash-metrics-head` — не карточка:
  без border/background; слева видимая подпись `dash.resources`
  (`.dash-metrics-title`, 12px uppercase, `--text` на `--bg`), справа
  **unframed**-строка `.dash-disk` без border/background/padding/radius:
  `Диск`, процент, 40×6
  `<progress class="dash-disk-meter" max="100" aria-labelledby="dash-disk-label">`
  и `quotaPair used/total` (12px). Текст строки — `--text` на `--bg`;
  третий framed-text класс не вводится. `Disk.Available=false` → «—» с
  `title` и sr-only `dash.resources.unavailable`, **без meter/totals**.
- **Три карточки** `.dash-metrics-grid` → CPU, RAM, Network
  (`.dash-metric-card` с модификаторами `--cpu`, `--ram`, `--network`). Шапка:
  декоративная inline SVG (`aria-hidden`), подпись (12px uppercase) и capacity
  справа (`Ядер: N` / `quotaPair` / имя интерфейса). Значение — 20px (сеть
  16px; 14px в узкой 3-колоночной полосе 1000–1199px), tabular-nums;
  `Available`/`RateAvailable` — единственный источник текущего значения,
  `0%`/`0 Mbps` — измеренный ноль. Иначе — «—» / `dash.traffic_stale` /
  `dash.traffic_unavailable` с `At`, без выдачи истории за текущее.
  Ниже — `avg … · pk …` (12px) только по доступной истории
  (CPU/RAM — собственный `HistoryPoints` карточки; сеть —
  `Network.History.Points` сохранённых точек), иначе «—» + sr-only
  `dash.resources.no_history`;
  у сети две строки по направлениям (↑ RX/Upload, ↓ TX/Download) с sr-only
  подписями. RAM capacity — `quotaPair` без ellipsis (перенос длинных
  значений), сеть при `TotalsKnown` — суммы RX/TX в `title`.
- **Цвета метрик:** иконки и столбцы — CPU `--accent`, RAM `--ok`, Network
  icon/RX `--accent`, TX `--ok`; подписи, capacity и avg/pk остаются
  нейтральными `--text-2`/`--text`. Без новых цветов, shadows и снижения
  контраста текста.
- **Графики:** server-rendered, no-JS, `aria-hidden`; Dozzle-геометрия:
  dense-сетка — 50 столбцов (`Buckets`, старые → новые) для карточки с
  content width ≥248px (50×3px + 49×2px); базовая ширина столбца 3px,
  `gap: 2px`, cap `max-width: 6px`, `flex: 1 1 0; min-width: 0;`, контейнер
  `justify-content: space-between` — на широкой карточке столбцы растут до
  6px, остаток уходит в промежутки. При content width <248px CSS container
  query `@container (max-width: 248px)` на `.dash-metric-card`
  (`container-type: inline-size`) скрывает dense и показывает coarse:
  25 столбцов, попарно усреднённых из 50 (available+available — округлённое
  среднее, available+missing — available, missing+missing — missing;
  измеренный ноль остаётся `is-zero`); обе сетки в DOM, видима одна.
  `.dash-chart` — 28px; missing bucket — невидимый placeholder, измеренный
  ноль — видимый 1px; CPU авто-масштаб к наблюдаемому пику, RAM — к 0–100%;
  сеть — две серии Rx/Tx с общим пиком, отдельные строки и стрелки (различие
  не только цветом).
  Title у avg/pk: CPU/RAM — `dash.resources.samples` («Доступных точек», свой
  `HistoryPoints`) + `dash.resources.last_point` (свой `LastAt`); сеть —
  `dash.resources.stored_samples` («Сохранённых точек»,
  `Network.History.Points`) + `dash.resources.last_point`
  (`Network.History.LastAt`). Сеть — legacy numeric projection успешно
  опрошенных тиков без per-point validity: текущие значения и их пригодность
  определяют `RateAvailable`/`CountersOK`/`At`, а не история. Сбой чтения
  истории сети не подменяет текущие значения: история остаётся пустой, факты и
  флаги сохраняются. Номинальное окно/интервал не выводятся
  (`Window`/`Interval` в модели отсутствуют), полные 5 минут не заявляются
  при короткой серии.
- **A11y и типографика:** group + labelled cards; charts/icons `aria-hidden`;
  disk `<progress>` non-focusable с accessible label; `aria-live` и новые tab
  stops отсутствуют; видимый текст ≥12px; `.dash-metrics-title` и текст
  disk-строки — `--text` на `--bg` для контраста; токены `--surface`,
  `--border`, `--radius-md`, `--text`, `--text-2`, `--accent`, `--ok`; без
  shadows, порогов и новой палитры.
- **События** (`.dash-events`): карточка на всю ширину; один список
  `.event-list` — события выводятся **новые первыми** в переданном порядке,
  независимо от severity, без дублирования (`TestDashboardEventsPreserveOrder`);
  известные метки severity локализованы, неожиданные значения не отбрасываются;
  пусто — «Событий пока нет». Отдельных `.attention-block`/`.events-block`
  больше нет.
  Отдельной карточки трафика нет: скорости остаются только в
  `.dash-strip-rates` статусной полосы.
- **Данные системы** — `<details class="disclosure system-details">` (без
  `.card`; шапка — `<summary id="dash-system-summary">`): версия AWG, «Панель
  работает» (аптайм панели, с подсказкой «время работы панели, не
  интерфейса»), интерфейс, порт и **endpoint** — действующий адрес + ссылка
  **«Изменить»** (`a.system-edit` → `/server#endpoint-field`), либо
  «Не настроен» + **«Настроить»** (`/server`); пустые — «—». Это
  `ServerState.Endpoint` (публичный адрес сервера); наблюдаемый адрес
  клиента выводится в «Сведениях» управления строкой (`IP клиента`).
- **Раскладка**: одна внешняя колонка на всех ширинах — статусная полоса,
  метрики (собственная сетка: 3 колонки ≥1000px, 2 с Network на всю ширину
  640–999px, 1 <640px), затем события на всю ширину
  (1124 / 740 / 745 / 684 / 652 / 362px на 1440/1024/861/800/768/390), ниже —
  «Данные системы». Отдельной сетки Dashboard нет; высоты — в
  `ui-measurements.md`. Статусная полоса — 40px на 1440/1024/768 (цель ≤64px),
  49.19px на 390 — responsive-значение, не проверка desktop-цели. Метрики —
  154.77 / 152.47 / 284.95 / 284.95 / 284.95 / 415.14px на
  1440/1024/861/800/768/390; события начинаются на 288.77 / 284.47 / 416.95 /
  440.95 / 440.95 / 660.33px (above the fold на 900/900/900/900/900/844; на
  390 карточка продолжается ниже fold и доступна скроллом); горизонтального
  скролла нет. Длинные значения RAM/Disk остаются видимыми; на 390 длинная
  disk-строка остаётся в одну строку (header 15.59px), без hscroll.

### 6.2 Clients (Клиенты)

- Шапка: h1 + **ZIP-ссылка** в `.page-actions`; ≤860px шапка страницы
  одноколоночная. **Disclosure создания** `.create-client` — первый блок
  композиции списка (`.clients-panel`, сразу над тулбаром):
  `summary.btn.btn-primary.btn-sm` «Создать клиента» с шевроном; сервер
  открывает его при ошибках создания или пустом списке. Открытая форма —
  ограниченный блок в потоке (`.create-client[open]`: 1px `--border`, радиус
  10px, padding 12px, ширина `min(100%, 404px)`) на общей левой кромке с
  тулбаром и ростером: форма создания и список — одна композиция, наложения
  нет ни на одной ширине (popover-форма ≥640px устранена по feedback
  live-тестирования 2026-12-08: «список и поле создания нового налазят друг
  на друга и выглядит убого»). Поля и поведение создания не менялись.
- При `RuntimeOK=false` — callout «Опрос AWG недоступен: runtime-статусы,
  handshake и трафик не отображаются»; сохранённое `Enabled` видно независимо.
  Для включённой записи строка отдельно показывает «Нет опроса», неизвестный
  runtime не превращается в offline.
- Секция `.clients-panel` (плоская, без `.section.panel`/карточки):
  - `<noscript>` с `clients.no_js`: без JS работают все формы и ссылки; поиск,
    фильтр, сортировка и подтверждения — с JavaScript.
  - Тулбар `.clients-toolbar`: поиск (`type=search`), фильтр «Статус»
    (Все/Включённые/Отключённые/Online/Не в сети; при `RuntimeOK=false`
    online/offline-опции **disabled**; «Не в сети» — только включённые клиенты
    с присутствующим peer и подтверждённым offline), сортировка (создание,
    имя, numeric IPv4, handshake, RX/Upload, TX/Download — каждое в обоих
    направлениях; также суммарный трафик по убыванию), счётчик «Показано X из Y»
    (`data-count-tpl`). **ZIP всех клиентов** (`/clients/zip`, `download`) —
    ровно одна ссылка, в шапке страницы, не в тулбаре.
  - **Сортировка по умолчанию:** `<option value="created-desc" selected>` — это
    выбранная подпись «Дата создания: новые → старые», а не гарантия серверного
    порядка.
    Без JS сервер отдаёт порядок store (по `client_id`); с JS
    `applySort('created-desc')` при загрузке сортирует по `data-created` по
    убыванию. Поиск/фильтр строку не пересортировывают.
  - Ошибка экспорта — `#export-error.form-error[role=alert]` (с JS текст
    сервера, напр. 409 без endpoint, либо `data-fallback`).
  - Массовые действия `.bulk-bar` (форма `POST /clients/bulk`): «Выбрать
    видимых» / `#clients-all` действует **только по видимым** строкам,
    состояние indeterminate при частичном выборе; скрытые фильтром строки
    снимаются с выбора (`clearHiddenSelections`), счётчик «Выбрано: N» —
    `aria-live="polite"`, bulk-кнопки disabled при нуле. **Удаление — за
    отдельным danger-disclosure** `.bulk-danger`: тело — **только кнопка**
    «Удалить» с `data-confirm` (отдельного текста последствия в popover нет;
    текст подтверждения живёт в `data-confirm` и показывается
    `window.confirm` с JS). `.bulk-danger-body` — **абсолютный popover**
    (`position:absolute`, `z-index:10`), позиционируемый относительно правого
    края `.bulk-bar`: тело живёт вне потока, высота `.bulk-bar` сохраняется,
    позиция ростера сохраняется (**Δy = 0** для первой строки и `.clients-grid`).
    Он рисуется поверх содержимого (overlay) и остаётся внутри viewport без
    горизонтального скролла. Прежние alignment-замеры и точные размеры из старых
    проходов перечислены как исторические в [`ui-measurements.md`](ui-measurements.md)
    §2.5. Отдельная браузерная проверка текущего worktree, включая измеренные
    ширины и расположение на 390/639/640/1024/1440, зафиксирована там же.
- **ARIA-таблица ростера:** `.clients-grid#clients-table` — `role="table"` с
  `aria-label`; `.roster-head` — `role="row"` из семи `role="columnheader"`
  (первая — sr-only «Выбрать»); `.roster#clients-roster` — `role="rowgroup"`;
  `.client-row` — `role="row"`, внутри `.row-summary` семь `role="cell"`.
  Шапка видима ≥768px и скрыта ≤767px; подписи ячеек дублируются
  `sr-only`-префиксами. Ячейка действий `.row-delivery` несёт
  `aria-label="Действия <имя>"` и `aria-owns="manage-<id>"`; само
  `<details class="row-manage">` остаётся ребёнком `role="row"` и
  привязывается к действиям через `aria-owns`. Summary управления имеет
  доступное имя «Управление <имя>», визуальная подпись/шеврон декоративны.
- Строка `.client-row` (волосяные линии, без карточек; высота 47px ≥768px —
  закрытая строка измерена 47px на 768/800/860/861/1024 synthetic-фикстуры и
  укладывается в hard target ≤48px, действующий на всех ширинах ≥768;
  карточки alice/carol 129.1px, bob 124.1px на 390px ≤767px —
  responsive-состояние и с этим порогом не сравниваются):
  - `.row-check` — label 24×24 с чекбоксом `form="clients-bulk"`,
    `aria-label="Выбрать <имя>"`;
  - `.row-identity` — имя и IP `.mono`; заметки живут в `title`,
    `data-search` и `sr-only`-тексте;
  - `.row-status` — компактные независимые подписи: сначала сохранённое
    `Включён`/`Отключён`, затем только подтверждённое runtime-состояние.
    Для включённого клиента это `Нет опроса`, `нет peer` (degraded;
    `clients.status.peer_missing_short`, EN `no peer`), `онлайн` (ok) или
    `не в сети` (offline); peer-missing сохраняет приоритет над offline/online.
    Для отключённого дополнительно отображается только подтверждённый online;
    offline для него не выводится. Два чипа располагаются вертикально и не
    увеличивают закрытую desktop/table-строку сверх 48px;
  - `.row-handshake` — `0 s` при валидном нулевом handshake; секунды <60 —
    `N s`; иначе `uptime`; без handshake — «—» с `title`/`sr-only`
    «Рукопожатий не было»; без опроса — «Нет опроса»;
  - `.row-traffic` — колонка **`Трафик, МБ`** (RU) / `Traffic, MB` (EN):
    единица один раз в заголовке, ячейки содержат только число — `0`, `<0.01`,
    `1.05`, `5000`. Значение — decimal MB (`clientMB`, max 2; nonzero <0.01 →
    `<0.01`); в traffic displays нет KB/KiB/MiB. При `!CountersOK` — «Нет опроса» либо
    «Данных нет» (`state.no_data`). В таблице ячейка занимает 112px (в ужатой
    сетке 768–860 — 102px); в карточке
    действует `max-width:112px` (на 1 TB фактическая ширина — 112px). Строка
    `↑ <up> · ↓ <down>` не переносится, при переполнении обрезается
    (summary использует `overflow:hidden; text-overflow:ellipsis`); при `CountersOK` нативный
    `<details class="traffic-disclosure">` даёт фокусируемое summary с
    полным доступным именем и раскрываемые видимые Upload/Download значения
    (decimal MB). Клавиатурное открытие/закрытие и касание summary используют
    нативное disclosure; во всех layouts раскрытие остаётся в потоке строки:
    в таблице увеличивает высоту строки, в карточке — высоту карточки. Соседние
    данные квоты и действия не перекрываются. Иконки направления
    декоративны. Пример 1 TB:
    `↑ 1000000 · ↓ 1000000` (157px с indicator) обрезается в 112px summary; при
    раскрытии видны оба `1000000 MB`. Табличная строка увеличивается по высоте,
    не перекрывая квоту/действия; в карточке лимиты и действия сдвигаются вниз.
    Страничного
    горизонтального скролла нет на 861/1024/1440/390;
  - `.row-limits` — лимиты направлений **`↓ X / ↑ Y Mbps`** (единица `Mbps`
    один раз на пару); отсутствующее направление — `—` (напр.
    `↓ — / ↑ 10 Mbps`), «Без лимита» — только когда оба направления не заданы.
    `.row-quota`: adaptive `used / limit UNIT`, unit один раз на пару;
    `UNIT` стартует от лимита — **GB** ≥1e9,
    **MB** ≥1e6, **KB** ≥1e3, иначе **B**; не более 2 знаков, процент целый.
    Если nonzero used после округления дал бы `0`, единица шагает вниз, пока
    предел остаётся не длиннее четырёх цифр; иначе used выводится как `<0.01`.
    Ложного нуля нет. Закрытое нативное `<details>` показывает полные значения
    в байтах по активации summary (мышь, touch, клавиатура и AT); постоянной
    подсказки нет. Примеры:
    `2.24 / 1 MB`, `4.2 / 5 GB`, `0 / 5 GB`,
    `1 / 5000 MB`, `<0.01 / 1000000 GB`, `0 / 1 B`, `1 / 1 B`, `99 / 100 B`. Форма `quota_gb`
    остаётся точной (`0.001` для 1 MB). Тон несёт только `.quota-bar` в
    `<progress>`: обычный `--accent`, `.quota-bar-warn` — янтарный при
    `Warned` (порог ≥80%), `.quota-bar-err` — красный при `AutoDisabled`
    (значение отражает текущий процент и ограничено 100). При нулевом usage
    после rollover красная обводка полосы остаётся видимой без заполнения:
    progress и его доступное значение остаются равны 0, не изображая полное
    использование. Текст процента остаётся обычным (`--text`), видимого
    флага нет. Причины — sr-only «Близко к лимиту» / «Автоотключён»; статус
    автоотключённой строки остаётся «Отключён». Без квоты видимого значения
    и полосы нет, причина — sr-only «Квота не задана». Строки лимита и
    квоты — один компактный масштаб 12px (`--type-xs`);
  - `.row-delivery` — колонка действий **156px** (в ужатой сетке 768–860 —
    152px); `.conf` (ссылка с
    `download`), миниатюра QR (без JS — переход на изображение), `vpn://` и
    **per-row delete** `.row-delete-form` (POST `/clients/{id}/delete`):
    кнопка `.row-delete` 24×24 ≥768px / 28×24 в карточке (≥24), иконка
    `.ic-trash` (SVG через mask), `aria-label`/`title` «Удалить <имя>»,
    `data-confirm` на форме. Видимые `conf`/`vpn` декоративны, доступные
    имена включают имя клиента. Подписи RX/TX поясняет `title` заголовка
    трафика (`clients.rx_note`), а не нижняя сноска.
  - Данные для JS: `data-search/data-name/data-ip/data-enabled/data-online/
    data-peer/data-created/data-handshake/data-rx/tx`; offline-фильтр требует
    `enabled=1`, `peer=1`, `online=0`. У неизвестного handshake — сентинел
    `-1` (остаётся последним в обоих направлениях), у реального 0 s — `0`.
- **Одна** раскрываемая секция управления на строку — `<details class="row-
  manage disclosure">`, открытая сервером, когда ошибки получила форма этой
  строки (метаданные/лимиты/квота). Блоки: **Доступ** (вкл./выкл. + форма
  метаданных), **Ограничения** (форма лимитов, форма квоты, «Восстановить
  доступ» при `AutoDisabled`), **Сведения** (`kv`: создан, **`IP клиента`** —
  IP-адрес клиента из последнего handshake AWG (host наблюдаемого endpoint;
  полный endpoint — в `title`), AllowedIPs). Удаление в управление не входит:
  это отдельная per-row кнопка `.row-delete` в `.row-delivery`.
  `.manage-body` — **3 колонки ≥1440px** (Доступ / Ограничения / Сведения),
  **2 колонки на 1024–1439px** (Сведения — на всю ширину), **1 колонка
  <1024px**. Открытое тело на фикстуре — **212.2px / 301.9px / 504.9px** для
  1440/1024/390 (высота зависит от текста и ошибок; замеры —
  `ui-measurements.md`). Парные поля
  стоят рядом в `.manage-fields` (две колонки): Download/Upload и
  «Лимит, ГБ»/«Период сброса» — в том числе на 390px. Ритм: заголовки
  блоков 12px normal-case 600, labels 12px, inputs 32px, textarea `rows=2`,
  кнопки 24px, hints 12px (в текущем manage-теле не выводятся).
- **Доступные имена manage.** Три формы названы `Доступ`,
  `Ограничение скорости`, `Лимит трафика` (`Access`, `Rate limit`,
  `Traffic limit`); их save-кнопки — `Сохранить доступ`,
  `Сохранить ограничение скорости`, `Сохранить лимит трафика`
  (`Save access`, `Save rate limit`, `Save traffic limit`), видимый текст
  остаётся `Сохранить`/`Save`. Видимая подпись входит в accessible name,
  три сохранения различаются для AT; видимые подзаголовки
  `Ограничение скорости`/`Лимит трафика` не возвращаются
  (`TestClientsManageSaveAccessibility`).
- **768–860px** — компактная семиколоночная строка с ужатыми колонками
  (`--client-cols: 24px minmax(58px, 1fr) 76px 81px 102px minmax(126px, 1.2fr)
  152px`, gap 3px): закрытая строка 47px — в пределах hard target ≤48px,
  действующего на всех ширинах ≥768 (решение пользователя: компактные строки до
  768px).
- **≤767px** — карточная строка: на 390px alice/carol 129.1px, bob 124.1px
  (`.roster-head { display:none }`, `.row-summary` — `24px | 1fr | auto` с
  областями `check identity status / . handshake traffic / . limits limits /
  . actions actions`; `.manage-label` снова видим, управление — статичная
  строка 24px с видимой подписью). В карточках (замер на 390px) верхние края
  текста лимита и квоты совпадают (`0.00px`, было `-2.50px`); progress-bar
  сохранился. Ниже 768 требуется только отсутствие горизонтального скролла
  страницы (его нет); карточные высоты с ≤48px не сравниваются.
- Без списка — `.empty-state` с ведущей кнопкой «Создать клиента»
  (`data-open-create`); при скрытии всех строк фильтром —
  `#clients-no-match` + сброс фильтров.

### 6.3 Server (Сервер)

- **Чипы готовности в шапке** `.server-chips` (`role="list"`,
  `aria-label` = `server.ready.title`), а не полоса `.server-readiness` /
  `.fact-strip.server-ready`: Конфиг (`ConfigOK` → ok «Найден» /
  absent «Не создан»), Интерфейс (`RuntimeOK` → ok «Доступен» / unknown «Нет
  опроса»), Экспорт показывает только конкретные входные факты: при `ConfigOK`
  — Endpoint «Задан» / «Не задан» (ссылка `#endpoint-field` «Задать»,
  aria-label «Задать Endpoint», только когда конфиг доступен); без конфига —
  «Нет конфига» без неверной ссылки.
  Это не полная проверка возможности экспорта. Рестарт
  (`RestartRequired` → degraded «Требуется» / ok «Не нужен», иначе
  «Неизвестно»). Подписи чипов сокращены по решению пользователя 2026-12-08
  (пары формулировок — §4.1). Чипы — framed text единого формата (§4.1:
  `2px 8px` и у чипов, отступления `0 2px` больше нет; единственная рамка —
  правило 2 §4.1). Чип — 24px,
  с export-ссылкой — 30px; это desktop/table-значения в рамках hard target
  ≤40px (768/800/1024 и шире). ≤860px чипы переносятся под `h1`, ≤767 — wrap
  2×2: 52px без ссылки / 58px со ссылкой на 390–767 (замер 8 декабря 2026;
  прежние 52–53px / 86px на 390 и 58px на 800/768 — stale-фикстура);
  responsive-высоты не сравниваются с ≤40px. Горизонтального
  скролла нет. Точные высоты — `ui-measurements.md`.
- **Основные параметры** `#server-basic` (форма `POST /server/basic`),
  сгруппированы fieldset'ами: «Публикация и экспорт» (Endpoint — во всю
  ширину `.field-wide`, `listen_port`, DNS) и «Интерфейс» (`address`, `mtu`);
  сетка: одна колонка <720px, две ≥720px. Поле Endpoint несёт подсказку
  **только в `title` и sr-only-hint** `hint-basic-endpoint`: публичный адрес
  сервера в формате host или host:port, используется в экспорте клиентских
  конфигов, пусто — экспорт отключён; видимого `.field-hint` под вводом нет.
  Обёртка поля — 52.5px, input — 32px (1440/1024/390). Настройка сохраняется
  в store; restart-гейт относится только к
  Address/MTU, и подтверждение перезапуска по-прежнему нужно для их
  изменения. **Подсказки полей** — `title` для указателя плюс
  программно связанный `aria-describedby` на `sr-only`-hint
  (`hint-basic-<field>`); ошибка поля добавляется в тот же `aria-describedby`
  (`err-basic-<field>`) и `aria-invalid="true"`
  (`TestServerBasicHintsAccessible`). **Блок перезапуска всегда в форме**:
  тихая подсказка «нужно только при изменении Address или MTU» по умолчанию;
  `.is-required` + callout с последствием при `RestartRequired` или ошибке
  `restart_ack`; чекбокс `name="restart_ack" value="1"` присутствует всегда
  (работает и без JS). JS дополнительно подсвечивает блок `.is-dirty` при
  грязной правке Address/MTU — визуальный акцент, не замена серверного
  предупреждения.
- **Advanced AWG 3.x** — `<details class="card adv-details"
  id="server-advanced">`, закрыт по умолчанию, **открыт сервером при ошибках
  своих полей**; группы: Junk и padding (`Jc`, `Jmin`, `Jmax`, `S1–S4`,
  `ContentPaddingAddition`), Заголовки (`H1–H4`), Клиентские строки CPS
  (`I1–I5`), Timing-параметры, Флаги (`RandomTrailers`, `DisableCookies` —
  `on`/`off` либо опция «— не задано —»); при `HPKSet` — подсказка
  «S1–S4 ≥ 12». Summary — 24px, шеврон — CSS, `summary` остаётся нативным.
- **HeaderProtectionKey** — отдельная **видимая** секция `.hpk-row`
  `#hpk-section` ниже Advanced (не внутри `<details>`; порядок держит
  `TestServerHPKSeparateSection`): `.hpk-head` с бейджем «Ключ задан/не задан»;
  risk-disclosure «Последствия смены ключа» с предупреждением о перевыдаче
  всех клиентских конфигов/QR/`vpn://` и запретом ввода ключа вручную;
  форма `POST /server/hpk` с **всегда присутствующим** видимым чекбоксом
  `input type="checkbox" name="confirm" value="regenerate" required`
  (подпись `server.hpk.confirm_ack`). `.hpk-row` — две колонки, одна ≤767px.
  С JS отправка перехватывается диалогом подтверждения (его кнопка отмечает
  чекбокс), без JS уходит обычный POST и требует отметки.
- **Диагностика** — `<details class="disclosure card diag-details">` внизу:
  версия AWG («—» при пустой) и маскированный конфиг `pre.config-pre`
  (`tabindex=0`, `PrivateKey`/`HeaderProtectionKey` = `(hidden)` по
  контракту §12.1) либо пустое состояние при `ConfigOK=false`.

### 6.4 Monitoring (Мониторинг)

- Шапка: h1 + ссылка «Обновить» (`.page-actions`): с JS `fetch`, без
  JS обычный `GET /monitoring`. При `RuntimeOK=false` — `.state-note`
  «Опрос AWG недоступен: статусы и трафик неизвестны». Бейджа свежести в шапке
  больше нет — он внутри верхней полосы.
- **Верхняя полоса «Сейчас»** `.mon-strip` (`aria-label` = `monitoring.now`,
  60px на 768–1440 (RU; EN на 1440 — 40px) — desktop/table-значения в рамках
  hard target ≤64px; 80px при 640 и 101px при 390 —
  responsive-состояние, не проверка цели; прежние 40px/55px/94.8px — stale,
  актуальные замеры — `ui-measurements.md` §2.2): один flex-wrap-ряд
  `.mon-strip-item`:
  - **Интерфейс** — present → `status-ok` с именем + sub **только порт**
    (`55424`); счётчик пиров **не выводится**. Отсутствует при доступном
    опросе → `status-absent` + причина в sr-only `#mon-iface-cause`; нет
    опроса → `status-unknown` «Нет опроса» + причина. Предупреждение runtime
    обновляется при каждом успешном ответе фрагмента; без JS начальное состояние
    совпадает с серверным снимком. В отдельном JSON-контракте
    `interface.peers` остаётся диагностическим полем и в UI не показывается.
  - **Онлайн** — `ОНЛАЙН` и `1 / 3` (online / total) либо «Нет опроса»,
    sr-only подсказка «Свежий handshake ≤ порог» с текущим порогом.
  - **Upload (RX) ↑** и **Download (TX) ↓** — скорость **Mbps-only** + общая
    сумма (`.mon-strip-total` с sr-only «Всего»); при `!CountersOK` —
    «Данных нет». Никаких bps/kbps/Gbps.
  - **Свежесть** `.freshness` — «Обновлено HH:MM:SS» + возраст (JS) либо
    «Данные устарели»/«Нет связи». Live-регион — **только подпись**
    `#mon-freshness-label` (`role="status" aria-live="polite"`); время
    `#mon-updated` и возраст `#mon-age` не live (идентичная запись не
    переобъявляется).
  - **Заметка о счётчиках** `.mon-strip-note` на всю ширину: после успешного
    счётчика — «Данные устарели · Последний успешный опрос: HH:MM:SS» (время —
    `TrafficStats.At`); до первого успеха — «Счётчики ещё не опрошены».
    `generated_at` — свежесть страницы, не время
    счётчиков; подставлять его как «последний опрос» нельзя
    (`TestMonitoringJSStaleWordingTruthful`).
  Отдельных `.now-panel`/`.now-grid`/`.now-block` больше нет. На 390px полоса
  занимает 101px — responsive; на 800/768 — 60px, также не отдельное
  acceptance-заявление (прежние 94.8px / 55px — **stale**; точные замеры —
  `ui-measurements.md`).
- **Короткая история** — карточка `.card.chart-panel`: заголовок + диапазон
  `Диапазон: DD.MM HH:MM–DD.MM HH:MM` (первый–последний образец; пустая
  история — «—»); контейнер `.chart[role=img]` с `aria-label` диапазона (или
  текста пустой истории). **Без JS** — только текст: «График доступен с
  JavaScript.» при наличии истории, «История появится после первых измерений»
  без неё; сводка «Пик»/«Последнее» и мета «Точек: N · интервал K с» при этом
  рендерятся сервером. **С JS** — SVG: сетка и подписи оси Y **в Mbps**
  (Mbps-only «nice max», без bps→Gbps), ось X — время HH:MM (первые/средние/
  последние метки), ряд RX — сплошная `--accent`, TX — пунктирная `--ok`
  (легенда `.chart-legend` рендерится сервером); `svg` — `aria-hidden`,
  перерисовка при resize (дебаунс 150 мс). Компактная высота графика — 180px;
  peak/latest и тики используют ту же Mbps-точность.
- **Клиенты** — карточка `.card.mon-clients-panel` с
  `.table.mon-table` (`th scope=col`: клиент, статус, последнее рукопожатие,
  трафик, скорость; строки `data-mon-row` + `<template
  id="mon-row-template">` для появившихся клиентов, `data-mon-empty` — пустая
  таблица). Статусы передают те же независимые факты, что Clients (§6.2):
  Enabled/disabled сохраняется при любом runtime, неизвестный runtime не
  отображается как offline, а подтверждённый online виден и у отключённой
  записи. Для включённой записи peer-missing сохраняет приоритет;
  server-render и polling используют одинаковую подпись online/offline;
  статический peer-бейдж —
  `clients.status.peer_missing_short` (`нет peer`/`no peer`); JS-перерисовка
  сохраняет то же состояние и короткую подпись;
  `0 s` — валидное
  рукопожатие; при `!CountersOK` трафик/скорость — «Данных нет»; трафик —
  `bytes` (MB/GB adaptive, max 2), скорость — `speed` (Mbps-only); стрелки ↑/↓ —
  `aria-hidden`, рядом `sr-only` Upload/Download. Контейнер
  `.table-wrap.mon-table-wrap` — `role="region" tabindex="0" aria-label`
  («Клиенты»): клавиатурно прокручиваемая область с видимым focus-контуром
  (`.mon-table-wrap:focus-visible`) там, где таблица выходит за ширину.
  Строка — 44px ≥640px. **≤639px** таблица становится карточками
  (alice/bob 244.3px, carol 189.3px при 390px): `thead` скрыт, ячейка —
  «метка: значение» через `td::before { content: attr(data-label) }`, ячейка
  клиента — шапка карточки; `.client-ip` в карточке — `var(--text)` на
  `--surface-2` (**15.89:1 light / 11.2:1 dark**; desktop 4.76:1 не менялся);
  горизонтального скролла нет (`.table-wrap` широких таблиц при этом не
  обрезается).
- **Polling** (`monitoring.js`): `GET /monitoring/fragment` возвращает HTML-фрагмент
  (`text/html; charset=utf-8`, `Cache-Control: no-store`); каденс
  `clamp(HistoryInterval, 5…15)` с, не более двух одновременно активных
  запросов, `cache: no-store`. Запрос, не завершившийся за 45 с, получает
  сигнал `AbortController`, если API доступен; без него используется нативный
  `XMLHttpRequest` с физическим `abort()`. Слот освобождается после завершения
  транспорта, поэтому физические pending-запросы не превышают двух. Ответ
  после deadline не применяется. Более старый `generated_at` не может заменить отображённый;
  при одинаковой секундной метке допускается только запрос, начатый позже
  уже принятого. Порядок старта сам по себе не определяет свежесть. Ручное
  обновление использует тот же ограниченный пул и игнорируется, если оба
  слота заняты. Deadline 45 с — три максимальных polling-интервала: он
  допускает разумно медленные ответы, ограничивая время ожидания при
  зависании; успешные ответы до deadline не отбрасываются по длительности;
  при неуспехе **меняется только
  свежесть** — прошлые значения остаются на месте, нули никогда не
  подставляются; успешный HTML-ответ обновляет видимость runtime-warning;
  замена live-секций сохраняет фокус, прокрутку страницы и прокрутку таблицы;
  без JS серверный рендер остаётся исходным содержимым страницы. Весь серверный текст
  поступает из HTML-фрагмента, разбираемого через `DOMParser`; `innerHTML` не
  используется (`TestMonitoringJSNoInnerHTML`).

### 6.5 Settings (Настройки)

Плоская `.settings-page` без `.card`: секции `.settings-section` разделены
волосяными границами; `.settings-row` — две колонки ≥1024px (account +
appearance) и одна ниже; monitoring/backup/restore/about идут `.settings-span`
на всю ширину. Account/password-поля — 3 колонки ≥1280px, 2 на 1024–1279px,
1 ниже; monitoring — 2/1 (≥1024/<1024). Inputs 32px (file 34px), кнопки и
сегменты 24px; restore — full-width `.danger-zone`, версии — inline `.kv`.
Порядок account → appearance → monitoring → backup → restore → versions и все
формы/поля/ids/ARIA сохранены.

**Ритм и иерархия.** `.section-title` — 12px, normal-case, 600 (не uppercase);
`.group-legend` — 12px uppercase, letter-spacing 0.05em, margin 11px 0 5px;
`.field-label` — 12px (единый масштаб `--type-xs`; значения до
type-scale-нормализации — stale, см. [`ui-measurements.md`](ui-measurements.md)
§2.3). Вертикальные зазоры: title→label 10px, label→input 4px,
input→hint 4px, hint→legend 9px, legend→label 5px. Отдельной legend
`СТАТУС ONLINE` нет: порог — поле `Порог online` (`.field-label`) вне
fieldset; единственная group legend в monitoring — `ХРАНЕНИЕ ДАННЫХ`. Uppercase
остаётся только у group legend и `.kv dt` версий. Высота документа —
998/1083/1667px на 1440/1024/390, горизонтального скролла нет (точные замеры
— [`ui-measurements.md`](ui-measurements.md) §2.3).

1. **Учётная запись и безопасность** — текущий пользователь (`kv`-подпись,
   «—» при пустом) + форма смены пароля (`POST /settings/password`; поля
   `current_password`/`new_password`/`confirm_password`, `autocomplete`
   соответствующие).
2. **Оформление и язык** — сегментированный переключатель темы
   (`.segmented`, кнопки `name="theme" value="light|dark|system"` с
   `aria-pressed`; с JS — мгновенное применение cookie + `data-theme` + fetch
   `POST /settings/theme`, без JS — обычный POST) и выбор языка
   (`POST /settings/lang`).
3. **Мониторинг и очистка** — `POST /settings/monitoring`: поле
   `Порог online` (сек), retention истории и максимум точек, retention событий
   и максимум записей; единицы — справа от поля (`.input-unit-tag`), диапазоны
   — в `.field-hint`. Подсказка порога включает граничное значение: «Клиент
   считается online, когда возраст последнего рукопожатия в пределах порога
   (≤).» (EN: «A client counts as online when the last handshake age is within
   the threshold (≤).»), то есть online при `HandshakeAgo <= Threshold`.
   Заметка: «Старые данные удаляются автоматически; на клиентов и их доступ
   это не влияет».
4. **Резервная копия** — ссылка скачивания (`GET /settings/backup`) +
   подсказка о содержимом/секретности.
5. **Восстановление** — `.danger-zone` (единственная ограниченная опасная
   поверхность экрана): последствие читается как заголовок («Заменит
   клиентов, настройки и учётную запись; завершит все сессии»), форма
   `multipart` (`file` `accept=".zip"` + **всегда присутствующий** чекбокс
   `name="confirm" value="restore"`), детали мелким текстом, кнопка
   `.btn-destructive`.
6. **Версии** — `kv`: версия панели и AWG; пустая —
   `.status.status-no-data` «Данных нет» + причина (`.field-hint`).

### 6.6 Auth / Setup / Error

- Общий `body.is-minimal`: без сайдбара, колонка `.auth` (max 420px),
  центрированный бренд (`.brand-center`), карточка `.auth-card.panel`.
- **Login:** h1 + lede; при маркерах восстановления — статичные callout'ы
  (`Restored` — info, `ApplyFailed` — warning); поля `username`
  (`autocomplete="username"`, `autofocus`) и `password`; подвалом — подсказка о
  `/setup`, пока bootstrap не завершён.
- **Setup:** поля `token` (`.code-line` с командой
  `docker exec amnezia-ui /opt/amnezia/bin/awg-panel bootstrap-token`),
  `username`, `password`, `confirm`; пароли не echo'ятся.
- **Error (404/500):** `.error-code` (число, `aria-hidden`), текст по статусу
  из i18n, кнопка «Вернуться к панели» на `/dashboard`; деталей 500 нет.

## 7. Прогрессивное раскрытие и no-JS контракт

**Работает без JS (нативный HTML):**

- вся навигация и выход; все формы `method="post"` и их обязательные поля;
- экспорт — обычные ссылки `GET` (`.conf`, QR-изображение, `vpn://`, ZIP):
  без JS ведут на ответ напрямую;
- все раскрытия — нативный `<details>`: создание клиента, управление строкой,
  массовое удаление, Advanced, диагностика, «Данные системы»;
- отрисовка `flash` (закрытие крестиком — JS-улучшение); тема `system` через
  `prefers-color-scheme`; страница Monitoring — серверный снимок со
  свежестью, «Сейчас», сводкой истории и таблицей; «Обновить» — обычный GET;
- воротки: danger-disclosure массового удаления (summary + кнопка),
  per-row delete с `data-confirm`, чекбокс `restart_ack`,
  `confirm=regenerate`, `confirm=restore`;
- без JS удаление доступно (кнопка отправляет форму), но интерактивного
  подтверждения нет: текст последствия задан в `data-confirm` и показывается
  `window.confirm` только при JS.

**Улучшения с JS (не единственный путь):**

- мгновенная тема без перезагрузки и закрытие flash (`panel.js`); HTMX-polling
  Dashboard; поиск/фильтр/сортировка/счётчики/indeterminate/блокировка
  bulk-кнопок, per-row delete и `window.confirm` (`clients.js`); читаемые
  ошибки экспорта,
  диалог QR, диалог `vpn://` с копированием (clipboard + `execCommand`
  фолбэк для HTTP вне secure context); диалог подтверждения HPK и подсветка
  грязного Address/MTU (`server.js`); polling и SVG-график + возраст свежести
  (`monitoring.js`).

**Правила обязательных полей:** любое поле, обязательное для серверной
мутации, присутствует в HTML **независимо от JS** — `restart_ack` (чекбокс в
форме Basic всегда), `confirm=regenerate` (чекбокс в форме HPK всегда),
`confirm=restore` (чекбокс в форме восстановления всегда), `name="action"
value="…"` (кнопки bulk-формы), обязательный `name` создания. JS не добавляет
и не убирает обязательные поля — он только окружает их UX.

**Правила `<details>`:** раскрытие — всегда нативный элемент (клавиатура и
без JS); сервер открывает его по данным (создание — при ошибке/пустом списке,
Advanced — при ошибках своих полей, управление строкой — при ошибке формы
этой строки); `summary` стилизуется под кнопку/шеврон, но остаётся
`summary`.

**Известное ограничение JS-улучшения:** без JS фильтра по статусу нет вовсе.
С JS при `RuntimeOK=false` online/offline-опции отключены и сервером
(`disabled`), и guard'ом в `clients.js`; поэтому фильтр не выдаёт неизвестные
строки за «не в сети». Колонка статуса остаётся честной («Нет опроса»).

## 8. Представление данных

- **`TrafficStats.At`** — время последнего **успешного** опроса счётчиков
  (`traffic.Rates().At`): ноль — опроса ещё не было (`state.no_data`);
  ненулевое при `CountersOK=false` — устаревший снимок (`state.stale`; время —
  в `title`, прошлые значения не выводятся). Питает time-only `HH:MM` в
  статусной полосе Dashboard (полное `HH:MM:SS` — в `title`) и `title`
  stale «Последний успешный опрос: …»; видимых stale-note и подписи
  «Данные на …» нет. В Monitoring `At` подставляется прямо в заметку:
  «Данные устарели · Последний успешный опрос: HH:MM:SS»; `GeneratedAt` —
  только свежесть текущего ответа и временем счётчиков не подменяется.
- **`ClientCounts.Online` / `ClientCounts.RuntimeOK`** — online считает свежие
  handshake через `clients.List` (не store); Dashboard показывает
  `ОНЛАЙН online / total` (напр. `1 / 3`), а полную пару total/enabled держит
  в `title` (`dash.clients_total_enabled`).
  `RuntimeOK=false` → `monitoring.no_poll` «Нет опроса», никогда не «0».
  `Active` (включённые в store) остаётся отдельным фактом; online считает
  только свежие handshake.
- **Скорости — Mbps-only, max 2 знака.** `speed` показывает `0 Mbps`,
  `<0.01 Mbps`, `1.2 Mbps`, `1240 Mbps`; nonzero <0.01 Mbps → `<0.01 Mbps`,
  никогда ложный `0`; юнитов bps/kbps/Gbps в UI нет — ни в полосе, ни в
  таблице, ни на тиках/peak/last графика.
- **Глобальное правило отображаемых quantities.** Не более **2 decimals**;
  скорости — Mbps-only по правилу выше; объёмы — **MB/GB adaptive** (`bytes`,
  max 2): `0 MB` только для нуля, `<0.01 MB` для ненулевого <0.01 MB, далее
  `1.05 MB`, `950 MB`, `5 GB`; в traffic displays нет KB/KiB/MiB (quota `B`
  для sub-KB — отдельно); проценты, порты и uptime — целые; IP, версии и
  timestamps не округляются. Редактируемые form values остаются точными:
  `quota_gb` для 1 MB — `0.001`, а не 2-знаковое ограничение. Клиентская
  колонка трафика — отдельная MB-колонка (`Трафик, МБ`/`Traffic, MB`), единица
  только в заголовке.
- **Рукопожатие 0 s** — валидный факт (`HandshakeOK=true`,
  `LastHandshake=0`), а не отсутствие данных; сортировочный сентинел `-1`
  остаётся только у неизвестного handshake.
- **Endpoint (связка P0):** `ServerState.Endpoint` — действующий публичный
  endpoint: настройка store `server.endpoint`, иначе `SERVER_ENDPOINT`
  процесса; пусто → «Не настроен» + действие. В UI он находится в «Данных
  системы» Dashboard (при заданном — со ссылкой «Изменить» на
  `/server#endpoint-field`); статусная полоса показывает interface, online,
  rates и time. `ClientRow.Endpoint` — отдельный факт: наблюдаемый адрес
  клиента, в UI — `IP клиента` (host из последнего handshake AWG) в
  «Сведениях» управления строкой. Закреплено
  `TestDashboardEndpointEffectiveValue`.
- Никаких **новых доменных фактов** не появляется: экраны только визуализируют
  то, что уже производят probe/store/тик трафика. Presentation-поля (`At`,
  `Online`, `RuntimeOK`, уточнённый `Endpoint`) переносят существующие факты в
  разметку. Маршруты и поведение бэкенда не меняются (§1).

## 9. Контракт доступности

- **Ориентиры:** `aside.app-sidebar` с `nav aria-label` («Основная
  навигация»/«Main navigation»), `main#main`; каждая страница — ровно один
  `h1` (на страницах разделов — в `.page-head`, на auth/error — в
  `.auth-head`), секции — `section`/`card` с `aria-labelledby` на свой `h2`,
  внутри — `h3` (блоки управления, полосы, события, история, клиенты).
- **Skip-link** первым в дереве → `#main` (`tabindex="-1"`); фокус
  `:focus-visible` — контур `--accent` 2px, у primary/активного сегмента —
  светлый контур с акцентным кольцом.
- **Цели касания:** минимальная hit-area — **24×24px** (WCAG 2.2 AA):
  `.btn-sm`, `.row-check`-label, `.bulk-check`, `.bulk-danger > summary`,
  `.qr-thumb`, `.row-delivery .btn` (conf/vpn), `.row-delete`,
  `.flash-close`, `.ack-row`, `.hpk-risk > summary`, `.adv-summary`, ссылка
  внутри `.server-chip`. Нативные чекбоксы остаются 13–14px и лежат внутри
  24px-label; `.row-delivery .btn` в карточном режиме — 24×24, `.row-delete` —
  28×24 (≥24). Это измеряется в Chromium (`ui-measurements.md`), а не
  предполагается по CSS.
- **Формы:** поле — управляющий элемент внутри `label.field` с видимой
  подписью (`.field-label`); чекбоксы-ворота — внутри видимой `label.ack-row`;
  ошибка поля — `aria-invalid="true"` + `aria-describedby` →
  `.field-error` с уникальным id; ошибка формы — `.form-error[role=alert]` над
  формой; `.input[aria-invalid]` получает красную границу. Basic-поля Server
  несут программно связанный `sr-only`-hint (`hint-basic-*`) в том же
  `aria-describedby`; `title` остаётся подсказкой указателя.
- **Статусы:** `.status` = точка + **текст**; точка — декоративный
  (`::before`, фон), смысл несёт текст — цвет не единственный канал; бейджи
  тоже текстовые.
- **Контраст и цветовые роли:** смысловой текст всегда `--text` (`.status`,
  бейджи, `.field-error`, `.event-sev`, текст `flash-error`, destructive-
  кнопки); семантический цвет несёт точка, граница или подтон
  (`.status-*::before`, рамки бейджей и `.danger-zone`, `color-mix`-подложки
  callout/flash), а не текст. Ссылки — `--accent-text` (в тёмной теме —
  `--accent-hover`), заливка primary-кнопки и нажатого сегмента —
  `--accent-fill`; кнопка в `.danger-zone` — контурная (прозрачный фон,
  граница `--err`, текст `--text`); отключённая кнопка имеет видимое
  состояние (`.btn:disabled` — прозрачность 0.55, `cursor: not-allowed`).
  Ошибки полей и severity-метки событий — текст + декоративная точка.
  Компактные подписи на `--bg`/`--surface-2` переведены на `--text`, чтобы
  удержать ≥4.5:1; минимальный контраст без brand-mark — 4.76 (light) и 5.41
  (dark) на 1440px. Текст квоты остаётся `--text` (16.54:1 на `--bg` в
  фикстуре), тон квоты несёт только `.quota-bar`. Палитра/hex не менялись.
- **Flash:** `role=status` (для `error` — `role=alert`), текст `error` —
  `--text`; закрытие — кнопка с `aria-label`, скрытая в `<noscript>`
  (`base.html`): без JS её действие недоступно.
- **Диалоги:** нативный `<dialog class="modal">` с `aria-labelledby` и
  `showModal`; закрытие — `form method=dialog`; при отсутствии поддержки
  `<dialog>` ссылки ведут на ответ напрямую (фолбэк §7). **HPK** — видимый
  обязательный чекбокс `confirm=regenerate` (серверная воротка) плюс JS-диалог
  подтверждения (`server.js`), чья кнопка отмечает чекбокс перед отправкой.
- **График:** контейнер `role=img` + `aria-label` с диапазоном; `svg`
  `aria-hidden`; текстовая сводка (Пик/Последнее, диапазон, «Точек: N»)
  дублирует смысл графика текстом. Суммы трафика в `.mon-strip-total` не
  `aria-hidden`, рядом — sr-only «Всего».
- **Таблицы и ростер:** Monitoring — нативная таблица `th scope="col"` +
  `.mon-table-wrap` как `role="region" tabindex="0"` с `aria-label` и видимым
  focus-контуром; ≤639px карточки сохраняют метки (`data-label`), скролла нет.
  Clients — ARIA-таблица `role="table"` (7 `columnheader`/7 `cell` на строку),
  `aria-owns` связывает раскрывающий блок управления (ребёнка строки
  `role="row"`) с ячейкой действий; доступные имена чекбокса строки, квоты,
  QR, per-row delete и summary управления содержат имя клиента. Форма
  удаления строки живёт внутри `.row-delivery` и вне массовой формы, поэтому
  формы не вкладываются.
  Стрелки ↑/↓ — `aria-hidden` рядом с `sr-only` Upload/Download; счётчик
  выбранных — `aria-live="polite"`; «Выбрать видимых» ограничен видимыми
  строками.
- **Движение:** `prefers-reduced-motion: reduce` обнуляет transition/animation.
- **Адаптивность:** подписи навигации скрываются визуально, но остаются в
  дереве доступности; широкие таблицы — прокрутка в `.table-wrap`, карточный
  режим ростера Clients ≤767px (требуется только отсутствие горизонтального
  скролла страницы) и мобильные карточки Monitoring ≤639px — без
  горизонтального скролла.

## 10. Верификация

- **Свежая автоматическая проверка:** independent tester сообщил PASS для
  `go test -race -count=1 ./...`, `go vet ./...`, `go build ./...`,
  `node --check` и `node --test` на corrected dirty worktree. Ключевые Go
  проверки презентации:
  - `internal/web/web_test.go` — утверждения по разметке: `TestShellStructure`
    (состав оболочки, порядок навигации, ровно один `aria-current`,
    minimal-shell), `TestSharedStateVocabulary` (ключи `state.*` в обоих
    каталогах + точки `.status-*` в CSS), `TestDashboardTrafficTruthfulness`
    (fresh/stale/never-polled/clients-no-poll без ложных нулей),
    `TestDashboardDirectionFrame`, `TestDashboardEventsNotDuplicated`,
    `TestDashboardStatusStripCompact` (только interface/online/rates/time),
    `TestDashboardStatusStripNotFactBand` (compact strip вместо band),
    `TestDashboardMetricsStructure` (вариант A: strip → header с диском →
    три карточки CPU/RAM/Network → события; dense 50 + coarse 25 на серию,
    RU/EN, fragment, отсутствие новых tab stops),
    `TestDashboardMetricsStates` (измеренный ноль ≠ missing, unavailable
    CPU/RAM/Disk, network stale/unpolled/baseline, no history),
    `TestCoarseBuckets` (попарное усреднение: available+available,
    available+missing, missing+missing, нечётный хвост),
    `TestDashboardHistoryTitlesHonest` (per-card sample count and LastAt,
    network stored-samples key, no total snapshot count, no raw
    `5m0s`/nominal window claim, RU/EN),
    `TestDashboardMetricsLongValuesRemainInRenderedText`,
    `TestPanelCSSDashboardMetrics` (3/2/1 колонки, 28px chart, 3px base /
    6px cap / 2px gap, container-query coarse <248px, 1px zero bar,
    40×6 disk meter, ≥12px, перенос без ellipsis),
    `TestHumanSpeedMbpsOnly` / `TestMonitoringSpeedFormattingMbps`
    (Mbps-only max-2 и `<0.01 Mbps`), `TestClientMB` (unitless MB-ячейки),
    `TestClientsPeerMissingShortLabels` (короткий `нет peer`/`no peer`),
    `TestClientsTrafficDisclosure` (1 TB → визуально раскрываемые полные
    значения, компактная строка не расширяет ячейку),
    `TestClientsQuotaTone` (тон полосы normal/warn/err, флага нет, sr-only
    причина), `TestQuotaPairDisplay` (adaptive unit/step-down/no false zero),
    `TestDisplayQuantitiesMaxTwoDecimals` (max-2), `TestSettingsCompactLayout`
    (flat sections/columns/order), `TestServerReadinessStates`
    (в т.ч. запрет «down» при no-poll),
    `TestServerHPKSeparateSection` (порядок секций),
    `TestServerBasicHintsAccessible` (aria-describedby у Basic-полей),
    `TestClientsMutationFormsArePost` / `TestServerMutationFormsArePost`
    (все мутации — POST), `TestClientsPageStates` (per-row delete-форма вне
    bulk, без опасной зоны управления), `TestClientsRosterAccessibility`
    (role=table/rows/cells, aria-owns, имена), `TestZeroSecondHandshake`
    (0 s ≠ отсутствие), `TestMonitoringJSStaleWordingTruthful`
    (не подставлять `generated_at` как время счётчиков),
    `TestMonitoringTotalsExposed`, `TestPaletteHexes` (точные hex +
    `prefers-color-scheme`), `TestPanelCSSResponsiveNavAndCards`,
    `TestPanelCSSClientsRoster` (24px targets, ≤767px cards, компактная строка
    от 768px, contrast),
    `TestPanelCSSServerSettings` (структура CSS), `TestPanelCSSFramedTextFormat`
    (единый формат рамки вокруг текста + измеренное отступление чипа, §4.1),
    `TestMonitoringJSNoInnerHTML`
    / `TestClientsJSNoInnerHTML` (без `innerHTML`), `TestAccessibilityFixes`
    (live-region свежести, table region, HPK-гейт), `TestTemplateKeysExist`
    (только литеральные `{{t}}`-ключи, паритет каталогов);
  - `internal/i18n/i18n_test.go` — `TestKeyParity` (ключи RU ↔ EN),
    fallback и нормализация языка;
  - `internal/panel` — факты данных и HTTP: `dashboard_facts_test.go`
    (действующий endpoint, enabled ≠ online, `Traffic.At`), тесты маршрутов,
    303/flash, ошибок форм.
- **JavaScript:** production-код остаётся vanilla JS без framework. Отдельный
  Node regression harness `tests/clients-regression.test.cjs` исполняет
  реальный `clients.js` в минимальном DOM mock и проверяет сортировку, фильтр,
  выбор и разметку/options/localization; это не браузер и не live E2E.
- **Исторические браузерные проверки:** результаты более раннего состояния,
  включая Dashboard polling/error recovery, Server missing-endpoint, EN
  render/layout и a11y-reviewer observations, описаны в
  [`ui-measurements.md`](ui-measurements.md) с их историческими SHA и
  ограничениями. Они не являются независимой проверкой текущего candidate.
  Текущие RU synthetic-fixture screenshots охватывают пять экранов ×
  1440/1024/390; локально проверены нулевой page overflow, изображения, ответы
  Monitoring fragment и синтетический PNG QR response для отображения Clients
  thumbnails. Это implementation-local визуальная проверка, не live AWG/E2E,
  production authentication или QR scan, и не полная WCAG/screen-reader оценка.
  EN screenshots, другие браузеры и фактический zoom не проверены.
- **Пределы автоматических тестов:** Go/Node tests и browser fixture не
  доказывают живой polling на production, работу с реальными AWG данными,
  физическое touch-поведение или полное соответствие WCAG.
- **Чего Go/Node-тесты не доказывают:** фактический рендер на брейкпоинтах,
  поведение JS в настоящем браузере (polling, диалоги, график, буфер обмена), реальный
  клавиатурный/focus-опыт и работу со скринридером, визуальную иерархию и
  контраст — это закрывается только браузерной проверкой (и независимой
  проверкой, если она назначена).

## 11. Границы изменений и владение

- **Маршруты Monitoring:** read-only `GET /monitoring/fragment` обслуживает UI
  polling отдельно от сохранённого read-only JSON `GET /monitoring/data`;
  обе точки защищены auth так же, как `/monitoring`. JSON-маршрут и его
  существующий формат/потребители сохраняются. Новые маршруты и HTTP-поля вне
  этих контрактов не добавляются. Зависимости не добавляются (JS — vanilla,
  HTMX vendored; CSS — собственный), как и палитра/шрифты/темы; i18n-паритет
  сохраняется (ключи — в ОБОИХ каталогах, только литеральные `{{t}}`).
- Документы — отдельная зона от кода: правка только `docs/*` не должна
  сопровождаться изменением шаблонов/CSS/JS/тестов, и наоборот.
- UI-пакеты обязаны сохранять функциональные контракты
  `templates-contract.md` (маршруты, имена полей, echo ошибок, flash,
  auth/сессии, экспорт): настоящий документ описывает, **как** это выводится,
  но не меняет, **что** выводится и обрабатывается.
- README — витрина: утверждения должны соответствовать candidate и фактическим
  captures. Обновление документации может менять README и `docs/assets`, не
  меняя функциональный контракт приложения.
