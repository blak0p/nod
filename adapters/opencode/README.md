# nod — OpenCode adapter

An OpenCode **2.x** server plugin that registers the `nod_run` tool: it runs a
shell command with secret environment variables injected or via sudo, after you
approve the exact command in an OpenCode **form**. The command runs through the
**nod core** (`core/`), which returns the output with every secret value
replaced by `[REDACTED]`.

Like the Claude Code adapter (`adapters/claude-code/`), secret values and the
sudo password **never enter OpenCode at all**: the plugin sends only secret
NAMES and flags (`collect_secrets` / `collect_sudo_password`, protocol v1); the
core collects the values itself in a native masked dialog before running the
command. OpenCode forms have no masked field, so they are only the approval
channel — they carry the command text, secret names, the sudo flag and the
folder, never values.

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

- **Every call asks.** Every call opens a new approval form and nothing is
  remembered between calls.
- **Own form with all the details.** Before anything runs, OpenCode shows a
  form with the exact, complete command, the secret NAMES (never values),
  whether sudo is needed and the folder (cwd). (OpenCode's own permission
  prompt would show only "Call tool nod_run" for a custom action, so the
  plugin uses its own form.)
- **Deny first.** The choice offers `Deny` then `Run` with no default, so a
  bare Enter picks Deny. Escape cancels the form, which also counts as Deny.
  Anything but an explicit `Run` means the command is not run at all — not
  even the core is spawned.
- **Stopping.** If you stop the session while the form waits, the form is
  cancelled and nothing runs. If you stop while the command runs, the `nod
  exec` child is terminated (the core kills the whole process tree) and the
  command may have partially run — the tool says so.
- **Not available under `opencode run`.** Non-interactive runs cancel every
  form immediately, so the command is never run there (the run itself fails
  with "Cancelled a request that this run cannot answer"). Approval requires
  an interactive client (TUI, desktop, ACP).

The tool returns only the core's redacted output, exit code and ok flag — the
same contract as the Pi tool. The agent never sees secret values.

## Layout

```
adapters/opencode/
  nod/                        the plugin (install this directory)
    index.js                  entry point (no package.json here on purpose:
                              a plugin directory without package.json
                              resolves to index.js)
    src/plugin.js             tool registration and the execute flow
    src/approval.js           the approval form (create, poll, signal race)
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
lives in modules with injected deps (core execution and the form wait), so
they never import `@opencode/plugin` — the same posture as `adapters/pi`.

Requirements:

- **Node with TypeScript type stripping** (Node ≥ 22.6; developed on Node 26):
  the test files are `.ts` and import the `.js` sources directly.
- **POSIX (Linux/macOS/WSL)** for the abort, EPIPE and fake-`nod` probe tests:
  they rely on POSIX signals, process groups and shell scripts. On Windows
  those tests skip with a clear reason; the rest of the suite still runs.