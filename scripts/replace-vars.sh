#!/bin/bash
# replace-vars <template> <values-file>
#
# Эквивалент SshSession::replaceVars официального Amnezia Client
# (client/core/utils/selfhosted/sshSession.cpp:231 @ 4f0fa344): литеральная
# (нерегулярная) замена каждого "$KEY", найденного в шаблоне, на значение из
# values-файла. Ключи, отсутствующие в values-файле, не трогаются — ровно как у
# официального клиента, который подставляет только vars из genBaseVars/genAwgVars.
# Результат печатается в stdout.
set -euo pipefail

if [ $# -ne 2 ]; then
    echo "usage: replace-vars <template> <KEY=VALUE file>" >&2
    exit 2
fi

template=$1
values=$2

content=$(<"$template")

while IFS= read -r line || [ -n "$line" ]; do
    case $line in
        '' | '#'*) continue ;;
    esac
    key=${line%%=*}
    value=${line#*=}
    # значения в values-файле заключены в одинарные кавычки
    value=${value#\'}
    value=${value%\'}
    content=${content//\$$key/$value}
done < "$values"

printf '%s\n' "$content"
