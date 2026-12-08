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
| **Обзор** | CPU, RAM и сеть: текущие значения, avg/peak по доступной истории; диск — только текущая занятость (процент, полоса, used/total); графики рисуются на сервере и работают без JS. |
| **Backup/restore** | ZIP состояния и восстановление на чистом контейнере без ручного переноса. |

Плюс: интерфейс на русском и английском, темы Light/Dark/System, bootstrap-настройка, Argon2id-пароли и защита от перебора.

## Скриншоты

Снимки ниже — RU synthetic fixtures, снятые 4 декабря 2026 и зафиксированные
коммитом `b9347fc`, не live AWG/E2E. Кадры предшествуют всем изменениям
видимого UI после фиксации — семи коммитам `4ff4989`…`356fb2f` — и их не
отражают. Среди отличий: readiness-чипы Сервера — в прежней раскладке и с
прежними подписями («Конфигурация», «Перезапуск»), удаление клиента — без
reveal, кнопки `.row-delivery` — 10px, подписи осей графика — 11px, форма
создания клиента — в шапке страницы, а не в потоке списка, у контейнеров текста
в рамке ещё есть внешние рамки, у сообщений (`.flash`, `.empty-state`, callout
блока перезапуска) прежний формат, на Dashboard — прежняя полоса ресурсов
вместо варианта A (строка диска + три карточки CPU/RAM/Network, решение
2026-12-09; §2.7 `docs/ui-measurements.md`). Полный список видимых изменений
этих семи коммитов по каждому коммиту, с методикой, hashes и ограничениями — в
[`docs/ui-measurements.md`](docs/ui-measurements.md) (§5). Для каждого из пяти
экранов доступны 1440/1024/390px. История Мониторинга отрисована; QR
thumbnails показывают fixture-изображение с синтетическим payload, а не конфиг
реального клиента. Это не WCAG-сертификация; production authentication, живое
сканирование QR, другие браузеры, screen reader и фактический zoom не
проверялись.

| Страница | RU, 1440px | Другие RU ширины |
|---|---|---|
| Обзор | ![Обзор 1440](docs/assets/dashboard.jpg) | [390px](docs/assets/current/dashboard-390-ru.png) · [1024px](docs/assets/current/dashboard-1024-ru.png) |
| Клиенты | ![Клиенты 1440](docs/assets/clients.jpg) | [390px](docs/assets/current/clients-390-ru.png) · [1024px](docs/assets/current/clients-1024-ru.png) |
| Сервер | ![Сервер 1440](docs/assets/server.jpg) | [390px](docs/assets/current/server-390-ru.png) · [1024px](docs/assets/current/server-1024-ru.png) |
| Мониторинг | ![Мониторинг 1440](docs/assets/monitoring.jpg) | [390px](docs/assets/current/monitoring-390-ru.png) · [1024px](docs/assets/current/monitoring-1024-ru.png) |
| Настройки | ![Настройки 1440](docs/assets/settings.jpg) | [390px](docs/assets/current/settings-390-ru.png) · [1024px](docs/assets/current/settings-1024-ru.png) |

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
