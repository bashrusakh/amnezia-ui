#!/bin/sh
# Validate packaging, then start the normal entrypoint on an isolated fresh container.
set -eu
image=${1:?image required}
expected_version=${2:-}
docker run --rm --entrypoint /bin/sh "$image" -ec '
  test -x /opt/amnezia/bin/awg-panel
  test -x /opt/amnezia/start.sh
  test -x /usr/local/bin/replace-vars
  test -s /opt/amnezia/upstream/template.conf
  test -s /opt/amnezia/upstream/configure_container.sh
  code=0
  /opt/amnezia/bin/awg-panel --help || code=$?
  test "$code" = 2
'

# Fresh setup does not require an AWG interface or a host volume. Exercise the
# normal entrypoint, HTTP handler and bootstrap CLI without exposing any port.
cid=$(docker run --detach --network none --cap-add NET_ADMIN "$image")
cleanup() {
  docker rm -f "$cid" >/dev/null 2>&1 || true
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
ready=false
for attempt in $(seq 1 30); do
  if [ "$(docker inspect --format '{{.State.Running}}' "$cid")" != true ]; then
    break
  fi
  if docker exec "$cid" curl --fail --silent --max-time 4 http://127.0.0.1:8080/status >/dev/null 2>&1 &&
     [ "$(docker exec "$cid" curl --silent --max-time 4 -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/setup)" = 200 ]; then
    ready=true
    break
  fi
  sleep 1
done
if [ "$ready" != true ]; then
  docker logs "$cid" >&2
  echo 'Panel did not become ready through its normal entrypoint' >&2
  exit 1
fi
docker exec "$cid" /opt/amnezia/bin/awg-panel bootstrap-token >/dev/null

version=$(docker exec "$cid" /opt/amnezia/bin/awg-panel version)
if [ -z "$version" ]; then
  echo 'awg-panel version printed an empty version' >&2
  exit 1
fi
if [ -n "$expected_version" ] && [ "$version" != "$expected_version" ]; then
  echo "awg-panel version = '$version', expected '$expected_version'" >&2
  exit 1
fi
echo 'Container startup and HTTP smoke test passed'
