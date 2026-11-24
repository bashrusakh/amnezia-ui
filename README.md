# AmneziaWG web-панель

Производный Docker-образ на базе официального Amnezia upstream:
`dumb-init → адаптированный start.sh → официальная инициализация AWG + firewall → Go-приложение (foreground)`.

**Статус:** Этап 1 (аудит и прототип) + Этап 2 (базовая панель и авторизация: bootstrap-настройка, login/logout, сессии SCS, rate limiting, cross-origin protection, постоянное хранилище bbolt) + Этап 3 (клиенты: список с поиском/фильтром/сортировкой, создание, метаданные, включение/отключение, удаление с подтверждением, массовые действия, экспорт QR / `.conf` / `vpn://` / ZIP) + Этап 4 (настройки сервера: раздел Server — basic и Advanced-параметры, DNS/endpoint как настройки панели, пред-валидация до применения, регенерация HeaderProtectionKey, применение с откатом при сбое).

Решения и отклонения от upstream: **[docs/integration-decisions.md](docs/integration-decisions.md)**.
Контракт шаблонов/presentation-слоя: **[docs/templates-contract.md](docs/templates-contract.md)**.

## Сборка

```bash
docker build -t amnezia-ui:latest .
```

- база: `amneziavpn/amneziawg-go:latest@sha256:e6ac67745f024e3e41a4897b8e72f090cd15c375e42c7e3e6f9c981e057edafd`
- builder: `golang:1.26.0-alpine` (Go 1.26.0, ТЗ §2.1)

## Запуск

```bash
# контейнер: официальные caps/sysctl/UDP-порт/restart + volume состояния + HTTP-порт панели
./scripts/run-container.sh

# первичная инициализация (нужна ТОЛЬКО пока awg0.conf ещё нет):
# официальный configure_container.sh с replaceVars-подстановкой → chmod 600 → docker restart
./scripts/init-container.sh
```

В контейнере панель слушает `:8080` (`ENV PANEL_ADDR=:8080` в Dockerfile): публикация
`docker -p` ходит через docker-proxy на eth0, loopback-дефолт вне контейнера не работает.
Вне контейнера дефолт — `127.0.0.1:8080`.

### Переменные окружения

| Переменная | Дефолт | Назначение |
|---|---|---|
| `PANEL_ADDR` | `127.0.0.1:8080` (`:8080` в контейнере) | слушатель HTTP |
| `DATA_DIR` | `/opt/amnezia/awg/panel` | каталог данных панели (0700) |
| `TRUSTED_PROXY_CIDRS` | — | прокси, которым верить в `X-Forwarded-For` (справа-налево, первый недоверенный = клиент) |
| `TRUSTED_ORIGINS` | — | доверенные `Origin` для `net/http.CrossOriginProtection` (`scheme://host[:port]`, можно без схемы → регистрируются http+https) |
| `SECURE_COOKIE` | `auto` | `auto` — Secure при TLS; `X-Forwarded-Proto: https` учитывается **только** от адреса из `TRUSTED_PROXY_CIDRS`; `true`/`false` — принудительно |
| `SESSION_IDLE` | `30m` | простой сессии (SCS, in-memory) |
| `SESSION_LIFETIME` | `12h` | абсолютный срок сессии |
| `SERVER_ENDPOINT` | — | публичный адрес **VPN-сервера** `host[:port]` — начальное значение настройки панели `endpoint` (сама настройка правится в разделе Server); пока действующее значение пусто, экспорт клиентов отвечает 409 |

Также: `PANEL_HTTP_PORT` (default `127.0.0.1:8080`), `AWG_SERVER_PORT` (default `55424`),
`STATE_VOLUME` (default `amnezia-ui-state`) — переменные `run-container.sh`.

## Первичная настройка и вход

При первом старте выпускается одноразовый bootstrap-токен `awgb_<base64url>`:
в store хранится только SHA-256, файл `/opt/amnezia/awg/bootstrap.token` — права 0600.
**Сам токен в логи не попадает** — в `docker logs` только указатель:

