#!/usr/bin/env bash
# Read NUL-delimited changed paths. Unknown paths conservatively require publication.
# Keep the known non-image inputs out of the release decision, not out of CI.
set -euo pipefail
changed=false
while IFS= read -r -d '' path; do
  case "$path" in
    renovate.json|README.md|CHANGELOG.md|CONTRIBUTING.md|AGENTS.md|docs/*.md|\
    tests/*|.node-version|compose.yaml|env.example|scripts/init-container.sh|\
    scripts/run-container.sh|.github/workflows/merge-readiness.yml|\
    .github/workflows/upstream-sync.yml|.github/scripts/upstream-sync.sh|\
    .github/scripts/upstream-sync.test.sh) ;;
    *) changed=true ;;
  esac
done
printf '%s\n' "$changed"
