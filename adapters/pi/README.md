# @blak0p/nod-pi — Pi adapter for nod

nod exposes **two** Pi tools:

- `nod_sudo` — run a shell command **as root** (the command is elevated even when
  it does not start with `sudo`).
- `nod_secrets` — run a shell command with **named secret environment variables**
  injected (refer to each secret as `$NAME` in sh on Linux/macOS or `$env:NAME` in PowerShell on Windows).

Every call of either tool opens **nod's own approval window**, drawn by the core
binary, and that window is the **only** approval, in every Pi mode (the terminal
UI and RPC mode alike). Pi draws nothing and this adapter collects no value: the
request carries the secret **names** and a sudo flag, and the core asks the human
for the values in its window. The core runs the command and returns the output
with the secret values redacted.

Every call must carry a **`reason`**: one line, at most 200 characters, no
control characters, written by the agent to say why it runs the command. The
core shows it above the command. A missing or invalid reason is refused before
anything runs.

Anything that does not need sudo or secrets should use the agent's normal shell
tool (`bash`); nod refuses a request that neither names a secret nor asks for sudo.

The logic lives in pure modules (`src/tools.ts`, `src/tool.ts`, `src/core.ts`,
`src/request.ts`, `src/safety.ts`, `src/mode.ts`) with no Pi imports, tested with
`node --test`. `src/index.ts` is thin glue around the Pi extension API that
injects the typebox `Type` builder and the real core calls.

## Protocol and versions

The adapter speaks **protocol v2**: `version: 2`, `adapter: {name: "pi", version}`
(the version comes from this package's `package.json`), `reason`, `command`,
absolute `cwd`, `secrets` as names, `sudo`, `timeout_seconds`. There is no
compatibility with v1. On a version mismatch the tool refuses and says what to
update: the core with `nod update`, or this adapter through its channel,
`nod setup --agents pi` (it pins the latest `@blak0p/nod-pi` package).

## Modes

| Pi mode | When | Behaviour |
| --- | --- | --- |
| `tui` | interactive terminal session | the core's window asks for approval and values |
| `rpc` | Pi driven over RPC, e.g. **Gentle Shell Desktop** (`gentle-shell --mode rpc`) | the same core window |
| `print` / `json` | non-interactive runs | refuses with `nod_run needs the interactive Pi UI to ask for approval; it never runs from subagents or print mode.` |
| no UI (subagents) | any mode without `ctx.hasUI` | same refusal as above |

Deny, Esc or closing the window runs nothing and the agent gets
`denied: the user denied the command in nod's window; nothing ran.` If the window
cannot open, nothing runs and the error says why. Commands with terminal control
characters or invisible/bidi Unicode are rejected before anything spawns
(`src/safety.ts`); so are invalid secret names (bad characters, the reserved
`NOD_` prefix, duplicates), with errors that never echo the raw name.

Most users should run `nod setup` instead (see the [main README](../../README.md#connect-your-agents) and [docs/adapters.md](../../docs/adapters.md)); the steps below are for installing from a checkout.

## Install the core

From the repository root:

```sh
cd core && go build -o ~/.local/bin/nod ./cmd/nod
```

Make sure `~/.local/bin` is on your `PATH`, or set `NOD_BIN` to the binary
path. The adapter checks the core on every run: if it is missing or speaks a
different protocol version, the tool fails with a clear message.

## Load the extension in Pi

Project-local (recommended):

```sh
mkdir -p .pi/extensions
ln -s /abs/path/to/nod/adapters/pi .pi/extensions/nod
```

Or globally/per-project via `settings.json`:

```json
{ "extensions": ["/abs/path/to/nod/adapters/pi"] }
```

Then run `/reload` in Pi (or restart it).

## Use it

Ask the agent to run something that needs root (`nod_sudo`) or a secret
(`nod_secrets`, referencing secrets as `$NAME`). Both take a required `reason`.
The core opens its window with the reason, the full command and the facts of the
call; you approve or deny there.

Interrupting the tool call while the command runs kills the core process and
reports that the command may have partially run.

The tools behave like `bash` (same shell syntax, cwd, pipes, redirects), so
`nod_secrets` can also write secrets into files. The tool tells the agent to
change only the key it needs, for example:

```sh
sed -i "s|^DB_PASS=.*|DB_PASS=$DB_PASS|" .env
jq --arg t "$API_TOKEN" '.github.token = $t' config.json > config.tmp && mv config.tmp config.json
```

Once a secret is in a file, nod no longer protects it: any tool that reads the
file sees the value. Protecting files such as `.env` from being read is left to
the agent's own guards.

## Threat model

Accidental leakage, not a malicious agent. The approval lives in nod's own
window, the channel to the core is local stdio, and there is no channel auth:
any process of the same user can run `nod exec`, so the window is the gate.
Files the command writes are not covered, and a command that deliberately
transforms a secret (hex, reversing) can print a derived form the redaction does
not catch. Tested only on Linux; macOS, Windows and WSL are implemented but untested.

## Limits

- No interactive UI (subagents, print/json mode): the tools refuse instead of
  running, because they cannot ask for approval.
- The adapter never sees a secret value or the sudo password, so it has nothing
  to redact; the redaction is the core's.

## Test

```sh
CI=1 node --test test/*.test.ts
```

Needs Go: some tests build the real core into a temp directory, but only for
paths that never open a window (`nod version`, a refused reason, a v1 request).
Everything else uses a fake core. The one test that opens the real system window
is skipped unless `NOD_TEST_REAL_WINDOW=1`.
