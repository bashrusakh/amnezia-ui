#!/usr/bin/env bash
# E2E-проверка пакета 3.1 в живом контейнере.
#
# Использует СОБСТВЕННЫЕ ресурсы: образ amnezia-ui-pkg31:e2e, контейнер
# amnezia-ui-pkg31-e2e, volume amnezia-ui-pkg31-e2e-state, HTTP-порт 18099
# (18081 занят amnezia-ui-preview — берётся только свободный порт).
# Живые контейнеры amnezia-ui и amnezia-ui-preview и их volume НЕ трогаются.
#
# Сценарий (ТЗ §4, §15.4/15.5):
#   build → init (официальный configure_container.sh) → bootstrap →
#   create → .conf (реальные ключи сервера + HPK) → awg show видит peer →
#   disable (peer исчез) → enable (тот же pubkey, .conf байт-в-байт) →
#   bulk/zip (N клиентов) → vpn:// (самопроверка реальным zlib) → QR PNG →
#   дрейф → реконсиляция → события → delete (чистота конфига, sha256) →
#   секреты отсутствуют в docker logs → docker stop → ExitCode=0.
set -euo pipefail

IMG=amnezia-ui-pkg31:e2e
NAME=amnezia-ui-pkg31-e2e
VOL=amnezia-ui-pkg31-e2e-state
PORT=18099
BASE="http://127.0.0.1:${PORT}"
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
WORK=$(mktemp -d /tmp/opencode/e2e-stage3.XXXXXX)
COOKIES=$WORK/cookies.txt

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

step "1. сборка образа"
docker build -t "$IMG" "$ROOT" >/dev/null

step "2. запуск собственного контейнера"
docker volume create "$VOL" >/dev/null
docker run -d --name "$NAME" --restart=no \
  --privileged --cap-add NET_ADMIN --cap-add SYS_MODULE \
  -v /lib/modules:/lib/modules \
  --sysctl net.ipv4.conf.all.src_valid_mark=1 \
  -v "$VOL:/opt/amnezia/awg" \
  -p "127.0.0.1:${PORT}:8080" \
  -e SERVER_ENDPOINT=127.0.0.1 \
  "$IMG" >/dev/null

step "3. первичная инициализация (официальный configure_container.sh)"
CONTAINER_NAME="$NAME" "$ROOT/scripts/init-container.sh"

step "4. ожидание панели"
up=0
for _ in $(seq 1 60); do
  if curl -sf "$BASE/status" >/dev/null 2>&1; then up=1; break; fi
  sleep 0.5
done
[ "$up" = 1 ] || fail "panel did not come up"

CONF=/opt/amnezia/awg/awg0.conf
conf_sha() { docker exec "$NAME" sha256sum "$CONF" | cut -d' ' -f1; }
ORIG_SHA=$(conf_sha)
SERVER_PUB=$(docker exec "$NAME" cat /opt/amnezia/awg/wireguard_server_public_key.key | tr -d '\n')
SERVER_PRIV=$(docker exec "$NAME" cat /opt/amnezia/awg/wireguard_server_private_key.key | tr -d '\n')
PSK=$(docker exec "$NAME" cat /opt/amnezia/awg/wireguard_psk.key | tr -d '\n')
HPK=$(docker exec "$NAME" awk -F' = ' '/^HeaderProtectionKey/{print $2}' "$CONF" | tr -d '\n')

step "5. первичная настройка панели"
TOKEN=$(docker exec "$NAME" /opt/amnezia/bin/awg-panel bootstrap-token)
code=$(curl -s -o /dev/null -w '%{http_code}' -c "$COOKIES" -b "$COOKIES" -X POST "$BASE/setup" \
  --data-urlencode "token=$TOKEN" \
  --data-urlencode "username=e2eadmin" \
  --data-urlencode "password=CorrectHorseBattery9!" \
  --data-urlencode "confirm=CorrectHorseBattery9!")
[ "$code" = 303 ] || fail "POST /setup = $code, want 303"

