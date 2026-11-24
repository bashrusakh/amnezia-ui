#!/bin/bash
# Запуск контейнера. Адаптация официального run_container.sh
# (client/server_scripts/awg/run_container.sh @ 4f0fa344).
#
# Сохранено из upstream: --privileged, --cap-add=NET_ADMIN, --cap-add=SYS_MODULE,
# -v /lib/modules:/lib/modules, --sysctl="net.ipv4.conf.all.src_valid_mark=1",
# -p <udp-порт>, --restart always.
#
# Отклонения (см. docs/integration-decisions.md):
#   - убран --log-driver none: diagnostics/bootstrap token должны быть видны
#     в docker logs (ТЗ §7.1);
#   - добавлен volume состояния на /opt/amnezia/awg (не затеняет
#     /opt/amnezia/start.sh, на который смотрит ENTRYPOINT);
#   - добавлен проброс HTTP-порта панели;
#   - docker network connect amnezia-dns-net необязателен (закомментирован);
#   - убран sudo (запуск от пользователя с доступом к docker.sock);
#   - дефолт AWG_SERVER_PORT берётся из deploy/awg-defaults.env, а не задан
#     литералом: одна переменная обязана одинаково определять и маппинг -p, и
#     ListenPort генерируемого awg0.conf (отклонение №10, §2).
set -euo pipefail

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# Единый источник дефолта порта — deploy/awg-defaults.env (тот же файл берёт
# scripts/init-container.sh): одна и та же переменная AWG_SERVER_PORT обязана
# одинаково определять и маппинг -p, и ListenPort генерируемого awg0.conf,
# иначе порт контейнера и порт интерфейса расходятся (отклонение №10,
# docs/integration-decisions.md §2).
DEFAULT_PORT=$(sed -n "s/^AWG_SERVER_PORT='\(.*\)'$/\1/p" "$ROOT_DIR/deploy/awg-defaults.env")

IMAGE=${IMAGE:-amnezia-ui:latest}
CONTAINER_NAME=${CONTAINER_NAME:-amnezia-ui}
AWG_SERVER_PORT=${AWG_SERVER_PORT:-$DEFAULT_PORT}
PANEL_HTTP_PORT=${PANEL_HTTP_PORT:-127.0.0.1:8080}
STATE_VOLUME=${STATE_VOLUME:-amnezia-ui-state}
case "$AWG_SERVER_PORT" in
  ''|*[!0-9]*) echo "AWG_SERVER_PORT must be a UDP port number, got: $AWG_SERVER_PORT" >&2; exit 2 ;;
esac

# Run container
docker run -d \
  --restart always \
  --privileged \
  --cap-add=NET_ADMIN \
  --cap-add=SYS_MODULE \
  -p "$AWG_SERVER_PORT:$AWG_SERVER_PORT/udp" \
  -p "$PANEL_HTTP_PORT:8080" \
  -v /lib/modules:/lib/modules \
  -v "$STATE_VOLUME:/opt/amnezia/awg" \
  --sysctl="net.ipv4.conf.all.src_valid_mark=1" \
  --name "$CONTAINER_NAME" \
  "$IMAGE"

# Опционально (как у официального клиента), если поднимается DNS-контейнер:
# docker network connect amnezia-dns-net "$CONTAINER_NAME"

# Prevent to route packets outside of the container in case if server behind of the NAT
#docker exec -i "$CONTAINER_NAME" sh -c "ifconfig eth0:0 $SERVER_IP_ADDRESS netmask 255.255.255.255 up"
