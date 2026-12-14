# nod — Claude Code adapter

A Claude Code **mod** (plugin) that registers two tools of the one `nod` plugin:
`nod_sudo` runs a shell command as root, and `nod_secrets` runs a shell command
with named secret environment variables injected. Every call opens **nod's own
native Run/Deny window** — that window is the only approval: there is no chat
prompt and no harness hook. The command runs through the **nod core** (`core/`),
which returns the output with every secret value replaced by `[REDACTED]`.

The key difference from the Pi adapter (`adapters/pi/`): Claude Code mods cannot
mask input, so secret values and the sudo password **never enter Claude Code at
all**. For `nod_secrets` the adapter sends only secret NAMES (`collect_secrets`,
protocol v1); for `nod_sudo` it sends `collect_sudo_password`. The core collects
the values itself in a native masked dialog (`zenity` / `systemd-ask-password`,
or a program you configure) before running the command. The value never transits
the mod or the agent — only the redacted output comes back.

## Layout

```
adapters/claude-code/
  nod/                        the plugin (install this directory)
    .claude-plugin/plugin.json
    hooks/hooks.json
    hooks/register.js         all mod logic (pure + thin glue, unit-tested)
  .claude-plugin/marketplace.json   local marketplace definition
  test/register.test.mjs      unit tests with a fake $ (node --test, no deps)
  spike/                      throwaway research spike (reference evidence, T1)
```

