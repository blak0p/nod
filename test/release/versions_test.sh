#!/bin/sh
# Tests for scripts/check-versions.sh and scripts/bump-version.sh
# (odd/tasks/distribution.md T11/S3-S6). Works on a temp copy of the files;
# the repository is never modified.
#
# Run: sh test/release/versions_test.sh
set -eu

REPO_DIR=$(cd "$(dirname "$0")/../.." && pwd)
FILES="core/cmd/nod/main.go
core/setup/setup.go
adapters/claude-code/nod/.claude-plugin/plugin.json
adapters/antigravity/nod/plugin.json
adapters/codex/src/server.js
adapters/claude-code/nod/hooks/register.js
adapters/opencode/nod/src/version.js
adapters/codex/package.json
adapters/opencode/package.json
adapters/pi/package.json"

WORK=$(mktemp -d) || { echo "FAIL: could not create temp dir" >&2; exit 1; }
trap 'rm -rf "$WORK"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
pass() { echo "ok: $*"; }

fresh_copy() {
    rm -rf "$WORK/tree"
    mkdir -p "$WORK/tree/scripts"
    cp "$REPO_DIR/scripts/check-versions.sh" "$REPO_DIR/scripts/bump-version.sh" "$WORK/tree/scripts/"
    for cf in $FILES; do
        mkdir -p "$WORK/tree/$(dirname "$cf")"
        cp "$REPO_DIR/$cf" "$WORK/tree/$cf"
    done
}

check() { sh "$WORK/tree/scripts/check-versions.sh" "$1"; }

before=$(cd "$REPO_DIR" && git status --porcelain)

# 1. bump to a version, then check passes (also: matching versions pass).
fresh_copy
sh "$WORK/tree/scripts/bump-version.sh" 7.8.9 >/dev/null || fail "bump failed"
check 7.8.9 >/dev/null 2>&1 || fail "check after bump should pass"
pass "bump then check passes"
check 7.8.8 >/dev/null 2>&1 && fail "check against another version should fail"
pass "wrong expected version fails"

# 2. each single mismatched file is reported and fails.
for f in $FILES; do
    fresh_copy
    sh "$WORK/tree/scripts/bump-version.sh" 7.8.9 >/dev/null
    sed 's/7\.8\.9/1.2.3/' "$WORK/tree/$f" > "$WORK/tmp" && cp "$WORK/tmp" "$WORK/tree/$f"
    if out=$(check 7.8.9 2>&1); then fail "mismatch in $f should fail"; fi
    printf '%s\n' "$out" | grep -q "$f" || fail "output should name $f: $out"
    for g in $FILES; do
        [ "$g" = "$f" ] && continue
        printf '%s\n' "$out" | grep -q "$g" && fail "output should not name $g: $out"
    done
    pass "mismatch reported: $f"
done

# 3. several mismatches are all listed.
fresh_copy
sh "$WORK/tree/scripts/bump-version.sh" 7.8.9 >/dev/null
out=$(check 7.8.8 2>&1) && fail "all-mismatch should fail"
for f in $FILES; do printf '%s\n' "$out" | grep -q "$f" || fail "output should list $f"; done
pass "every mismatching file is listed"

# 4. invalid versions are rejected.
check 1.2 >/dev/null 2>&1 && fail "invalid version accepted by check"
sh "$WORK/tree/scripts/bump-version.sh" v1.2.3 >/dev/null 2>&1 && fail "invalid version accepted by bump"
pass "non-semver rejected"

# 5. the repository was not touched.
after=$(cd "$REPO_DIR" && git status --porcelain)
[ "$before" = "$after" ] || fail "repository changed"
pass "repository untouched"
