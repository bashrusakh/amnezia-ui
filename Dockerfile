# =============================================================================
# AmneziaWG web-панель — производный Docker-образ (ТЗ §12).
#
# Блок с пометками "UPSTREAM" воспроизводит содержимое официального Dockerfile
#   amnezia-client/client/server_scripts/awg/Dockerfile
#   @ 4f0fa34449439428619aeb89d6d8622671dffbbb (ветка dev)
# дословно; комментарий "# UPSTREAM: строка N" указывает строку источника.
# Собственные добавления проекта помечены "# PROJECT:".
# Единственное требуемое изменение UPSTREAM-строки — фиксация digest базы (§3.1).
# =============================================================================

# PROJECT: multi-stage builder; Go 1.26.0 (ТЗ §2.1)
FROM golang:1.27.5-alpine AS go-toolchain
ENV GOTOOLCHAIN=local
RUN set -eu; \
    go version > /tmp/go-toolchain; \
    apk info -v >> /tmp/go-toolchain; \
    sort /tmp/go-toolchain | sha256sum | cut -d ' ' -f 1 > /go-cache-toolchain; \
    rm /tmp/go-toolchain

FROM scratch AS go-cache-identity
COPY --from=go-toolchain /go-cache-toolchain /toolchain

FROM go-toolchain AS go-builder
WORKDIR /src
# PROJECT: go.mod/go.sum отдельным слоем — кэш модулей не сгорает на правках кода
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
ARG GO_CACHE_SEED
ARG GO_CACHE_TOOLCHAIN
# PROJECT: версия панели для ldflags; пусто → дефолт из internal/store/bbolt.go
ARG PANEL_VERSION
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    set -eu; \
    key="$(cat /go-cache-toolchain)"; \
    if [ -n "${GO_CACHE_TOOLCHAIN:-}" ]; then test "$GO_CACHE_TOOLCHAIN" = "$key"; fi; \
    : "${GO_CACHE_SEED:-}"; \
    export GOCACHE="/root/.cache/go-build/$key"; \
    ldflags="-s -w"; \
    if [ -n "${PANEL_VERSION:-}" ]; then ldflags="$ldflags -X amnezia-ui/internal/store.PanelVersion=$PANEL_VERSION"; fi; \
    CGO_ENABLED=0 go build -trimpath -ldflags="$ldflags" -o /out/awg-panel ./cmd/panel

# Export populated cache mounts separately; never include them in the image.
FROM go-toolchain AS go-cache-collect
ARG GO_CACHE_SEED
ARG GO_CACHE_TOOLCHAIN
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    set -eu; \
    key="$(cat /go-cache-toolchain)"; \
    test "$GO_CACHE_TOOLCHAIN" = "$key"; \
    test -n "$GO_CACHE_SEED"; \
    mkdir -p /export/go-mod "/export/go-build/$key"; \
    cp -a /go/pkg/mod/. /export/go-mod/; \
    cp -a "/root/.cache/go-build/$key/." "/export/go-build/$key/"

FROM scratch AS go-cache-export
COPY --from=go-cache-collect /export/ /

# UPSTREAM: строка 1 + фиксация digest базового образа на момент сборки (ТЗ §3.1)
FROM amneziavpn/amneziawg-go:latest@sha256:aaefcfbc0f730dfa06b38117034ed751a4ac8f0703fc840a2af7821729f5862d

# UPSTREAM: строка 3
LABEL maintainer="AmneziaVPN"
# PROJECT: SPDX license expression for the distributed image (see THIRD_PARTY_NOTICES.md)
LABEL org.opencontainers.image.licenses="MIT AND GPL-2.0-only AND GPL-3.0-only"

# UPSTREAM: строка 5
#Install required packages
# UPSTREAM: строка 6
RUN apk add --no-cache bash curl dumb-init
# UPSTREAM: строка 7
RUN apk --update upgrade --no-cache

# UPSTREAM: строка 9
RUN mkdir -p /opt/amnezia
# UPSTREAM: строка 10 (стаб start.sh; адаптированный start.sh проекта ниже
# перезаписывает этот путь — иначе ENTRYPOINT запустил бы "tail -f /dev/null")
RUN echo -e "#!/bin/bash\ntail -f /dev/null" > /opt/amnezia/start.sh
# UPSTREAM: строка 11
RUN chmod a+x /opt/amnezia/start.sh

