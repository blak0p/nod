#!/bin/sh
# Install the nod plugin into Antigravity: copies the plugin into
# ~/.gemini/config/plugins/nod/ and fills the absolute path of the Codex
# adapter's server.js into mcp_config.json. Re-run after `git pull` to update.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
server="$here/../codex/src/server.js"
dest="${AGY_PLUGINS_DIR:-$HOME/.gemini/config/plugins}/nod"
mkdir -p "$dest"
# T8: an older install shipped a force_ask PreToolUse hook (`hooks.json` and a
# `hooks/` directory). The current plugin has no hooks and agy must ask for
# nothing beyond the core's own window, so an upgrade removes those two stale
# paths (only those) before writing the current files.
rm -rf -- "$dest/hooks.json" "$dest/hooks"
cp "$here/nod/plugin.json" "$dest/"
# In a nod checkout the plugin runs the checkout's codex server; the published
# package has no ../codex, so it runs the published nod-codex pinned to the
# plugin's own version (the same version `nod setup` pins).
if [ -f "$server" ]; then
  server=$(cd "$(dirname "$server")" && pwd)/server.js
else
  server=
fi
node -e '
const fs = require("fs");
const [src, out, server, plugin] = process.argv.slice(1);
const c = JSON.parse(fs.readFileSync(src, "utf8"));
const version = JSON.parse(fs.readFileSync(plugin, "utf8")).version;
if (server) {
  c.mcpServers.nod.command = "node";
  c.mcpServers.nod.args = [server, "--adapter", "antigravity"];
} else {
  c.mcpServers.nod.args = c.mcpServers.nod.args.map((a) => a.replace("__NOD_VERSION__", version));
}
fs.writeFileSync(out, JSON.stringify(c, null, 2) + "\n");
' "$here/nod/mcp_config.json" "$dest/mcp_config.json" "$server" "$here/nod/plugin.json"
echo "installed nod plugin to $dest (server: ${server:-npx nod-codex})"
