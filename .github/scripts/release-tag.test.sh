#!/usr/bin/env bash
# Hermetic tests for release-tag.sh: parsing, version floor, numeric ordering,
# and remote refresh against a temporary bare repository.
set -euo pipefail
# Isolate from the host's Git identity, signing and default-branch settings.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_EDITOR=true
script=$(cd "$(dirname "$0")" && pwd)/release-tag.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
source "$script"

fail() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

assert_equal() {
  local label=$1 expected=$2 actual=$3
  [[ $actual == "$expected" ]] || fail "$label: expected '$expected', got '$actual'"
}

assert_valid() {
  validate_tag "$1" 2>/dev/null || fail "expected '$1' to be accepted"
}

assert_invalid() {
  if validate_tag "$1" 2>/dev/null; then
    fail "expected '$1' to be rejected"
  fi
}

# Parsing: canonical tags only, within Docker's tag length limit.
assert_valid v1.2.3
assert_valid v0.2.1
assert_valid v1.2.3-rc.1
assert_invalid 1.2.3
assert_invalid v1.2
assert_invalid v01.2.3
assert_invalid v1.2.3+build
assert_invalid v1.2.3-
assert_invalid latest
assert_invalid ''
assert_invalid "v1.2.3-$(printf 'a%.0s' {1..130})"
is_stable_tag v1.2.3 || fail 'v1.2.3 should be stable'
if is_stable_tag v1.2.3-rc.1; then fail 'v1.2.3-rc.1 should not be stable'; fi

# Floor: the 0.2.0 image already exists in GHCR.
assert_invalid v0.2.0
assert_invalid v0.2.0-rc.1
assert_invalid v0.1.9
assert_valid v0.2.1

# Numeric ordering, not completion order.
assert_equal 'compare 1.9.9 with 1.10.0' -1 "$(compare_versions 1.9.9 1.10.0)"
assert_equal 'compare 1.10.0 with 1.9.9' 1 "$(compare_versions 1.10.0 1.9.9)"
assert_equal 'compare 2.0.3 with 2.0.3' 0 "$(compare_versions 2.0.3 2.0.3)"

# Integration against a local bare remote: no network access.
remote=$tmp/remote.git
repo=$tmp/repo
git init -q --bare -b master "$remote"
git init -q -b master "$repo"
git -C "$repo" config user.email release-tag@example.invalid
git -C "$repo" config user.name 'Release Tag Test'
git -C "$repo" remote add origin "$remote"
printf 'one\n' > "$repo/file"
git -C "$repo" add file
git -C "$repo" commit -qm one
git -C "$repo" push -q origin master

run() { # mode tag sha [remote] [branch]
  local mode=$1 tag=$2 sha=$3 remote_name=${4:-origin} branch_name=${5:-master}
  (
    cd "$repo" &&
      GITHUB_REF_NAME="$tag" GITHUB_SHA="$sha" RELEASE_REMOTE="$remote_name" \
        RELEASE_BRANCH="$branch_name" bash "$script" "$mode"
  )
}

expect_valid() {
  run validate "$1" "$2" || fail "expected $1 at $2 to validate"
}

expect_rejected() {
  if run validate "$1" "$2" 2>/dev/null; then
    fail "expected $1 at $2 to be rejected"
  fi
}

expect_current() { # tag sha expected-word
  local output
  output=$(run current "$1" "$2") || fail "expected current $1 to succeed"
  assert_equal "current $1" "$3" "$output"
}

first=$(git -C "$repo" rev-parse HEAD)
git -C "$repo" tag v1.2.3 "$first"
git -C "$repo" push -q origin v1.2.3
printf 'two\n' > "$repo/file"
git -C "$repo" commit -qam two
git -C "$repo" push -q origin master
second=$(git -C "$repo" rev-parse HEAD)
git -C "$repo" tag v1.9.9 "$second"
git -C "$repo" tag v1.10.0 "$second"
git -C "$repo" push -q origin v1.9.9 v1.10.0

expect_valid v1.2.3 "$first"
expect_valid v1.9.9 "$second"
expect_current v1.10.0 "$second" true
# 1.10.0 is higher than 1.9.9 even though it was created later alphabetically.
expect_current v1.9.9 "$second" false

# Prereleases validate but never move latest/stable.
git -C "$repo" tag v1.11.0-rc.1 "$second"
git -C "$repo" push -q origin v1.11.0-rc.1
expect_valid v1.11.0-rc.1 "$second"
expect_current v1.11.0-rc.1 "$second" false
expect_current v1.10.0 "$second" true

# A tag deleted remotely is pruned: it no longer exists or suppresses releases.
git -C "$repo" push -q origin :refs/tags/v1.10.0
expect_current v1.9.9 "$second" true
expect_rejected v1.10.0 "$second"

# A tag moved remotely is refreshed to its new commit.
git -C "$repo" tag v1.10.0 "$second"
git -C "$repo" push -q origin v1.10.0
expect_current v1.9.9 "$second" false
git -C "$repo" checkout -q -b side
printf 'side\n' > "$repo/side"
git -C "$repo" add side
git -C "$repo" commit -qm side
side=$(git -C "$repo" rev-parse HEAD)
git -C "$repo" tag -f v1.10.0 "$side" >/dev/null
git -C "$repo" push -q --force origin v1.10.0
git -C "$repo" tag -d v1.10.0 >/dev/null
git -C "$repo" checkout -q master
expect_current v1.9.9 "$second" true
expect_rejected v1.10.0 "$second"
# A tag whose commit is not merged into the release branch is rejected.
expect_rejected v1.10.0 "$side"
git -C "$repo" tag v2.0.0 "$side"
git -C "$repo" push -q origin v2.0.0
expect_rejected v2.0.0 "$side"
expect_current v1.9.9 "$second" true

# Fetch failures fail closed.
if run validate v1.9.9 "$second" origin does-not-exist 2>/dev/null; then
  fail 'expected a fetch failure to fail closed'
fi

printf 'Release tag tests passed\n'