```bash
docker logs amnezia-ui 2>&1 | grep bootstrap
# …первичная настройка; токен: docker exec <container> cat /opt/amnezia/awg/bootstrap.token …

# канал 1: файл в контейнере
docker exec amnezia-ui cat /opt/amnezia/awg/bootstrap.token

# канал 2: CLI-сабкоманда (печатает токен; store не открывает — работает и при живом процессе)
docker exec amnezia-ui /opt/amnezia/bin/awg-panel bootstrap-token
```

Сценарий настройки (curl; в браузере — редирект `/setup`):

```bash
TOKEN=$(docker exec amnezia-ui /opt/amnezia/bin/awg-panel bootstrap-token)

# первичная настройка: 303 → /dashboard (сессия создаётся), файл токена удаляется
curl -si -X POST http://127.0.0.1:8080/setup \
  -d "token=$TOKEN" -d username=admin01 \
  -d 'password=CorrectHorseBattery9' -d 'confirm=CorrectHorseBattery9' | head -3
# после настройки /setup → 404, повтор/гонка POST /setup → 409

# вход: 303 → / (сессия ротируется)
curl -si -c jar -X POST http://127.0.0.1:8080/login \
  -d username=admin01 -d 'password=CorrectHorseBattery9' | head -3

# разделы панели (нужна сессия из jar)
for p in dashboard clients server monitoring settings; do
  curl -s -b jar -o /dev/null -w "$p %{http_code}\n" "http://127.0.0.1:8080/$p"
done

# выход: сессия инвалидируется
curl -si -b jar -X POST http://127.0.0.1:8080/logout | head -3

# rate limiting: 5/мин на (clientIP‖username) + 20/мин на IP → 429 + Retry-After
for i in 1 2 3 4 5 6; do
  curl -s -o /dev/null -w "$i %{http_code}\n" -X POST http://127.0.0.1:8080/login \
    -d username=admin01 -d 'password=WrongPassword12345'
done
```

Смена пароля — форма в разделе Settings (`POST /settings/password`): verify текущего
пароля + ротация своей сессии. Пароли — Argon2id (`m=64MiB,t=3,p=4`, PHC-строка),
проверка `subtle.ConstantTimeCompare`; неизвестный логин проходит dummy-hash verify
(ответ неотличим от неверного пароля).

## Управление клиентами (Этап 3)

Раздел **Клиенты** (`/clients`, за авторизацией) — таблица клиентов и полный
жизненный цикл: создание (имя + заметки), переименование/метаданные,
включение/отключение (реальный `[Peer]` в `awg0.conf` + `awg syncconf`),
удаление с явным подтверждением (необратимо), массовые
включение/отключение/удаление через чекбоксы строк.

- **Список (ТЗ §4.2):** имя, VPN IP, статус, дата создания, последний handshake,
  endpoint, RX/TX; поиск, сортировка по клику на заголовок, фильтр по статусу.
  `Online` определяется по свежести handshake (порог — store-ключ
  `clients.online_threshold_seconds`, по умолчанию 180 с); если опрос `awg show`
  недоступен, runtime-столбцы честно показывают `—`.
- **RX/TX** подписаны с точки зрения интерфейса `awg0` (получено/отправлено
  интерфейсом) и не перекраиваются в «скачано/отправлено» клиента.
- **Ограничения скорости и лимит трафика** — живые колонки Этапа 5: значения
  приходят из store (лимиты скорости и квота), `—` — честное «нет данных»
  (фейковых значений панель не показывает).
- **Peer, добавленный в интерфейс вручную мимо конфига панели, не сохраняется:**
  следующая мутация панели применяет `awg0.conf` как источник истины
  (официальная семантика `awg syncconf`) и убирает его из интерфейса; резерв
  его адреса в аллокаторе действует до тех пор.

### Экспорт конфигураций (ТЗ §4.3, §15.5)

Четыре действия наравне, у каждого клиента в строке (ZIP — на уровне страницы):

