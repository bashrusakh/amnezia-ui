# Решения по интеграции с официальным AmneziaWG runtime (Этап 1)

**Дата:** 23.11.2026 · **Статус:** подтверждено локальной проверкой прототипа

**Источник upstream:** `amnezia-vpn/amnezia-client`, ветка `dev`,
SHA `4f0fa34449439428619aeb89d6d8622671dffbbb`, справочный клон
`/tmp/opencode/amnezia-client-ref`. Все ссылки `file:line` — на этот SHA.

**Образы:**

| Образ | Идентификатор |
|---|---|
| База (upstream) | `amneziavpn/amneziawg-go:latest@sha256:e6ac67745f024e3e41a4897b8e72f090cd15c375e42c7e3e6f9c981e057edafd` (создан 2026-11-16) |
| Builder | `golang:1.26.0-alpine` (go1.26.0, ТЗ §2.1) |
| Результат сборки | `amnezia-ui:latest` = `sha256:1383ff0522d6dde43aaef9d14a15b5990762ec0b943a433cdaa39a78e56a5495` |

## 1. Таблица решений

Решения по терминологии ТЗ §3.3: **использовать без изменений** / **адаптировать** / **заменить функциональностью панели**.

| Компонент | Решение | Обоснование (upstream) | Как реализовано в прототипе |
|---|---|---|---|
| `Dockerfile` | **Адаптировать** (upstream-блок дословно + multi-stage) | `server_scripts/awg/Dockerfile:1–46`: база `amneziavpn/amneziawg-go:latest` (стр. 1), `apk add bash curl dumb-init` (стр. 6), блок sysctl/limits (стр. 13–43), `ENTRYPOINT ["dumb-init","/opt/amnezia/start.sh"]` (стр. 45), `CMD [""]` (стр. 46) — воспроизведены построчно и помечены `# UPSTREAM:`; строка 1 дополнена только обязательной фиксацией digest (ТЗ §3.1). Строки 10–11 (стаб `tail -f /dev/null`) сохранены дословно, путь `/opt/amnezia/start.sh` ниже перезаписан адаптированным скриптом. Добавлен builder-стейдж `golang:1.26.0-alpine` и копирование бинаря (`# PROJECT:`) | корневой `Dockerfile` |
| `configure_container.sh` | **Использовать без изменений**, вызывать с текстовой подстановкой переменных | Файл не правится (стр. 1–45). Официальный вызов: `replaceVars(...)` → `bash` внутри контейнера (`installController.cpp:706–709`); сама подстановка — литеральная (`sshSession.cpp:231–238`) | файл лежит в репо `upstream/awg/` байт-в-байт (`diff` + sha256 `2da679ca…` совпадает с upstream и с копией в образе `/opt/amnezia/upstream/`); вызов — `scripts/init-container.sh`: подстановка `scripts/replace-vars.sh` (эквивалент `replaceVars`) → `docker exec -i … bash` → `docker restart` |
| `start.sh` | **Адаптировать**: официальная инициализация дословно, `tail -f /dev/null` → Go-приложение | Официальная инициализация: `awg-quick down` (стр. 9), `awg-quick up` при наличии конфига (стр. 12), 8 правил iptables (стр. 15–17, 20–21, 23, 25–26), финальный `tail -f /dev/null` (стр. 28). `diff` с upstream = ровно 1 строка (`28c28`) | `upstream/awg/start.sh`: заменено только `tail -f /dev/null` → `exec /opt/amnezia/bin/awg-panel` (foreground, без фоновых демонов, exit code пробрасывается напрямую dumb-init). Литеральная подстановка `$AWG_SUBNET_IP/$WIREGUARD_SUBNET_CIDR` → `10.8.1.0/24` выполняется **при сборке образа** тем же `replace-vars` (официально клиент делает это при загрузке скрипта в контейнер — см. §2, отклонение №5) |
| `run_container.sh` | **Адаптировать** (список отклонений — §2) | `run_container.sh:2–14`: сохранены `--restart always` (стр. 4), `--privileged` (стр. 5), `--cap-add=NET_ADMIN` (стр. 6), `--cap-add=SYS_MODULE` (стр. 7), `-p …/udp` (стр. 8), `-v /lib/modules:/lib/modules` (стр. 9), `--sysctl="net.ipv4.conf.all.src_valid_mark=1"` (стр. 10); `--log-driver none` (стр. 3) и безусловный `docker network connect amnezia-dns-net` (стр. 14) — см. отклонения | `scripts/run-container.sh` |
| `template.conf` | **Использовать без изменений** | `template.conf:1–36` — клиентский шаблон для экспорта `.conf`/`vpn://` (ТЗ §4.3) | `upstream/awg/template.conf` байт-в-байт (sha256 `115b3b4e…` = upstream), копия в образе `/opt/amnezia/upstream/template.conf`; в прототипе не используется, будет нужен на Этапе 3 |
| Механизм применения peer: `awg syncconf awg0 <(awg-quick strip …)` | **Использовать без изменений** | Добавление peer: `[Peer]`-секция дописывается в `awg0.conf` → syncconf (`wireguardConfigurator.cpp:183–204`, команда — стр. 199–200); удаление: правка конфига → та же команда (`usersController.cpp:654–667`, для `Awg2`: `awg`/`awg0`, стр. 655–656) | подтверждено проверкой: тестовый peer добавлен (peers 0→1, `awg show awg0 allowed-ips` показал `10.8.1.99/32`), удалён (peers 1→0), конфиг возвращён байт-в-байт к исходному (sha256 до = после); `/status` отразил изменение без перезапуска |
| Мониторинг: `awg show` | **Использовать без изменений** | `awg show all` официально (`usersController.cpp:102–124`), трафик через `awg show <iface> transfer` (парсинг «received/sent» — `usersController.cpp:169–177`; ТЗ §6.3) | `/status` читает `awg show awg0 listen-port` и `awg show awg0 peers` (только количество, без ключей); `awg show transfer` использован на Этапе 5, семантика измерена: rx = Upload клиента, tx = Download клиента (§16.4 закрыта) |
| disable/enable peer | **Заменить функциональностью панели** (механика применения — официальная) | В upstream per-peer disable/enable **отсутствует**: есть только revoke (`usersController.h:47`, реализация `revokeWireGuard` — `usersController.cpp:597–670`). `setDockerContainerEnabledState` (`installController.cpp:1991–2019`) — старт/стоп **всего контейнера**, не peer | на Этапе 3: отключение = правка `awg0.conf` (удаление/возврат `[Peer]`-секции либо `AllowedIPs`) + тот же `awg syncconf`; в прототипе не реализуется |
| `clientsTable` | **Не использовать как хранилище** (ТЗ §3.4) | Это JSON-файл, который пишет только официальный клиент по пути `/opt/amnezia/awg/clientsTable` (`usersController.cpp:353`, `489`, `642–652`); назначение и полнота не подтверждены как источник истины | панель хранит метаданные клиентов сама (Этап 2/8); файл в прототипе не создаётся и не читается |
| MTU | **В прототипе не задавать**; решение за Этапом 4 (ТЗ §5) | Серверные `configure_container.sh`/`template.conf` MTU **не содержат**; константа `defaultMtu = 1376` (десктоп) / `1280` (моб.) — `protocolConstants.h:280–284` — применяется к клиентским конфигам, не к серверу | наблюдение проверки: без явного MTU `awg-quick` поднял интерфейс с **MTU 1420** (`ip link set mtu 1420 up dev awg0` в логе старта). Значение зафиксировано; осознанное задание MTU сервером — на Этапе 4 |
| Постоянное хранилище (volume) | **Добавить** (отклонение, см. §2 №3) | У официального `awg/run_container.sh` volume **нет** — состояние живёт в слое контейнера и теряется при `docker rm`. Прецедент volume у официальных же скриптов есть: `xray/run_container.sh:9` (`-v $CONTAINER_NAME-data:/opt/amnezia/xray`), `mtproxy/run_container.sh:6`, `telemt/run_container.sh:7`, `tproxy/run_container.sh:7`; миграция/проверка volume у клиента — `installController.cpp:786–790` | `-v amnezia-ui-state:/opt/amnezia/awg` — только каталог состояния AWG (ключи, `awg0.conf`, PSK); **не** затеняет `/opt/amnezia/start.sh`, на который смотрит ENTRYPOINT. Персистентность подтверждена: sha256 ключей/конфига совпадали после `docker stop`/`docker start` |
| `setup_host_firewall.sh` | **Не переносить в образ** (host-side обвязка; не требуется для прототипа) | `server_scripts/setup_host_firewall.sh` — выполняется на **хосте** официальным клиентом по SSH (`installController.cpp:1271`): `ip_forward`, правила DOCKER-USER/CVE-mitigation, sysctl-тюнинг хоста | в контейнер не копируется; для реального развёртывания — отдельная задача хоста (Этап 6/deploy), вне потолка Этапа 1 |
| lifecycle: `dumb-init` → `start.sh` | **Использовать без изменений** | `Dockerfile:45` официальный ENTRYPOINT; аудит: dumb-init **v1.2.5** в образе (проверено `dumb-init --version`) | подтверждено: PID 1 = `dumb-init /opt/amnezia/start.sh`, его прямой потомок = `awg-panel`; `docker stop` → SIGTERM → `graceful shutdown complete result=ok` → `ExitCode=0`; SIGINT (`docker kill --signal=INT`) — так же, `ExitCode=0` |
| Подстановка параметров (`replaceVars`) | **Адаптировать** (механизм эквивалентный) | `sshSession.cpp:231–238` — литеральная замена `$KEY` только для ключей из списков vars | `scripts/replace-vars.sh`: нерегулярная замена `$KEY` по файлу значений; ключи, которых нет в файле (например, внутренние `$WIREGUARD_SERVER_PRIVATE_KEY` скрипта), не трогаются — как у официального клиента |
| `HeaderProtectionKey` | **Адаптировать** (генерация эквивалентна) | Официально: `awgInstaller.cpp:56` — `WireguardConfigurator::genClientKeys().clientPrivKey` (X25519, `wireguardConfigurator.cpp:60–77`), далее подставляется в `configure_container.sh:28` | первичная инициализация генерирует ключ штатным `awg genkey` (тот же X25519-формат) и подставляет в `configure_container.sh`; ключ не логируется; в `awg0.conf` присутствует (проверено) |