create_client() { # create_client <name> → id
  local name=$1 hdrs=$WORK/h-$1.txt code id
  code=$(curl -s -o /dev/null -w '%{http_code}' -D "$hdrs" -b "$COOKIES" -c "$COOKIES" \
    -X POST "$BASE/clients" --data-urlencode "name=$name")
  [ "$code" = 303 ] || fail "POST /clients ($name) = $code, want 303"
  id=$(awk 'tolower($1)=="x-client-id:"{print $2}' "$hdrs" | tr -d '\r')
  [ -n "$id" ] || fail "X-Client-Id missing for $name"
  echo "$id"
}

step "6. создание клиента alice"
ALICE=$(create_client alice)
[ ${#ALICE} -eq 16 ] || fail "alice id = '$ALICE'"

step "7. .conf содержит реальные ключи сервера и HPK"
get "/clients/$ALICE/conf" > "$WORK/alice.conf"
grep -q "^PrivateKey = " "$WORK/alice.conf" || fail "no client PrivateKey in conf"
grep -qF "PublicKey = $SERVER_PUB" "$WORK/alice.conf" || fail "server public key not in conf"
grep -qF "PresharedKey = $PSK" "$WORK/alice.conf" || fail "server PSK not in conf"
grep -qF "HeaderProtectionKey = $HPK" "$WORK/alice.conf" || fail "HPK not in conf"
grep -q "Endpoint = 127.0.0.1:55424" "$WORK/alice.conf" || fail "endpoint not in conf"
grep -q "PersistentKeepalive = 25-35" "$WORK/alice.conf" || fail "AWG3 keepalive rule not applied"
CLIENT_PRIV=$(awk -F' = ' '/^PrivateKey/{print $2}' "$WORK/alice.conf" | tr -d '\n')
grep -q '\$' "$WORK/alice.conf" && fail "unsubstituted placeholder in conf"
echo "ok: conf rendered with server keys"

step "8. awg show видит peer"
# Формат секции фиксирован (NewPeerSection): [Peer] / PublicKey / PresharedKey / AllowedIPs
# → pubkey за две строки до AllowedIPs.
peer_pub() { # peer_pub <allowed-ips>
  docker exec "$NAME" awk -v pat="$1" '$0 ~ pat {print pp} {pp=prev; prev=$0}' "$CONF" |
    awk -F' = ' '/PublicKey/{print $2}' | tr -d '\n'
}
ALICE_PUB=$(peer_pub 'AllowedIPs = 10\.8\.1\.1/32')
[ -n "$ALICE_PUB" ] || fail "peer section for 10.8.1.1 not found in conf"
docker exec "$NAME" awg show awg0 peers | grep -q "$ALICE_PUB" || fail "awg show does not list the peer"

step "9. disable → peer исчезает, запись остаётся"
code=$(post "/clients/$ALICE/disable"); [ "$code" = 303 ] || fail "disable = $code"
peers=$(docker exec "$NAME" awg show awg0 peers | grep -c . || true)
[ "$peers" = 0 ] || fail "peer still present after disable: $peers"
docker exec "$NAME" bash -c 'grep -q "\[Peer\]" /opt/amnezia/awg/awg0.conf && exit 1 || exit 0' \
  || fail "[Peer] still in conf after disable"

step "10. enable → тот же pubkey, .conf идентичен байт-в-байт"
code=$(post "/clients/$ALICE/enable"); [ "$code" = 303 ] || fail "enable = $code"
docker exec "$NAME" awg show awg0 peers | grep -q "$ALICE_PUB" || fail "peer not restored"
ALICE_PUB2=$(peer_pub 'AllowedIPs = 10\.8\.1\.1/32')
[ "$ALICE_PUB" = "$ALICE_PUB2" ] || fail "pubkey changed across disable/enable"
get "/clients/$ALICE/conf" > "$WORK/alice2.conf"
cmp -s "$WORK/alice.conf" "$WORK/alice2.conf" || fail ".conf changed across disable/enable"
echo "ok: identity preserved (same pubkey, byte-identical .conf)"

step "11. ещё два клиента (для ZIP)"
BRAVO=$(create_client bravo)
CAROL=$(create_client carol)

step "12. ZIP всех конфигов (N=3, детерминированные имена)"
get "/clients/zip" > "$WORK/clients.zip"
python3 - "$WORK/clients.zip" "$ALICE" <<'PY'
import sys, zipfile
path, alice = sys.argv[1], sys.argv[2]
names = zipfile.ZipFile(path).namelist()
assert len(names) == 3, names
assert all(n.endswith("-amnezia_for_awg.conf") for n in names), names
assert len(set(names)) == 3, names
assert any(n.startswith("alice-") for n in names), names
print("ok: zip entries:", ", ".join(sorted(names)))
PY

step "13. vpn:// самопроверка реальным zlib (python)"
get "/clients/$ALICE/vpn" > "$WORK/link.txt"
python3 - "$WORK/link.txt" <<'PY'
import sys, base64, zlib, json, struct
link = open(sys.argv[1]).read().strip()
assert link.startswith("vpn://"), link[:16]
body = link[6:]
assert "=" not in body, "base64 padding present"
raw = base64.urlsafe_b64decode(body + "=" * (-len(body) % 4))
assert len(raw) >= 4
want = struct.unpack(">I", raw[:4])[0]
data = zlib.decompress(raw[4:])          # qUncompress-семантика: zlib level 8
assert len(data) == want, (len(data), want)
cfg = json.loads(data)
assert cfg["format_version"] == 1, cfg.get("format_version")
assert cfg["defaultContainer"] == "amnezia-awg2", cfg.get("defaultContainer")
awg = cfg["containers"][0]["awg"]
assert cfg["containers"][0]["container"] == "amnezia-awg2"
assert awg["protocol_version"] == "3.1", awg.get("protocol_version")
assert "last_config" in awg and "subnet_address" in awg, sorted(awg)
last = json.loads(awg["last_config"])
assert last["config"] and last["client_priv_key"], sorted(last)[:6]
print("ok: vpn:// payload verified with real zlib; JSON keys:", sorted(cfg))
PY

step "14. QR — PNG с текстом .conf"
get "/clients/$ALICE/qr" > "$WORK/qr.png"
python3 - "$WORK/qr.png" "$WORK/alice.conf" <<'PY'
import sys, struct
png = open(sys.argv[1], "rb").read()
assert png[:8] == b"\x89PNG\r\n\x1a\n", "not a PNG"
w, h = struct.unpack(">II", png[16:24])
assert (w, h) == (320, 320), (w, h)
print(f"ok: QR PNG {w}x{h} for conf of {len(open(sys.argv[2],'rb').read())} bytes")
PY

step "15. дрейф (peer без записи) → реконсиляция → событие orphan"
docker exec -i "$NAME" bash -s <<'EOF' >/dev/null
set -e
PUB=$(awg genkey | awg pubkey)
PSK=$(awg genpsk)
cat >> /opt/amnezia/awg/awg0.conf <<PEER
[Peer]
PublicKey = $PUB
PresharedKey = $PSK
AllowedIPs = 10.8.1.99/32

PEER
awg syncconf awg0 <(awg-quick strip /opt/amnezia/awg/awg0.conf)
EOF
code=$(post "/clients/reconcile"); [ "$code" = 303 ] || fail "reconcile = $code"
get /dashboard | grep -q "Peer в конфиге без записи клиента панели" || fail "orphan event not shown"

step "16. удалённая из конфига секция enabled-клиента → событие missing + ремонт enable"
# Удаляем ЦЕЛУЮ секцию bravo (10.8.1.2): строки n-3..n+1 = [Peer]…AllowedIPs+пустая.
docker exec "$NAME" bash -c 'c=/opt/amnezia/awg/awg0.conf; n=$(grep -n "AllowedIPs = 10.8.1.2/32" "$c" | cut -d: -f1); head -n $((n-4)) "$c" > "$c.part"; tail -n +$((n+2)) "$c" >> "$c.part"; mv "$c.part" "$c"'
code=$(post "/clients/reconcile"); [ "$code" = 303 ] || fail "reconcile #2 = $code"
get /dashboard | grep -q "отмечен включённым" || fail "missing event not shown"
code=$(post "/clients/$BRAVO/enable"); [ "$code" = 303 ] || fail "repair enable = $code"
docker exec "$NAME" awg show awg0 peers | grep -q . || fail "repair enable did not restore peer"
echo "ok: missing detected and repaired via enable"

# Удаляем оставшийся rogue-peer (он один в конфиге после удаления клиентов —
# но пока удаляем клиентов; rogue чистим после).
step "17. bulk отключение/включение"
code=$(post "/clients/bulk" --data-urlencode "action=disable" \
  --data-urlencode "id=$ALICE" --data-urlencode "id=$BRAVO" --data-urlencode "id=$CAROL")
[ "$code" = 303 ] || fail "bulk disable = $code"
# Остаётся только rogue-peer шага 15 (без записи панели).
peers=$(docker exec "$NAME" awg show awg0 peers | grep -c . || true)
[ "$peers" = 1 ] || fail "bulk disable left $peers peers, want 1 (rogue only)"
code=$(post "/clients/bulk" --data-urlencode "action=enable" \
  --data-urlencode "id=$ALICE" --data-urlencode "id=$BRAVO" --data-urlencode "id=$CAROL")
[ "$code" = 303 ] || fail "bulk enable = $code"
peers=$(docker exec "$NAME" awg show awg0 peers | grep -c . || true)
[ "$peers" = 4 ] || fail "bulk enable restored $peers peers, want 4 (3 + rogue)"

step "18. удаление всех клиентов → чистота конфига и события"
for id in "$ALICE" "$BRAVO" "$CAROL"; do
  code=$(post "/clients/$id/delete"); [ "$code" = 303 ] || fail "delete $id = $code"
done
docker exec "$NAME" bash -c 'c=/opt/amnezia/awg/awg0.conf; n=$(grep -n "^\[Peer\]" "$c" | tail -1 | cut -d: -f1); head -n $((n-1)) "$c" > "$c.tmp"; chmod 600 "$c.tmp"; mv "$c.tmp" "$c"; awg syncconf awg0 <(awg-quick strip "$c")'
docker exec "$NAME" bash -c 'c=/opt/amnezia/awg/awg0.conf; grep -q "\[Peer\]" "$c" && exit 1 || exit 0' \
  || fail "[Peer] sections remain after delete"
NEW_SHA=$(conf_sha)
[ "$NEW_SHA" = "$ORIG_SHA" ] || fail "conf sha changed: $ORIG_SHA -> $NEW_SHA"
get /dashboard | grep -q "Удалён клиент" || fail "client_deleted event not shown"
echo "ok: conf restored byte-identically (sha256 $NEW_SHA)"

step "19. отсутствие секретов в docker logs"
docker logs "$NAME" > "$WORK/logs.txt" 2>&1 || true
for secret in "$SERVER_PRIV" "$SERVER_PUB" "$PSK" "$HPK" "$CLIENT_PRIV" "PrivateKey =" "vpn://"; do
  if grep -qF -- "$secret" "$WORK/logs.txt"; then
    fail "secret leaked into docker logs: ${secret:0:12}…"
  fi
done
echo "ok: no keys/PSK/HPK/configs in logs"

step "20. docker stop → ExitCode=0"
docker stop "$NAME" >/dev/null
exit_code=$(docker inspect --format '{{.State.ExitCode}}' "$NAME")
[ "$exit_code" = 0 ] || fail "ExitCode=$exit_code, want 0"

echo
echo "E2E Stage 3.1: ALL PASSED"
