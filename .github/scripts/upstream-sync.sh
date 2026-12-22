#!/usr/bin/env bash
# Sync the vendored AmneziaWG runtime files with amnezia-vpn/amnezia-client.
#
# Usage:
#   upstream-sync.sh pinned-sha
#   upstream-sync.sh remote-sha
#   upstream-sync.sh check
#   upstream-sync.sh sync [<sha>]
#   upstream-sync.sh upstream-diff <old-sha> <new-sha> <file>
#   upstream-sync.sh branch-ownership <branch>
#
# The pinned commit has one source: the "Upstream source" line in
# docs/integration-decisions.md. This script keeps no copy of its own; it
# rewrites the other references (Dockerfile comment, THIRD_PARTY_NOTICES links,
# short commit prefixes, documented sha256 prefixes) relative to that pin and
# the vendored files.
#
# The base-image digest is read from Dockerfile and copied into the documents
# that quote it. The Dockerfile itself stays owned by Renovate.
#
# Upstream content is treated as data: it is only written to files, never
# evaluated, and every path is quoted.
#
# Environment overrides (used by upstream-sync.test.sh; defaults are production):
#   REPO_ROOT          repository checkout (default: this script's ../..)
#   UPSTREAM_GIT_URL   upstream git URL
#   UPSTREAM_BRANCH    upstream branch (default: dev)
#   UPSTREAM_RAW_BASE  raw file base URL
set -euo pipefail