## 2. Явные отклонения от официального поведения

Обязательные по заданию (1–4) и фактически внесённые дополнительно (5–10):

1. **Замена foreground-процесса.** Официальный контейнер держится на `tail -f /dev/null` (`start.sh:28`); у нас та же строка заменена на `exec /opt/amnezia/bin/awg-panel` — Go-приложение как единственный foreground-процесс под dumb-init, с обработкой SIGTERM/SIGINT и graceful shutdown. Вся официальная инициализация выше этой строки — дословно.
2. **Отказ от `--log-driver none`** (`run_container.sh:3`). Причина: bootstrap token и диагностика должны быть видны в `docker logs` (ТЗ §7.1). Официальный клиент так не делает, потому что не печатает секретов в логи контейнера.
3. **Добавление persistent volume** на `/opt/amnezia/awg` (официального volume у `awg` нет; прецедент — `xray`/`mtproxy`/`telemt`/`tproxy`, см. §1). Точка монтирования выбрана так, чтобы **не** затенять `/opt/amnezia/start.sh` (путь ENTRYPOINT): volume — подкаталог состояния, а не `/opt/amnezia`.
4. **`docker network connect amnezia-dns-net` необязателен** (официально — безусловная команда сразу после запуска, `run_container.sh:14`; падает, если сети нет). В `scripts/run-container.sh` закомментирована как опциональная.
5. **Публикация HTTP-порта панели** `-p 127.0.0.1:8080:8080` — официального аналога нет (в `run_container.sh` публикуется только UDP-порт AWG). По умолчанию привязан к loopback.
6. **Убран `sudo`** перед `docker` (официальный `run_container.sh:2` и далее использует `sudo`). Не влияет на механизм; запуск от пользователя с доступом к `docker.sock`.
7. **`FROM` с digest.** Строка 1 официального Dockerfile дополнена `@sha256:…` (обязательное требование ТЗ §3.1 зафиксировать digest на момент сборки); `:latest` сохранён для читаемости.
8. **Способ поставки `start.sh` и вызова `configure_container.sh`.** Официально: контейнер стартует со стабом `tail`, клиент загружает подстановленный `start.sh` в контейнер и запускает его через `docker exec -d` (`installController.cpp:748–757`), `configure_container.sh` выполняется через `docker exec` (`installController.cpp:706–709`). У нас: адаптированный `start.sh` (с подстановкой литералов) запечён в образ на этапе сборки и запускается самим ENTRYPOINT при каждом старте; первичная инициализация — `scripts/init-container.sh` (подстановка → `docker exec -i bash` → `docker restart`), после чего штатный `start.sh` поднимает интерфейс. Смысл и состав команд не менялись — изменены только канал поставки и момент вызова.
9. **Права файлов состояния: 0600/0700 вместо 644 у upstream** (ТЗ §7.5, пакет 2.3). Официальный `configure_container.sh` создаёт `awg0.conf` и `*.key` с правами `0644` (у официального клиента — та же картина, `awg-quick` печатает `Warning: … is world accessible`); `panel.db` и `bootstrap.token` — наших собственные артефакты. Реализация в две точки: `scripts/init-container.sh` выполняет `chmod 600` на `awg0.conf`/`*.key` сразу после создания (перед `docker restart`), а Go-приложение при **каждом** старте вызывает `panel.FixPermissions` — верификация/исправление прав `awg0.conf`, `*.key`, `panel.db`, `bootstrap.token` (0600) и каталогов состояния (0700). Файлы с неверными правами исправляются с записью `result=fixed` в лог; отсутствующие файлы не создаются.
10. **Согласованность UDP-порта: `AWG_SERVER_PORT` — одна переменная для маппинга и `ListenPort`** (находка приёмки, пакет 4.1). Рассинхрон: дефолт порта в `run-container.sh` был задан литералом `55424`, а `ListenPort` генерируемого `awg0.conf` брался из `deploy/awg-defaults.env` — при `AWG_SERVER_PORT=60000 ./scripts/run-container.sh` маппинг публиковал 60000, а интерфейс слушал 55424 (порт был бы недостижим). Исправление: оба скрипта берут дефолт из одного источника `deploy/awg-defaults.env`, переданное значение перекрывает дефолт в файле подстановки (`AWG_SERVER_PORT` удаляется из копии defaults и дописывается своё — `replace-vars.sh` подставляет литерал первым вхождением), нечисловое значение — отклонение. Остальные официальные флаги и сам `configure_container.sh` — дословно; `upstream/awg/*` не менялись. Ограничение: **смена `ListenPort` уже запущенного контейнера через панель не меняет публикацию `-p` docker'а** — новый порт должен быть опубликован при запуске контейнера (`AWG_SERVER_PORT=… ./scripts/run-container.sh`), иначе трафик до интерфейса не дойдёт; это операционное условие зафиксировано в контракте §12.

