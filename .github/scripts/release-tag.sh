#!/usr/bin/env bash
# Gate Docker image publication on canonical Git release tags.
# Usage: release-tag.sh validate|current
#
# GITHUB_REF_NAME is the pushed tag and GITHUB_SHA the commit it must still
# point at. RELEASE_REMOTE (default origin) and RELEASE_BRANCH (default master)
# name the branch that decides whether a stable tag is still the newest release.

release_tag_regex='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$'
stable_tag_regex='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
minimum_version='0.2.0'
maximum_tag_length=128

usage() {
  printf 'Usage: %s validate|current\n' "${0##*/}" >&2
}

is_release_tag() {
  [[ $1 =~ $release_tag_regex && ${#1} -le $maximum_tag_length ]]
}

is_stable_tag() {
  [[ $1 =~ $stable_tag_regex ]]
}

base_version() {
  local version=${1#v}
  printf '%s\n' "${version%%-*}"
}

# Compare two non-negative decimal integers without overflowing the shell.
compare_numbers() {
  if (( ${#1} < ${#2} )); then
    printf '%s\n' -1
  elif (( ${#1} > ${#2} )); then
    printf '%s\n' 1
  elif [[ $1 < $2 ]]; then
    printf '%s\n' -1
  elif [[ $1 > $2 ]]; then
    printf '%s\n' 1
  else
    printf '%s\n' 0
  fi
}

# Compare X.Y.Z versions; print -1 when left is older, 0 when equal, 1 when newer.
compare_versions() {
  local left=$1 right=$2 index result
  local -a left_fields right_fields
  IFS=. read -r -a left_fields <<< "$left"
  IFS=. read -r -a right_fields <<< "$right"
  for index in 0 1 2; do
    result=$(compare_numbers "${left_fields[$index]}" "${right_fields[$index]}")
    if [[ $result != 0 ]]; then
      printf '%s\n' "$result"
      return 0
    fi
  done
  printf '%s\n' 0
}

# Accept only canonical, Docker-tag-safe release tags newer than the 0.2.0
# image that is already published.
validate_tag() {
  local tag=$1
  if [[ -z $tag ]]; then
    printf 'release-tag: tag name is empty\n' >&2
    return 1
  fi
  if (( ${#tag} > maximum_tag_length )); then
    printf 'release-tag: %s is longer than %d characters\n' "$tag" "$maximum_tag_length" >&2
    return 1
  fi
  if ! is_release_tag "$tag"; then
    printf 'release-tag: %s is not a canonical vX.Y.Z or vX.Y.Z-prerelease tag\n' "$tag" >&2
    return 1
  fi
  if [[ $(compare_versions "$(base_version "$tag")" "$minimum_version") != 1 ]]; then
    printf 'release-tag: %s must be newer than %s, the last published stable image\n' "$tag" "$minimum_version" >&2
    return 1
  fi
}

# Refresh branch and tag refs together so moved or deleted tags cannot linger.
fetch_release_refs() {
  local remote=$1 branch=$2
  # Keep stdout clean for `current`; fetch progress belongs in the log.
  git fetch --prune "$remote" "$branch" '+refs/tags/*:refs/tags/*' >&2
}

# Resolve the refreshed branch head. Remote URLs have no refs/remotes entry,
# so fall back to the branch fetched first into FETCH_HEAD.
remote_branch_head() {
  local remote=$1 branch=$2 head
  if head=$(git rev-parse --verify --quiet "refs/remotes/$remote/$branch^{commit}"); then
    printf '%s\n' "$head"
    return 0
  fi
  if head=$(git rev-parse --verify --quiet 'FETCH_HEAD^{commit}'); then
    printf '%s\n' "$head"
    return 0
  fi
  printf 'release-tag: cannot resolve %s/%s after fetch\n' "$remote" "$branch" >&2
  return 1
}

tag_commit() {
  git rev-parse --verify --quiet "refs/tags/$1^{commit}"
}

# The tag must still exist and resolve to the commit the workflow ran for.
require_tag_at_sha() {
  local tag=$1 expected=$2 commit
  if ! commit=$(tag_commit "$tag"); then
    printf 'release-tag: tag %s does not exist\n' "$tag" >&2
    return 1
  fi
  if [[ -z $expected ]]; then
    printf 'release-tag: GITHUB_SHA is not set\n' >&2
    return 1
  fi
  if ! expected=$(git rev-parse --verify --quiet "$expected^{commit}"); then
    printf 'release-tag: GITHUB_SHA is not a commit\n' >&2
    return 1
  fi
  if [[ $commit != "$expected" ]]; then
    printf 'release-tag: tag %s points to %s, not GITHUB_SHA %s\n' "$tag" "$commit" "$expected" >&2
    return 1
  fi
}

require_tag_merged() {
  local tag=$1 head=$2 commit
  commit=$(tag_commit "$tag")
  if ! git merge-base --is-ancestor "$commit" "$head"; then
    printf 'release-tag: tag %s is not merged into the release branch\n' "$tag" >&2
    return 1
  fi
}

# Print the highest canonical stable tag whose commit is merged into $1.
highest_merged_stable_tag() {
  local head=$1 tag commit best='' tags
  tags=$(git for-each-ref --format='%(refname:strip=2)' refs/tags)
  while IFS= read -r tag; do
    [[ -n $tag ]] || continue
    is_stable_tag "$tag" || continue
    commit=$(tag_commit "$tag") || continue
    git merge-base --is-ancestor "$commit" "$head" || continue
    if [[ -z $best || $(compare_versions "${tag#v}" "${best#v}") == 1 ]]; then
      best=$tag
    fi
  done <<< "$tags"
  printf '%s\n' "$best"
}

# Stable tags stay current only while no higher stable tag is merged, so a
# re-run of an old tag cannot move latest/stable backwards.
release_is_current() {
  local tag=$1 head=$2 highest
  if ! is_stable_tag "$tag"; then
    printf '%s\n' false
    return 0
  fi
  highest=$(highest_merged_stable_tag "$head")
  if [[ -n $highest ]] && [[ $(compare_versions "${tag#v}" "${highest#v}") == -1 ]]; then
    printf '%s\n' false
  else
    printf '%s\n' true
  fi
}

main() {
  set -euo pipefail
  local mode=${1:-} tag=${GITHUB_REF_NAME:-} remote=${RELEASE_REMOTE:-origin}
  local branch=${RELEASE_BRANCH:-master} head
  case "$mode" in
    validate|current) ;;
    *) usage; return 2 ;;
  esac
  validate_tag "$tag"
  if ! fetch_release_refs "$remote" "$branch"; then
    printf 'release-tag: failed to refresh %s/%s\n' "$remote" "$branch" >&2
    return 1
  fi
  head=$(remote_branch_head "$remote" "$branch")
  require_tag_at_sha "$tag" "${GITHUB_SHA:-}"
  require_tag_merged "$tag" "$head"
  if [[ $mode == current ]]; then
    release_is_current "$tag" "$head"
  fi
}

# Sourceable by tests: define functions without running when sourced.
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  main "$@"
fi
