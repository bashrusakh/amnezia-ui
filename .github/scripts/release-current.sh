#!/usr/bin/env bash
# Return whether this commit still represents current master image inputs.
set -euo pipefail
git fetch --no-tags origin master
master_sha="$(git rev-parse FETCH_HEAD)"
if ! git merge-base --is-ancestor "$GITHUB_SHA" "$master_sha"; then
  printf '%s\n' false
elif [ "$GITHUB_SHA" = "$master_sha" ]; then
  printf '%s\n' true
else
  git diff --no-renames --name-only -z "$GITHUB_SHA" "$master_sha" > "$RUNNER_TEMP/newer-paths"
  case "$(bash "$(dirname "$0")/image-inputs.sh" < "$RUNNER_TEMP/newer-paths")" in
    true) printf '%s\n' false ;;
    false) printf '%s\n' true ;;
    *) exit 1 ;;
  esac
fi