| Действие | Куда ведёт | Что делать |
|---|---|---|
| QR-код | `GET /clients/{id}/qr` | клик по миниатюре — крупный просмотр; сканируется телефоном (payload — **текст `.conf`**, а не `vpn://`) |
| Скачать `.conf` | `GET /clients/{id}/conf` | файл `amnezia_for_awg.conf` — «AmneziaWG native format» |
| Ссылка `vpn://` | `GET /clients/{id}/vpn` | ссылка копируется в буфер и **показывается строкой** для ручной вставки в поле импорта Amnezia Client (несёт метаданные AWG 3.x) |
| ZIP всех клиентов | `GET /clients/zip` | архив `amnezia-clients.zip` |

Ошибки экспорта показываются человекочитаемо: без заданного endpoint (настройка
панели либо `SERVER_ENDPOINT`) или без `awg0.conf` сервер отвечает **409** с
переводом, панель выводит это сообщение на странице (plain text остаётся при
открытии ссылки напрямую).

### `SERVER_ENDPOINT` — какой адрес указывать

Экспорт вшивает в конфиги адрес **VPN-сервера**: домен или IP, под которым
доступен UDP-порт `awg0` (`AWG_SERVER_PORT`, default `55424`) снаружи.
**Это не адрес панели** (HTTP `:8080`) и не внутренний адрес контейнера —
панель и VPN-слушатель могут быть на разных хостах/портах, угадывать адрес
нельзя, поэтому без указанного значения (переменная окружения или настройка
панели) экспорт отвечает 409.

**Где задаётся:** `endpoint` и `dns` — настройки панели (раздел **Server**,
`POST /server/basic`); `SERVER_ENDPOINT` даёт только начальное значение
настройки `endpoint` при отсутствии сохранённого ключа. Действующее значение
берётся из панели, `awg0.conf` их не содержит — они влияют только на экспорт
клиентских конфигов (docs/templates-contract.md §12.6).

```bash
# формат: host | host:port (схема и путь недопустимы — это сетевой адрес, не URL)
docker run ... -e SERVER_ENDPOINT=vpn.example.org        # публичный домен
docker run ... -e SERVER_ENDPOINT=185.100.87.10          # или публичный IP
docker run ... -e SERVER_ENDPOINT=vpn.example.org:55424  # port override: за DNAT наружу другой порт
```

`host:port` переопределяет порт (сценарий DNAT: наружу проброшен не тот порт,
что в `awg0.conf`); без порта в конфиги уходит `ListenPort` серверного
конфигурации. Переменная задаётся через `-e` при `docker run`: `scripts/run-container.sh`
её сейчас не пробрасывает — добавьте флаг в запуск или в скрипт.

> ⚠️ **AllowedIPs клиента не должен пересекаться с его LAN-подсетью** (в
> выданном `.conf` это `0.0.0.0/0` — сузьте до нужных подсетей): при
> пересечении `ip route add` у клиента падает и `awg-quick` удаляет интерфейс —
> правьте AllowedIPs на клиенте перед подключением.

## Управление настройками сервера (Этап 4)

Раздел **Server** (`/server`, за авторизацией): формы основных параметров,
Advanced AWG 3.x и регенерации HeaderProtectionKey, read-only просмотр
`[Interface]` (секреты замаскированы) и версия AWG.

- **До применения** значения проверяются на объединённом состоянии «конфиг +
  store + значения формы»; при отказе показывается ошибка у поля, файл,
  интерфейс и store не меняются.
- **Классы применения:** `ListenPort` и Advanced-параметры — живьём через
  `awg syncconf`; `Address`/`MTU` — только пересозданием интерфейса с явным
  чекбоксом подтверждения; `dns`/`endpoint` — настройки панели, влияют на
  будущий экспорт клиентских конфигов.
- Сбой любого шага (запись `awg0.conf` → применение → commit store) откатывает
  файл и компенсирует runtime; батч настроек пишется одной транзакцией.
- **Регенерация HPK** требует подтверждения и `S1–S4 ≥ 12` в конфиге (проверка
  до генерации ключа); после неё все ранее выданные клиентские `.conf`, QR и
  `vpn://`-ссылки устаревают — клиенты перевыпускают конфиги.

## Лимиты, квота и мониторинг (Этап 5)

- **Лимиты скорости (ТЗ §6.1):** независимые `down`/`up` Мбит/с на клиента —
  цепочка `tc` (класс HTB + ingress-redirect через IFB): сверка/восстановление
  на каждом тике, изменение лимита не пересоздаёт клиента.
