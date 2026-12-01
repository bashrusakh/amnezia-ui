<div align="center">

<img src="internal/web/static/svg/favicon.svg" width="72" height="72" alt="AmneziaWG Panel">

<h1>AmneziaWG Panel</h1>

<p>Веб-панель управления AmneziaWG: клиенты, конфиги, лимиты и мониторинг — в одном Docker-контейнере.</p>

<p>
  <img alt="Go 1.26" src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&amp;logoColor=white">
  <img alt="Docker ready" src="https://img.shields.io/badge/Docker-ready-2496ED?logo=docker&amp;logoColor=white">
  <img alt="AmneziaWG 3.x" src="https://img.shields.io/badge/AmneziaWG-3.x-6366f1">
  <img alt="UI RU / EN" src="https://img.shields.io/badge/UI-RU%20%2F%20EN-8b5cf6">
</p>

<p>
  <a href="#быстрый-старт">Быстрый старт</a> ·
  <a href="#возможности">Возможности</a> ·
  <a href="#скриншоты">Скриншоты</a> ·
  <a href="#документация">Документация</a>
</p>

</div>

![Раздел «Сервер»: готовность, публикация и базовые параметры интерфейса](docs/assets/server.jpg)

## Зачем это

AmneziaWG — VPN-протокол на базе WireGuard. Панель закрывает повседневную рутину вокруг сервера: клиенты и ключи, конфиги, лимиты, мониторинг и бэкапы. Работает поверх официального AmneziaWG runtime — отдельная инфраструктура не нужна.

- **Один контейнер.** Панель и VPN-сервер вместе; клиенты, настройки и конфиги переживают пересоздание.
- **Полный цикл.** Создание клиента → конфиг → лимит → мониторинг → бэкап.
- **Предсказуемые изменения.** Параметры сервера проверяются до применения и откатываются при сбое.

## Возможности

| Возможность | Что даёт |
|---|---|
| **Клиенты** | Поиск, фильтры, сортировка и массовые действия; включение и отключение без перезапуска сервера. |
| **Конфиги** | QR-код, `.conf`, ссылка `vpn://` и ZIP со всеми клиентами — совместимо с Amnezia Client. |
| **Лимиты и квоты** | Независимые `down`/`up` в Мбит/с; квота `daily`/`monthly` с автоотключением. |
| **Сервер** | Basic и Advanced-параметры AWG 3.x, DNS и endpoint, валидация и откат при ошибке. |
| **Мониторинг** | Текущие скорости, суммарный RX/TX и история метрик. |
| **Backup/restore** | ZIP состояния и восстановление на чистом контейнере без ручного переноса. |

Плюс: интерфейс на русском и английском, темы Light/Dark/System, bootstrap-настройка, Argon2id-пароли и защита от перебора.

## Скриншоты

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/assets/dashboard.jpg" alt="Обзор: статусная полоса, ресурсы ЦП, ОЗУ и диска, трафик и события" width="100%"><br>
      <sub><b>Обзор</b> — состояние сервера, ресурсы ЦП, ОЗУ и диска (загрузка и занято/всего), текущий трафик и события.</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/assets/clients.jpg" alt="Клиенты: компактный ростер, статусы и массовые действия" width="100%"><br>
      <sub><b>Клиенты</b> — статусы, выдача конфигов и массовые действия.</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/assets/monitoring.jpg" alt="Мониторинг: свежесть, короткая история и клиенты" width="100%"><br>
      <sub><b>Мониторинг</b> — свежесть, история и клиенты.</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/assets/server-settings.jpg" alt="Сервер: HeaderProtectionKey и раздел диагностики" width="100%"><br>
      <sub><b>Сервер</b> — HPK и раздел диагностики текущего конфига.</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/assets/export.jpg" alt="QR-код конфигурации" width="100%"><br>
      <sub><b>Экспорт</b> — QR-код, <code>.conf</code> и ссылка <code>vpn://</code>.</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/assets/login.jpg" alt="Вход в панель" width="100%"><br>
      <sub><b>Вход</b> — авторизация администратора и сессии.</sub>
    </td>
  </tr>
</table>

## Быстрый старт

**Требуется:** Linux, Docker и доступ к `docker.sock`. Остальное — в разделе требований.

1. **Соберите образ:**

   ```bash
   docker build -t amnezia-ui:latest .
   ```

2. **Запустите контейнер:**

   ```bash
   ./scripts/run-container.sh
   ```

3. **Сгенерируйте конфиг сервера** — только при первом запуске:

   ```bash
   ./scripts/init-container.sh
   ```

4. **Получите bootstrap-токен:**

   ```bash
   docker exec amnezia-ui /opt/amnezia/bin/awg-panel bootstrap-token
   ```

Откройте [http://127.0.0.1:8080](http://127.0.0.1:8080) — панель предложит ввести токен и создать администратора.

> **Endpoint.** После входа укажите публичный адрес VPN-сервера в разделе «Сервер» → Endpoint. Без него экспорт конфигов недоступен.

Панель по умолчанию слушает только loopback. Для доступа по сети:

```bash
PANEL_HTTP_PORT=0.0.0.0:8080 ./scripts/run-container.sh
```

## Требования к хосту

- Linux и Docker; запуск от пользователя с доступом к `docker.sock`.
- `--privileged`, `NET_ADMIN`, `SYS_MODULE` и `/lib/modules` — уже в `scripts/run-container.sh`.
- UDP-порт AWG (`AWG_SERVER_PORT`, по умолчанию `55424`) доступен извне.
- Без kernel-модуля AmneziaWG интерфейс поднимается в userspace-режиме — панель работает, но медленнее.

## Безопасность

- Bootstrap-токен не попадает в логи: его печатает отдельная CLI-команда.
- Пароли хранятся как Argon2id-хеши; сессии живут в памяти, есть защита от перебора.
- Backup содержит приватные ключи и PSK — храните архив как секрет.

## Документация

| Документ | О чём |
|---|---|
| [env.example](env.example) | Все переменные окружения с комментариями. |
| [docs/operations.md](docs/operations.md) | Persistence, backup, endpoint и ручные peer. |
| [docs/integration-decisions.md](docs/integration-decisions.md) | Как панель интегрирована с официальным upstream. |

## Разработка

```bash
go test -race ./...
```

Контракты presentation-слоя — в [docs/templates-contract.md](docs/templates-contract.md).

---

AmneziaWG — проект Amnezia. Панель использует официальный runtime. Шрифты Inter и JetBrains Mono — SIL OFL.