Дополнительно зафиксировано (не является отклонением, а уточнение): замена `$AWG_SUBNET_IP/$WIREGUARD_SUBNET_CIDR` в `start.sh` зашита **в образ при сборке** — при изменении подсети на Этапе 4 потребуется перегенерация `start.sh` в контейнере (или пересборка), иначе iptables-правила будут со старой подсетью.

## 3. Зафиксированные значения параметров

Источник: `protocolConstants.h` (ветка dev, SHA выше) и `awgInstaller.cpp:37–64`. Где константа и «рандомизированный» дефолт клиента расходились, выбрана **константа** из `protocolConstants.h` (требование задания).

| Параметр | Значение | Источник |
|---|---|---|
| `AWG_SUBNET_IP` | `10.8.1.0` | `wireguard::defaultSubnetAddress`, `protocolConstants.h:253` |
| `WIREGUARD_SUBNET_CIDR` | `24` | `protocolConstants.h:255` |
| `AWG_SERVER_PORT` | `55424` | `awg::defaultPort`, `protocolConstants.h:279` |
| `JUNK_PACKET_COUNT` (Jc) | `3` | `protocolConstants.h:291` (клиент при установке рандомизирует 4–6: `awgInstaller.cpp:39`) |
| `JUNK_PACKET_MIN_SIZE` / `MAX_SIZE` | `10` / `30` | `protocolConstants.h:292–293` |
| `S1–S4` (junk sizes) | `12` | `awg::defaultPadding`, `protocolConstants.h:308`, применение `awgInstaller.cpp:46–49` |
| `H1–H4` | `1`, `2`, `3`, `4` | `protocolConstants.h:299–302` |
| `I1` (закомментирован в конфиге) | `<r 2><b 0x8580…3737>` | `protocolConstants.h:303`; `I2–I5` пустые (`:304–308`) — `configure_container.sh:44–45` удаляет строки с пустыми значениями |
| `ContentPaddingAddition` | `10-100` | `protocolConstants.h:314` |
| `RekeyAfterTime` / `RekeyTimeout` / `RejectAfterTime` | `100-120` / `3-7` / `150-180` | `protocolConstants.h:315–317` |
| `KeepaliveTimeout` / `MaxHandshakeAttempts` | `5-15` / `15-20` | `protocolConstants.h:318–319` |
| `RandomTrailers` / `DisableCookies` | `on` / `on` | `protocolConstants.h:321–322`, применение `awgInstaller.cpp:62–63` |
| `HeaderProtectionKey` | генерируется при первичной инициализации (`awg genkey`) | эквивалент `awgInstaller.cpp:56` |
| `PERSISTENT_KEEPALIVE` (клиентский шаблон) | `25-35` | `protocolConstants.h:320` — используется только в неизменённом `template.conf` |