- **Квота трафика (ТЗ §6.2):** лимит в GB (10^9) с периодом
  `daily`/`monthly`/`none`; ротация периода — собственная временная логика
  внутри транзакции тика; 80 % — не более одного предупреждения за период
  (0 при прыжке через лимит одним тиком); при
  исчерпании автоотключение (условие — состояние: тик повторяет отключение,
  пока оно не пройдёт), возврат — только вручную: кнопка восстановления или
  обычное включение клиента (гистерезис `restored` подавляет повторное
  автоотключение до конца периода).
- **Мониторинг и история (ТЗ §10):** текущие скорости, суммарный RX/TX,
  история метрик тика с retention; при недоступном опросе runtime-столбцы
  честно показывают `—`.
- **Настройки:** retention очистки журнала/метрик и порог «online»
  (свежесть handshake) — в разделах настроек панели.

## Backup и restore (Этап 6)

- **Формат архива:** ZIP `amnezia-backup-<UTC>.zip` (format_version 1):
  `manifest.json` (версия формата и схемы, список компонентов),
  `store/snapshot.json` (горячий снапшот store: админ, клиенты, IP-аллокация,
  квоты/лимиты/счётчики, журнал событий, настройки), `awg0.conf` и файлы
  ключей сервера (`*.key`). Bootstrap-токен и история метрик в архив НЕ
  входят.
- **Создание:** раздел «Настройки» → `GET /settings/backup` (нужен вход;
  композиция и содержимое архива в логи не пишутся).
- **Восстановление:** «Настройки» → файл архива + подтверждение
  (`POST /settings/restore`, multipart `file` + `confirm=restore`): полная
  валидация без мутаций → точная замена данных и файлов → ВСЕ сессии
  погашены (вход заново) → применение `awg0.conf` штатным протоколом
  (`awg-quick` down/up), восстановление tc-цепочки и сверка peer.
- **Новый экземпляр:** на чистом контейнере выполните первичную настройку
  панели и загрузите архив — клиенты, настройки, серверные ключи и `awg0.conf`
  приходят из него, состояние воспроизводится без ручного переноса файлов.
- **Чувствительность:** архив содержит приватные ключи сервера и клиентов и
  PSK — храните его как секрет (права 0600, без публикации); сообщения об
  ошибках архива общие, без состава и содержимого (ТЗ §13).

## Persistence

Что переживает пересоздание контейнера (volume `/opt/amnezia/awg`):

- store панели (`panel/panel.db`) — клиенты, настройки, квоты/лимиты, журнал;
- `awg0.conf` и файлы ключей сервера (`*.key`).

Что НЕ переживает:

- HTTP-сессии панели (хранятся в памяти процесса) — после пересоздания нужен
  вход заново;
- `tc`-правила и сам интерфейс awg0 — восстанавливаются АВТОМАТИЧЕСКИ при
  старте (`awg-quick` → интерфейс, `RestoreAfterRestart`/тик `ReconcileTC` →
  цепочка лимитов).

## Проверка

```bash
# статус awg-интерфейса (доступен всегда, без авторизации; поведение Этапа 1)
curl -s http://127.0.0.1:8080/status
# → {"present":true,"listen_port":"55424","peers":0}

# цепочка старта: dumb-init → start.sh → awg-quick → amneziawg-go (userspace fallback)
docker logs amnezia-ui

# интерфейс и правила (официальные 8 правил iptables: 6 filter + 2 nat)
docker exec amnezia-ui bash -c 'ip -o link show awg0; iptables -S; iptables -t nat -S'

# graceful shutdown по SIGTERM: лог "graceful shutdown complete", ExitCode=0
docker stop amnezia-ui
docker inspect amnezia-ui --format 'ExitCode={{.State.ExitCode}}'
docker start amnezia-ui

# персистентность volume: ключи/awg0.conf не пересоздаются
sha256sum() { docker exec amnezia-ui sha256sum "/opt/amnezia/awg/$1" | cut -d' ' -f1; }
sha256sum wireguard_server_private_key.key; sha256sum awg0.conf   # до/после рестарта — совпадают

# права (отклонение от upstream 644 — docs/integration-decisions.md §2 №9)
docker exec amnezia-ui sh -c 'ls -l /opt/amnezia/awg/awg0.conf /opt/amnezia/awg/*.key \
  /opt/amnezia/awg/panel/panel.db; ls -ld /opt/amnezia/awg /opt/amnezia/awg/panel'
# → файлы -rw------- (0600), каталоги drwx------ (0700)
```

