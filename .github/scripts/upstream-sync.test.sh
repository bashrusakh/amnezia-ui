#!/usr/bin/env bash
# Fixture-based tests for upstream-sync.sh. No network access: upstream files
# are served from a local directory through curl file:// URLs, and the remote
# branch head comes from a local git repository.
set -euo pipefail
script="$(cd "$(dirname "$0")" && pwd)/upstream-sync.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail() { printf 'upstream-sync.test: %s\n' "$*" >&2; exit 1; }
expect_eq() { [[ $1 == "$2" ]] || fail "expected '$2', got '$1'${3:+ ($3)}"; }
prefix() { sha256sum "$1" | cut -c1-8; }

old=1111111111111111111111111111111111111111
new=2222222222222222222222222222222222222222
old8=${old:0:8}
new8=${new:0:8}
digest_old=$(printf 'a%.0s' {1..64})
digest_new=$(printf 'b%.0s' {1..64})

repo=$tmp/repo
raw=$tmp/raw
old_up=$raw/$old/client/server_scripts/awg
new_up=$raw/$new/client/server_scripts/awg
mkdir -p "$old_up" "$new_up" "$repo/upstream/awg" "$repo/internal/awg" "$repo/scripts" "$repo/docs"

# --- upstream fixtures -------------------------------------------------------
write_upstream() { # <dir> <label>
  local dir=$1 label=$2
  printf '%s configure\n' "$label" > "$dir/configure_container.sh"
  printf '%s template\n' "$label" > "$dir/template.conf"
  printf '#!/bin/bash\necho "%s startup"\ntail -f /dev/null\n' "$label" > "$dir/start.sh"
  printf '%s dockerfile\n' "$label" > "$dir/Dockerfile"
  printf '%s run container\n' "$label" > "$dir/run_container.sh"
}
write_upstream "$old_up" old
write_upstream "$new_up" new
cp "$new_up/start.sh" "$tmp/new-start.sh"

# --- repository fixture ------------------------------------------------------
cp "$old_up/configure_container.sh" "$repo/upstream/awg/configure_container.sh"
cp "$old_up/template.conf" "$repo/upstream/awg/template.conf"
cp "$old_up/template.conf" "$repo/internal/awg/template.conf"
awk -v idle='tail -f /dev/null' -v adapted='exec /opt/amnezia/bin/awg-panel' \
  '$0 == idle { print adapted; next } { print }' "$old_up/start.sh" > "$repo/upstream/awg/start.sh"
printf '# upstream @ %s\nFROM amneziavpn/amneziawg-go:latest@sha256:%s\n' "$old" "$digest_old" > "$repo/Dockerfile"

conf_prefix=$(prefix "$repo/upstream/awg/configure_container.sh")
tmpl_prefix=$(prefix "$repo/upstream/awg/template.conf")
cat > "$repo/docs/integration-decisions.md" <<'EOF'
# Decisions

**Upstream source:** `amnezia-vpn/amnezia-client`, branch `dev`, SHA `@OLD@`. All references target this SHA.

| Base | `amneziavpn/amneziawg-go:latest@sha256:@DIGEST@` |

configure sha256 `@CONF@…`, template sha256 `@TMPL@…`.
EOF
sed -i -e "s/@OLD@/$old/" -e "s/@DIGEST@/$digest_old/" -e "s/@CONF@/$conf_prefix/" -e "s/@TMPL@/$tmpl_prefix/" \
  "$repo/docs/integration-decisions.md"
cat > "$repo/THIRD_PARTY_NOTICES.md" <<'EOF'
# Notices

- Commit: https://github.com/amnezia-vpn/amnezia-client/tree/@OLD@
- Base image: `amneziavpn/amneziawg-go:latest@sha256:@DIGEST@`
EOF
sed -i -e "s/@OLD@/$old/" -e "s/@DIGEST@/$digest_old/" "$repo/THIRD_PARTY_NOTICES.md"