REPO_ROOT=${REPO_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}
UPSTREAM_GIT_URL=${UPSTREAM_GIT_URL:-https://github.com/amnezia-vpn/amnezia-client}
UPSTREAM_BRANCH=${UPSTREAM_BRANCH:-dev}
UPSTREAM_RAW_BASE=${UPSTREAM_RAW_BASE:-https://raw.githubusercontent.com/amnezia-vpn/amnezia-client}

PIN_DOC=docs/integration-decisions.md
UPSTREAM_DIR=upstream/awg
EMBEDDED_TEMPLATE=internal/awg/template.conf
ADAPTED_START_LINE='exec /opt/amnezia/bin/awg-panel'
UPSTREAM_IDLE_LINE='tail -f /dev/null'
SYNC_BOT_IDENTITY='github-actions[bot] <41898282+github-actions[bot]@users.noreply.github.com>'
UPSTREAM_FILES=(configure_container.sh start.sh template.conf Dockerfile run_container.sh)
# Files copied verbatim from upstream (start.sh is adapted separately).
VENDORED_FILES=(configure_container.sh template.conf)

TMP_PATHS=()
cleanup() {
  local path
  for path in ${TMP_PATHS[@]+"${TMP_PATHS[@]}"}; do
    rm -rf "$path"
  done
}
trap cleanup EXIT

die() { printf 'upstream-sync: %s\n' "$*" >&2; exit 1; }
note() { printf 'upstream-sync: %s\n' "$*" >&2; }

usage() {
  printf 'Usage: %s pinned-sha|remote-sha|check|sync [<sha>]|upstream-diff <old> <new> <file>|branch-ownership <branch>\n' "${0##*/}" >&2
}

require_commit() {
  [[ ${1:-} =~ ^[0-9a-f]{40}$ ]] || die "expected a 40-character lowercase commit SHA, got '${1:-}'"
}

# The pin is the "Upstream source" line. Every 40-hex reference in the files
# that carry it must agree, so a half-applied manual edit cannot survive a sync.
pinned_sha() {
  local -a matches
  local file other sha
  mapfile -t matches < <(sed -n 's/.*\*\*Upstream source:\*\*.*SHA `\([0-9a-f]\{40\}\)`.*/\1/p' "$REPO_ROOT/$PIN_DOC")
  [[ ${#matches[@]} -eq 1 ]] || die "expected exactly one pinned upstream SHA in $PIN_DOC, found ${#matches[@]}"
  sha=${matches[0]}
  require_commit "$sha"
  for file in Dockerfile THIRD_PARTY_NOTICES.md "$PIN_DOC"; do
    while IFS= read -r other; do
      [[ $other == "$sha" ]] || die "$file references commit $other, but $PIN_DOC pins $sha"
    done < <(grep -oE '\b[0-9a-f]{40}\b' "$REPO_ROOT/$file" || true)
    grep -q -F -- "$sha" "$REPO_ROOT/$file" || die "$file does not reference the pinned upstream commit $sha"
  done
  printf '%s\n' "$sha"
}

# Resolve the current upstream branch head anonymously; no API rate limit.
remote_sha() {
  local output sha
  output=$(git ls-remote "$UPSTREAM_GIT_URL" "refs/heads/$UPSTREAM_BRANCH") ||
    die "git ls-remote failed for $UPSTREAM_GIT_URL refs/heads/$UPSTREAM_BRANCH"
  [[ -n $output ]] || die "upstream branch not found: $UPSTREAM_GIT_URL refs/heads/$UPSTREAM_BRANCH"
  [[ $(printf '%s\n' "$output" | wc -l) -eq 1 ]] || die "ambiguous ls-remote output for $UPSTREAM_BRANCH"
  sha=${output%%[[:space:]]*}
  require_commit "$sha"
  printf '%s\n' "$sha"
}

# Refuse to overwrite a sync branch that carries commits from other people.
# Prints the fetched origin/<branch> tip (empty when the branch is absent) so
# the caller can bind its force push with --force-with-lease.
branch_ownership() {
  local branch=${1:-} remote_ref remote_branch sha commit author committer foreign=''
  [[ -n $branch ]] || die 'branch-ownership requires a branch name'
  remote_ref="refs/remotes/origin/$branch"
  remote_branch=$(git -C "$REPO_ROOT" ls-remote --heads origin "refs/heads/$branch") ||
    die "could not query origin for refs/heads/$branch"
  if [[ -z $remote_branch ]]; then
    printf '\n'
    return 0
  fi
  git -C "$REPO_ROOT" fetch --quiet --no-tags origin "+refs/heads/$branch:$remote_ref" ||
    die "could not fetch origin/$branch"
  sha=$(git -C "$REPO_ROOT" rev-parse --verify "$remote_ref^{commit}")
  while IFS=$'\t' read -r commit author committer; do
    [[ -n $commit ]] || continue
    if [[ $author != "$SYNC_BOT_IDENTITY" || $committer != "$SYNC_BOT_IDENTITY" ]]; then
      foreign+="$commit author=$author committer=$committer"$'\n'
    fi
  done < <(git -C "$REPO_ROOT" log --format='%H%x09%an <%ae>%x09%cn <%ce>' "$remote_ref" --not HEAD)
  if [[ -n $foreign ]]; then
    printf 'upstream-sync: refusing to overwrite %s: it contains commits not authored or committed by the sync bot:\n%sMove those commits to another branch first; this branch is force-updated by the next run.\n' "$branch" "$foreign" >&2
    exit 1
  fi
  printf '%s\n' "$sha"
}

fetch_file() {
  local sha=$1 name=$2 dest=$3 url
  url="$UPSTREAM_RAW_BASE/$sha/client/server_scripts/awg/$name"
  curl -fsSL --retry 3 --retry-all-errors --retry-delay 2 --max-time 60 --output "$dest" "$url" ||
    die "failed to fetch $url"
  [[ -s $dest ]] || die "empty upstream file fetched: $url"
}

fetch_upstream() {
  local sha=$1 dir=$2 name
  mkdir -p "$dir"
  for name in "${UPSTREAM_FILES[@]}"; do
    fetch_file "$sha" "$name" "$dir/$name"
  done
}

# Replace the single upstream idle line with the panel process. Refuses to
# guess when the upstream shape changed.
adapt_start() {
  local src=$1 dest=$2 count
  count=$(grep -c -x -F -- "$UPSTREAM_IDLE_LINE" "$src" || true)
  [[ $count -eq 1 ]] ||
    die "expected exactly one '$UPSTREAM_IDLE_LINE' line in upstream start.sh, found $count; refusing to guess the adaptation"
  awk -v idle="$UPSTREAM_IDLE_LINE" -v adapted="$ADAPTED_START_LINE" \
    '$0 == idle { print adapted; next } { print }' "$src" > "$dest"
}

verify_vendored() {
  local sha=$1 dir=$2 name adapted
  for name in "${VENDORED_FILES[@]}"; do
    cmp -s "$dir/$name" "$REPO_ROOT/$UPSTREAM_DIR/$name" ||
      die "local $UPSTREAM_DIR/$name does not match upstream $sha; reconcile the manual drift before syncing"
  done
  adapted=$(mktemp)
  TMP_PATHS+=("$adapted")
  # Scratch files and directories share TMP_PATHS; cleanup removes both.
  adapt_start "$dir/start.sh" "$adapted"
  [[ $(grep -c -x -F -- "$ADAPTED_START_LINE" "$REPO_ROOT/$UPSTREAM_DIR/start.sh" || true) -eq 1 ]] ||
    die "expected exactly one '$ADAPTED_START_LINE' line in $UPSTREAM_DIR/start.sh"
  cmp -s "$adapted" "$REPO_ROOT/$UPSTREAM_DIR/start.sh" ||
    die "local $UPSTREAM_DIR/start.sh does not match upstream $sha with the documented one-line adaptation; reconcile the manual drift before syncing"
  cmp -s "$REPO_ROOT/$UPSTREAM_DIR/template.conf" "$REPO_ROOT/$EMBEDDED_TEMPLATE" ||
    die "$EMBEDDED_TEMPLATE diverges from $UPSTREAM_DIR/template.conf; fix the embedded copy first"
  note "vendored files match upstream $sha"
}

sha256_prefix() { sha256sum "$1" | cut -c1-8; }

# Rewrite a literal in every tracked text file. Values are hex, so sed is safe;
# git grep keeps the change to tracked files only.
replace_literal_in_tracked() {
  local old=$1 new=$2 file
  [[ $old != "$new" ]] || return 0
  while IFS= read -r file; do
    sed -i "s/$old/$new/g" "$REPO_ROOT/$file"
  done < <(git -C "$REPO_ROOT" grep -l -F -- "$old" -- . || true)
}

# Same, but whole words only: a short prefix inside a longer digest must stay.
replace_word_in_tracked() {
  local old=$1 new=$2 file
  [[ $old != "$new" ]] || return 0
  while IFS= read -r file; do
    sed -i -E "s/\\b$old\\b/$new/g" "$REPO_ROOT/$file"
  done < <(git -C "$REPO_ROOT" grep -l -F -- "$old" -- . || true)
}

base_image_digest() {
  local -a matches
  mapfile -t matches < <(sed -n 's|^FROM amneziavpn/amneziawg-go:latest@sha256:\([0-9a-f]\{64\}\)$|\1|p' "$REPO_ROOT/Dockerfile")
  [[ ${#matches[@]} -eq 1 ]] || die "expected exactly one amneziawg-go digest pin in Dockerfile, found ${#matches[@]}"
  printf '%s\n' "${matches[0]}"
}

# The Dockerfile digest is owned by Renovate; copy its value into the documents
# that quote it.
sync_base_image_docs() {
  local digest file
  digest=$(base_image_digest)
  while IFS= read -r file; do
    [[ $file == Dockerfile ]] && continue
    sed -i -E "s|(amneziawg-go:latest@sha256:)[0-9a-f]{64}|\1$digest|g" "$REPO_ROOT/$file"
  done < <(git -C "$REPO_ROOT" grep -l -F -- 'amneziawg-go:latest@sha256:' -- . || true)
}

verify_base_image_docs() {
  local digest file other
  digest=$(base_image_digest)
  while IFS= read -r file; do
    [[ $file == Dockerfile ]] && continue
    while IFS= read -r other; do
      [[ $other == "$digest" ]] || die "$file quotes base-image digest $other, but Dockerfile pins $digest"
    done < <(grep -oE 'amneziawg-go:latest@sha256:[0-9a-f]{64}' "$REPO_ROOT/$file" | sed 's/.*sha256://' || true)
  done < <(git -C "$REPO_ROOT" grep -l -F -- 'amneziawg-go:latest@sha256:' -- . || true)
}

# Every documented "sha256 `<prefix>...`" must still name a vendored file.
verify_documented_sha256() {
  local -a prefixes=()
  local file prefix
  for file in "${VENDORED_FILES[@]}"; do
    prefixes+=("$(sha256_prefix "$REPO_ROOT/$UPSTREAM_DIR/$file")")
  done
  while IFS= read -r prefix; do
    [[ " ${prefixes[*]} " == *" $prefix "* ]] ||
      die "documented sha256 prefix $prefix matches no vendored file; run upstream-sync.sh sync"
  done < <(grep -oE 'sha256 `[0-9a-f]{8}' "$REPO_ROOT/$PIN_DOC" | sed 's/.*`//' || true)
}

check() {
  local sha dir
  sha=$(pinned_sha)
  dir=$(mktemp -d)
  TMP_PATHS+=("$dir")
  fetch_upstream "$sha" "$dir"
  verify_vendored "$sha" "$dir"
  verify_documented_sha256
  verify_base_image_docs
  note "check passed for upstream $sha"
}

# Update vendored files and references to <sha> (default: current dev head).
# Prints changed paths; prints nothing when already in sync.
sync() {
  local new=${1:-} old dir_old dir_new adapted line_old line_new before after
  [[ -n $new ]] || new=$(remote_sha)
  require_commit "$new"
  old=$(pinned_sha)
  before=$(mktemp)
  TMP_PATHS+=("$before")
  git -C "$REPO_ROOT" diff --name-only > "$before"
  if [[ $new != "$old" ]]; then
    dir_old=$(mktemp -d)
    TMP_PATHS+=("$dir_old")
    dir_new=$(mktemp -d)
    TMP_PATHS+=("$dir_new")
    fetch_upstream "$old" "$dir_old"
    verify_vendored "$old" "$dir_old"
    fetch_upstream "$new" "$dir_new"
    adapted=$(mktemp)
    TMP_PATHS+=("$adapted")
    adapt_start "$dir_new/start.sh" "$adapted"
    # Line references in docs are manual; surface a moved adaptation line.
    line_old=$(grep -n -x -F -- "$UPSTREAM_IDLE_LINE" "$dir_old/start.sh" | cut -d: -f1)
    line_new=$(grep -n -x -F -- "$UPSTREAM_IDLE_LINE" "$dir_new/start.sh" | cut -d: -f1)
    if [[ $line_old != "$line_new" ]]; then
      note "warning: the start.sh adaptation moved from line $line_old to line $line_new; update line references in $PIN_DOC by hand"
    fi
    cp "$dir_new/configure_container.sh" "$REPO_ROOT/$UPSTREAM_DIR/configure_container.sh"
    cp "$adapted" "$REPO_ROOT/$UPSTREAM_DIR/start.sh"
    cp "$dir_new/template.conf" "$REPO_ROOT/$UPSTREAM_DIR/template.conf"
    cp "$dir_new/template.conf" "$REPO_ROOT/$EMBEDDED_TEMPLATE"
    replace_literal_in_tracked "$old" "$new"
    replace_word_in_tracked "${old:0:8}" "${new:0:8}"
    replace_word_in_tracked "$(sha256_prefix "$dir_old/configure_container.sh")" "$(sha256_prefix "$dir_new/configure_container.sh")"
    replace_word_in_tracked "$(sha256_prefix "$dir_old/template.conf")" "$(sha256_prefix "$dir_new/template.conf")"
    verify_vendored "$new" "$dir_new"
  fi
  sync_base_image_docs
  # Report only paths this run changed; an already-dirty tree keeps its old list.
  after=$(mktemp)
  TMP_PATHS+=("$after")
  git -C "$REPO_ROOT" diff --name-only > "$after"
  comm -13 <(sort "$before") <(sort "$after")
}

upstream_diff() {
  local old=${1:-} new=${2:-} name=${3:-} dir_old dir_new status=0
  require_commit "$old"
  require_commit "$new"
  case "$name" in
    configure_container.sh|start.sh|template.conf|Dockerfile|run_container.sh) ;;
    *) die "unknown upstream file: '${name}'" ;;
  esac
  dir_old=$(mktemp -d)
  TMP_PATHS+=("$dir_old")
  dir_new=$(mktemp -d)
  TMP_PATHS+=("$dir_new")
  fetch_file "$old" "$name" "$dir_old/$name"
  fetch_file "$new" "$name" "$dir_new/$name"
  diff -u \
    --label "client/server_scripts/awg/$name @ $old" \
    --label "client/server_scripts/awg/$name @ $new" \
    "$dir_old/$name" "$dir_new/$name" || status=$?
  [[ $status -le 1 ]] || die "diff failed for $name"
}

case "${1:-}" in
  pinned-sha) pinned_sha ;;
  remote-sha) remote_sha ;;
  check) check ;;
  sync) shift; sync "${1:-}" ;;
  upstream-diff) shift; upstream_diff "${1:-}" "${2:-}" "${3:-}" ;;
  branch-ownership) shift; branch_ownership "${1:-}" ;;
  *) usage; exit 2 ;;
esac