## Тесты

```bash
go test -race ./...   # + go vet ./... && gofmt -l .
```

Покрывают: жизненный цикл bootstrap (генерация/CLI-файл/setup/инвалидация/404/409-гонка),
ротацию и инвалидацию сессий, 429 с Retry-After, флаги cookie, инвариант
GET/HEAD/OPTIONS «store не изменился», cross-origin denial, отсутствие секретов в логах,
dummy-hash путь, валидацию форм, разрешение client IP, права файлов.

## Применение тестового peer (официальный механизм `awg syncconf`)

```bash
# ADD
docker exec -i amnezia-ui bash -s <<'EOF'
set -e
PRIV=$(awg genkey); PUB=$(echo "$PRIV" | awg pubkey); PSK=$(awg genpsk)
cat >> /opt/amnezia/awg/awg0.conf <<PEER

[Peer]
PublicKey = $PUB
PresharedKey = $PSK
AllowedIPs = 10.8.1.99/32
PEER
awg syncconf awg0 <(awg-quick strip /opt/amnezia/awg/awg0.conf)
awg show awg0 peers            # → 1
EOF

# REMOVE (удалить добавленный блок [Peer] из awg0.conf, затем)
docker exec -i amnezia-ui bash -c \
  'awg syncconf awg0 <(awg-quick strip /opt/amnezia/awg/awg0.conf); awg show awg0 peers'   # → 0
```

## Проверка отсутствия секретов в логах

```bash
TOKEN=$(docker exec amnezia-ui /opt/amnezia/bin/awg-panel bootstrap-token)
docker logs amnezia-ui 2>&1 | grep -E "$TOKEN|argon2id\\\$|PrivateKey|CorrectHorseBattery9"   # → пусто
```

## Структура

```
Dockerfile                     # upstream-блок (помечен # UPSTREAM) + multi-stage Go (# PROJECT)
cmd/panel/main.go              # склейка: config → slog → store → web → routes → graceful shutdown
                               # + сабкоманда bootstrap-token (CLI-канал токена)
internal/awg/                  # проба интерфейса (ip/awg) и версия AWG — без ключей в ответе/логах
internal/auth/                 # argon2id-wrapper: PHC-строка, constant-time verify, dummy-hash
internal/config/               # env-конфигурация (PANEL_ADDR, доверенные прокси/origin, Secure, сессии)
internal/i18n/                 # каталоги RU/EN
internal/panel/                # HTTP-слой 2.3: маршруты, middleware-цепочка, сессии SCS,
                               # rate limit (httprate), CrossOriginProtection, bootstrap/login,
                               # валидация, права файлов
internal/store/                # bbolt: admin/bootstrap/clients/… атомарные транзакции
internal/tc/                   # tc-цепочка лимитов (qdisc/классы/filters + IFB): применение и проба
internal/traffic/              # квота с периодами, тик учёта, автоотключение/восстановление, мониторинг
internal/web/                  # шаблоны, рендер страниц/фрагментов, статика (контракт 2.2)
deploy/awg-defaults.env        # значения replaceVars-подстановки (protocolConstants.h)
scripts/replace-vars.sh        # эквивалент SshSession::replaceVars
scripts/run-container.sh       # адаптация официального run_container.sh
scripts/init-container.sh      # первичный вызов официального configure_container.sh (+ chmod 600)
upstream/awg/start.sh          # upstream дословно, 1 строка: tail → exec awg-panel
upstream/awg/configure_container.sh  # без изменений (байт-в-байт)
upstream/awg/template.conf     # без изменений (байт-в-байт)
docs/integration-decisions.md  # таблица решений и отклонений
docs/templates-contract.md     # binding-контракт presentation-слоя
```