# A longer digest that starts with the short commit prefix and one that starts
# with a documented sha256 prefix: both must survive word-boundary replacement.
unrelated_commit=${old8}$(printf '0%.0s' {1..56})
unrelated_sha=${tmpl_prefix}$(printf '0%.0s' {1..56})
cat > "$repo/scripts/run-container.sh" <<EOF
#!/bin/bash
# Adapted from run_container.sh @ $old8.
# Unrelated digests: $unrelated_commit $unrelated_sha
EOF

git -C "$repo" init -q
git -C "$repo" add -A

mkdir -p "$tmp/upstream-git"
git -C "$tmp/upstream-git" init -q
git -C "$tmp/upstream-git" checkout -q -b dev
printf 'upstream\n' > "$tmp/upstream-git/file"
git -C "$tmp/upstream-git" add file
git -C "$tmp/upstream-git" -c user.name=test -c user.email=test@example.com commit -q -m fixture
remote_head=$(git -C "$tmp/upstream-git" rev-parse HEAD)

run() {
  REPO_ROOT=$repo UPSTREAM_RAW_BASE="file://$raw" UPSTREAM_GIT_URL=$tmp/upstream-git UPSTREAM_BRANCH=dev \
    bash "$script" "$@"
}

# --- pin resolution ----------------------------------------------------------
# Production parsers against this checkout (default REPO_ROOT, no network).
real_root=$(cd "$(dirname "$0")/../.." && pwd)
real_sha=$(unset REPO_ROOT; bash "$script" pinned-sha)
[[ $real_sha =~ ^[0-9a-f]{40}$ ]] || fail "real pinned-sha returned '$real_sha'"
grep -q -F -- "$real_sha" "$real_root/docs/integration-decisions.md" || fail 'real pinned-sha is absent from the pin doc'

expect_eq "$(run pinned-sha)" "$old" 'pinned-sha reads the pin from the docs'
expect_eq "$(run remote-sha)" "$remote_head" 'remote-sha reads the upstream branch'
run check 2> /dev/null

# --- consistency checks ------------------------------------------------------
printf '\n- stale: https://github.com/amnezia-vpn/amnezia-client/tree/%s\n' "$new" >> "$repo/THIRD_PARTY_NOTICES.md"
if output=$(run pinned-sha 2>&1); then fail 'pinned-sha accepted a disagreeing commit reference'; fi
[[ $output == *"references commit $new"* ]] || fail "unexpected pin conflict error: $output"
git -C "$repo" checkout -- THIRD_PARTY_NOTICES.md

sed -i "s/$digest_old/$digest_new/" "$repo/docs/integration-decisions.md"
if output=$(run check 2>&1); then fail 'check accepted a stale base-image digest'; fi
[[ $output == *'quotes base-image digest'* ]] || fail "unexpected digest error: $output"
git -C "$repo" checkout -- docs/integration-decisions.md

sed -i -E 's/sha256 `[0-9a-f]{8}/sha256 `deadbeef/' "$repo/docs/integration-decisions.md"
if output=$(run check 2>&1); then fail 'check accepted an unknown sha256 prefix'; fi
[[ $output == *'documented sha256 prefix deadbeef'* ]] || fail "unexpected sha256 error: $output"
git -C "$repo" checkout -- docs/integration-decisions.md

# --- safety: manual drift and lost adaptation are refused ---------------------
printf '# drift\n' >> "$repo/upstream/awg/configure_container.sh"
if output=$(run sync "$new" 2>&1); then fail 'sync accepted a drifted vendored file'; fi
[[ $output == *'does not match upstream'* ]] || fail "unexpected drift error: $output"
git -C "$repo" checkout -- upstream/awg/configure_container.sh

sed -i '/exec \/opt\/amnezia\/bin\/awg-panel/d' "$repo/upstream/awg/start.sh"
if output=$(run sync "$new" 2>&1); then fail 'sync accepted a missing start.sh adaptation'; fi
[[ $output == *"expected exactly one 'exec /opt/amnezia/bin/awg-panel'"* ]] || fail "unexpected adaptation error: $output"
git -C "$repo" checkout -- upstream/awg/start.sh

