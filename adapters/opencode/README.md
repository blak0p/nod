# nod — OpenCode adapter

An OpenCode **2.x** server plugin that registers **two tools**:

- **`nod_sudo`** — runs a shell command **as root**. The command is executed
  elevated even when its text does not start with `sudo`.
- **`nod_secrets`** — runs a shell command with the named **secret environment
  variables** injected.

Every call of either tool opens **nod's own native approval window**
(Run/Deny), which is the **only** approval: the plugin asks OpenCode for no
permission and registers no permission hook. The command runs through the
**nod core** (`core/`), which returns the output with every secret value
replaced by `[REDACTED]`.

Secret values and the sudo password **never enter OpenCode at all**: the
plugin sends only secret NAMES and flags (`collect_secrets` /
`collect_sudo_password`, protocol v1); the core collects the values itself in a
native masked dialog before running the command.

Most users should run `nod setup` instead (see the [main README](../../README.md#connect-your-agents) and [docs/adapters.md](../../docs/adapters.md)); the steps below are for installing from a checkout.

## Install the core

The plugin needs the `nod` core binary (protocol v1). From the repository root:

```sh
cd core && go build -o ~/.local/bin/nod ./cmd/nod
```

The plugin finds the core at `$NOD_BIN` when set, otherwise `nod` on `PATH`,
and refuses to run anything unless `nod version` reports protocol 1. **`nod`
must be on `PATH`** (or `NOD_BIN` set) for the OpenCode server process.

## Install the plugin

Add the plugin directory to the `plugins` list of your project's
`opencode.json`, as an **absolute path**:

```json
{
  "plugins": ["/absolute/path/to/nod/adapters/opencode/nod"]
}
```

Relative paths and bare package names are NOT supported for local plugins (the
server treats them as npm package specs). A plugin directory without a
`package.json` resolves to its `index.js`, which is the plugin entry point.

## The two tools

| Tool | Arguments | Core request |
| --- | --- | --- |
| `nod_sudo` | `command` (required), `timeout_seconds` (optional) | `collect_sudo_password: true` |
| `nod_secrets` | `command`, `secrets` (NAMES, at least one), `timeout_seconds` (optional) | `collect_secrets: [names]` |

The tools expose no `sudo` flag and no plain-command tool: if you need neither
root nor secrets, use your normal shell tool. Each tool accepts exactly the
arguments in the table — any other argument key is rejected before anything
runs (`invalid input: unexpected argument: <name>`), so a stray `secrets` on
`nod_sudo` or a stray `sudo` on `nod_secrets` can never be silently dropped.

## How approval works

Approval is **nod's native window only**. A call **always** opens it, because
either the sudo tool always requests the sudo password or the secrets tool
always requests at least one named value:

- **What the window shows.** The exact full command as the agent sent it, the
  cwd, the secret NAMES (never values), and — for `nod_sudo` — `sudo` yes with
  a "runs as root" warning, then the masked fields and **Run/Deny**.
- **No harness prompt.** The plugin makes no `ctx.permission.assert` request
  and registers no `permission.evaluate` hook, so OpenCode never asks
  "Allow once / Reject" on top of nod's window.
- **Deny/cancel runs nothing.** Deny, Cancel or any failure in nod's window
  (or before it) means the command is not run. A command over the fixed limit
  (800 bytes / 20 lines) is refused before any dialog.
- **Stopping.** If you stop the session before the command starts, nothing
  runs and the tool says so. If you stop while the command runs, the `nod exec`
  child is terminated (the core kills the whole process tree) and the command
  may have partially run — the tool says so.
- **`nod_sudo` does not need `sudo` in the command.** It runs the command
  elevated even when the text does not start with `sudo`; a command that
  already starts with `sudo` still works.

Per-backend window shape and limits:
[core/README.md](../../core/README.md#the-approval-dialog).

The tool returns only the core's redacted output, exit code and ok flag — the
same contract as the other adapters. The agent never sees secret values.

## Known limitations (OpenCode 2.5)

- **The prompt understates the window.** OpenCode's own tool-call row shows
  the tool name and arguments; the authoritative command, cwd and secret names
  are in nod's native window. Read the window before pressing Run.
- **Multi-line commands in the tool row.** OpenCode's tool row flattens a
  multi-line command onto one line (e.g. `echo uno` / `echo dos` on separate
  lines appears as `echo uno echo dos`); nod's window shows the full command.
  Expand the tool row (or press ctrl+f for fullscreen, if available in your
  client) to read it exactly.
- **No live forms.** Forms created during a tool call are not drawn live by
  OpenCode 2.5 — nod's approval is its own native window, not an OpenCode
  form (upstream issue: https://github.com/anomalyco/opencode/issues/69457).

## Layout

```
adapters/opencode/
  nod/                        the plugin (install this directory)
    index.js                  entry point (no package.json here on purpose:
                              a plugin directory without package.json
                              resolves to index.js)
    src/plugin.js             the two tools and the execute flow
    src/approval.js           the cancellation messages (no permission prompt)
    src/core.js               core detection (nod version) and nod exec
    src/request.js            protocol v1 request (names/flags only) + result
  test/                       unit tests with a fake ctx (node --test, no deps)
  spike/NOTES.md              T1 spike evidence against OpenCode v2.5.0
  package.json                test harness only (npm test)
```

## Tests

```sh
cd adapters/opencode && npm test
```

The tests run with `node --test` and no package dependencies: the plugin logic
lives in modules with injected deps (core execution), so they never import
`@opencode/plugin` — the same posture as `adapters/pi`.

Requirements:

- **Node with TypeScript type stripping** (Node ≥ 22.6; developed on Node 26):
  the test files are `.ts` and import the `.js` sources directly.
- **POSIX (Linux/macOS/WSL)** for the abort, EPIPE and fake-`nod` probe tests:
  they rely on POSIX signals, process groups and shell scripts. On Windows
  those tests skip with a clear reason; the rest of the suite still runs.
