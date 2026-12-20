# nod adapter for Codex CLI

A dependency-free Node MCP stdio server that gives Codex (0.175) two tools of
one `nod` server:

- `sudo` — run a shell command as root.
- `secrets` — run a shell command with the named secrets injected as
  environment variables.

Commands run in sh on Linux/macOS and in PowerShell on Windows; secrets arrive as
environment variables named exactly as requested, referenced as `$NAME` (sh) or
`$env:NAME` (PowerShell).

Codex raises no prompt of its own for these tools: every call opens nod's own
native Run/Deny window, and the values you are asked for are entered there, so
they never reach Codex, the model, the adapter or the transcript. The agent only
sees the redacted output, the exit code and the ok flag.

Arguments: `sudo` takes `command`, `reason` and optional `timeout_seconds`;
`secrets` takes `command`, `reason`, `secrets` (names only, at least one) and
optional `timeout_seconds`. **`reason` is required** on both tools: one line, at
most 200 characters, written by the agent to say why it runs the command. nod
shows it above the command in its window; a missing, empty, multi-line or
over-long reason is refused and nothing runs (`error_code: "missing_reason"`). Any other argument key is rejected before anything runs
(`invalid input: unexpected argument: <name>`), so a stray `secrets` on `sudo`
or a stray `sudo` on `secrets` can never be silently dropped. A plain command
belongs in Codex's normal shell tool: nod refuses a request that needs neither
sudo nor a secret.

Most users should run `nod setup` instead (see the [main README](../../README.md#connect-your-agents) and [docs/adapters.md](../../docs/adapters.md)); the steps below are for installing from a checkout.

## Install

Requirements: Node 20+ and the `nod` core binary **on the `PATH` of the Codex
process** (or `NOD_BIN` set in its environment). `nod setup --agents codex` writes this config for you;
the steps below are the manual equivalent.

Add the server to `~/.codex/config.toml` (or to a project's
`.codex/config.toml`):

```toml
[mcp_servers.nod]
command = "node"
args = ["/abs/path/to/nod/adapters/codex/src/server.js"]
default_tools_approval_mode = "approve"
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
#    default_tools_approval_mode = "approve"
#    tool_timeout_sec = 900
#    env_vars = ["DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE", "DBUS_SESSION_BUS_ADDRESS"]
```

`default_tools_approval_mode = "approve"` silences Codex's own approval for this
server: there is no harness prompt to answer, because nod's own native window is
the approval, and each request always carries a secret name or the sudo
password, so the window always appears. Do **not** use `"prompt"`: it adds a
second Allow/Reject question in front of nod's window.

`tool_timeout_sec` caps a call (the core's own default is 600 s, so keep it
above that; the approval wait does not count).

**Why `env_vars`:** Codex 0.175 starts stdio MCP servers with a *filtered*
environment — a probe MCP server saw only `HOME LANG LOGNAME PATH SHELL TMPDIR
USER`. Without `DISPLAY`/`WAYLAND_DISPLAY`/`XDG_RUNTIME_DIR`/
`DBUS_SESSION_BUS_ADDRESS` the core's approval window cannot open on
Linux. The line above passes those through (verified with codex 0.175.0: the
probe saw all of them once `env_vars` was set). On macOS none of the Linux
display variables are needed; the line is harmless there. The window belongs
to the core process, which has no terminal of its own.

**Working directory:** the request carries the MCP server's working directory
as an absolute `cwd` — the directory Codex was launched from (its launch dir),
not the project being edited. `cd` inside the command if
that matters.

## Approval

- The only approval is nod's native window, raised on every `sudo` or
  `secrets` call. Codex asks nothing and remembers nothing.
- Only Run in nod's window runs the command. Deny, an interrupt or any error
  runs nothing and never starts `nod exec`.
- The native window shows the exact full command, so a long or multi-line
  command is not truncated by a harness prompt (there is none).
- `codex exec` (non-interactive) has no native window available; the core fails
  closed and nothing runs there.
- `--dangerously-bypass-approvals-and-sandbox` skips Codex approvals, not
  nod's: the core's window still appears.
- When Codex cancels a running call (interrupt/stop), the adapter sends the
  `nod exec` child SIGTERM and the core cancels and kills the command's
  process tree on SIGTERM. On Windows the adapter instead kills the whole
  tree with `taskkill /T /F /PID`: there `child.kill()` is TerminateProcess,
  which would kill the core before its own tree kill and orphan the command
  tree (R3-001).

## Approval window

The core opens its OS-native window showing the exact full command, the cwd,
the secret names, `sudo` yes/no with a "runs as root" warning, then the masked
fields and Run/Deny. Cancel, Deny or any failure runs nothing, and a command
over the fixed limit (800 bytes / 20 lines) is refused before the window opens.
Per-backend shape and limits:
[core/README.md](../../core/README.md#the-approval-window-s7).

## Out-of-band values

`secrets: ["API_TOKEN"]` and the `sudo` tool only send names and flags
(`secrets: [names]`, `sudo: true`, protocol v2 in
[core/README.md](../../core/README.md)); the request also carries `version: 2`,
`adapter: {name: "codex", version}` (this package's version), `reason` and an
absolute `cwd`. No request ever carries a value. The core asks you for the
values in nod's window. Refer to a value as `$API_TOKEN` in the command; never
put a value in the command or the arguments.

Codex does not sandbox MCP server processes, so the core can run `sudo` and
open the window like in the other adapters.

## Protocol v2 and errors

The adapter speaks protocol v2 only, with no compatibility with v1. It checks
the core's `nod version` and every response's `version`; on a mismatch (or a
`version_mismatch` from the core) it refuses and says what to update: the core
with `nod update`, or this adapter by re-running `nod setup --agents codex`
(which pins the latest `nod-codex` package). The core's `error_code` values
come back as tool errors: `missing_reason` (write a valid reason and call
again), `denied` (the user denied the window), `window_unavailable` (the
window could not open, nothing ran) and `timeout`.

The server takes `--adapter <name>` to change the adapter name it sends (the
Antigravity plugin uses `--adapter antigravity`); the default is `codex`.

## Tests

```sh
cd adapters/codex && npm test
```

`node --test`, no dependencies: the server is spawned and driven over
JSON-RPC pipes against a fake `nod` core.