printf 'tail -f /dev/null\n' >> "$new_up/start.sh"
if output=$(run sync "$new" 2>&1); then fail 'sync guessed an ambiguous upstream adaptation'; fi
[[ $output == *'refusing to guess the adaptation'* ]] || fail "unexpected upstream adaptation error: $output"
cp "$tmp/new-start.sh" "$new_up/start.sh"

# --- sync --------------------------------------------------------------------
run sync "$new" > "$tmp/changed" 2> /dev/null
expected_changed=$(printf '%s\n' \
  Dockerfile \
  THIRD_PARTY_NOTICES.md \
  docs/integration-decisions.md \
  internal/awg/template.conf \
  scripts/run-container.sh \
  upstream/awg/configure_container.sh \
  upstream/awg/start.sh \
  upstream/awg/template.conf | sort)
expect_eq "$(sort "$tmp/changed")" "$expected_changed" 'sync reports exactly the changed paths'

cmp -s "$new_up/configure_container.sh" "$repo/upstream/awg/configure_container.sh" || fail 'configure_container.sh not synced'
cmp -s "$new_up/template.conf" "$repo/upstream/awg/template.conf" || fail 'template.conf not synced'
cmp -s "$new_up/template.conf" "$repo/internal/awg/template.conf" || fail 'embedded template not synced'
awk -v idle='tail -f /dev/null' -v adapted='exec /opt/amnezia/bin/awg-panel' \
  '$0 == idle { print adapted; next } { print }' "$new_up/start.sh" > "$tmp/expected-start.sh"
cmp -s "$tmp/expected-start.sh" "$repo/upstream/awg/start.sh" || fail 'start.sh adaptation not applied'

grep -q -F -- "$new" "$repo/Dockerfile" || fail 'Dockerfile pin not updated'
grep -q -F -- "$new" "$repo/THIRD_PARTY_NOTICES.md" || fail 'THIRD_PARTY_NOTICES pin not updated'
grep -q -F -- "$new" "$repo/docs/integration-decisions.md" || fail 'docs pin not updated'
! grep -q -F -- "$old" "$repo/Dockerfile" || fail 'old pin left in Dockerfile'
grep -q -F -- "$new8" "$repo/scripts/run-container.sh" || fail 'short commit prefix not updated'
grep -q -F -- "$unrelated_commit" "$repo/scripts/run-container.sh" || fail 'unrelated digest was rewritten'
grep -q -F -- "$unrelated_sha" "$repo/scripts/run-container.sh" || fail 'sha256 prefix inside a digest was rewritten'

new_conf_prefix=$(prefix "$new_up/configure_container.sh")
new_tmpl_prefix=$(prefix "$new_up/template.conf")
grep -q -F -- "$new_conf_prefix" "$repo/docs/integration-decisions.md" || fail 'configure sha256 prefix not updated'
grep -q -F -- "$new_tmpl_prefix" "$repo/docs/integration-decisions.md" || fail 'template sha256 prefix not updated'
run check 2> /dev/null

# --- idempotency -------------------------------------------------------------
git -C "$repo" add -A
expect_eq "$(run sync "$new" 2> /dev/null)" '' 'second sync changes nothing'

# --- digest propagation from Dockerfile into docs (Renovate owns the pin) ----
sed -i "s/$digest_old/$digest_new/" "$repo/Dockerfile"
run sync "$new" > "$tmp/digest-changed" 2> /dev/null
grep -qx THIRD_PARTY_NOTICES.md "$tmp/digest-changed" || fail 'digest sync missed THIRD_PARTY_NOTICES.md'
grep -qx docs/integration-decisions.md "$tmp/digest-changed" || fail 'digest sync missed docs/integration-decisions.md'
grep -q -F -- "$digest_new" "$repo/THIRD_PARTY_NOTICES.md" || fail 'THIRD_PARTY digest not propagated'
grep -q -F -- "$digest_new" "$repo/docs/integration-decisions.md" || fail 'docs digest not propagated'
grep -q -F -- "$digest_new" "$repo/Dockerfile" || fail 'Dockerfile digest fixture was not preserved'
run check 2> /dev/null
git -C "$repo" add -A

