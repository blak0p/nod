# nod adapter for Codex CLI

A dependency-free Node MCP stdio server that gives Codex (0.175) one tool,
`nod_run`: run a shell command with environment variables injected or through
`sudo`. Codex asks you to approve every call; the values you are asked for are
entered by you in the native masked dialog the nod core opens, so they never
reach Codex, the model, the adapter or the transcript. The agent only sees the
redacted output, the exit code and the ok flag.

Arguments: `command`, `secrets` (names only), `sudo`, `timeout_seconds`.

## Install

Requirements: Node 20+ and the `nod` core binary **on the `PATH` of the Codex
process** (or `NOD_BIN` set in its environment). The adapter never writes
Codex config for you.

Add the server to `~/.codex/config.toml` (or to a project's
`.codex/config.toml`):

```toml
[mcp_servers.nod]
command = "node"
args = ["/abs/path/to/nod/adapters/codex/src/server.js"]
default_tools_approval_mode = "prompt"
tool_timeout_sec = 900
env_vars = ["DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE", "DBUS_SESSION_BUS_ADDRESS"]
```

Or register it with the CLI — a complete sequence, because `codex mcp add`
writes only the command line and leaves out the settings (R1-001):

```sh
# 1. Register the server (writes the command line only).
codex mcp add nod -- node /abs/path/to/nod/adapters/codex/src/server.js
# 2. Add the settings to the [mcp_servers.nod] table in ~/.codex/config.toml
#    (the same table shown above):
#    default_tools_approval_mode = "prompt"
#    tool_timeout_sec = 900
#    env_vars = ["DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE", "DBUS_SESSION_BUS_ADDRESS"]
```

**Risk of skipping step 2:** without
`default_tools_approval_mode = "prompt"` in the server's table, Codex may run
`nod_run` without asking — the ask-every-time approval guarantee holds only in
`prompt` mode. `default_tools_approval_mode = "prompt"` is required: it makes
every call ask and removes the "allow for this session" / "always allow"
choices.
`tool_timeout_sec` caps a call (the core's own default is 600 s, so keep it
above that; the approval wait does not count).

**Why `env_vars`:** Codex 0.175 starts stdio MCP servers with a *filtered*
environment — a probe MCP server saw only `HOME LANG LOGNAME PATH SHELL TMPDIR
USER`. Without `DISPLAY`/`WAYLAND_DISPLAY`/`XDG_RUNTIME_DIR`/
`DBUS_SESSION_BUS_ADDRESS` the core's native secret/sudo dialog cannot open on
Linux. The line above passes those through (verified with codex 0.175.0: the
probe saw all of them once `env_vars` was set). On macOS none of the Linux
display variables are needed; the line is harmless there. A terminal-only
pinentry is **not** usable from this server: the dialog belongs to the core
process, which has no terminal of its own.

**Working directory:** the request carries no `cwd`, so the command runs in
the MCP server's working directory — the directory Codex was launched from
(its launch dir), not the project being edited. `cd` inside the command if
that matters.

## Approval

- Every `nod_run` call raises Codex's tool approval prompt. The only choices
  are **Allow** and **Cancel**; nothing is remembered between calls.
- Only Allow runs the command. Cancel, an interrupt, a reject or any error
  runs nothing and never starts `nod exec`.
- **The prompt truncates the command.** Codex shows up to 3 arguments,
  flattens whitespace and cuts each at 60 characters (graphemes), so a long or
  multi-line command is not shown in full. There is no length limit on the
  command; the full command is in the Codex session transcript
  (`~/.codex/sessions`). Review the transcript entry when the command is long.
- `codex exec` (non-interactive) rejects approval requests, so `nod_run` never
  runs there.
- `--approve-for-me` (automatic review) and
  `--dangerously-bypass-approvals-and-sandbox` are out of scope: a non-human
  approver defeats the point of this tool. Do not use them with nod.
- When Codex cancels a running call (interrupt/stop), the adapter sends the
  `nod exec` child SIGTERM and the core cancels and kills the command's
  process tree on SIGTERM. On Windows the adapter instead kills the whole
  tree with `taskkill /T /F /PID`: there `child.kill()` is TerminateProcess,
  which would kill the core before its own tree kill and orphan the command
  tree (R3-001).

## Approval window

When a request carries `secrets` or `sudo`, the nod core opens its OS-native
approval window — because Codex's own prompt truncates the command — showing the exact full command, the cwd, the secret
names, `sudo` yes/no with a "runs as root" warning, then the masked fields and
Run/Deny. Cancel, Deny or any failure runs nothing, and a command over the
fixed limit (800 bytes / 20 lines) is refused before any dialog. Per-backend
shape and limits: [core/README.md](../../core/README.md#the-approval-dialog).

## Out-of-band values

`secrets: ["API_TOKEN"]` and `sudo: true` only send names and flags
(`collect_secrets`, `collect_sudo_password`, protocol v1 in
[core/README.md](../../core/README.md)). The core asks you for the values in a
native masked dialog. Refer to a value as `$API_TOKEN` in the command; never
put a value in the command or the arguments.

Codex does not sandbox MCP server processes, so the core can run `sudo` and
open the dialog like in the other adapters.

## Tests

```sh
cd adapters/codex && npm test
```

`node --test`, no dependencies: the server is spawned and driven over
JSON-RPC pipes against a fake `nod` core.