# Tune network
# UPSTREAM: строки 13-43 (блок sysctl/limits, дословно)
RUN echo -e " \n\
  fs.file-max = 51200 \n\
  \n\
  net.core.rmem_max = 67108864 \n\
  net.core.wmem_max = 67108864 \n\
  net.core.netdev_max_backlog = 250000 \n\
  net.core.somaxconn = 4096 \n\
  \n\
  net.ipv4.tcp_syncookies = 1 \n\
  net.ipv4.tcp_tw_reuse = 1 \n\
  net.ipv4.tcp_tw_recycle = 0 \n\
  net.ipv4.tcp_fin_timeout = 30 \n\
  net.ipv4.tcp_keepalive_time = 1200 \n\
  net.ipv4.ip_local_port_range = 10000 65000 \n\
  net.ipv4.tcp_max_syn_backlog = 8192 \n\
  net.ipv4.tcp_max_tw_buckets = 5000 \n\
  net.ipv4.tcp_fastopen = 3 \n\
  net.ipv4.tcp_mem = 25600 51200 102400 \n\
  net.ipv4.tcp_rmem = 4096 87380 67108864 \n\
  net.ipv4.tcp_wmem = 4096 65536 67108864 \n\
  net.ipv4.tcp_mtu_probing = 1 \n\
  net.ipv4.tcp_congestion_control = hybla \n\
  # for low-latency network, use cubic instead \n\
  # net.ipv4.tcp_congestion_control = cubic \n\
  " | sed -e 's/^\s\+//g' | tee -a /etc/sysctl.conf && \
  mkdir -p /etc/security && \
  echo -e " \n\
  * soft nofile 51200 \n\
  * hard nofile 51200 \n\
  " | sed -e 's/^\s\+//g' | tee -a /etc/security/limits.conf

# UPSTREAM: строка 45
ENTRYPOINT [ "dumb-init", "/opt/amnezia/start.sh" ]
# UPSTREAM: строка 46
CMD [ "" ]

# ---------------------------- PROJECT: additions ----------------------------
# PROJECT: официальные скрипты в образе — configure_container.sh и template.conf
# без каких-либо изменений (ТЗ, ограничения 4 и 6)
COPY upstream/awg/configure_container.sh /opt/amnezia/upstream/configure_container.sh
COPY upstream/awg/template.conf          /opt/amnezia/upstream/template.conf

# PROJECT: replaceVars-эквивалент и значения подстановки
COPY --chmod=755 scripts/replace-vars.sh /usr/local/bin/replace-vars
COPY deploy/awg-defaults.env             /opt/amnezia/awg-defaults.env

# PROJECT: адаптированный start.sh = текст upstream (upstream/awg/start.sh,
# отличие от upstream — только строка "tail -f /dev/null" → запуск Go-приложения)
# + текстовая подстановка литералов параметров при сборке (ТЗ, ограничение 1)
COPY upstream/awg/start.sh /opt/amnezia/start.sh.upstream
RUN replace-vars /opt/amnezia/start.sh.upstream /opt/amnezia/awg-defaults.env \
      > /opt/amnezia/start.sh \
 && chmod a+x /opt/amnezia/start.sh \
 && rm -f /opt/amnezia/start.sh.upstream

# PROJECT: Go-приложение — foreground process под dumb-init (ТЗ §3.3)
COPY --from=go-builder /out/awg-panel /opt/amnezia/bin/awg-panel

# PROJECT: лицензии и сторонние уведомления в составе распространяемого образа
COPY LICENSE THIRD_PARTY_NOTICES.md /usr/share/licenses/amnezia-ui/
COPY LICENSES/ /usr/share/licenses/amnezia-ui/LICENSES/
COPY internal/web/static/fonts/LICENSE-Inter.txt internal/web/static/fonts/LICENSE-JetBrainsMono.txt /usr/share/licenses/amnezia-ui/fonts/

# PROJECT: слушатель контейнера — все интерфейсы: публикация docker -p ходит
# через docker-proxy на eth0, loopback-дефолт (config.DefaultAddr) вне
# контейнера не работает. Вне контейнера дефолт остаётся 127.0.0.1:8080.
ENV PANEL_ADDR=:8080