# --- check detects a diverged embedded template -------------------------------
printf 'drift\n' >> "$repo/internal/awg/template.conf"
if run check 2> /dev/null; then fail 'check accepted a diverged embedded template'; fi
git -C "$repo" checkout -- internal/awg/template.conf

# --- upstream diff for the PR body -------------------------------------------
diff_out=$(run upstream-diff "$old" "$new" Dockerfile)
[[ $diff_out == *'-old dockerfile'* && $diff_out == *'+new dockerfile'* ]] || fail "unexpected upstream diff: $diff_out"
expect_eq "$(run upstream-diff "$old" "$old" Dockerfile)" '' 'identical revisions produce no diff'

# --- branch ownership guard --------------------------------------------------
origin=$tmp/origin.git
work=$tmp/ownership
bot_name='github-actions[bot]'
bot_email='41898282+github-actions[bot]@users.noreply.github.com'
git init -q --bare "$origin"
git init -q -b master "$work"
git -C "$work" remote add origin "$origin"
printf 'base\n' > "$work/base.txt"
git -C "$work" add base.txt
git -C "$work" -c user.name=test -c user.email=test@example.com commit -q -m base
git -C "$work" push -q origin master

ownership() { REPO_ROOT=$work bash "$script" branch-ownership "$1"; }

# No remote branch: empty lease, so the push must create the ref.
expect_eq "$(ownership ci/absent)" '' 'absent branch yields an empty lease'

# Bot-only branch: the fetched tip is returned for the lease.
git -C "$work" switch -q -c ci/bot-only
printf 'bot\n' > "$work/bot.txt"
git -C "$work" add bot.txt
git -C "$work" -c user.name="$bot_name" -c user.email="$bot_email" commit -q -m bot
git -C "$work" push -q origin ci/bot-only
git -C "$work" switch -q master
expect_eq "$(ownership ci/bot-only)" "$(git -C "$origin" rev-parse ci/bot-only)" 'bot branch yields its tip'

# Human commit on top of a bot commit: refused.
git -C "$work" switch -q -c ci/human
printf 'bot\n' > "$work/bot.txt"
git -C "$work" add bot.txt
git -C "$work" -c user.name="$bot_name" -c user.email="$bot_email" commit -q -m bot
printf 'human\n' > "$work/human.txt"
git -C "$work" add human.txt
git -C "$work" -c user.name=Human -c user.email=human@example.com commit -q -m human
git -C "$work" push -q origin ci/human
git -C "$work" switch -q master
if output=$(ownership ci/human 2>&1); then fail 'branch-ownership accepted a human commit'; fi
[[ $output == *'not authored or committed by the sync bot'* ]] || fail "unexpected ownership error: $output"
[[ $output == *'Human <human@example.com>'* ]] || fail "ownership error omits the human identity: $output"

# Amended bot commit (bot author, human committer): refused.
git -C "$work" switch -q -c ci/amended
printf 'bot\n' > "$work/bot.txt"
git -C "$work" add bot.txt
git -C "$work" -c user.name="$bot_name" -c user.email="$bot_email" commit -q -m bot
GIT_COMMITTER_NAME=Human GIT_COMMITTER_EMAIL=human@example.com \
  git -C "$work" commit -q --amend --no-edit
git -C "$work" push -q origin ci/amended
git -C "$work" switch -q master
if output=$(ownership ci/amended 2>&1); then fail 'branch-ownership accepted an amended bot commit'; fi
[[ $output == *'committer=Human <human@example.com>'* ]] || fail "ownership error omits the foreign committer: $output"

echo 'Upstream sync helper tests passed'
