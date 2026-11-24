#!/usr/bin/env bash
# E2E-проверка пакета 6.1c (backup/restore HTTP-слой) в живых контейнерах.
#
# Использует СОБСТВЕННЫЕ ресурсы: образ amnezia-ui-pkg61:e2e, контейнеры
# amnezia-ui-pkg61-e2e-a (инстанс A) и amnezia-ui-pkg61-e2e-b (инстанс B),
# volume amnezia-ui-pkg61-e2e-vol-a / -vol-b, HTTP-порты 18106/18107,
# UDP-порт 55456. Живые контейнеры amnezia-ui / amnezia-ui-preview и их
# volume НЕ трогаются.
#
# Сценарий (ТЗ §11, §15.13, контракт §15) — перенос на НОВЫЙ инстанс:
#   A: build → run → init → bootstrap → endpoint/клиенты/лимиты/квота/
#      настройки мониторинга → GET /settings/backup (заголовки + ZIP) →
#      fingerprint conf/ключей → docker stop ExitCode=0;
#   B (пустой volume): run → init → bootstrap (временный админ) →
#      1) POST restore БЕЗ confirm → 200, ничего не изменено, сессия жива;
#      2) extras (foreign.key) + неуправляемый файл (keep.txt);
#      3) POST restore c confirm → 303 /login?restored=1;
#      4) старая сессия B погашена; временный админ заменён восстановленной
#         учёткой A (логин A → 303, логин B → отказ);
#      5) данные на месте: клиенты/лимиты/квота/настройки/endpoint-экспорт,
#         conf байт-в-байт == A, набор ключей == A, extras удалён,
#         неуправляемый файл цел, awg up + awg show + peers, tc-класс,
#         firewall 6+2, событие backup_restored;
#   docker stop обоих → ExitCode=0.
set -euo pipefail

IMG=amnezia-ui-pkg61:e2e
NAME_A=amnezia-ui-pkg61-e2e-a
NAME_B=amnezia-ui-pkg61-e2e-b
VOL_A=amnezia-ui-pkg61-e2e-vol-a
VOL_B=amnezia-ui-pkg61-e2e-vol-b
PORT_A=18106
PORT_B=18107
AWG_SERVER_PORT=55456
BASE_A="http://127.0.0.1:${PORT_A}"
BASE_B="http://127.0.0.1:${PORT_B}"
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
WORK=$(mktemp -d /tmp/opencode/e2e-stage6.XXXXXX)
COOKIES_A=$WORK/cookies-a.txt
COOKIES_B=$WORK/cookies-b.txt
CONF=/opt/amnezia/awg/awg0.conf

