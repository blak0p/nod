#!/bin/sh
# Usage: scripts/check-versions.sh X.Y.Z
# Exits non-zero, listing every file whose hard-coded version differs from
# X.Y.Z. The file list is shared with scripts/bump-version.sh; keep both
# in sync (test/release/versions_test.sh covers them).
set -eu

if [ $# -ne 1 ]; then echo "usage: $0 X.Y.Z" >&2; exit 2; fi
want=$1
if ! printf '%s' "$want" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'; then
    echo "not a plain semver X.Y.Z: $want" >&2
    exit 2
fi
root=$(cd "$(dirname "$0")/.." && pwd)

bad=0
# check <file> <sed expression capturing the version in \1>
check() {
    got=$(sed -n "$2" "$root/$1" | head -n 1)
    if [ "$got" != "$want" ]; then
        echo "version mismatch: $1 has '${got:-<not found>}', want $want" >&2
        bad=1
    fi
}

check core/cmd/nod/main.go 's/^var nodVersion = "\([^"]*\)".*/\1/p'
check core/setup/setup.go 's/^var AdapterVersion = "\([^"]*\)".*/\1/p'
check adapters/claude-code/nod/.claude-plugin/plugin.json 's/^  "version": "\([^"]*\)".*/\1/p'
check adapters/antigravity/nod/plugin.json 's/^  "version": "\([^"]*\)".*/\1/p'
check adapters/codex/src/server.js 's/.*serverInfo: { name: "nod", version: "\([^"]*\)" }.*/\1/p'
check adapters/claude-code/nod/hooks/register.js 's/^export const ADAPTER_VERSION = "\([^"]*\)".*/\1/p'
check adapters/opencode/nod/src/version.js 's/^export const ADAPTER_VERSION = "\([^"]*\)".*/\1/p'
for pkg in codex opencode pi; do
    check "adapters/$pkg/package.json" 's/^  "version": "\([^"]*\)".*/\1/p'
done

if [ "$bad" -ne 0 ]; then exit 1; fi
echo "all versions are $want"
