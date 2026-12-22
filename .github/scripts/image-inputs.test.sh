#!/usr/bin/env bash
set -euo pipefail
script="$(dirname "$0")/image-inputs.sh"
check() {
  local expected=$1 actual
  shift
  actual=$(printf '%s\0' "$@" | bash "$script")
  if [[ "$actual" != "$expected" ]]; then
    printf 'Expected %s, got %s for %s\n' "$expected" "$actual" "$*" >&2
    exit 1
  fi
}
check false README.md docs/integration-decisions.md renovate.json
check false tests/ui.test.cjs .node-version .github/workflows/merge-readiness.yml
check false .github/workflows/upstream-sync.yml .github/scripts/upstream-sync.sh .github/scripts/upstream-sync.test.sh
check false compose.yaml env.example scripts/init-container.sh scripts/run-container.sh
check true tests/ui.test.cjs internal/web/static/js/app.js
check true Dockerfile
check true .dockerignore
check true .github/workflows/ci.yml
check true scripts/ci-smoke-test.sh
check true deploy/awg-defaults.env
check true LICENSES/new-license.txt
check true 'unknown file'
echo 'Image input classification tests passed'
