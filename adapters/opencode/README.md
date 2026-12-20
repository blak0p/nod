# nod — OpenCode adapter

An OpenCode **2.x** server plugin that registers **two tools**:

- **`nod_sudo`** — runs a shell command **as root**. The command is executed
  elevated even when its text does not start with `sudo`.
- **`nod_secrets`** — runs a shell command with the named **secret environment
  variables** injected. Commands run in sh on Linux/macOS and in PowerShell on
  Windows; reference a secret as `$NAME` (sh) or `$env:NAME` (PowerShell).

Every call of either tool opens **nod's own native approval window**
(Run/Deny), which is the **only** approval: the plugin asks OpenCode for no
permission and registers no permission hook. The command runs through the
**nod core** (`core/`), which returns the output with every secret value
replaced by `[REDACTED]`.

Secret values and the sudo password **never enter OpenCode at all**: the
plugin sends only secret NAMES and a sudo flag (`secrets: [names]` /
`sudo: true`, protocol v2); the core collects the values itself in a native
masked window field before running the command.

Most users should run `nod setup` instead (see the [main README](../../README.md#connect-your-agents) and [docs/adapters.md](../../docs/adapters.md)); the steps below are for installing from a checkout.

## Install the core

The plugin needs the `nod` core binary (protocol v2). From the repository root:

```sh
cd core && go build -o ~/.local/bin/nod ./cmd/nod
```

The plugin finds the core at `$NOD_BIN` when set, otherwise `nod` on `PATH`,
and refuses to run anything unless `nod version` reports protocol 2. **`nod`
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
| `nod_sudo` | `command`, `reason` (required), `timeout_seconds` (optional) | `sudo: true` |
| `nod_secrets` | `command`, `reason`, `secrets` (NAMES, at least one), `timeout_seconds` (optional) | `secrets: [names]` |

**`reason` is required** on both tools: one line, at most 200 characters,
written by the agent to say why it runs the command. nod shows it above the
command in its window. A missing, empty, multi-line or over-long reason is
refused and nothing runs (`error_code: "missing_reason"`).

Every request is protocol v2: `version: 2`, `adapter: {name: "opencode",
version}` (this package's version), `reason`, `command`, an absolute `cwd`
(the session's directory; without one the call is refused and nothing runs),
secret names, `sudo` and `timeout_seconds`. No value is ever sent.

There is no compatibility with v1. On a version mismatch (a core answering
another protocol, or `error_code: "version_mismatch"`) the tool refuses and
says what to update: the core with `nod update`, or this plugin through
OpenCode's plugin channel (`opencode plugin add nod-opencode@<version>`, or
`nod setup --agents opencode`). The core's `missing_reason`, `denied`,
`window_unavailable` and `timeout` codes come back as tool errors.

The tools expose no `sudo` flag and no plain-command tool: if you need neither
root nor secrets, use your normal shell tool. Each tool accepts exactly the
arguments in the table — any other argument key is rejected before anything
runs (`invalid input: unexpected argument: <name>`), so a stray `secrets` on
`nod_sudo` or a stray `sudo` on `nod_secrets` can never be silently dropped.

## How approval works

Approval is **nod's native window only**. A call **always** opens it, because
either the sudo tool always requests the sudo password or the secrets tool
always requests at least one named value:

- **What the window shows.** The agent's reason, the exact full command as the
  agent sent it, the cwd, the secret NAMES (never values), and — for `nod_sudo` — `sudo` yes with
  a "runs as root" warning, then the masked fields and **Run/Deny**.
- **No harness prompt.** The plugin makes no `ctx.permission.assert` request
  and registers no `permission.evaluate` hook, so OpenCode never asks
  "Allow once / Reject" on top of nod's window.
- **Deny/cancel runs nothing.** Deny, Cancel or any failure in nod's window
  (or before it) means the command is not run. A command over the fixed limit
  (800 bytes / 20 lines) is refused before the window opens.
- **Stopping.** If you stop the session before the command starts, nothing
  runs and the tool says so. If you stop while the command runs, the `nod exec`
  child is terminated (the core kills the whole process tree) and the command
  may have partially run — the tool says so.
- **`nod_sudo` does not need `sudo` in the command.** It runs the command
  elevated even when the text does not start with `sudo`; a command that
  already starts with `sudo` still works.

Per-backend window shape and limits:
[core/README.md](../../core/README.md#the-approval-window-s7).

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
    src/request.js            protocol v2 request (names/flags only), response checks, result
    src/version.js            adapter name and version (kept equal to package.json by a test)
  test/                       unit tests with a fake ctx (node --test, no deps)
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