Range-значения вида `100-120` приняты `awg-quick`/amneziawg-tools v3.1.20260812 — интерфейс поднялся (проверено).

## 4. Подтверждённая схема интеграции

```
docker run (scripts/run-container.sh)
  └─ PID 1: dumb-init v1.2.5            # upstream Dockerfile:45, без изменений
       └─ /opt/amnezia/start.sh          # upstream start.sh, дословно:
            1) awg-quick down            #    строка 9
            2) [awg-quick up, если есть awg0.conf]   # строка 12
            3) 8 правил iptables         #    строки 15–17, 20–21, 23, 25–26
            4) exec awg-panel            #    замена строки 28 (единственное отличие)
                 └─ HTTP :8080 /status, SIGTERM/SIGINT → graceful shutdown → exit 0

первичная инициализация (scripts/init-container.sh, только если awg0.conf нет):
  replace-vars(upstream configure_container.sh, defaults + HeaderProtectionKey)
    → docker exec -i <name> bash   →  /opt/amnezia/awg/{awg0.conf, *.key}
    → docker restart → start.sh → awg-quick up → awg0 (userspace fallback допустим)

изменения peer: правка awg0.conf → awg syncconf awg0 <(awg-quick strip awg0.conf)
```

**Результат локальной проверки (команды — README):** 8 правил iptables (6 filter + 2 nat, без дублей после рестарта); `awg0` поднят (userspace `amneziawg-go`, MTU 1420, listen-port 55424); `/status` → `{"present":true,"listen_port":"55424","peers":0}`; `docker stop` → `ExitCode=0` за ~0.5 с с логом `graceful shutdown complete result=ok`; персистентность volume (sha256 ключей/конфига до/после рестарта совпали), повторный `init-container.sh` — no-op; syncconf add/remove peer 0→1→0; секретов в `docker logs` нет (приватный ключ, PSK, HeaderProtectionKey, key-подобные токены, `PrivateKey` — отсутствуют).

## 5. Ограничения прототипа / не покрыто Этапом 1

- Смена подсети/порта после сборки: literals в `start.sh` останутся старыми до перегенерации/пересборки (см. §2 хвост).
- `iptables` в `start.sh` — дословно, включая отсутствие проверки на дубли: при повторном выполнении **внутри одного netns** правила продублировались бы; в прототипе скрипт выполняется один раз на старт, а рестарт даёт свежий netns (проверено: 6+2 после рестарта).
- `awg0.conf` создаётся с правами 644 → `awg-quick` печатает `Warning: … is world accessible` (у официального клиента — те же права, это не отклонение).
- Live-пробы IFB/HTB/kernel-модулей, tc/quota, авторизация, UI, БД — вне потолка Этапа 1.
