# AmneziaWG web-панель

Веб-панель управления VPN-сервером AmneziaWG в одном Docker-образе поверх официального upstream: `dumb-init → start.sh → официальная инициализация AWG + firewall → Go-приложение`.

## Возможности

- **Клиенты** — список с поиском/фильтром/сортировкой, создание, включение/отключение, удаление с подтверждением, массовые действия.
- **Экспорт конфигов** — QR-код, файл `.conf`, ссылка `vpn://`, ZIP всех клиентов.
- **Настройки сервера** — basic и Advanced-параметры AWG 3.x, DNS/endpoint, пред-валидация до применения, откат при сбое.
- **Лимиты скорости и квоты трафика** — независимые `down`/`up` Мбит/с на клиента (tc + IFB); квота в GB с периодом `daily`/`monthly`/`none` и автоотключением при исчерпании.
- **Мониторинг** — текущие скорости, суммарный RX/TX, история метрик с retention.
- **Backup/restore** — ZIP-архив состояния, восстановление на чистый контейнер без ручного переноса.
- **Авторизация** — bootstrap-настройка, Argon2id-пароли, сессии, защита от перебора.
- **Интерфейс** — русский/английский, темы Light/Dark/System.

## Быстрый старт

```bash
# 1. Сборка образа
docker build -t amnezia-ui:latest .

# 2. Запуск (UDP-порт AWG, HTTP-порт панели, volume состояния)
./scripts/run-container.sh

# 3. Первичная генерация конфига сервера — нужна только пока awg0.conf ещё нет
./scripts/init-container.sh

# 4. Bootstrap-токен (в логи не попадает — печатает CLI-сабкоманда)
docker exec amnezia-ui /opt/amnezia/bin/awg-panel bootstrap-token
```

Откройте панель в браузере — `http://127.0.0.1:8080`: при первом заходе сработает редирект на `/setup`, где нужно ввести bootstrap-токен и задать логин/пароль. После настройки `/setup` закрывается, вход — обычный `/login`.

Панель снаружи по умолчанию слушает только loopback; для доступа по сети укажите порт при запуске:

```bash
PANEL_HTTP_PORT=0.0.0.0:8080 ./scripts/run-container.sh
```

## Требования к хосту

- Linux с установленным Docker, запуск от пользователя с доступом к docker.sock.
- Контейнеру нужны `--privileged`, `NET_ADMIN`, `SYS_MODULE` и монтирование `/lib/modules` — всё это задаёт `scripts/run-container.sh`.
- Для лимитов скорости используются модули ядра `ifb`, `sch_htb`, `cls_u32`, `act_mirred` — автозагружаются по запросу при смонтированных `/lib/modules`.
- Без kernel-модуля AmneziaWG официальный runtime поднимает интерфейс в userspace-режиме (`amneziawg-go`) — панель работает, производительность ниже.
- Наружу должен быть доступен UDP-порт AWG (`AWG_SERVER_PORT`, default `55424`).

## Переменные окружения

| Переменная | Дефолт | Назначение |
|---|---|---|
| `PANEL_ADDR` | `127.0.0.1:8080` (`:8080` в контейнере) | HTTP-слушатель панели |
| `SERVER_ENDPOINT` | — | публичный адрес VPN-сервера `host[:port]`; начальное значение настройки панели `endpoint` (вшивается в экспорт клиентов) |
| `AWG_SERVER_PORT` | `55424` (из `deploy/awg-defaults.env`) | UDP-порт AWG: и маппинг `-p`, и ListenPort `awg0.conf` (переменная `run-container.sh`) |
| `SECURE_COOKIE` | `auto` | `auto` — Secure при TLS; `true`/`false` — принудительно |
| `TRUSTED_PROXY_CIDRS` | — | прокси, которым верить в `X-Forwarded-For` |
| `TRUSTED_ORIGINS` | — | доверенные `Origin` для cross-origin защиты |

Также `run-container.sh` принимает `IMAGE`, `CONTAINER_NAME`, `PANEL_HTTP_PORT` (`127.0.0.1:8080`), `STATE_VOLUME` (`amnezia-ui-state`). `SERVER_ENDPOINT` скрипт не пробрасывает — задавайте её через `docker run -e` или добавьте флаг в скрипт.

## Документация

- [docs/integration-decisions.md](docs/integration-decisions.md) — решения по интеграции с официальным upstream и отклонения от него.
- [docs/templates-contract.md](docs/templates-contract.md) — внутренние контракты presentation-слоя, для контрибьюторов; тесты: `go test -race ./...`.
- [docs/operations.md](docs/operations.md) — эксплуатационные заметки: persistence, backup, ручные peer.

---

Локальные ассеты: шрифты Inter и JetBrains Mono — лицензия SIL OFL (файлы `LICENSE-Inter.txt` / `LICENSE-JetBrainsMono.txt` рядом со шрифтами в `internal/web/static/fonts/`). Проект использует официальный AmneziaWG runtime (производный Docker-образ).
