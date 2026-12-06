# nod-pi — Pi adapter for nod

`nod_run` is a Pi tool that runs a shell command with secret environment
variables injected, or with sudo, after you approve it in the chat. The core
binary runs the command and returns the output with every secret value replaced
by `[REDACTED]`; this adapter redacts the values again before the agent sees
them. Secret values are typed into a masked prompt (bullets only), are never
stored, and never appear in the command text, the session file or the logs.

The logic lives in pure modules (`src/core.ts`, `src/request.ts`,
`src/masked-input.ts`) with no Pi imports, tested with `node --test`.
`src/index.ts` is thin glue around the Pi extension API.

## Install the core

From the repository root:

```sh
cd core && go build -o ~/.local/bin/nod ./cmd/nod
```

Make sure `~/.local/bin` is on your `PATH`, or set `NOD_BIN` to the binary
path. The adapter checks the core on every run: if it is missing or speaks a
different protocol version, `nod_run` fails with a clear message.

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

Ask the agent to run something that needs a secret or sudo; it calls `nod_run`
with the command (referencing secrets as `$NAME`), you approve the exact
command in a confirmation window, type the secret values into masked prompts,
and the agent receives only the redacted output.

## Threat model

Accidental leakage: approval lives in the agent UI, the channel to the core is
local stdio, and there is no channel auth. Commands that deliberately
transform a secret (base64, hashing, reversing) can still print a derived form.

## Limits

- No interactive UI (subagents, print/json mode): `nod_run` refuses instead of
  running, because it cannot ask for approval.
- `ctx.ui.input` has no masking, so secrets are never collected through it;
  masked entry is a custom component.
- The sudo password is served to sudo once, so a wrong password costs one
  attempt (see `core/README.md`).

## Test

```sh
node --test test/*.test.ts
```

Needs Go: the core tests build the real core into a temp directory.
