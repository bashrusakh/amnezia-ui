#!/usr/bin/env bash
# E2E-проверка пакета 4.1 (настройки сервера) в живом контейнере.
#
# Использует СОБСТВЕННЫЕ ресурсы: образ amnezia-ui-pkg41:e2e, контейнер
# amnezia-ui-pkg41-e2e, volume amnezia-ui-pkg41-e2e-state, HTTP-порт 18101 и
# UDP-порт 55445 (занятые берутся только свободные). Живые контейнеры
# amnezia-ui и amnezia-ui-preview и их volume НЕ трогаются.
#
# Сценарий (ТЗ §5, §5.1, §15.6/15.7, §16.9):
#   build → запуск scripts/run-container.sh + init-container.sh с ОДНИМ
#   AWG_SERVER_PORT (порт маппинга = ListenPort, отклонение №10) → bootstrap →
#   endpoint как настройка панели → создание клиента →
#   класс (а): Jc/S1–S4/тоглы/ListenPort применяются живьём (awg show) →
#   класс (б): MTU → контролируемый перезапуск (ifindex сменился, ровно 8
#   firewall-правил без дублей, клиентские peer целы, .conf байт-в-байт) →
#   политика подсети и валидация → регенерация HPK (подтверждение, событие,
#   flash-предупреждение, перевыдача конфигов) → события журнала →
#   секретов в docker logs нет → docker stop ExitCode=0.
set -euo pipefail

IMG=amnezia-ui-pkg41:e2e
NAME=amnezia-ui-pkg41-e2e
VOL=amnezia-ui-pkg41-e2e-state
PORT=18101
AWG_SERVER_PORT=55445          # один и тот же порт: -p и ListenPort
BASE="http://127.0.0.1:${PORT}"
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
WORK=$(mktemp -d /tmp/opencode/e2e-stage4.XXXXXX)
COOKIES=$WORK/cookies.txt
CONF=/opt/amnezia/awg/awg0.conf

