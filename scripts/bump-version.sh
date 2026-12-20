#!/bin/sh
# Usage: scripts/bump-version.sh X.Y.Z
# Rewrites every hard-coded version that scripts/check-versions.sh checks.
set -eu

if [ $# -ne 1 ]; then echo "usage: $0 X.Y.Z" >&2; exit 2; fi
new=$1
if ! printf '%s' "$new" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'; then
    echo "not a plain semver X.Y.Z: $new" >&2
    exit 2
fi
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp) || exit 1
trap 'rm -f "$tmp"' EXIT

# bump <file> <sed expression with \1 = text before version, \2 = text after>
bump() {
    sed "$2" "$root/$1" > "$tmp"
    if cmp -s "$tmp" "$root/$1" && ! grep -q "\"$new\"" "$tmp"; then
        echo "version line not found in $1" >&2
        exit 1
    fi
    cat "$tmp" > "$root/$1"
    echo "bumped $1"
}

bump core/cmd/nod/main.go "s/^\(var nodVersion = \"\)[^\"]*\(\".*\)/\1$new\2/"
bump core/setup/setup.go "s/^\(var AdapterVersion = \"\)[^\"]*\(\".*\)/\1$new\2/"
bump adapters/claude-code/nod/.claude-plugin/plugin.json "s/^\(  \"version\": \"\)[^\"]*\(\".*\)/\1$new\2/"
bump adapters/antigravity/nod/plugin.json "s/^\(  \"version\": \"\)[^\"]*\(\".*\)/\1$new\2/"
bump adapters/codex/src/server.js "s/\(serverInfo: { name: \"nod\", version: \"\)[^\"]*\(\" }\)/\1$new\2/"
bump adapters/claude-code/nod/hooks/register.js "s/^\(export const ADAPTER_VERSION = \"\)[^\"]*\(\".*\)/\1$new\2/"
bump adapters/opencode/nod/src/version.js "s/^\(export const ADAPTER_VERSION = \"\)[^\"]*\(\".*\)/\1$new\2/"
for pkg in codex opencode pi; do
    bump "adapters/$pkg/package.json" "s/^\(  \"version\": \"\)[^\"]*\(\".*\)/\1$new\2/"
done

sh "$root/scripts/check-versions.sh" "$new" >/dev/null
