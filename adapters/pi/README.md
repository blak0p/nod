# @blak0p/nod-pi — Pi adapter for nod

nod exposes **two** Pi tools:

- `nod_sudo` — run a shell command **as root** (the command is elevated even when
  it does not start with `sudo`).
- `nod_secrets` — run a shell command with **named secret environment variables**
  injected (refer to each secret as `$NAME`).

Every call of either tool opens nod's own approval window, and that window —
Pi's centered modal in the TUI, or the core's native masked dialog in RPC mode —
is the **only** approval. There is no extra confirm step. The core binary runs
the command and returns the output with every secret value replaced by
`[REDACTED]`; this adapter redacts the values again before the agent sees them —
including in any error thrown after the secrets are known (for example a core
that prints a secret to stderr while failing). Secret values are typed into
masked fields (bullets only), are never stored, and never appear in the command
text, the session file or the logs.

Anything that does not need sudo or secrets should use the agent's normal shell
tool (`bash`); nod refuses a request that neither collects nor carries a secret
or a sudo password.

The logic lives in pure modules (`src/tools.ts`, `src/tool.ts`, `src/core.ts`,
`src/request.ts`, `src/masked-input.ts`, `src/approval-modal.ts`, `src/rpc.ts`,
`src/rpc-approval.ts`, `src/safety.ts`, `src/mode.ts`) with no Pi imports,
tested with `node --test`. `src/index.ts` is thin glue around the Pi extension
API that injects the real pi-tui functions, the typebox `Type` builder and the
real core calls.

## Modes

| Pi mode | When | Behaviour |
| --- | --- | --- |
| `tui` | interactive terminal session | centered overlay modal (below) with masked fields; the modal **is** the approval; secret values are typed into the Pi UI, never stored |
| `rpc` | Pi driven over RPC, e.g. **Gentle Shell Desktop** (`gentle-shell --mode rpc`) | **no Pi-side approval**: the request carries secret NAMES / a sudo flag only (`collect_secrets` / `collect_sudo_password`), and the **core's native masked window** is the only Run/Deny — values never transit Pi |
| `print` / `json` | non-interactive runs | refuses with `nod_run needs the interactive Pi UI to ask for approval; it never runs from subagents or print mode.` |
| no UI (subagents) | any mode without `ctx.hasUI` | same refusal as above |

In both interactive modes the only question is nod's own window; Deny/cancel
there runs nothing. Commands with terminal control characters or invisible/bidi
Unicode are rejected before anything spawns, as in the Claude Code adapter
(`src/safety.ts`); so are invalid secret names (bad characters, the reserved
`NOD_` prefix, duplicates — the same rules the core enforces), with errors that
never echo the raw name.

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
(`nod_secrets`, referencing secrets as `$NAME`). A centered overlay modal opens
in the chat, styled with your configured Pi theme, and it is the only approval:

- It shows the exact, complete command (wrapped, never truncated), plus the
  cwd, the secret names and whether sudo is used. For `nod_sudo` a
  `runs as root` warning is shown.
- Each line of a multi-line command gets its own row, marked with a muted `↵`
  at the break, so trailing newlines and empty lines stay visible; each row is
  still wrapped to the box width.
- Other control characters in the command (`\t`, `\r`, `\xNN`, C1, DEL) and
  all control characters in the secret names are shown escaped, so the
  approved text cannot hide what actually runs (a raw `\r` could overwrite
  earlier text); the command sent to the core is unchanged.
- One masked field per secret name (plus one for the sudo password): bullets
  only, never the value. `Tab`/`Up`/`Down` move between fields, `Enter` runs
  once every field is filled (it jumps to the first empty one otherwise).
- The overlay is height-bounded to 80% of the terminal: when a long command
  does not fit, its section becomes a scrollable viewport with a muted
  `↑ N` / `↓ N more` indicator while the title, the fields/buttons and the
  footer stay visible. `PageUp`/`PageDown` scroll it (in buttons mode
  `Up`/`Down` do too), and the footer adds a `pgup/pgdn scroll` hint only when
  scrolling is possible.
- Keys work with both legacy terminal sequences and the kitty keyboard
  protocol (`Enter`, `Esc`, `Tab`/`Shift+Tab`, arrows, `PageUp`/`PageDown`,
  `Backspace`); kitty key-release events are ignored.
- Approval fails closed: `Enter`/`Run` only approves after the modal has
  rendered with a known, bounded height that shows the command. Before the
  first render, when the terminal height is unknown, or in a too-small box,
  `Enter` does nothing — the box says why and that `Esc` cancels.
- `Esc` anywhere denies; the agent receives the explicit rejection
  `Denied by the user: the command was not run.` and nothing is executed.

Interrupting the tool call while the modal is open denies; interrupting it
while the command runs kills the core process and reports that the command may
have partially run.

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

Accidental leakage: approval lives in nod's own window, the channel to the core
is local stdio, and there is no channel auth. Commands that deliberately
transform a secret (base64, hashing, reversing) can still print a derived form.

## Limits

- No interactive UI (subagents, print/json mode): the tools refuse instead of
  running, because they cannot ask for approval.
- `ctx.ui.input` has no masking, so secrets are never collected through it; in
  TUI mode the masked entry is a custom component, and in RPC mode the core
  collects the values in its native window instead.
- The sudo password is served to sudo once, so a wrong password costs one
  attempt (see `core/README.md`).

## Test

```sh
node --test test/*.test.ts
```

Needs Go: the core tests build the real core into a temp directory.
