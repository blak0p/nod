# nod adapter for Antigravity (agy CLI)

A native Antigravity plugin that gives `agy` two MCP tools, `sudo` and
`secrets`, served by the existing nod MCP server of the Codex adapter (the published
`nod-codex` package, not a copy):

- `sudo` — run a shell command as root.
- `secrets` — run a shell command with the named secrets injected.

Commands run in sh on Linux/macOS and in PowerShell on Windows; reference a secret
as `$NAME` (sh) or `$env:NAME` (PowerShell).

Every call opens nod's own native Run/Deny window; Antigravity raises no prompt
of its own. The values you are asked for are entered by you in that window, so
they never reach Antigravity, the model, the adapter or the transcript.

Arguments: `sudo` takes `command`, `reason` and optional `timeout_seconds`;
`secrets` takes `command`, `reason`, `secrets` (names only, at least one) and
optional `timeout_seconds`. **`reason` is required**: one line, at most 200
characters, written by the agent to say why it runs the command; nod shows it
above the command in its window, and a missing or invalid reason is refused and
nothing runs. A plain command belongs in agy's normal shell tool: nod
refuses a request that needs neither sudo nor a secret.

## Install

Requirements: `agy`, Node 20+ and the `nod` core binary **on the `PATH` of the
agy process** (or `NOD_BIN` set in its environment).

Normally `nod setup` does this (`nod setup --agents antigravity`): it downloads
`nod-antigravity@<version>` with `npm pack` (needs `npm` on `PATH`; without it
the agent is skipped), writes `plugin.json` and `mcp_config.json` into
`~/.gemini/config/plugins/nod/` and pins the MCP server to the same version
(`npx -y nod-codex@<version>`). No checkout needed.

From a checkout (development), run the script instead:

```sh
adapters/antigravity/install.sh       # or: NOD_REPO=/path/to/nod nod setup --agents antigravity
agy plugin list                       # nod (enabled) — 1 MCP server
agy plugin validate --strict ~/.gemini/config/plugins/nod
```

The script writes the same two files with the absolute path of this checkout's
`adapters/codex/src/server.js` (run with `node`) instead of npx. The committed
`adapters/antigravity/nod/mcp_config.json` is a template whose
`__NOD_VERSION__` is filled in by the installer, because plugin-relative paths
in `mcp_config.json` are undocumented. Run from the published package (no
`../codex`), the script falls back to `npx -y nod-codex@<plugin version>`.
Re-run after pulling to update the copy; an older install that still ships
`hooks.json`/`hooks/` is replaced by the current files.

If you registered nod globally before (`agy mcp add nod …`), remove that entry:
`agy mcp remove nod`.

## Approval

The only approval is nod's native window, raised by the core on every call of
either tool: no `PreToolUse` hook, no `force_ask`, nothing to configure in agy.
An installed copy from an earlier version may still carry a `hooks.json` and a
`hooks/` directory; re-running `install.sh` removes both, so agy asks for
nothing beyond the core's own window.

Deny, cancel or any failure in nod's window runs nothing. A command over the
fixed limit (800 bytes / 20 lines) is refused before the window opens.

## Approval window

The core opens its OS-native window showing the exact full command, the cwd,
the secret names, `sudo` yes/no with a "runs as root" warning, then the masked
fields and Run/Deny. Per-backend shape and limits:
[core/README.md](../../core/README.md#the-approval-window-s7).

## Working directory

The request carries the MCP server's working directory as an absolute `cwd`,
as set by Antigravity — not necessarily the project being edited.
`cd` inside the command if that matters.

## Protocol v2

The plugin runs the Codex adapter's MCP server with `--adapter antigravity`, so
requests are protocol v2 (`version: 2`, `adapter: {name: "antigravity", version}`,
`reason`, `cwd`, secret names only) and the window names Antigravity. There is
no compatibility with v1: on a version mismatch the tool refuses and says to
update the core with `nod update` or this plugin by re-running
`nod setup --agents antigravity` (it re-pins `nod-codex`). The core's
`missing_reason`, `denied`, `window_unavailable` and `timeout` codes come back
as tool errors.

## Limits and unverified

The agy e2e run in the previous version listed the tool as `nod_nod/nod_run`
and ran it without a harness prompt. The two tools now exposed are `sudo` and
`secrets` of the `nod` server; the effective agy tool names (`nod/sudo`,
`nod/secrets`) and that the agy-spawned server sees `DISPLAY`/
`WAYLAND_DISPLAY`/`XDG_RUNTIME_DIR`/`DBUS_SESSION_BUS_ADDRESS` (present in this
shell) are verified on the manual e2e run. Add those variables to the installed
`mcp_config.json` `env` if the window does not open.

## Tests

```sh
cd adapters/antigravity && npm test
```

`node --test`, no dependencies: the plugin files and the installer are checked.
