#!/bin/sh
# Tests for install.sh (odd/tasks/distribution.md T3/S2).
#
# Serves fake release assets from a temp directory with python3
# -m http.server and asserts:
#   1. the asset matching the host OS/arch is the one installed,
#   2. a checksum mismatch fails and installs nothing,
#   3. success installs an executable under a temp HOME and prints "nod setup".
#
# Run: sh test/install/install_test.sh
set -eu

REPO_DIR=$(cd "$(dirname "$0")/../.." && pwd)
INSTALL_SH="$REPO_DIR/install.sh"

WORK=$(mktemp -d) || { echo "FAIL: could not create temp dir" >&2; exit 1; }
SERVER_PID=""
cleanup() {
    [ -n "$SERVER_PID" ] && kill "$SERVER_PID" 2>/dev/null || true
    rm -rf "$WORK"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
pass() { echo "ok: $*"; }

# sha256sum is missing on some macOS versions; shasum -a 256 prints the same format.
sha256() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }

# --- fake release tree ------------------------------------------------------
# Layout the installer expects: $BASE/blak0p/nod/releases/download/<tag>/<asset>
SERVE="$WORK/serve"
DL="$SERVE/blak0p/nod/releases/download"
mkdir -p "$DL/core-v9.9.9" "$DL/core-v8.8.8" "$SERVE/api/repos/blak0p/nod"

# The host asset, using the same mapping as the installer.
case "$(uname -s)" in
    Linux)  GOOS=linux ;;
    Darwin) GOOS=darwin ;;
    *) fail "unsupported OS for this test: $(uname -s)" ;;
esac
case "$(uname -m)" in
    x86_64|amd64)  GOARCH=amd64 ;;
    arm64|aarch64) GOARCH=arm64 ;;
    *) fail "unsupported arch for this test: $(uname -m)" ;;
esac
HOST_ASSET="nod-${GOOS}-${GOARCH}"
HOST_MARKER="fake-binary-$GOOS-$GOARCH"

# One distinguishable fake "binary" per target, so installing the wrong
# asset is detectable.
for goos in linux darwin; do
    for goarch in amd64 arm64; do
        for dir in core-v9.9.9 core-v8.8.8; do
            printf '#!/bin/sh\necho %s\n' "fake-binary-$goos-$goarch" \
                > "$DL/$dir/nod-$goos-$goarch"
            chmod 755 "$DL/$dir/nod-$goos-$goarch"
        done
    done
done

# checksums.txt in sha256sum format, for the good release.
(cd "$DL/core-v9.9.9" && sha256 nod-linux-amd64 nod-linux-arm64 nod-darwin-amd64 nod-darwin-arm64 > checksums.txt)
# For the bad release: correct assets, wrong hashes (mismatch test).
(cd "$DL/core-v8.8.8" && sha256 nod-linux-amd64 nod-linux-arm64 nod-darwin-amd64 nod-darwin-arm64 \
    | sed 's/^[0-9a-f]*/0000000000000000000000000000000000000000000000000000000000000000/' > checksums.txt)

# Fake GitHub API: a newer non-core release listed first, then the core one,
# so the installer must pick the first core-v* tag.
cat > "$SERVE/api/repos/blak0p/nod/releases" <<'JSON'
[
  {"tag_name": "v10.0.0"},
  {"tag_name": "core-v9.9.9"}
]
JSON

# --- serve -------------------------------------------------------------------
PORT=$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
python3 -m http.server "$PORT" --bind 127.0.0.1 --directory "$SERVE" >/dev/null 2>&1 &
SERVER_PID=$!
i=0
while [ $i -lt 50 ]; do
    curl -fsS -o /dev/null "http://127.0.0.1:$PORT/" 2>/dev/null && break
    i=$((i + 1))
    sleep 0.1
done
[ $i -lt 50 ] || fail "fake release server did not come up"

BASE_URL="http://127.0.0.1:$PORT"

# --- test 1+3: success installs the host asset under a temp HOME -------------
HOME_OK="$WORK/home-ok"
mkdir -p "$HOME_OK"
OUT="$WORK/success.out"
if ! env HOME="$HOME_OK" NOD_INSTALL_BASE_URL="$BASE_URL" \
        sh "$INSTALL_SH" --version 9.9.9 >"$OUT" 2>&1; then
    fail "installer failed on a good release: $(cat "$OUT")"
fi
[ -x "$HOME_OK/.local/bin/nod" ] || fail "nod was not installed as an executable under \$HOME/.local/bin"
grep -q "$HOST_MARKER" "$HOME_OK/.local/bin/nod" \
    || fail "installed asset is not the host asset ($HOST_ASSET): $(cat "$HOME_OK/.local/bin/nod")"
grep -q "next: run 'nod setup'" "$OUT" || fail "installer did not print the 'nod setup' next step"
pass "success: installed $HOST_ASSET under a temp HOME and printed 'nod setup'"

# --- test 2: checksum mismatch fails and installs nothing --------------------
HOME_BAD="$WORK/home-bad"
mkdir -p "$HOME_BAD"
ERR="$WORK/mismatch.err"
set +e
env HOME="$HOME_BAD" NOD_INSTALL_BASE_URL="$BASE_URL" \
    sh "$INSTALL_SH" --version 8.8.8 >"$WORK/mismatch.out" 2>"$ERR"
RC=$?
set -e
[ $RC -ne 0 ] || fail "installer succeeded despite a checksum mismatch"
grep -qi "checksum mismatch" "$ERR" || fail "installer did not report a checksum mismatch: $(cat "$ERR")"
[ ! -e "$HOME_BAD/.local/bin/nod" ] || fail "installer installed nod despite a checksum mismatch"
pass "checksum mismatch: non-zero exit, clear error, nothing installed"

# --- test 5: every accepted --version form reaches the same tag ----------------
for form in v9.9.9 core-v9.9.9; do
    HOME_V="$WORK/home-$form"
    mkdir -p "$HOME_V"
    if ! env HOME="$HOME_V" NOD_INSTALL_BASE_URL="$BASE_URL" \
            sh "$INSTALL_SH" --version "$form" >"$WORK/$form.out" 2>&1; then
        fail "--version $form failed: $(cat "$WORK/$form.out")"
    fi
    [ -x "$HOME_V/.local/bin/nod" ] || fail "--version $form installed nothing"
done
pass "version forms: 9.9.9, v9.9.9 and core-v9.9.9 all install core-v9.9.9"

# --- test 4: latest core-v* resolution through the API -----------------------
HOME_API="$WORK/home-api"
mkdir -p "$HOME_API"
if ! env HOME="$HOME_API" NOD_INSTALL_BASE_URL="$BASE_URL" \
        NOD_INSTALL_API_URL="$BASE_URL/api" \
        sh "$INSTALL_SH" >"$WORK/api.out" 2>&1; then
    fail "installer failed resolving latest via the API: $(cat "$WORK/api.out")"
fi
grep -q "core-v9.9.9" "$WORK/api.out" || fail "API resolution did not pick core-v9.9.9: $(cat "$WORK/api.out")"
[ -x "$HOME_API/.local/bin/nod" ] || fail "API-resolved install missing"
pass "API resolution: latest core-v* release chosen over newer non-core tags"

echo "PASS: all install.sh tests"
