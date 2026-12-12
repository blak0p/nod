# nod — OpenCode adapter

An OpenCode **2.x** server plugin that registers the `nod_run` tool: it runs a
shell command with secret environment variables injected or via sudo, after you
approve the exact command in **OpenCode's own permission prompt**. The command
runs through the **nod core** (`core/`), which returns the output with every
secret value replaced by `[REDACTED]`.

Like the Claude Code adapter (`adapters/claude-code/`), secret values and the
sudo password **never enter OpenCode at all**: the plugin sends only secret
NAMES and flags (`collect_secrets` / `collect_sudo_password`, protocol v1); the
core collects the values itself in a native masked dialog before running the
command.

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

## How approval works

Approval uses **OpenCode's own permission prompt** (`ctx.permission.assert`),
asked on every call:

- **The prompt shows "Call tool nod_run".** The exact command, the secret
  NAMES (never values), the sudo flag and the folder travel in the request
  (`resources`/`metadata`); the TUI draws them in the `nod_run` tool row right
  above the prompt (the tool input), so that is where you read the details.
- **Every call asks; "always" saves nothing.** The request carries no `save`
  patterns, so answering "always" behaves like "once" — nothing is persisted
  and the next call asks again. The plugin also registers an OpenCode
  `permission.evaluate` hook that forces `ask` for `nod_run` on every call,
  whatever the configured rules or evaluation defaults say — so the prompt is
  never bypassed.
- **Deny first in practice.** Reject, dismiss (Escape), cancel, a non-
  interactive session or any permission error means the command is not run —
  not even the core is spawned. The permission error propagates; it is never
  returned to the model as tool output.
- **Stopping.** If you stop the session while the prompt waits, the pending
  request is rejected and nothing runs. If you stop while the command runs,
  the `nod exec` child is terminated (the core kills the whole process tree)
  and the command may have partially run — the tool says so.
- **`opencode run` never runs it.** Non-interactive runs auto-reject every
  ask with feedback, so the command is not run there. `--auto` does not
  approve it either: the request carries `metadata.required: true`, which
  `opencode run --auto` respects by auto-rejecting instead of auto-approving.
  Approval requires an interactive client (TUI, desktop, ACP).
- **`sudo: true` does not add `sudo`.** The command itself must contain
  `sudo` (e.g. `sudo whoami`); `sudo: true` only makes the core collect the
  sudo password in its native masked dialog before running the command.

## Approval window

When a request carries `secrets` or `sudo`, the nod core opens its OS-native
approval window — because OpenCode's own prompt shows only "Call tool nod_run" — showing the exact full command, the cwd, the secret
names, `sudo` yes/no with a "runs as root" warning, then the masked fields and
Run/Deny. Cancel, Deny or any failure runs nothing, and a command over the
fixed limit (800 bytes / 20 lines) is refused before any dialog. Per-backend
shape and limits: [core/README.md](../../core/README.md#the-approval-dialog).

The tool returns only the core's redacted output, exit code and ok flag — the
same contract as the Pi tool. The agent never sees secret values.

## Known limitations (OpenCode 2.5)

- **Enter approves immediately.** OpenCode's permission prompt preselects
  "Allow once", so a bare Enter approves the call. Read the tool row before
  pressing Enter.
- **The prompt hides the command.** The prompt shows only "Call tool
  nod_run"; the exact command is in the `nod_run` tool row above it, and that
  row shows a multi-line command flattened onto one line (e.g. a command with
  `echo uno` / `echo dos` on separate lines appears as `echo uno echo dos`).
  Expand the tool row (or press ctrl+f for fullscreen, if available in your
  client) to read it exactly.
- **The folder is not shown.** Unless the tool call passes `cwd`, the folder
  is not displayed; the command runs in the session's project directory.
- **No live forms.** Forms created during a tool call are not drawn live by
  OpenCode 2.5 (this is why approval uses the permission prompt) —
  (upstream issue: https://github.com/anomalyco/opencode/issues/69457).

## Layout

```
adapters/opencode/
  nod/                        the plugin (install this directory)
    index.js                  entry point (no package.json here on purpose:
                              a plugin directory without package.json
                              resolves to index.js)
    src/plugin.js             tool registration and the execute flow
    src/approval.js           the approval wait (permission.assert + signal race)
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
lives in modules with injected deps (core execution and the approval wait), so
they never import `@opencode/plugin` — the same posture as `adapters/pi`.

Requirements:

- **Node with TypeScript type stripping** (Node ≥ 22.6; developed on Node 26):
  the test files are `.ts` and import the `.js` sources directly.
- **POSIX (Linux/macOS/WSL)** for the abort, EPIPE and fake-`nod` probe tests:
  they rely on POSIX signals, process groups and shell scripts. On Windows
  those tests skip with a clear reason; the rest of the suite still runs.