#!/bin/bash
# Первичная инициализация состояния контейнера.
#
# Выполняет официальный configure_container.sh БЕЗ изменений (upstream/awg/…),
# но с текстовой подстановкой переменных тем же способом, как официальный клиент:
# replaceVars + передача текста в bash внутри контейнера
# (client/core/controllers/selfhosted/installController.cpp:706-709 @ 4f0fa344).
#
# Запуск только когда awg0.conf ещё нет (первичная инициализация); при наличии
# конфига выход без действий. После инициализации контейнер перезапускается,
# чтобы штатный start.sh поднял интерфейс через awg-quick up.
set -euo pipefail

CONTAINER_NAME=${CONTAINER_NAME:-amnezia-ui}
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

# Согласованность порта (отклонение №10, docs/integration-decisions.md §2):
# AWG_SERVER_PORT определяет И маппинг -p (scripts/run-container.sh), И
# ListenPort генерируемого awg0.conf. Дефолт берётся из того же
# deploy/awg-defaults.env; переданное значение затирает дефолт в файле
# подстановки (строка AWG_SERVER_PORT удаляется, значение дописывается своё —
# replace-vars.sh заменяет литерал первым найденным вхождением).
DEFAULT_PORT=$(sed -n "s/^AWG_SERVER_PORT='\(.*\)'$/\1/p" "$ROOT_DIR/deploy/awg-defaults.env")
AWG_SERVER_PORT=${AWG_SERVER_PORT:-$DEFAULT_PORT}
case "$AWG_SERVER_PORT" in
  ''|*[!0-9]*) echo "AWG_SERVER_PORT must be a UDP port number, got: $AWG_SERVER_PORT" >&2; exit 2 ;;
esac

if docker exec "$CONTAINER_NAME" test -f /opt/amnezia/awg/awg0.conf; then
    echo "awg0.conf already exists — nothing to do"
    exit 0
fi

# HeaderProtectionKey: официальный клиент генерирует его при установке
# (client/core/installers/awgInstaller.cpp:56: genClientKeys().clientPrivKey);
# здесь — эквивалентный X25519-ключ штатным "awg genkey". Ключ не логируется.
hpk=$(docker exec "$CONTAINER_NAME" awg genkey | tr -d '\n')

values=$(mktemp)
substituted=$(mktemp)
trap 'rm -f "$values" "$substituted"' EXIT

sed '/^AWG_SERVER_PORT=/d' "$ROOT_DIR/deploy/awg-defaults.env" > "$values"
printf "AWG_SERVER_PORT='%s'\n" "$AWG_SERVER_PORT" >> "$values"
printf "HEADER_PROTECTION_KEY='%s'\n" "$hpk" >> "$values"

"$ROOT_DIR/scripts/replace-vars.sh" \
    "$ROOT_DIR/upstream/awg/configure_container.sh" "$values" > "$substituted"

docker exec -i "$CONTAINER_NAME" bash < "$substituted"

# Права 0600 на конфиг и ключи сразу после создания: официальный upstream
# оставляет 0644 (отклонение — docs/integration-decisions.md, §2, №9).
# Go-приложение дополнительно проверяет права при каждом старте.
docker exec "$CONTAINER_NAME" bash -c '
    chmod 600 /opt/amnezia/awg/awg0.conf
    for f in /opt/amnezia/awg/*.key; do
        [ -e "$f" ] && chmod 600 "$f"
    done
    true'

echo "initialized: /opt/amnezia/awg/awg0.conf created, restarting container"
docker restart "$CONTAINER_NAME" > /dev/null
