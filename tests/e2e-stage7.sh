#!/usr/bin/env bash
# E2E-проверка первичной инициализации кнопкой в UI (POST /server/init)
# в живых контейнерах.
#
# Использует СОБСТВЕННЫЕ ресурсы: образ amnezia-ui-pkg7:e2e, контейнеры
# amnezia-ui-pkg7-e2e (путь кнопки) и amnezia-ui-pkg7-e2e-host (путь
# host-init), volume amnezia-ui-pkg7-e2e-state / -host-state, HTTP-порты
# 18108/18109, UDP-порт 55457 (кастомный маппинг). Живые контейнеры
# amnezia-ui / amnezia-ui-preview и их volume НЕ трогаются.
#
# Сценарий:
#   Часть 1 (кнопка — основной путь чистой установки):
#     build → run-container на СВЕЖИЙ volume БЕЗ ручного
#     scripts/init-container.sh → bootstrap → GET /server показывает
#     секцию инициализации (без инъекции err.no_config в Basic) →
#     POST /server/init с listen_port=опубликованный UDP-порт → 303 /server
#     → GET /server: ConfigOK, init-секции нет → awg show listen-port ==
#     маппингу, адрес интерфейса есть → права 0600 → секретов нет в logs;
#   Часть 2 (host-init — fallback; один канал инициализации):
#     свежий volume → run-container тем же AWG_SERVER_PORT →
#     scripts/init-container.sh → bootstrap → sha256 хост-конфига →
#     прямой POST /server/init — no-op (sha256 неизменен) → права 0600 у
#     awg0.conf и *.key → docker stop/start: sha256 тот же, интерфейс
#     поднят start.sh без клика → секретов нет в logs → ExitCode=0.
set -euo pipefail

IMG=amnezia-ui-pkg7:e2e
NAME=amnezia-ui-pkg7-e2e
NAME_HOST=amnezia-ui-pkg7-e2e-host
VOL=amnezia-ui-pkg7-e2e-state
VOL_HOST=amnezia-ui-pkg7-e2e-host-state
PORT=18108
PORT_HOST=18109
AWG_SERVER_PORT=55457          # кастомный порт: -p маппинг == listen_port кнопки
BASE="http://127.0.0.1:${PORT}"
BASE_HOST="http://127.0.0.1:${PORT_HOST}"
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
WORK=$(mktemp -d /tmp/opencode/e2e-stage7.XXXXXX)
COOKIES=$WORK/cookies.txt
COOKIES_HOST=$WORK/cookies-host.txt
COOKIES_HOST_RESTART=$WORK/cookies-host-restart.txt
CONF=/opt/amnezia/awg/awg0.conf
SERVER_ADDR_CIDR=10.8.1.0/24   # baked-дефолты: AWG_SUBNET_IP/WIREGUARD_SUBNET_CIDR

