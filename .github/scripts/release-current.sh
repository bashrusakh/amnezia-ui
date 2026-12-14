#!/usr/bin/env bash
# Return whether this commit still represents current master image inputs.
set -euo pipefail
git fetch --no-tags origin master
master_sha="$(git rev-parse FETCH_HEAD)"
current=true
if ! git merge-base --is-ancestor "$GITHUB_SHA" "$master_sha"; then
  current=false
elif [ "$GITHUB_SHA" != "$master_sha" ]; then
  git diff --no-renames --name-only -z "$GITHUB_SHA" "$master_sha" > "$RUNNER_TEMP/newer-paths"
  while IFS= read -r -d '' path; do
    case "$path" in
      renovate.json|README.md|CHANGELOG.md|CONTRIBUTING.md|AGENTS.md|docs/*.md) ;;
      *) current=false; break ;;
    esac
  done < "$RUNNER_TEMP/newer-paths"
fi
printf "%s\n" "$current"