cleanup() {
  docker rm -f "$NAME_A" >/dev/null 2>&1 || true
  docker rm -f "$NAME_B" >/dev/null 2>&1 || true
  docker volume rm -f "$VOL_A" >/dev/null 2>&1 || true
  docker volume rm -f "$VOL_B" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
step() { printf '\n=== %s\n' "$*"; }

get_a() { curl -s -b "$COOKIES_A" -c "$COOKIES_A" "$BASE_A$1"; }
get_b() { curl -s -b "$COOKIES_B" -c "$COOKIES_B" "$BASE_B$1"; }
post_a() { # post_a <path> key=value... → http-код (инстанс A)
  local path=$1; shift; local args=() kv
  for kv in "$@"; do args+=(--data-urlencode "$kv"); done
  curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES_A" -c "$COOKIES_A" -X POST "$BASE_A$path" "${args[@]}"
}
post_b() { # post_b <path> key=value... → http-код (инстанс B)
  local path=$1; shift; local args=() kv
  for kv in "$@"; do args+=(--data-urlencode "$kv"); done
  curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES_B" -c "$COOKIES_B" -X POST "$BASE_B$path" "${args[@]}"
}
exec_a() { docker exec "$NAME_A" "$@"; }
exec_b() { docker exec "$NAME_B" "$@"; }

wait_panel() { # wait_panel <base> — до 30 с на подъём /status
  local base=$1 i
  for i in $(seq 1 60); do
    if curl -sf "$base/status" >/dev/null 2>&1; then return 0; fi
    sleep 0.5
  done
  return 1
}
wait_for() { # wait_for <сек> <команда...>
  local secs=$1; shift; local i
  for i in $(seq 1 "$secs"); do
    if "$@" >/dev/null 2>&1; then return 0; fi
    sleep 1
  done
  return 1
}
stop0() { # stop0 <имя> — docker stop с проверкой ExitCode=0
  local name=$1 code
  docker stop "$name" >/dev/null
  code=$(docker inspect --format '{{.State.ExitCode}}' "$name")
  [ "$code" = 0 ] || fail "$name: ExitCode=$code, want 0"
}

step "1. сборка образа (собственный тег)"
docker build -t "$IMG" "$ROOT" >/dev/null

step "2. инстанс A: run-container + init (собственные ресурсы)"
docker volume create "$VOL_A" >/dev/null
IMAGE=$IMG CONTAINER_NAME=$NAME_A STATE_VOLUME=$VOL_A \
  PANEL_HTTP_PORT="127.0.0.1:${PORT_A}" AWG_SERVER_PORT=$AWG_SERVER_PORT \
  "$ROOT/scripts/run-container.sh" >/dev/null
AWG_SERVER_PORT=$AWG_SERVER_PORT CONTAINER_NAME=$NAME_A \
  "$ROOT/scripts/init-container.sh"

step "3. ожидание панели A"
wait_panel "$BASE_A" || fail "panel A did not come up"
LISTEN=$(exec_a awg show awg0 listen-port | tr -d '\n')
[ "$LISTEN" = "$AWG_SERVER_PORT" ] || fail "A ListenPort=$LISTEN, want $AWG_SERVER_PORT"

step "4. bootstrap A"
TOKEN_A=$(exec_a /opt/amnezia/bin/awg-panel bootstrap-token)
code=$(curl -s -o /dev/null -w '%{http_code}' -c "$COOKIES_A" -b "$COOKIES_A" -X POST "$BASE_A/setup" \
  --data-urlencode "token=$TOKEN_A" \
  --data-urlencode "username=e2eadmin" \
  --data-urlencode "password=CorrectHorseBattery9!" \
  --data-urlencode "confirm=CorrectHorseBattery9!")
[ "$code" = 303 ] || fail "POST /setup (A) = $code, want 303"

step "5. настройки A: endpoint/клиенты/лимиты/квота/мониторинг"
A_IP=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$NAME_A")
[ -n "$A_IP" ] || fail "container A has no IP"
code=$(post_a /server/basic "listen_port=$AWG_SERVER_PORT" "address=10.8.1.0/24" \
  "mtu=1400" "dns=8.8.8.8, 8.8.4.4" "endpoint=$A_IP" "restart_ack=1")
[ "$code" = 303 ] || fail "POST /server/basic (A) = $code, want 303"

hdr=$WORK/h.txt
code=$(curl -s -o /dev/null -w '%{http_code}' -D "$hdr" -b "$COOKIES_A" -c "$COOKIES_A" \
  -X POST "$BASE_A/clients" --data-urlencode "name=alice")
[ "$code" = 303 ] || fail "POST /clients (alice) = $code, want 303"
ALICE=$(awk 'tolower($1)=="x-client-id:"{print $2}' "$hdr" | tr -d '\r')
[ ${#ALICE} -eq 16 ] || fail "alice id = '$ALICE'"

code=$(curl -s -o /dev/null -w '%{http_code}' -D "$hdr" -b "$COOKIES_A" -c "$COOKIES_A" \
  -X POST "$BASE_A/clients" --data-urlencode "name=bob")
[ "$code" = 303 ] || fail "POST /clients (bob) = $code, want 303"
BOB=$(awk 'tolower($1)=="x-client-id:"{print $2}' "$hdr" | tr -d '\r')
[ ${#BOB} -eq 16 ] || fail "bob id = '$BOB'"

code=$(post_a "/clients/$ALICE/limits" "down_mbps=20" "up_mbps=10")
[ "$code" = 303 ] || fail "POST limits (A) = $code, want 303"
code=$(post_a "/clients/$ALICE/quota" "quota_gb=0.5" "period=daily")
[ "$code" = 303 ] || fail "POST quota (A) = $code, want 303"
code=$(post_a /settings/monitoring "online_threshold_seconds=30" "metrics_retention_hours=12" \
  "metrics_max_points=9999" "events_retention_hours=48" "events_max_items=1111")
[ "$code" = 303 ] || fail "POST /settings/monitoring (A) = $code, want 303"

step "6. GET /settings/backup на A (заголовки + ZIP)"
code=$(curl -s -o "$WORK/backup.zip" -w '%{http_code}' -D "$WORK/bh.txt" \
  -b "$COOKIES_A" -c "$COOKIES_A" "$BASE_A/settings/backup")
[ "$code" = 200 ] || fail "GET /settings/backup = $code, want 200"
grep -qi '^content-type: application/zip' "$WORK/bh.txt" || fail "backup: Content-Type is not application/zip"
grep -qiE '^content-disposition: attachment; filename="amnezia-backup-[0-9]{8}T[0-9]{6}Z\.zip"' "$WORK/bh.txt" \
  || fail "backup: Content-Disposition mismatch: $(grep -i '^content-disposition' "$WORK/bh.txt" || true)"
head -c 4 "$WORK/backup.zip" | grep -q 'PK' || fail "backup: body is not a ZIP"
# Имена записей ZIP лежат в заголовках открытым текстом — без unzip.
grep -aq 'manifest.json' "$WORK/backup.zip" || fail "backup: manifest.json missing from archive"

CONF_SHA_A=$(exec_a sha256sum "$CONF" | cut -d' ' -f1)
PSK_SHA_A=$(exec_a sha256sum /opt/amnezia/awg/wireguard_psk.key | cut -d' ' -f1)
KEYS_A=$(exec_a bash -c 'ls /opt/amnezia/awg/*.key 2>/dev/null | xargs -n1 basename | sort | tr "\n" " "')
[ -n "$KEYS_A" ] || fail "instance A has no key files"

step "7. docker stop A → ExitCode=0 (UDP-порт освобождён для B)"
stop0 "$NAME_A"

step "8. инстанс B: НОВЫЙ инстанс с пустым volume"
docker volume create "$VOL_B" >/dev/null
IMAGE=$IMG CONTAINER_NAME=$NAME_B STATE_VOLUME=$VOL_B \
  PANEL_HTTP_PORT="127.0.0.1:${PORT_B}" AWG_SERVER_PORT=$AWG_SERVER_PORT \
  "$ROOT/scripts/run-container.sh" >/dev/null
AWG_SERVER_PORT=$AWG_SERVER_PORT CONTAINER_NAME=$NAME_B \
  "$ROOT/scripts/init-container.sh"
wait_panel "$BASE_B" || fail "panel B did not come up"

step "9. bootstrap B (временный админ — будет заменён восстановлением)"
TOKEN_B=$(exec_b /opt/amnezia/bin/awg-panel bootstrap-token)
code=$(curl -s -o /dev/null -w '%{http_code}' -c "$COOKIES_B" -b "$COOKIES_B" -X POST "$BASE_B/setup" \
  --data-urlencode "token=$TOKEN_B" \
  --data-urlencode "username=tempadmin" \
  --data-urlencode "password=TempAdminPassphrase1" \
  --data-urlencode "confirm=TempAdminPassphrase1")
[ "$code" = 303 ] || fail "POST /setup (B) = $code, want 303"

step "10. extras managed-набора + неуправляемый файл на B"
exec_b bash -c 'printf "foreign-psk\n" > /opt/amnezia/awg/foreign.key; printf "keep\n" > /opt/amnezia/awg/keep.txt'

step "11. POST restore БЕЗ confirm → 200, ничего не изменено, сессия жива"
code=$(curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES_B" -c "$COOKIES_B" \
  -X POST "$BASE_B/settings/restore" -F "file=@$WORK/backup.zip")
[ "$code" = 200 ] || fail "restore without confirm = $code, want 200 (отказ формы)"
exec_b test -f /opt/amnezia/awg/foreign.key || fail "no-confirm restore deleted foreign.key"
code=$(curl -s -o /dev/null -w '%{http_code}' -b "$COOKIES_B" -c "$COOKIES_B" "$BASE_B/dashboard")
[ "$code" = 200 ] || fail "no-confirm restore killed the session (dashboard=$code)"

step "12. POST restore c confirm → 303 /login?restored=1"
code=$(curl -s -o /dev/null -w '%{http_code}' -D "$WORK/rh.txt" -b "$COOKIES_B" -c "$COOKIES_B" \
  -X POST "$BASE_B/settings/restore" -F "file=@$WORK/backup.zip" -F "confirm=restore")
[ "$code" = 303 ] || fail "restore = $code, want 303"
tr -d '\r' < "$WORK/rh.txt" | grep -qiE '^location: /login\?restored=1$' \
  || fail "restore Location mismatch: $(grep -i '^location' "$WORK/rh.txt" || true)"

step "13. сессии погашены; временный админ заменён восстановленной учёткой"
curl -s -o /dev/null -D "$WORK/dh.txt" -b "$COOKIES_B" -c "$COOKIES_B" "$BASE_B/dashboard" >/dev/null
grep -qiE '^location: /login' "$WORK/dh.txt" \
  || fail "old B session after restore: want 303 /login, got: $(head -1 "$WORK/dh.txt")"

# Восстановленная учётка A работает.
rm -f "$WORK/c-restored.txt"
code=$(curl -s -o /dev/null -w '%{http_code}' -c "$WORK/c-restored.txt" -b "$WORK/c-restored.txt" \
  -X POST "$BASE_B/login" \
  --data-urlencode "username=e2eadmin" --data-urlencode "password=CorrectHorseBattery9!")
[ "$code" = 303 ] || fail "login restored account (e2eadmin) = $code, want 303"
# Временный админ B больше не существует (store заменён).
code=$(curl -s -o /dev/null -w '%{http_code}' -c "$WORK/c-temp.txt" -b "$WORK/c-temp.txt" \
  -X POST "$BASE_B/login" \
  --data-urlencode "username=tempadmin" --data-urlencode "password=TempAdminPassphrase1")
[ "$code" = 200 ] || fail "login replaced temp admin = $code, want 200 (отказ входа)"
cp "$WORK/c-restored.txt" "$COOKIES_B"

step "14. точная замена набора файлов на B"
exec_b test ! -f /opt/amnezia/awg/foreign.key || fail "foreign.key survived restore (extras не удалён)"
KEPT=$(exec_b cat /opt/amnezia/awg/keep.txt | tr -d '\r\n')
[ "$KEPT" = "keep" ] || fail "keep.txt not preserved: '$KEPT'"
CONF_SHA_B=$(exec_b sha256sum "$CONF" | cut -d' ' -f1)
[ "$CONF_SHA_B" = "$CONF_SHA_A" ] || fail "conf sha mismatch: A=$CONF_SHA_A B=$CONF_SHA_B"
# Содержимое ключей заменено архивом (не только имена файлов).
PSK_SHA_B=$(exec_b sha256sum /opt/amnezia/awg/wireguard_psk.key | cut -d' ' -f1)
[ "$PSK_SHA_B" = "$PSK_SHA_A" ] || fail "psk key content mismatch: A=$PSK_SHA_A B=$PSK_SHA_B"
KEYS_B=$(exec_b bash -c 'ls /opt/amnezia/awg/*.key 2>/dev/null | xargs -n1 basename | sort | tr "\n" " "')
[ "$KEYS_B" = "$KEYS_A" ] || fail "key set mismatch: A=[$KEYS_A] B=[$KEYS_B]"

step "15. awg работает на B (up, awg show, peers)"
exec_b awg show >/dev/null 2>&1 || fail "awg show failed on B"
LISTEN_B=$(exec_b awg show awg0 listen-port | tr -d '\n')
[ "$LISTEN_B" = "$AWG_SERVER_PORT" ] || fail "B ListenPort=$LISTEN_B, want $AWG_SERVER_PORT (восстановленный conf)"
PEERS=$(exec_b awg show awg0 peers | grep -c . || true)
[ "$PEERS" = 2 ] || fail "B peers=$PEERS, want 2 (alice+bob)"

step "16. данные на месте: клиенты/лимиты/квота/настройки"
CL=$(get_b /clients)
echo "$CL" | grep -q "alice" || fail "clients page misses alice"
echo "$CL" | grep -q "bob" || fail "clients page misses bob"
echo "$CL" | grep -q "20 Mbps" || fail "clients page misses restored limit 20 Mbps"
echo "$CL" | grep -q 'value="0.5"' || fail "clients page misses restored quota 0.5 GB"
ST=$(get_b /settings)
echo "$ST" | grep -q 'value="9999"' || fail "settings page misses metrics_max_points=9999"
echo "$ST" | grep -q 'value="1111"' || fail "settings page misses events_max_items=1111"
# Endpoint-настройка восстановлена: экспорт клиентского .conf несёт её.
get_b "/clients/$ALICE/conf" > "$WORK/alice-b.conf"
grep -q "Endpoint = $A_IP:$AWG_SERVER_PORT" "$WORK/alice-b.conf" \
  || fail "restored endpoint missing in exported conf: $(grep Endpoint "$WORK/alice-b.conf" || true)"

step "17. tc-класс лимита и событие backup_restored"
tc_class_ok() { exec_b tc class show dev awg0 2>/dev/null | grep -q "rate 20Mbit"; }
wait_for 15 tc_class_ok || fail "tc class 20Mbit not restored on B"
DASH=$(get_b /dashboard)
echo "$DASH" | grep -q "Выполнено восстановление из резервной копии" \
  || fail "backup_restored event missing on dashboard"

step "18. firewall: 6 filter + 2 MASQUERADE (restart не трогает iptables)"
FW=$(exec_b bash -c 'iptables -S | grep -c "^-A"; iptables -t nat -S | grep -c MASQUERADE' | tr '\n' ' ')
FILTER=$(echo "$FW" | awk '{print $1}')
NAT=$(echo "$FW" | awk '{print $2}')
[ "$FILTER" = 6 ] && [ "$NAT" = 2 ] || fail "B firewall: want 6 filter + 2 MASQUERADE, got [$FW]"

step "19. docker stop B → ExitCode=0"
stop0 "$NAME_B"

echo
echo "E2E Stage 6.1c (backup/restore): ALL PASSED"