cleanup() {
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  docker rm -f "$NAME_HOST" >/dev/null 2>&1 || true
  docker volume rm -f "$VOL" >/dev/null 2>&1 || true
  docker volume rm -f "$VOL_HOST" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
step() { printf '\n=== %s\n' "$*"; }
# get <base> <cookies> <path> — тело ответа
get() { curl -s -b "$2" -c "$2" "$1$3"; }
exec_c() { # exec_c <имя> <команда...>
  local name=$1; shift
  docker exec "$name" "$@"
}

wait_panel() { # wait_panel <base> — до 30 с на подъём /status
  local base=$1 i
  for i in $(seq 1 60); do
    if curl -sf "$base/status" >/dev/null 2>&1; then return 0; fi
    sleep 0.5
  done
  return 1
}
stop0() { # stop0 <имя> — docker stop с проверкой ExitCode=0
  local name=$1 code
  docker stop "$name" >/dev/null
  code=$(docker inspect --format '{{.State.ExitCode}}' "$name")
  [ "$code" = 0 ] || fail "$name: ExitCode=$code, want 0"
}
bootstrap() { # bootstrap <имя> <base> <cookies> — первичная настройка панели
  local name=$1 base=$2 cookies=$3 token code
  token=$(exec_c "$name" /opt/amnezia/bin/awg-panel bootstrap-token)
  code=$(curl -s -o /dev/null -w '%{http_code}' -c "$cookies" -b "$cookies" -X POST "$base/setup" \
    --data-urlencode "token=$token" \
    --data-urlencode "username=e2eadmin" \
    --data-urlencode "password=CorrectHorseBattery9!" \
    --data-urlencode "confirm=CorrectHorseBattery9!")
  [ "$code" = 303 ] || fail "POST /setup ($name) = $code, want 303"
}
conf_sha() { # conf_sha <имя> → sha256 awg0.conf
  exec_c "$1" sha256sum "$CONF" | cut -d' ' -f1
}
check_key_perms() { # check_key_perms <имя> — 0600 у awg0.conf и всех *.key (stat)
  local name=$1 bad
  exec_c "$name" bash -c 'ls /opt/amnezia/awg/*.key >/dev/null 2>&1' \
    || fail "$name: no *.key files"
  bad=$(exec_c "$name" bash -c '
    for f in /opt/amnezia/awg/awg0.conf /opt/amnezia/awg/*.key; do
      [ -e "$f" ] || continue
      mode=$(stat -c %a "$f")
      [ "$mode" = 600 ] || echo "$f:$mode"
    done')
  [ -z "$bad" ] || fail "$name: permissions != 0600: $bad"
  echo "ok: awg0.conf and *.key are 0600 ($name)"
}
check_interface() { # check_interface <имя> — listen-port == маппингу, адрес есть
  local name=$1 listen
  listen=$(exec_c "$name" awg show awg0 listen-port | tr -d '\n')
  [ "$listen" = "$AWG_SERVER_PORT" ] \
    || fail "$name: awg listen-port=$listen, want $AWG_SERVER_PORT (опубликованный маппинг)"
  exec_c "$name" ip -o -4 addr show dev awg0 | grep -qF "inet $SERVER_ADDR_CIDR" \
    || fail "$name: awg0 has no inet $SERVER_ADDR_CIDR"
  echo "ok: awg0 listen-port=$listen, address $SERVER_ADDR_CIDR present ($name)"
}
check_no_secrets_in_logs() { # check_no_secrets_in_logs <имя> — паттерн stage3
  local name=$1 priv pub psk hpk logs secret
  priv=$(exec_c "$name" cat /opt/amnezia/awg/wireguard_server_private_key.key | tr -d '\n')
  pub=$(exec_c "$name" cat /opt/amnezia/awg/wireguard_server_public_key.key | tr -d '\n')
  psk=$(exec_c "$name" cat /opt/amnezia/awg/wireguard_psk.key | tr -d '\n')
  hpk=$(exec_c "$name" awk -F' = ' '/^HeaderProtectionKey/{print $2}' "$CONF" | tr -d '\n')
  [ -n "$priv" ] && [ -n "$psk" ] && [ -n "$hpk" ] \
    || fail "$name: empty key value read (log check would be vacuous)"
  logs=$WORK/logs-$name.txt
  docker logs "$name" > "$logs" 2>&1 || true
  for secret in "$priv" "$pub" "$psk" "$hpk" "PrivateKey ="; do
    if grep -qF -- "$secret" "$logs"; then
      fail "$name: secret leaked into docker logs: ${secret:0:12}…"
    fi
  done
  echo "ok: no key values in docker logs ($name)"
}

step "1. сборка образа (собственный тег)"
docker build -t "$IMG" "$ROOT" >/dev/null

step "2. кнопка: свежий volume, run-container БЕЗ init-container.sh"
docker volume create "$VOL" >/dev/null
IMAGE=$IMG CONTAINER_NAME=$NAME STATE_VOLUME=$VOL \
  PANEL_HTTP_PORT="127.0.0.1:${PORT}" AWG_SERVER_PORT=$AWG_SERVER_PORT \
  "$ROOT/scripts/run-container.sh" >/dev/null

step "3. панель поднялась без конфига; awg0.conf ещё нет"
wait_panel "$BASE" || fail "panel did not come up without awg0.conf"
exec_c "$NAME" test ! -f "$CONF" \
  || fail "awg0.conf exists before any initialization (fresh volume expected)"

step "4. bootstrap админа"
bootstrap "$NAME" "$BASE" "$COOKIES"

step "5. GET /server до инициализации: init-секция — единственная поверхность"
page=$(get "$BASE" "$COOKIES" /server)
echo "$page" | grep -qF 'id="server-init"' || fail "pre-init page lacks the init section"
echo "$page" | grep -qF 'action="/server/init"' || fail "pre-init page lacks the init form"
if echo "$page" | grep -qF 'awg0.conf не найден'; then
  fail "err.no_config still injected into Basic on GET (duplicate alert)"
fi

step "6. POST /server/init (listen_port=опубликованный порт) → 303 /server"
code=$(curl -s -o /dev/null -w '%{http_code}' -D "$WORK/init-h.txt" \
  -b "$COOKIES" -c "$COOKIES" -X POST "$BASE/server/init" \
  --data-urlencode "listen_port=$AWG_SERVER_PORT")
[ "$code" = 303 ] || fail "POST /server/init = $code, want 303"
tr -d '\r' < "$WORK/init-h.txt" | grep -qiE '^location: /server$' \
  || fail "POST /server/init Location mismatch: $(grep -i '^location' "$WORK/init-h.txt" || true)"
exec_c "$NAME" test -f "$CONF" || fail "POST /server/init did not create awg0.conf"

step "7. GET /server после кнопки: flash, ConfigOK, init-секции нет"
page=$(get "$BASE" "$COOKIES" /server)
echo "$page" | grep -qF "Сервер инициализирован, интерфейс awg0 поднят." \
  || fail "flash.server_initialized missing after button init"
if echo "$page" | grep -qF 'id="server-init"'; then
  fail "init section still rendered after successful button init"
fi
echo "$page" | grep -qF '>Найден<' || fail "GET /server lacks the ConfigOK chip after init"

step "8. awg show listen-port == маппингу, адрес интерфейса есть"
check_interface "$NAME"
exec_c "$NAME" grep -q "^ListenPort = $AWG_SERVER_PORT" "$CONF" \
  || fail "awg0.conf ListenPort != $AWG_SERVER_PORT"

step "9. права 0600 у созданных кнопкой файлов"
check_key_perms "$NAME"
BUTTON_SHA=$(conf_sha "$NAME")
[ -n "$BUTTON_SHA" ] || fail "empty sha256 of button-created conf"
echo "ok: button-created conf sha256 $BUTTON_SHA"

step "10. значения ключей отсутствуют в docker logs (кнопка)"
check_no_secrets_in_logs "$NAME"

step "11. stop инстанса кнопки (UDP-порт освобождён для host-инстанса)"
stop0 "$NAME"

step "12. host-init: свежий volume, run-container + init-container.sh (fallback)"
docker volume create "$VOL_HOST" >/dev/null
IMAGE=$IMG CONTAINER_NAME=$NAME_HOST STATE_VOLUME=$VOL_HOST \
  PANEL_HTTP_PORT="127.0.0.1:${PORT_HOST}" AWG_SERVER_PORT=$AWG_SERVER_PORT \
  "$ROOT/scripts/run-container.sh" >/dev/null
AWG_SERVER_PORT=$AWG_SERVER_PORT CONTAINER_NAME=$NAME_HOST \
  "$ROOT/scripts/init-container.sh"

step "13. ожидание панели host-инстанса + bootstrap"
wait_panel "$BASE_HOST" || fail "panel (host) did not come up"
bootstrap "$NAME_HOST" "$BASE_HOST" "$COOKIES_HOST"

step "14. host-конфиг: sha256, права 0600, интерфейс поднят"
HOST_SHA=$(conf_sha "$NAME_HOST")
[ -n "$HOST_SHA" ] || fail "empty sha256 of host-created conf"
check_key_perms "$NAME_HOST"
check_interface "$NAME_HOST"

step "15. прямой POST /server/init при живом host-конфиге — no-op"
code=$(curl -s -o /dev/null -w '%{http_code}' -D "$WORK/init-host-h.txt" \
  -b "$COOKIES_HOST" -c "$COOKIES_HOST" -X POST "$BASE_HOST/server/init" \
  --data-urlencode "listen_port=$AWG_SERVER_PORT")
[ "$code" = 303 ] || fail "POST /server/init (host, no-op) = $code, want 303"
tr -d '\r' < "$WORK/init-host-h.txt" | grep -qiE '^location: /server$' \
  || fail "POST /server/init (host) Location mismatch: $(grep -i '^location' "$WORK/init-host-h.txt" || true)"
page=$(get "$BASE_HOST" "$COOKIES_HOST" /server)
echo "$page" | grep -qF "Сервер уже инициализирован, интерфейс awg0 поднят — действий не требуется." \
  || fail "flash.server_initialized_already missing on no-op init"
HOST_SHA_AFTER=$(conf_sha "$NAME_HOST")
[ "$HOST_SHA_AFTER" = "$HOST_SHA" ] \
  || fail "host conf sha256 changed on no-op init: $HOST_SHA -> $HOST_SHA_AFTER"
echo "ok: host conf sha256 unchanged by direct POST init ($HOST_SHA)"

step "16. docker stop/start host-инстанса: sha256 тот же, интерфейс поднял start.sh без клика"
docker stop "$NAME_HOST" >/dev/null
code=$(docker inspect --format '{{.State.ExitCode}}' "$NAME_HOST")
[ "$code" = 0 ] || fail "$NAME_HOST: ExitCode=$code after stop, want 0"
docker start "$NAME_HOST" >/dev/null
wait_panel "$BASE_HOST" || fail "panel (host) did not come up after docker start"
HOST_SHA_RESTART=$(conf_sha "$NAME_HOST")
[ "$HOST_SHA_RESTART" = "$HOST_SHA" ] \
  || fail "host conf sha256 changed across docker stop/start: $HOST_SHA -> $HOST_SHA_RESTART"
check_interface "$NAME_HOST"

step "17. после restart: новый вход, GET /server — ConfigOK без клика инициализации"
code=$(curl -s -o /dev/null -w '%{http_code}' -c "$COOKIES_HOST_RESTART" -b "$COOKIES_HOST_RESTART" \
  -X POST "$BASE_HOST/login" \
  --data-urlencode "username=e2eadmin" --data-urlencode "password=CorrectHorseBattery9!")
[ "$code" = 303 ] || fail "POST /login after restart = $code, want 303"
page=$(get "$BASE_HOST" "$COOKIES_HOST_RESTART" /server)
echo "$page" | grep -qF '>Найден<' || fail "GET /server after restart lacks the ConfigOK chip"
if echo "$page" | grep -qF 'id="server-init"'; then
  fail "init section rendered after restart with existing host conf"
fi

step "18. значения ключей отсутствуют в docker logs (host)"
check_no_secrets_in_logs "$NAME_HOST"

step "19. docker stop host-инстанса → ExitCode=0"
stop0 "$NAME_HOST"

echo
echo "E2E Stage 7 (button init): ALL PASSED"