Most users should run `nod setup` instead (see the [main README](../../README.md#connect-your-agents) and [docs/adapters.md](../../docs/adapters.md)); the steps below are for installing from a checkout.

## Install the core

The mod needs the `nod` core binary (protocol v1). From the repository root:

```sh
cd core && go build -o ~/.local/bin/nod ./cmd/nod
```

The mod finds the core at `$NOD_BIN` when set, otherwise `nod` on `PATH`, and
refuses to run anything unless `nod version` reports protocol 1.

## Install the mod

Published install (what `nod setup` runs, no checkout): the repository root
holds the marketplace `nod` (`.claude-plugin/marketplace.json`), whose plugin
source is the relative path `./adapters/claude-code/nod`. Adding it at a tag
pins the plugin to that release:

```sh
claude plugin marketplace add blak0p/nod#core-v0.1.0
claude plugin install nod@nod
```

To move to a newer release, run `nod update` (or `nod setup --upgrade`): it
removes the marketplace and adds it again at the new tag
(`claude plugin marketplace remove nod`, then `add blak0p/nod#core-v<new>`),
and reinstalls `nod@nod` if the removal dropped it. Nothing changes when the
marketplace is already at the running version.

Option 1 — one session only, no install:

```bash
claude --plugin-dir ./adapters/claude-code/nod
```

Option 2 — local marketplace, persists across sessions (same pattern as the
spike README, `spike/README.md`):

1. Create a marketplace directory outside the repo:

   ```bash
   mkdir -p ~/cc-nod-market/.claude-plugin ~/cc-nod-market/plugins
   cp -r <repo>/adapters/claude-code/nod ~/cc-nod-market/plugins/
   ```

2. Write `~/cc-nod-market/.claude-plugin/marketplace.json`:

   ```json
   {
     "name": "cc-nod-market",
     "description": "Local nod marketplace",
     "owner": { "name": "alejandro" },
     "plugins": [
       { "name": "nod", "source": "./plugins/nod", "description": "nod Claude Code adapter" }
     ]
   }
   ```

3. Register and install:

   ```bash
   claude plugin marketplace add ~/cc-nod-market
   claude plugin install nod@cc-nod-market
   ```

Sanity check: `claude plugin validate ./adapters/claude-code/nod` (last line
should read `✔ Validation passed`).

## Configuration

| Variable | Where | Effect |
|----------|-------|--------|
| `NOD_BIN` | the mod's environment | Core binary path; default `nod` on `PATH` |
| `NOD_ASKPASS_PROGRAM` | the **core's** environment | Prompt program that collects secret values / the sudo password. Default: the system's dialog — `osascript` on macOS; elsewhere `pinentry` (graphical session only), then `kdialog`/`zenity` (KDE first picks `kdialog`), then `systemd-ask-password` on `PATH`. Any other program follows the generic contract `program <title> <prompt>` (first stdout line is the value). Set it for the core process, not the request — an agent can never choose an arbitrary program. `pkexec` is deliberately not a default (see `core/README.md`) |

The core binary inherits its environment from Claude Code's process, so export
`NOD_ASKPASS_PROGRAM` (if you need a non-default program) before starting
`claude`.

## Using it

Two tools, each with the arguments its job needs (S1):

- `nod_sudo` (`mcp__nod__nod_sudo`) — runs the command as root:
  - `command` — the shell command
  - `timeout_seconds` — optional command timeout (minimum 1 s; default and
    effective cap 295 s — the approval dialog's up-to-5-min window is not
    counted in it)

- `nod_secrets` (`mcp__nod__nod_secrets`) — runs the command with named secrets
  injected:
  - `command` — the shell command; reference secrets as `$NAME`
  - `secrets` — array of secret **names** (at least one; values are asked in
    the native dialog)
  - `timeout_seconds` — optional command timeout (minimum 1 s; default and
    effective cap 295 s — the approval dialog's up-to-5-min window is not
    counted in it)

Never ask Claude to paste a secret value into the chat; the tool input is
persisted in the session transcript and model-visible.

## Input validation (fail closed)

- **nod's native window is the only approval (S4).** The mod registers no
  `tool.check` hook and never shows a chat dialog; whether to run is decided only
  by Run/Deny in nod's own window. A call denied there runs nothing.
- **Undeclared arguments are rejected.** Each tool accepts exactly the
  arguments listed above; any other key is refused before any core probe or
  spawn (`invalid input: unexpected argument: <name>`), so a stray `secrets`
  on `nod_sudo` or a stray `sudo` on `nod_secrets` can never be silently
  dropped.
- **The command is screened before anything is spawned, and nothing runs for a
  bad one.** A command is rejected when it contains:
  - terminal control characters (C0 except newline and tab — so ESC, CR,
    backspace, NUL — plus DEL and C1);
  - invisible/bidi/format Unicode, by Unicode category: format `Cf` (U+00AD,
    U+061C, U+180E, U+200B–U+200F, U+202A–U+202E, U+2060–U+2064,
    U+2066–U+2069, U+206A–U+206F, U+FFF9–U+FFFB, U+E0001, U+E0020–U+E007F,
    U+FEFF), lone surrogates (`Cs`), private use (`Co`), unassigned (`Cn`),
    line/paragraph separators U+2028/U+2029 (`Zl`/`Zp`), invisible fillers
    (U+034F, U+115F–U+1160, U+17B4–U+17B5, U+2800, U+3164, U+FFA0) and
    variation selectors (U+FE00–U+FE0F, U+E0100–U+E01EF).
    **Note:** the `Cn` (unassigned) classification depends on the Node/ICU
    Unicode version — a code point that is unassigned in one version can be
    assigned (and then no longer refused) in a newer one.
  - **with one deliberate exception for visible text** (T7): ZWJ (U+200D),
    ZWNJ (U+200C) and VS16 (U+FE0F) are allowed only when they are part of
    visible content. The emoji context is the real Unicode
    **Extended_Pictographic** property (not a hand-rolled range, so circled
    letters, arrows and keycap bases do not count): ZWJ between two
    Extended_Pictographic characters (👨‍💻, 👨‍👩‍👦; the side before it may carry a
    VS16, e.g. ❤️‍🔥), VS16 directly after an Extended_Pictographic base (❤️).
    **ZWNJ is narrower** (verifier finding F1): it is allowed only between
    two letters of scripts that actually use it — Arabic/Persian/Urdu and the
    Indic scripts — because a ZWNJ between Latin/ASCII letters changes the
    word (`exa<ZWNJ>mple.com` is not `example.com`, `$HO<ZWNJ>ME` is not
    `$HOME`); ZWNJ with a Latin neighbour is refused. Isolated, leading,
    repeated, or whitespace/punctuation-adjacent occurrences stay rejected
    (they can hide or reflow content), and keycap bases (digits, `#`, `*`)
    are deliberately not accepted as emoji neighbours — such sequences are
    refused (fail closed). As with `Cn`, the Extended_Pictographic
    classification depends on the Node/ICU Unicode version.
  - the end-of-command marker text (any `(--- end of command,` prefix). The
    comparison runs after **NFKC normalization plus Unicode hyphen/dash
    lookalike folding** (U+2010–U+2015, U+2212, and U+FE58/U+FE63/U+FF0D
    which NFKC folds to `-`), so a marker written with lookalike hyphens or
    fullwidth parentheses/comma is refused too. The lookalikes themselves are
    legitimate punctuation elsewhere and stay allowed.
  - layout padding (T7 rules, verifier finding F2 restores the original
    invariant): **any line with no alphanumeric character** (letter or digit)
    counts toward a run of consecutive no-alphanumeric lines, and a run
    longer than 3 is rejected — blank lines, whitespace-only lines (tabs
    count), comment-only lines, and `:`/`-`/`//`/`\`/`*`/`{`-style
    punctuation-only lines all count. The one exception: **pure closer lines**
    (optional leading whitespace, then only `)` `]` `}` with an optional
    trailing `;` or `,`, and no trailing whitespace beyond normal spaces/tabs
    — e.g. `}`, `});`, `})  `, `\t}`) may extend the run up to a **hard cap of
    8 consecutive no-alphanumeric lines**, so heredoc and nested-JSON closer
    stacks pass while unbounded bracket or punctuation padding does not (a
    9th consecutive closer is rejected; a blank/filler line inside an
    extended run neither resets nor extends it). Exactly **one trailing empty
    line** (the final "" after a terminating newline) is ignored when
    counting runs, so a closer stack followed by a final newline is not
    padding — two trailing empty lines still count. Block keywords `fi`/`done`/
    `esac` contain alphanumerics and reset the run anyway. Additionally
    rejected: a line with more than 200 **total** whitespace characters (not
    only consecutive) **when the whitespace also dominates the line** — more
    than half of its characters (a line of 100 × (40 spaces + `;`) carries
    4000 whitespace chars and is rejected; a `git add` line with 250 file
    names has ~250 spaces among ~1800 non-whitespace chars and stays
    allowed), and a run of more than **40 consecutive whitespace characters
    inside a line with visible content** (it would push text off the line).
    Occasional comment lines in a normal script are fine.

  Newline and tab stay allowed, and visible spaces (U+00A0, U+2003, U+202F,
  U+3000) are not rejected. The error names the character class and code point
  (once) and **never echoes the command**. (Decision: padding is rejected, not
  collapsed, so the reviewed bytes are the bytes that run.)
- **The tool-call hooks fail closed.** Each `tool.call` registration carries
  exactly one `.catch(handler)` (the mod API gives a registration `.catch` and
  nothing else): if a call ever errors it returns a deny result — nothing is
  spawned and nothing is asked. There is no `tool.check` hook (S4).

## Approval window

nod's OS-native Run/Deny window is **the only approval** (S4). Every call
carries `collect_sudo_password` (`nod_sudo`) or `collect_secrets` (`nod_secrets`),
so the core always opens it. It shows the exact full command, the cwd, the
secret names (`nod_secrets`), a sudo/"runs as root" line (`nod_sudo`), then the
masked fields and Run/Deny. Cancel, Deny or any failure runs nothing, and a
command over the fixed limit (800 bytes / 20 lines) is refused before any
dialog. Per-backend shape and limits:
[core/README.md](../../core/README.md#the-approval-dialog).

## What the model sees

The tool result contains only the core's response fields: `ok`, `exit_code`,
`output` (already redacted), plus `truncated` / `error` when set. It never echoes
the request payload. The tool input and result are stored in
`~/.claude/projects/*.jsonl`, but no secret value can appear there, because the
mod never receives one — only the NAMES and flags it sent.

## Limits

- **10-minute cap per run; approval window up to 5 min, commands up to 295 s.**
  `$.process.run` (the only stdin path on the supported Claude Code versions;
  `$.process.open` needs 2.1.336+) defaults to a 30 s timeout and caps at
  10 min. The core's approval dialog waits on its own fixed limit of up to
  5 minutes (it is NOT counted in `timeout_seconds`), and the request's
  `timeout_seconds` bounds only the command, starting after Run — so one core
  call can last dialog + command. Because both wait inside the core process,
  the mod's run timeout covers the approval window plus the command, never
  30 s; commands longer than 295 s are not supported through this adapter.
  A timeout returns a clear `ok: false` result saying the run timed out and may
  have partially run; the core also enforces its own deadlines and kills the
  whole process group.
- **Timeout consistency and grace margin.** `timeout_seconds` below 1 s is
  rejected before anything runs (nothing is spawned). The request always carries
  an explicit core timeout — the core's own default is never relied on — capped
  at 295 s, and the adapter's `$.process.run` timeout is the command timeout
  plus the core's 5-minute approval window plus a 5 s grace margin, within the
  10-min cap (295 s + 300 s + 5 s fill the cap exactly). The core therefore
  always reaches its own deadline first and reports the timeout cleanly; the
  adapter never kills `nod exec` mid-run, which would orphan the command's
  process group.
- **Clamped/floored timeouts are reported, never silent.** When an explicit
  `timeout_seconds` is clamped (above the 295 s cap) or floored (fractional),
  the tool result carries a `note` saying so — it never echoes the command, the
  requested value, or any secret name.
- **The core's response wins over the process exit code.** The adapter parses
  the core's stdout first: a valid response object is passed through (redacted
  `output`/`error`/`exit_code`) whatever the process exit code, because the real
  core answers with a JSON body even for command failure, prompt cancel and
  empty command. Only when there is no valid response does the numeric error
  apply — `exited abnormally with exit code N` for a non-zero exit, or a
  distinct spawn-failure / timeout / invalid-response message — and it never
  embeds the core's stdout/stderr, which must not reach the transcript.
- **Redaction is exact-byte.** A command that transforms a secret (base64,
  hashing) can still print a derived form; that is outside the v1 threat model
  (accidental leakage). See `core/README.md`.
- **sudo shim limits** (absolute `/usr/bin/sudo`, nested shells) are documented
  in `core/README.md` and unchanged from the Pi adapter.
- The manual end-to-end test in real Claude Code was run by the user in
  Claude Code 2.1.337 (Log L10) for the previous single-tool design: the native
  dialog's Run/Deny/dismiss, sudo via the native dialog, prompt-cancel, and a
  > 10 s command all behaved as specified; the secret-redaction case is still
  pending. The two-tool split (S1/S4) has not been re-run end-to-end yet.

## Test

```sh
cd adapters/claude-code && npm test
```

Unit tests only (fake `$`, no Claude Code, no core, no dependencies): both tools
are registered with their schemas; no `tool.check` hook and no `$.ui.ask` call
exist; each tool builds the right core request (names/flags only — no values);
result shaping, redaction pass-through, timeout handling and clamp/floor notes,
core location, input validation (control/bidi characters, marker spoofing,
blank-line padding, secret-name rules), abnormal-exit diagnostics, both
`tool.call` hooks failing closed on a thrown internal step, and
NOD_BIN-independent tests. T7 additions: closer stacks up to the 8-line cap pass
while blank/comment/punctuation padding runs and unbounded bracket stacks stay
rejected, ZWJ/VS16 allowed only in Extended_Pictographic contexts and ZWNJ only
between letters of scripts that use it (Latin/ZWNJ forms rejected with an exact
message), inline whitespace runs > 40 rejected (40 allowed), per-line total
whitespace > 200 with > 50% whitespace share rejected (long content lines like
`git add` × 250 files allowed), one trailing empty line ignored for closer
stacks, tab-only lines count toward the padding run, and hyphen-lookalike /
fullwidth end-marker spoofs refused after normalization — every rejected case
asserts zero `$.ui.ask` and zero `$.process.run` calls.