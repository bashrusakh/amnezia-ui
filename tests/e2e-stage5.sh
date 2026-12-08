#!/usr/bin/env bash
# E2E-проверка пакета 5.1 (ограничения скорости/объёма и мониторинг) в живом
# контейнере.
#
# Использует СОБСТВЕННЫЕ ресурсы: образ amnezia-ui-pkg51:e2e, контейнеры
# amnezia-ui-pkg51-e2e (сервер) и amnezia-ui-pkg51-client (VPN-клиент из
# ВЫДАННОГО панелью .conf), volume amnezia-ui-pkg51-e2e-state, HTTP-порт 18105
# и UDP-порт 55455. Живые контейнеры amnezia-ui / amnezia-ui-preview и их
# volume НЕ трогаются.
#
# Сценарий (ТЗ §6, §10, §15.8–15.12):
#   build → run-container + init-container → bootstrap → endpoint = IP сервера →
#   клиент alice → клиентский контейнер поднимает выданный .conf →
#   1) Download 5 Mbit реально ограничивает: 10 MiB ≥ 12 c (без лимита < 1 c);
#   2) смена лимита до 50 Mbit БЕЗ пересоздания клиента (.conf байт-в-байт,
#      peer цел, ровно 1 класс/1 фильтр) → те же 10 MiB ≤ 8 c; повторные
#      смены в живом ядре не плодят дубли (1/1/1 после каждой);
#   3) Upload 3 Mbit: 2 MiB ≥ 4 c (ingress → IFB);
#   4) квота 0.001 GB: перенос → автоотключение (peer исчез, событие), ручное
#      восстановление возвращает peer (счётчики не трогаются);
#   5) tc восстанавливается после awg-quick down/up тиком ≤12 c (событие);
#   6) tc восстанавливается после docker restart (стартовый тик);
#   7) firewall ровно 6 filter + 2 MASQUERADE до/после всех операций;
#   8) события журнала → docker stop ExitCode=0.
set -euo pipefail

IMG=amnezia-ui-pkg51:e2e
NAME=amnezia-ui-pkg51-e2e
CLIENT=amnezia-ui-pkg51-client
VOL=amnezia-ui-pkg51-e2e-state
PORT=18105
AWG_SERVER_PORT=55455
BASE="http://127.0.0.1:${PORT}"
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
WORK=$(mktemp -d /tmp/opencode/e2e-stage5.XXXXXX)
COOKIES=$WORK/cookies.txt
CONF=/opt/amnezia/awg/awg0.conf