cleanup() {
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  docker volume rm -f "$VOL" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
step() { printf '\n=== %s\n' "$*"; }
post() { # post <path> [fields...]
  local path=$1; shift
  curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES" -c "$COOKIES" -X POST "$BASE$path" "$@"
}
get() { curl -s -b "$COOKIES" -c "$COOKIES" "$BASE$1"; }
exec_c() { docker exec "$NAME" "$@"; }
conf_sha() { exec_c sha256sum "$CONF" | cut -d' ' -f1; }
ifindex() { exec_c ip -o link show dev awg0 | cut -d: -f1 | tr -d ' '; }
mtu_now() { exec_c ip -o link show dev awg0 | sed -n 's/.* mtu \([0-9]*\) .*/\1/p'; }
listen_port_now() { exec_c awg show awg0 listen-port | tr -d '\n'; }
show_val() { # show_val "jc" → значение строки "  jc: 7" из `awg show awg0`
  exec_c awg show awg0 | sed -n "s/^ *$1: *//p" | head -1
}
fw_rules() { # "6 2" — filter: все добавленные (-A); nat: только MASQUERADE
  # В nat `^-A` хрупок: на user-defined сетях Docker добавляет ~6 служебных
  # правил DNS (DOCKER_OUTPUT/DNAT/SNAT) — считаем именно MASQUERADE (оф. 2).
  exec_c bash -c 'iptables -S | grep -c "^-A" || true; iptables -t nat -S | grep -c MASQUERADE || true' | tr '\n' ' '
}

step "1. сборка образа"
docker build -t "$IMG" "$ROOT" >/dev/null

step "2. запуск scripts/run-container.sh сAWG_SERVER_PORT=$AWG_SERVER_PORT"
docker volume create "$VOL" >/dev/null
IMAGE=$IMG CONTAINER_NAME=$NAME STATE_VOLUME=$VOL \
  PANEL_HTTP_PORT="127.0.0.1:${PORT}" AWG_SERVER_PORT=$AWG_SERVER_PORT \
  "$ROOT/scripts/run-container.sh" >/dev/null

step "3. инициализация scripts/init-container.sh с тем же AWG_SERVER_PORT"
AWG_SERVER_PORT=$AWG_SERVER_PORT CONTAINER_NAME=$NAME "$ROOT/scripts/init-container.sh"

step "4. ожидание панели"
up=0
for _ in $(seq 1 60); do
  if curl -sf "$BASE/status" >/dev/null 2>&1; then up=1; break; fi
  sleep 0.5
done
[ "$up" = 1 ] || fail "panel did not come up"

step "5. согласованность порта: маппинг docker == ListenPort awg0"
# Одна переменная AWG_SERVER_PORT обязана определять и публикацию, и ListenPort
# (отклонение №10, docs/integration-decisions.md §2): если маппинг сделан на
# другой порт, docker port <AWG_SERVER_PORT>/udp не найдёт публикации.
HOSTP=$(docker port "$NAME" "${AWG_SERVER_PORT}/udp" 2>/dev/null | head -1 | sed 's/.*://' || true)
[ -n "$HOSTP" ] || fail "container port ${AWG_SERVER_PORT}/udp is not published"
LISTEN=$(listen_port_now)
echo "published host port=$HOSTP listen_port=$LISTEN"
[ "$HOSTP" = "$AWG_SERVER_PORT" ] || fail "published host port $HOSTP != $AWG_SERVER_PORT"
[ "$LISTEN" = "$AWG_SERVER_PORT" ] || fail "ListenPort $LISTEN != $AWG_SERVER_PORT"

step "6. первичная настройка панели"
TOKEN=$(exec_c /opt/amnezia/bin/awg-panel bootstrap-token)
code=$(curl -s -o /dev/null -w '%{http_code}' -c "$COOKIES" -b "$COOKIES" -X POST "$BASE/setup" \
  --data-urlencode "token=$TOKEN" \
  --data-urlencode "username=e2eadmin" \
  --data-urlencode "password=CorrectHorseBattery9!" \
  --data-urlencode "confirm=CorrectHorseBattery9!")
[ "$code" = 303 ] || fail "POST /setup = $code, want 303"

step "7. endpoint — настройка панели (POST /server/basic), затем клиент"
code=$(curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES" -c "$COOKIES" -X POST "$BASE/server/basic" \
  --data-urlencode "listen_port=$AWG_SERVER_PORT" \
  --data-urlencode "address=10.8.1.0/24" \
  --data-urlencode "mtu=" \
  --data-urlencode "dns=8.8.8.8, 8.8.4.4" \
  --data-urlencode "endpoint=127.0.0.1")
[ "$code" = 303 ] || fail "POST /server/basic (endpoint) = $code, want 303"

code=$(curl -s -o /dev/null -w '%{http_code}' -D "$WORK/h.txt" -b "$COOKIES" -c "$COOKIES" \
  -X POST "$BASE/clients" --data-urlencode "name=alice")
[ "$code" = 303 ] || fail "POST /clients = $code, want 303"
ALICE=$(awk 'tolower($1)=="x-client-id:"{print $2}' "$WORK/h.txt" | tr -d '\r')
[ ${#ALICE} -eq 16 ] || fail "alice id = '$ALICE'"

get "/clients/$ALICE/conf" > "$WORK/alice.conf"
grep -q "Endpoint = 127.0.0.1:$AWG_SERVER_PORT" "$WORK/alice.conf" || fail "endpoint missing in client conf"
HPK_BEFORE=$(exec_c awk -F' = ' '/^HeaderProtectionKey/{print $2}' "$CONF" | tr -d '\n')
grep -qF "HeaderProtectionKey = $HPK_BEFORE" "$WORK/alice.conf" || fail "HPK missing in client conf"
CONF_BEFORE=$(conf_sha)
IFINDEX_BEFORE=$(ifindex)
FW_BEFORE=$(fw_rules)
echo "before: ifindex=$IFINDEX_BEFORE fw=[$FW_BEFORE] conf=$CONF_BEFORE"

step "8. класс (а): Jc/S1–S4/тоглы применяются живьём (awg show)"
ADV=$(get /server)  # страница рендерится (200)
echo "$ADV" | grep -Eq "Advanced AWG 3.x|Дополнительные параметры AWG 3.x" || fail "server page does not render advanced section"

advanced_post() { # advanced_post <Jc> <S1> <RandomTrailers> [extra...]
  local jc=$1 s1=$2 rt=$3; shift 3
  curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES" -c "$COOKIES" -X POST "$BASE/server/advanced" \
    --data-urlencode "Jc=$jc" \
    --data-urlencode "Jmin=10" \
    --data-urlencode "Jmax=30" \
    --data-urlencode "S1=$s1" \
    --data-urlencode "S2=$s1" \
    --data-urlencode "S3=$s1" \
    --data-urlencode "S4=$s1" \
    --data-urlencode "H1=1" \
    --data-urlencode "H2=2" \
    --data-urlencode "H3=3" \
    --data-urlencode "H4=4" \
    --data-urlencode "I1=<r 2><b 0x858000010001000000000669636c6f756403636f6d0000010001c00c000100010000105a00044d583737>" \
    --data-urlencode "I2=" --data-urlencode "I3=" --data-urlencode "I4=" --data-urlencode "I5=" \
    --data-urlencode "ContentPaddingAddition=10-100" \
    --data-urlencode "RekeyAfterTime=100-120" \
    --data-urlencode "RekeyTimeout=3-7" \
    --data-urlencode "RejectAfterTime=150-180" \
    --data-urlencode "KeepaliveTimeout=5-15" \
    --data-urlencode "MaxHandshakeAttempts=15-20" \
    --data-urlencode "RandomTrailers=$rt" \
    --data-urlencode "DisableCookies=on" \
    "$@"
}

# Shared padding changes must be rejected before touching config/runtime.
ADV_BEFORE=$(conf_sha)
S1_BEFORE=$(show_val s1)
[ "$S1_BEFORE" != "13" ] || fail "fixture must start with S1 different from 13"
code=$(advanced_post 7 13 off)
[ "$code" = 200 ] || fail "unacknowledged advanced change = $code, want 200"
[ "$(conf_sha)" = "$ADV_BEFORE" ] || fail "unacknowledged advanced change wrote config"
[ "$(show_val s1)" = "$S1_BEFORE" ] || fail "unacknowledged advanced change touched runtime"
code=$(advanced_post 7 13 off --data-urlencode "compatibility_ack=1")
[ "$code" = 303 ] || fail "POST /server/advanced (Jc/S1/toggle) = $code, want 303"
[ "$(show_val jc)" = "7" ] || fail "awg show does not reflect Jc=7 (got '$(show_val jc)')"
[ "$(show_val s1)" = "13" ] || fail "awg show does not reflect S1=13 (got '$(show_val s1)')"
[ "$(show_val s4)" = "13" ] || fail "awg show does not reflect S4=13 (got '$(show_val s4)')"
[ "$(show_val "random trailers")" = "off" ] || fail "awg show does not reflect RandomTrailers=off"
[ "$(ifindex)" = "$IFINDEX_BEFORE" ] || fail "advanced apply must not recreate the interface"
echo "ok: live apply via syncconf (jc=7, s1=s4=13, random trailers off)"

step "9. валидация: booleans строго on/off, смена подсети отклоняется"
code=$(advanced_post 7 13 1)
[ "$code" = 200 ] || fail "RandomTrailers=1 must be rejected with 200, got $code"
exec_c grep -q "^RandomTrailers = off$" "$CONF" || fail "config changed by rejected advanced post"

code=$(curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES" -c "$COOKIES" -X POST "$BASE/server/basic" \
  --data-urlencode "listen_port=$AWG_SERVER_PORT" \
  --data-urlencode "address=10.9.9.1/24" \
  --data-urlencode "mtu=" \
  --data-urlencode "dns=8.8.8.8, 8.8.4.4" \
  --data-urlencode "endpoint=127.0.0.1")
[ "$code" = 200 ] || fail "subnet change must be rejected with 200, got $code"
exec_c grep -q "^Address = 10.8.1.0/24$" "$CONF" || fail "address changed by rejected post"

step "10. класс (а): ListenPort меняется живьём"
code=$(curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES" -c "$COOKIES" -X POST "$BASE/server/basic" \
  --data-urlencode "listen_port=55446" \
  --data-urlencode "address=10.8.1.0/24" \
  --data-urlencode "mtu=" \
  --data-urlencode "dns=8.8.8.8, 8.8.4.4" \
  --data-urlencode "endpoint=127.0.0.1")
[ "$code" = 303 ] || fail "ListenPort apply = $code, want 303"
[ "$(listen_port_now)" = "55446" ] || fail "listen port not applied live: $(listen_port_now)"
# Возвращаем порт к опубликованному (публикуются только значения, заданные при запуске).
code=$(curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES" -c "$COOKIES" -X POST "$BASE/server/basic" \
  --data-urlencode "listen_port=$AWG_SERVER_PORT" \
  --data-urlencode "address=10.8.1.0/24" \
  --data-urlencode "mtu=" \
  --data-urlencode "dns=8.8.8.8, 8.8.4.4" \
  --data-urlencode "endpoint=127.0.0.1")
[ "$code" = 303 ] || fail "ListenPort restore = $code, want 303"
[ "$(listen_port_now)" = "$AWG_SERVER_PORT" ] || fail "listen port not restored"

step "11. класс (б): MTU требует подтверждения и даёт контролируемый перезапуск"
# Снимок .conf ПЕРЕД перезапуском: сравнение должно переживать только
# пересоздание интерфейса (правки Advanced из шага 8 уже применены).
get "/clients/$ALICE/conf" > "$WORK/alice_pre.conf"
code=$(curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES" -c "$COOKIES" -X POST "$BASE/server/basic" \
  --data-urlencode "listen_port=$AWG_SERVER_PORT" \
  --data-urlencode "address=10.8.1.0/24" \
  --data-urlencode "mtu=1400" \
  --data-urlencode "dns=8.8.8.8, 8.8.4.4" \
  --data-urlencode "endpoint=127.0.0.1")
[ "$code" = 200 ] || fail "MTU without restart_ack = $code, want 200"
if exec_c grep -q "^MTU" "$CONF"; then fail "MTU written without acknowledgement"; fi

code=$(curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES" -c "$COOKIES" -X POST "$BASE/server/basic" \
  --data-urlencode "listen_port=$AWG_SERVER_PORT" \
  --data-urlencode "address=10.8.1.0/24" \
  --data-urlencode "mtu=1400" \
  --data-urlencode "dns=8.8.8.8, 8.8.4.4" \
  --data-urlencode "endpoint=127.0.0.1" \
  --data-urlencode "restart_ack=1")
[ "$code" = 303 ] || fail "MTU with restart_ack = $code, want 303"
[ "$(mtu_now)" = "1400" ] || fail "MTU not applied by restart: $(mtu_now)"
IFINDEX_AFTER=$(ifindex)
[ "$IFINDEX_AFTER" != "$IFINDEX_BEFORE" ] || fail "interface was not recreated (ifindex $IFINDEX_AFTER)"
FW_AFTER=$(fw_rules)
echo "after restart: ifindex=$IFINDEX_AFTER fw=[$FW_AFTER]"
[ "$FW_AFTER" = "$FW_BEFORE" ] || fail "firewall rules changed: [$FW_BEFORE] → [$FW_AFTER]"
FILTER=$(echo "$FW_AFTER" | awk '{print $1}'); NAT=$(echo "$FW_AFTER" | awk '{print $2}')
[ "$FILTER" = 6 ] && [ "$NAT" = 2 ] || fail "want exactly 6 filter + 2 nat rules, got $FILTER + $NAT"

# Клиентские peer целы: тот же pubkey, тот же .conf байт-в-байт.
PEERS=$(exec_c awg show awg0 peers | grep -c . || true)
[ "$PEERS" = 1 ] || fail "peers after restart = $PEERS, want 1"
get "/clients/$ALICE/conf" > "$WORK/alice2.conf"
cmp -s "$WORK/alice_pre.conf" "$WORK/alice2.conf" || fail "client .conf changed across interface restart"
echo "conf after restart: $(conf_sha)"
echo "ok: controlled restart (mtu=1400, 8 firewall rules intact, peer and .conf byte-identical)"

step "12. регенерация HPK: только с подтверждением, событие + предупреждение"
code=$(post "/server/hpk")
[ "$code" = 200 ] || fail "HPK without confirm = $code, want 200"
[ "$(exec_c awk -F' = ' '/^HeaderProtectionKey/{print $2}' "$CONF" | tr -d '\n')" = "$HPK_BEFORE" ] \
  || fail "HPK changed without confirmation"

code=$(curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES" -c "$COOKIES" -X POST "$BASE/server/hpk" \
  --data-urlencode "confirm=regenerate")
[ "$code" = 303 ] || fail "POST /server/hpk = $code, want 303"
HPK_AFTER=$(exec_c awk -F' = ' '/^HeaderProtectionKey/{print $2}' "$CONF" | tr -d '\n')
[ -n "$HPK_AFTER" ] || fail "HPK missing after regeneration"
[ "$HPK_AFTER" != "$HPK_BEFORE" ] || fail "HPK did not change"
[ "$(show_val "header protection key")" = "$HPK_AFTER" ] || fail "new HPK not applied to the interface"
# Выданный ранее конфиг устарел: клиент обязан перевыпустить (§12.5).
get "/clients/$ALICE/conf" > "$WORK/alice3.conf"
grep -qF "HeaderProtectionKey = $HPK_AFTER" "$WORK/alice3.conf" || fail "new HPK not exported"
if cmp -s "$WORK/alice_pre.conf" "$WORK/alice3.conf"; then fail "issued config must change after HPK regeneration"; fi
# Flash-предупреждение видно после перехода.
get /server | grep -q "HeaderProtectionKey обновлён" || fail "hpk flash warning missing"
echo "ok: HPK regenerated with confirmation; issued configs require reissue"

step "13. события журнала (тип ↔ ключ event.<Type>)"
DASH=$(get /dashboard)
echo "$DASH" | grep -q "Применены настройки сервера" || fail "server_settings_applied event missing"
echo "$DASH" | grep -q "Интерфейс awg0 перезапущен" || fail "interface_restarted event missing"
echo "$DASH" | grep -q "Обновлён HeaderProtectionKey" || fail "hpk_regenerated event missing"
echo "ok: events rendered localized on the dashboard"

step "14. секреты отсутствуют в docker logs"
docker logs "$NAME" > "$WORK/logs.txt" 2>&1 || true
SERVER_PRIV=$(exec_c cat /opt/amnezia/awg/wireguard_server_private_key.key | tr -d '\n')
for secret in "$SERVER_PRIV" "$HPK_BEFORE" "$HPK_AFTER" "PrivateKey =" "HeaderProtectionKey = " "vpn://"; do
  if grep -qF -- "$secret" "$WORK/logs.txt"; then
    fail "secret leaked into docker logs: ${secret:0:12}…"
  fi
done
echo "ok: no keys/HPK/configs in logs"

step "15. docker stop → ExitCode=0"
docker stop "$NAME" >/dev/null
exit_code=$(docker inspect --format '{{.State.ExitCode}}' "$NAME")
[ "$exit_code" = 0 ] || fail "ExitCode=$exit_code, want 0"

echo
echo "E2E Stage 4.1: ALL PASSED"
