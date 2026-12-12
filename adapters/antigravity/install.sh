#!/bin/sh
# Install the nod plugin into Antigravity: copies the plugin into
# ~/.gemini/config/plugins/nod/ and fills the absolute path of the Codex
# adapter's server.js into mcp_config.json. Re-run after `git pull` to update.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
server="$here/../codex/src/server.js"
[ -f "$server" ] || { echo "missing $server" >&2; exit 1; }
server=$(cd "$(dirname "$server")" && pwd)/server.js
dest="${AGY_PLUGINS_DIR:-$HOME/.gemini/config/plugins}/nod"
mkdir -p "$dest/hooks"
cp "$here/nod/plugin.json" "$here/nod/hooks.json" "$dest/"
cp "$here/nod/hooks/pretooluse.js" "$dest/hooks/"
node -e '
const fs = require("fs");
const [src, out, server] = process.argv.slice(1);
const c = JSON.parse(fs.readFileSync(src, "utf8"));
c.mcpServers.nod.args = [server];
fs.writeFileSync(out, JSON.stringify(c, null, 2) + "\n");
' "$here/nod/mcp_config.json" "$dest/mcp_config.json" "$server"
echo "installed nod plugin to $dest (server: $server)"