cleanup() {
  docker rm -f "$CLIENT" >/dev/null 2>&1 || true
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  docker volume rm -f "$VOL" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
step() { printf '\n=== %s\n' "$*"; }

get() { curl -s -b "$COOKIES" -c "$COOKIES" "$BASE$1"; }
postform() { # postform <path> key=value... → http-код
  local path=$1; shift
  local args=()
  local kv
  for kv in "$@"; do args+=(--data-urlencode "$kv"); done
  curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES" -c "$COOKIES" -X POST "$BASE$path" "${args[@]}"
}
login() { # SCS-сессии in-memory: после docker restart нужен новый вход
  local code
  code=$(curl -s -o /dev/null -w '%{http_code}' -c "$COOKIES" -b "$COOKIES" -X POST "$BASE/login" \
    --data-urlencode "username=e2eadmin" --data-urlencode "password=CorrectHorseBattery9!")
  [ "$code" = 303 ] || fail "POST /login = $code, want 303"
}
exec_s() { docker exec "$NAME" "$@"; }
exec_c() { docker exec "$CLIENT" "$@"; }

# fw: filter — все добавленные правила; nat — только MASQUERADE (оф. 2; в nat
# «^-A» хрупок из-за служебных правил Docker DNS на user-defined сетях).
fw_rules() {
  exec_s bash -c 'iptables -S | grep -c "^-A" || true; iptables -t nat -S | grep -c MASQUERADE || true' | tr '\n' ' '
}
assert_fw() { # assert_fw <label> <got>
  local label=$1 got=$2 filter nat
  filter=$(echo "$got" | awk '{print $1}')
  nat=$(echo "$got" | awk '{print $2}')
  [ "$filter" = 6 ] && [ "$nat" = 2 ] || fail "$label: want 6 filter + 2 MASQUERADE, got [$got]"
}
peer_count() { exec_s awg show awg0 peers 2>/dev/null | grep -c . || true; }
class_count() { exec_s bash -c "tc class show dev $1 2>/dev/null | grep -c '^class htb'" || true; }
fh_count() { # fh_count <dev> <parent> — реальные фильтры (заголовок ht не считается)
  exec_s bash -c "tc filter show dev $1 parent $2 2>/dev/null | grep -c 'fh 800::'" || true
}
assert_chain_ones() { # ровно 1 класс и 1 фильтр на каждую цепочку клиента (§6.4)
  [ "$(class_count awg0)" = 1 ] || fail "awg0 classes = $(class_count awg0), want 1"
  [ "$(fh_count awg0 '1:')" = 1 ] || fail "awg0 classify filters = $(fh_count awg0 '1:'), want 1"
  [ "$(fh_count awg0 'ffff:')" = 1 ] || fail "redirect filters = $(fh_count awg0 'ffff:'), want 1"
  [ "$(fh_count awg0ifb0 '1:')" = 1 ] || fail "ifb classify filters = $(fh_count awg0ifb0 '1:'), want 1"
}
peers_gone() { [ "$(peer_count)" = 0 ]; }
chain_present() { [ "$(class_count awg0)" = 1 ]; }
start_sink() { # приёмник в контейнере <сервер|клиент>, порт 5201
  docker exec "$1" pkill -f 'nc -l' >/dev/null 2>&1 || true
  docker exec -d "$1" bash -c 'nc -l -p 5201 > /dev/null'
  sleep 0.5
}
send_mib() { # send_mib <контейнер-отправитель> <dst-ip> <MiB> → секунды (нет лимита/лимит — видно по времени)
  local cn=$1 dst=$2 mib=$3 t0 t1
  t0=$(docker exec "$cn" date +%s)
  docker exec "$cn" bash -c "dd if=/dev/zero bs=1M count=$mib 2>/dev/null | nc -w 120 $dst 5201"
  t1=$(docker exec "$cn" date +%s)
  echo $((t1 - t0))
}
wait_for() { # wait_for <секунд> <команда...> — ретраи до успеха
  local secs=$1; shift
  local i
  for i in $(seq 1 "$secs"); do
    if "$@" >/dev/null 2>&1; then return 0; fi
    sleep 1
  done
  return 1
}
ping_ok() { exec_s ping -c 1 -W 2 "$ALICE_IP" >/dev/null 2>&1; }

step "1. сборка образа"
docker build -t "$IMG" "$ROOT" >/dev/null

step "2. запуск scripts/run-container.sh (собственные ресурсы)"
docker volume create "$VOL" >/dev/null
IMAGE=$IMG CONTAINER_NAME=$NAME STATE_VOLUME=$VOL \
  PANEL_HTTP_PORT="127.0.0.1:${PORT}" AWG_SERVER_PORT=$AWG_SERVER_PORT \
  "$ROOT/scripts/run-container.sh" >/dev/null

step "3. инициализация scripts/init-container.sh"
AWG_SERVER_PORT=$AWG_SERVER_PORT CONTAINER_NAME=$NAME "$ROOT/scripts/init-container.sh"

step "4. ожидание панели"
up=0
for _ in $(seq 1 60); do
  if curl -sf "$BASE/status" >/dev/null 2>&1; then up=1; break; fi
  sleep 0.5
done
[ "$up" = 1 ] || fail "panel did not come up"
LISTEN=$(exec_s awg show awg0 listen-port | tr -d '\n')
[ "$LISTEN" = "$AWG_SERVER_PORT" ] || fail "ListenPort $LISTEN != $AWG_SERVER_PORT"

step "5. первичная настройка панели"
TOKEN=$(exec_s /opt/amnezia/bin/awg-panel bootstrap-token)
code=$(curl -s -o /dev/null -w '%{http_code}' -c "$COOKIES" -b "$COOKIES" -X POST "$BASE/setup" \
  --data-urlencode "token=$TOKEN" \
  --data-urlencode "username=e2eadmin" \
  --data-urlencode "password=CorrectHorseBattery9!" \
  --data-urlencode "confirm=CorrectHorseBattery9!")
[ "$code" = 303 ] || fail "POST /setup = $code, want 303"

step "6. firewall-базовая линия (§15: 6 filter + 2 MASQUERADE)"
FW0=$(fw_rules)
assert_fw "baseline" "$FW0"
echo "fw=[$FW0]"

step "7. endpoint = IP сервера в сети docker (для выдаваемого .conf)"
SRV_IP=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' "$NAME" | awk '{print $1}')
[ -n "$SRV_IP" ] || fail "server container has no IP"
code=$(postform /server/basic "listen_port=$AWG_SERVER_PORT" "address=10.8.1.0/24" \
  "mtu=" "dns=8.8.8.8, 8.8.4.4" "endpoint=$SRV_IP")
[ "$code" = 303 ] || fail "POST /server/basic (endpoint) = $code, want 303"

step "8. клиент alice и выданный панелью .conf"
code=$(curl -s -o /dev/null -w '%{http_code}' -D "$WORK/h.txt" -b "$COOKIES" -c "$COOKIES" \
  -X POST "$BASE/clients" --data-urlencode "name=alice")
[ "$code" = 303 ] || fail "POST /clients = $code, want 303"
ALICE=$(awk 'tolower($1)=="x-client-id:"{print $2}' "$WORK/h.txt" | tr -d '\r')
[ ${#ALICE} -eq 16 ] || fail "alice id = '$ALICE'"
get "/clients/$ALICE/conf" > "$WORK/alice.conf"
grep -q "Endpoint = $SRV_IP:$AWG_SERVER_PORT" "$WORK/alice.conf" || fail "endpoint missing in .conf"
ALICE_IP=$(sed -n 's/^Address = \([0-9.]*\)\/32$/\1/p' "$WORK/alice.conf")
[ -n "$ALICE_IP" ] || fail "client Address not parsed from .conf"
SRVVPN=$(exec_s bash -c "sed -n 's/^Address = \([0-9.]*\)\/24$/\1/p' $CONF")
[ -n "$SRVVPN" ] || fail "server Address not parsed"
echo "alice=$ALICE ip=$ALICE_IP server_vpn=$SRVVPN"

step "9. клиентский контейнер: туннель из ВЫДАННОГО конфига"
docker run -d --name "$CLIENT" \
  --privileged --cap-add NET_ADMIN --cap-add SYS_MODULE \
  -v /lib/modules:/lib/modules \
  --sysctl="net.ipv4.conf.all.src_valid_mark=1" \
  --entrypoint bash "$IMG" -c "sleep 86400" >/dev/null
docker exec -i "$CLIENT" bash -c 'cat > /tmp/alice.conf' < "$WORK/alice.conf"
# DNS в контейнере задаёт docker: строка клиентскому wg-quick не нужна
# (клиентская установка, как правка AllowedIPs в README).
exec_c sed -i '/^DNS/d' /tmp/alice.conf
if ! exec_c awg-quick up /tmp/alice.conf; then
  exec_c awg show all || true
  fail "awg-quick up failed in the client container"
fi
wait_for 40 ping_ok || fail "tunnel is down (ping $ALICE_IP)"
echo "tunnel up: $(exec_s ping -c 1 -W 2 "$ALICE_IP" | tail -1)"

step "10. Download 5 Mbit реально ограничивает (§6.1, §15.8)"
code=$(postform "/clients/$ALICE/limits" "down_mbps=5" "up_mbps=3")
[ "$code" = 303 ] || fail "POST limits (5/3) = $code, want 303"
exec_s tc qdisc show dev awg0 | grep -q "htb 1: root" || fail "HTB root missing on awg0"
exec_s tc qdisc show dev awg0 | grep -q "ingress" || fail "ingress qdisc missing on awg0"
assert_chain_ones
# txqueuelen IFB выставлен в ШАГЕ ПРИМЕНЕНИЯ (измеренный факт: дефолт 32 дропает)
exec_s ip -o link show dev awg0ifb0 | grep -q "qlen 200" || fail "ifb txqueuelen != 200"
start_sink "$CLIENT"
DL_LIM=$(send_mib "$NAME" "$ALICE_IP" 10)
echo "download 10 MiB @5Mbit: ${DL_LIM}s"
[ "$DL_LIM" -ge 12 ] || fail "10 MiB at 5 Mbit took ${DL_LIM}s (<12s — лимит не ограничивает)"

step "11. смена лимита без пересоздания клиента (§6.1)"
CONF_SHA=$(exec_s sha256sum "$CONF" | cut -d' ' -f1)
code=$(postform "/clients/$ALICE/limits" "down_mbps=50" "up_mbps=3")
[ "$code" = 303 ] || fail "POST limits (50/3) = $code, want 303"
get "/clients/$ALICE/conf" > "$WORK/alice2.conf"
cmp -s "$WORK/alice.conf" "$WORK/alice2.conf" || fail ".conf changed by a limits edit"
[ "$(exec_s sha256sum "$CONF" | cut -d' ' -f1)" = "$CONF_SHA" ] || fail "server conf changed"
[ "$(peer_count)" = 1 ] || fail "peer count = $(peer_count), want 1 (peer not recreated)"
exec_s tc class show dev awg0 | grep -q "rate 50Mbit" || fail "class rate not updated to 50Mbit"
get /dashboard | grep -q "Изменены лимиты скорости" || fail "limits_changed event missing"
assert_chain_ones
# живая идемпотентность: повторные смены не плодят дубли
for rate in 30 50; do
  code=$(postform "/clients/$ALICE/limits" "down_mbps=$rate" "up_mbps=3")
  [ "$code" = 303 ] || fail "POST limits ($rate) = $code, want 303"
  assert_chain_ones
done
start_sink "$CLIENT"
DL_HI=$(send_mib "$NAME" "$ALICE_IP" 10)
echo "download 10 MiB @50Mbit: ${DL_HI}s"
[ "$DL_HI" -le 8 ] || fail "10 MiB at 50 Mbit took ${DL_HI}s (>8s — смена лимита не применилась)"

step "12. Upload 3 Mbit (ingress → IFB, §6.1)"
code=$(postform "/clients/$ALICE/limits" "down_mbps=50" "up_mbps=3")
[ "$code" = 303 ] || fail "POST limits (50/3) = $code, want 303"
assert_chain_ones
start_sink "$NAME"
UL=$(send_mib "$CLIENT" "$SRVVPN" 4)
echo "upload 4 MiB @3Mbit: ${UL}s"
[ "$UL" -ge 6 ] || fail "4 MiB upload at 3 Mbit took ${UL}s (<6s — upload-лимит не ограничивает)"

step "13. квота копится и автоотключает (§6.2, §15.9)"
code=$(postform "/clients/$ALICE/quota" "quota_gb=0.001" "period=daily")
[ "$code" = 303 ] || fail "POST quota = $code, want 303"
start_sink "$CLIENT"
# 3 MiB > квоты (0.001 GB = 1 MB): отключение происходит на ближайшем тике,
# поэтому обрыв переноса посреди тика допустим (семантика автоотключения).
send_mib "$NAME" "$ALICE_IP" 3 >/dev/null || true
wait_for 15 peers_gone || fail "quota did not auto-disable the peer"
get /dashboard | grep -q "квота исчерпана" || fail "quota_exceeded event missing on dashboard"
echo "peer auto-disabled by quota"

step "14. ручное восстановление доступа (§6.2)"
code=$(postform "/clients/$ALICE/quota/restore")
[ "$code" = 303 ] || fail "POST quota/restore = $code, want 303"
[ "$(peer_count)" = 1 ] || fail "peer not restored (count=$(peer_count))"
get /dashboard | grep -q "Доступ восстановлен вручную" || fail "client_restored event missing"
wait_for 40 ping_ok || fail "tunnel not working after restore"

step "15. восстановление tc после awg-quick down/up (§6.4, §15.11)"
exec_s awg-quick down "$CONF" >/dev/null 2>&1 || true
exec_s awg-quick up "$CONF" >/dev/null 2>&1 || fail "awg-quick up failed"
[ "$(class_count awg0)" = 0 ] || fail "qdisc must vanish with the recreated interface"
RESTORED_BEFORE=$(get /dashboard | grep -c "Восстановлены tc-правила" || true)
wait_for 15 chain_present || fail "tc chain not restored after awg-quick down/up"
assert_chain_ones
exec_s ip -o link show dev awg0ifb0 | grep -q "qlen 200" || fail "ifb queue lost after restore"
RESTORED_AFTER=$(get /dashboard | grep -c "Восстановлены tc-правила" || true)
[ "$RESTORED_AFTER" -gt "$RESTORED_BEFORE" ] || fail "tc_restored event missing after down/up"
FW1=$(fw_rules)
assert_fw "after awg-quick down/up" "$FW1"
wait_for 40 ping_ok || fail "tunnel not working after interface recreation"
start_sink "$CLIENT"
DL2=$(send_mib "$NAME" "$ALICE_IP" 10)
echo "download after restore @50Mbit: ${DL2}s"
[ "$DL2" -le 8 ] || fail "limit not effective after restore (${DL2}s)"

step "16. восстановление после docker restart (§15.10/§15.11)"
RESTORED_BEFORE=$(get /dashboard | grep -c "Восстановлены tc-правила" || true)
docker restart "$NAME" >/dev/null
up=0
for _ in $(seq 1 60); do
  if curl -sf "$BASE/status" >/dev/null 2>&1; then up=1; break; fi
  sleep 0.5
done
[ "$up" = 1 ] || fail "panel did not come up after restart"
# Стартовый тик восстанавливает цепочку ДО открытия HTTP, поэтому chain_present
# должен быть уже выполнен; wait — страховка.
login
wait_for 25 chain_present || fail "tc chain not restored after docker restart"
assert_chain_ones
RESTORED_AFTER=$(get /dashboard | grep -c "Восстановлены tc-правила" || true)
[ "$RESTORED_AFTER" -gt "$RESTORED_BEFORE" ] || fail "startup tc_restored event missing"
FW2=$(fw_rules)
assert_fw "after docker restart" "$FW2"
[ "$(peer_count)" = 1 ] || fail "peer lost after docker restart"
wait_for 40 ping_ok || fail "tunnel not working after docker restart"

step "17. журнал событий (тип ↔ ключ event.<Type>, §13.5)"
# Дашборд отдаёт 10 последних событий: сверяем свежие (limits_changed — в шаге 11).
DASH=$(get /dashboard)
echo "$DASH" | grep -q "квота исчерпана" || fail "quota_exceeded event missing"
echo "$DASH" | grep -q "Доступ восстановлен вручную" || fail "client_restored event missing"
echo "$DASH" | grep -q "Восстановлены tc-правила" || fail "tc_restored event missing"
echo "ok: events rendered localized on the dashboard"

step "18. monitoring: страница и фрагмент (§14)"
get /monitoring | grep -q "<title>" || fail "monitoring page does not render"
get /monitoring/fragment | grep -q 'id="mon-poll-state"' || fail "monitoring fragment missing poll state"
get /monitoring/fragment | grep -q "data-id=\"$ALICE\"" || fail "monitoring fragment misses the client"

step "19. docker stop → ExitCode=0"
docker stop "$NAME" >/dev/null
exit_code=$(docker inspect --format '{{.State.ExitCode}}' "$NAME")
[ "$exit_code" = 0 ] || fail "ExitCode=$exit_code, want 0"

echo
echo "E2E Stage 5.1: ALL PASSED"
