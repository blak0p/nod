#!/bin/sh
# nod bootstrap installer (odd/tasks/distribution.md T3/S2).
#
# Downloads the core binary from a GitHub Release (blak0p/nod, tag core-v*),
# verifies it against checksums.txt, installs it to ~/.local/bin/nod and
# prints the next step. POSIX sh; needs curl or wget and sha256sum or shasum.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/blak0p/nod/main/install.sh | sh
#   sh install.sh [--version X.Y.Z]
#
# Environment overrides:
#   NOD_INSTALL_VERSION     version tag to install (default: latest core-v*)
#   NOD_INSTALL_BASE_URL    release download root (default: https://github.com)
#   NOD_INSTALL_API_URL     releases API root (default: https://api.github.com)
#   NOD_INSTALL_DIR         install directory (default: $HOME/.local/bin)
set -eu

REPO="blak0p/nod"
BASE_URL="${NOD_INSTALL_BASE_URL:-https://github.com}"
API_URL="${NOD_INSTALL_API_URL:-https://api.github.com}"
VERSION="${NOD_INSTALL_VERSION:-}"
INSTALL_DIR="${NOD_INSTALL_DIR:-$HOME/.local/bin}"

# Arguments: only --version is accepted.
while [ $# -gt 0 ]; do
    case "$1" in
        --version)
            [ $# -ge 2 ] || { echo "install: --version needs a value" >&2; exit 2; }
            VERSION="$2"
            shift 2
            ;;
        *)
            echo "install: unknown argument: $1" >&2
            echo "usage: install.sh [--version X.Y.Z]" >&2
            exit 2
            ;;
    esac
done

# Accept "X.Y.Z", "vX.Y.Z" or "core-vX.Y.Z"; normalize to the tag form.
case "$VERSION" in
    core-v*) ;;
    v*) VERSION="core-v${VERSION#v}" ;;
    *) [ -n "$VERSION" ] && VERSION="core-v$VERSION" ;;
esac

err() { echo "install: $*" >&2; exit 1; }

# fetch URL [OUT]: print the body, or write it to OUT when given.
fetch() {
    if command -v curl >/dev/null 2>&1; then
        if [ $# -ge 2 ]; then curl -fsSL "$1" -o "$2"; else curl -fsSL "$1"; fi
    elif command -v wget >/dev/null 2>&1; then
        if [ $# -ge 2 ]; then wget -q "$1" -O "$2"; else wget -q -O- "$1"; fi
    else
        err "need curl or wget to download"
    fi
}

# sum_of FILE: print the sha256 of FILE (hash first, then path, sha256sum style).
sum_of() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1"
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1"
    else
        err "need sha256sum or shasum to verify the download"
    fi
}

# OS and architecture, as GitHub release asset names use them.
case "$(uname -s)" in
    Linux)  GOOS=linux ;;
    Darwin) GOOS=darwin ;;
    *) err "unsupported operating system: $(uname -s) (use install.ps1 on Windows)" ;;
esac
case "$(uname -m)" in
    x86_64|amd64)  GOARCH=amd64 ;;
    arm64|aarch64) GOARCH=arm64 ;;
    *) err "unsupported architecture: $(uname -m)" ;;
esac
ASSET="nod-${GOOS}-${GOARCH}"

TMPDIR_NOD="$(mktemp -d)" || err "could not create a temporary directory"
trap 'rm -rf "$TMPDIR_NOD"' EXIT

# Resolve the version: --version/NOD_INSTALL_VERSION, else the latest release
# whose tag starts with core-v (the API lists releases newest first).
if [ -z "$VERSION" ]; then
    VERSION="$(fetch "$API_URL/repos/$REPO/releases?per_page=30" \
        | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\(core-v[^"]*\)".*/\1/p' \
        | head -n 1)"
    [ -n "$VERSION" ] || err "could not find a core-v* release of $REPO; pass --version X.Y.Z"
fi

BASE="$BASE_URL/$REPO/releases/download/$VERSION"
fetch "$BASE/$ASSET" "$TMPDIR_NOD/$ASSET" || err "download failed: $BASE/$ASSET"
fetch "$BASE/checksums.txt" "$TMPDIR_NOD/checksums.txt" || err "download failed: $BASE/checksums.txt"

# Verify the checksum. Fail closed: anything but an exact match aborts and
# nothing is installed. checksums.txt lines are "<hash>  <asset>".
EXPECTED="$(awk -v a="$ASSET" '$2 == a {print $1; exit}' "$TMPDIR_NOD/checksums.txt")"
[ -n "$EXPECTED" ] || err "checksums.txt has no entry for $ASSET"
ACTUAL="$(sum_of "$TMPDIR_NOD/$ASSET" | awk '{print $1}')"
if [ "$EXPECTED" != "$ACTUAL" ]; then
    err "checksum mismatch for $ASSET: expected $EXPECTED, got $ACTUAL; nothing was installed"
fi

mkdir -p "$INSTALL_DIR" || err "could not create $INSTALL_DIR"
# Install via mv so a running nod is never overwritten in place; fall back to
# cp when the temporary directory is on another filesystem.
if ! mv "$TMPDIR_NOD/$ASSET" "$INSTALL_DIR/nod" 2>/dev/null; then
    cp "$TMPDIR_NOD/$ASSET" "$INSTALL_DIR/nod" || err "could not install to $INSTALL_DIR/nod"
fi
chmod 755 "$INSTALL_DIR/nod" || err "could not make $INSTALL_DIR/nod executable"

case ":$PATH:" in
    *":$INSTALL_DIR:"*) ;;
    *) echo "install: warning: $INSTALL_DIR is not on your PATH; add it to run nod" >&2 ;;
esac

echo "install: installed nod ($VERSION) to $INSTALL_DIR/nod"
echo "next: run 'nod setup' to configure your agents"
