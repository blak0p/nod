# nod core

The core runs one shell command per call and returns its output with every
secret value replaced by `[REDACTED:NAME]`. It stores nothing: secret values are
collected by the core itself through its approval window and die with the
process; a request never carries a value.

## Commands

| Command | What it does |
|---------|--------------|
| `nod version` | Prints `{"nod":"0.1.0","protocol":2}` |
| `nod exec` | Reads one JSON request on stdin, runs it, prints one JSON response |
| `nod setup` | Detects installed agents and configures the nod adapter for the chosen ones (`--agents a,b`, `--all-detected`, `--dry-run`; see the top-level README). Exit 0 success, 1 an agent failed, 2 usage error |
| `nod update` | Replaces the binary with the latest release (`--check` only reports, `--version X.Y.Z` picks one), then re-pins the installed adapters — also when the binary is already the latest (see [nod update](#nod-update)) |
| `nod stats` | Prints, for the last 7 days, the number of approvals and the median time the human took to approve, one line per level (`heavy`, then `medium`), and the path of the data file. Exit 0, or 1 if the cache directory cannot be found |

### Local approval-time measurement

After each approved window, nod appends one line to `approvals.jsonl` in
`nod/` under the user cache directory (`~/.cache/nod` on Linux): `{"t": unix
seconds, "level": "heavy"|"medium", "ms": milliseconds}`. Nothing else is
stored (no command, reason, folder, program or secret name or value), the
file is `0600` in a `0700` directory, it keeps at most the newest 1000 to 2000
lines, and nothing leaves the machine. It lets you check that a heavy window
is read (the median time to approve). The time runs from the moment the
window opens until Ejecutar is pressed, so it includes the cooldown (3 s
heavy, 1 s medium): no value is below it. Denied or closed windows record
nothing; a failure to write never affects an approval. An existing `nod`
cache directory is tightened to `0700`; a symlinked directory or file is
refused. Test binaries never write it. To delete it, remove that file (or the
`nod` cache directory).

Any other argument prints the usage to stderr and exits with code 2.

## nod update

`nod update` (`core/update/update.go`) downloads the release binary, checks its
SHA-256 against `checksums.txt`, replaces the running binary, and then runs
`nod setup --upgrade` (`update.go:238`). That re-pins the adapters; it does not
update only the core. When the binary is already the latest, `nod update` still
runs `nod setup --upgrade` (`update.go:173`), without downloading, so adapters
pinned to an older version are re-pinned to the core's version; `setup
--upgrade` reports per agent whether it changed or was already configured.
`nod update --version <current>` also re-pins, without downloading.
`--check` only reports and never re-pins. `setup --upgrade` (`core/setup/upgrade.go:16`) works
per agent, only where nod is already set up, never adding it to a new agent,
and always to the core's own version (`cmd/nod/main.go:50`):

| Agent | How its adapter is updated |
|-------|----------------------------|
| Claude Code | `claude plugin marketplace remove/add blak0p/nod#core-v<version>`, then reinstalls the plugin if needed |
| OpenCode | `opencode plugin add nod-opencode@<version>` |
| Pi, Gentle Shell | `pi install npm:@blak0p/nod-pi@<version>` (`gentle-shell -- install …`) |
| Codex | rewrites the `nod-codex@<version>` entry in `~/.codex/config.toml` |
| Antigravity | re-renders the plugin in `~/.gemini/config/plugins/nod` |

The adapter packages must already be published at the core's version. Known
gap: if the re-pin fails, the error says to run `nod setup --upgrade` to retry;
after a replacement the binary is already the new version.

## Protocol v2

Protocol v2 has no compatibility with v1: every side checks the version when
it speaks, and on a mismatch refuses and says what to update. The core reads
only the version of an incoming request before anything else, so a request of
another version gets the version error — not an unknown-field error — naming
both versions: a request below the core's version means the adapter is older
(`update the nod adapter through your agent's channel`); a request above it
means the core is older (`run \`nod update\``).

Request (stdin):

```json
{
  "version": 2,
  "adapter": { "name": "codex", "version": "0.2.0" },
  "reason": "deploy the app",
  "command": "curl -H \"Authorization: Bearer $API_TOKEN\" https://example.com",
  "cwd": "/path/to/project",
  "secrets": ["API_TOKEN"],
  "sudo": true,
  "timeout_seconds": 600
}
```

| Field | Required | Notes |
|-------|----------|-------|
| `version` | yes | Must be `2` |
| `adapter` | yes | The requesting agent adapter: `name` and `version`, both required. The approval window shows the name |
| `reason` | yes | The one-line reason the agent wrote for this call, shown above the command in the approval window: at most 200 characters (runes), no newline and no control character. A missing, empty or invalid reason is refused with `error_code: "missing_reason"` and nothing runs |
| `command` | yes | Run through the platform's shell (see [Platforms](#platforms)): `/bin/sh -c` on Linux, macOS and WSL |
| `cwd` | yes | The working directory: must be absolute |
| `secrets` | no | Secret NAMES injected as environment variables; the core collects every value through its own approval window (see below). Refer to them as `$NAME` so the value never appears in the command text. Names use letters, digits and `_`; the `NOD_` prefix is reserved; no duplicates |
| `sudo` | no | `true` runs the command elevated (as root); the core collects the sudo password through the approval window |
| `timeout_seconds` | no | Defaults to 600; bounds only the command and starts after Run (the approval window waits up to 5 minutes on its own limit); the whole process tree is killed on timeout |

Unknown JSON fields are refused: the request is decoded strictly, so a field
this version does not define never runs. Value-carrying fields are gone: v1's
`secrets` map (with values), `sudo_password`, `collect_secrets` and
`collect_sudo_password` do not exist in v2 — the core always collects values
through its prompt/dialog path.

At least one of `secrets` or `sudo` is required: nod exists only for sudo and
secrets. A plain command is refused with
`nod is only for commands that need sudo or secrets; use your normal shell tool for this command`
(`error_code: "not_needed"`) and nothing runs (no dialog, no process). Plain
commands belong in the agent's own shell tool.

Response (stdout):

```json
{ "version": 2, "ok": true, "exit_code": 0, "output": "…", "truncated": false, "error": "", "error_code": "" }
```

- `ok` is true only when the command exited with code 0.
- `output` holds stdout and stderr interleaved, redacted, and at most 64 KiB
  (the tail is kept; `truncated` is then true).
- `error` explains failures that are not a plain non-zero exit: invalid request,
  denied window, timeout, or a command that could not start. `exit_code` is
  then `-1`.
- `error_code` names the outcome for the adapter (empty on success):

| `error_code` | Outcome |
|--------------|---------|
| `version_mismatch` | The request's protocol version is not this core's; the error names both versions and what to update |
| `missing_reason` | The agent's reason is missing, empty, more than one line, carries a control character or is over 200 characters |
| `invalid_request` | Any other validation or decode failure (unknown field, bad name, relative cwd, …) |
| `not_needed` | A plain command: nod is only for sudo and secrets |
| `denied` | The user denied the approval window |
| `window_unavailable` | The approval window could not be opened: the system webview runtime is missing (WebKitGTK `webkit2gtk-4.1` on Linux, WebView2 on Windows), there is no graphical session, or the window failed to start. Nothing runs and there is no fallback |
| `timeout` | The approval window or the command ran out of time |
| `cancelled` | The call was cancelled (an adapter cancelling signals the core) |

- Cancelling an in-flight call — the adapter signals the `nod exec` process
  (`SIGTERM`, `SIGINT` or `SIGHUP`; on Windows the process is killed and the
  tree kill takes the command down with it) — cancels the command: the whole
  process tree is killed and the response reports `command cancelled` with
  `error_code: "cancelled"`.
- The command's stdin is the null device (`/dev/null`).

## Platforms

Supported: Linux, macOS, Windows and WSL (a Linux whose
`/proc/sys/kernel/osrelease` contains `microsoft`, case-insensitive).

| Platform | Shell | Process-tree kill | `sudo: true` | Old dialog (not used by `nod exec`) |
|----------|-------|-------------------|--------------|-----------------------|
| Linux | `/bin/sh -c` | process group (`SIGKILL`) | `sudo -A`, `SUDO_ASKPASS` served by nod | pinentry → kdialog/zenity → systemd-ask-password |
| macOS | `/bin/sh -c` | process group | as Linux | osascript |
| Windows | `pwsh` if on `PATH`, else `powershell.exe`, with `-NoProfile -NonInteractive -Command` | `taskkill /T /F` | Windows 11 `sudo` if on `PATH`, else `gsudo`, else the command is not run and the error names both; UAC confirms, no password is collected | `powershell.exe` credential dialog (CredUI), masked; title and prompt passed as environment data |
| WSL | `/bin/sh -c` | process group | as Linux | the Windows dialog through `powershell.exe` interop (found on `PATH` or at `/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe`); falls back to the Linux chain when unreachable |

On Windows `sudo` collects no password: UAC confirms the elevation.

Known limitation: on Windows an unelevated `taskkill` may be denied against an
elevated command. nod reports it in the timeout/cancel error (`could not stop
the elevated command (taskkill: …); it may still be running`).

Tested on Linux only. macOS, Windows and WSL are implemented but untested. CI
runs the test suite on Linux (Ubuntu, Fedora, Arch), Windows and WSL; macOS is
covered only by the darwin cross-build (`GOOS=darwin go build ./...`). The
approval window, UAC elevation and killing elevated commands on Windows, WSL
and macOS have **not** been tried on real machines. Please open an issue with
your OS version and the error.

The "Old dialog" column and the `NOD_ASKPASS_PROGRAM` text below describe
the old system-dialog chain. In release builds `nod exec` never reaches it:
the window is the only approval. The chain stays in `core/prompt` behind the
`nodtestchain` test tag until T9 removes it.

## Adding an OS adapter

The core never branches on the OS; everything OS-specific lives in
`core/osadapter`.

1. `Detect(goos, readOSRelease)` maps `runtime.GOOS` (and the kernel release,
   for WSL) to a `Platform`; `Current()` returns the one adapter chosen once at
   startup via `AdapterFor(platform)`.
2. Implement the `Adapter` interface:

   | Method | Must do |
   |--------|---------|
   | `Platform()` | Report the platform served |
   | `ShellArgv(command)` | Return the argv that runs `command` through the OS shell |
   | `ConfigureProcess(cmd)` | Make cancel/timeout kill the whole process tree; return a reporter of the last failed kill (or nil when the failure already surfaces through the command's error) |
   | `Elevate(ctx, sudo, argv, password)` | For `sudo: true`, return the argv to run, a cleanup (always safe to call) and extra env; without sudo change nothing and never fail; if the elevation tool is missing, fail before running |
   | `CollectsSudoPassword()` | `true` if the sudo password is collected through a dialog, `false` when the OS confirms elevation itself |
   | `PromptCandidates(getenv)` | Default dialog programs in preference order; the first on `PATH` wins |
   | `PromptArgv(program, title, prompt, getenv)` | Native invocation for a resolved program, with title and prompt as data (env), never inside a script; `ok=false` leaves the generic contract |

3. Add the detection case in `Detect` (`core/osadapter/osadapter.go`) and the
   `Platform` constant, and make `AdapterFor` return your adapter. The adapter
   files go in `core/osadapter/` with build tags (`adapter_unix.go` is
   `!windows`, `adapter_windows.go` is `windows`); keep decisions as pure
   functions over injected lookups (as `windows.go` and `wsl.go` do) so they
   are testable on any host.
4. The core must still build and vet for linux, darwin and windows.
5. Add a `core (<platform>)` job to `.github/workflows/ci.yml` that runs
   `go vet ./...` and `go test ./...` on that system.

CI runs five `core (<platform>)` jobs — ubuntu, windows, fedora, arch
and wsl — on every PR and every push to main.

## The approval window (S7)

Since v0.2 the core draws its own approval window: embedded HTML
(`core/window/approval.html`) in the system webview through
[`github.com/abemedia/go-webview`](https://github.com/abemedia/go-webview)
(purego, no cgo; `CGO_ENABLED=0` cross-compiles for linux, darwin and
windows). It is the **only** approval: if it cannot open, nod refuses with
`error_code: "window_unavailable"` and a message naming what to install; there
is no fallback to a system dialog.

Layout, top to bottom, always the same: the level band (a placeholder until the
levels are wired) with the adapter name and version; «El agente dice» with the
reason; the full command, monospace, wrapped and scrollable, never truncated,
with control, bidi, zero-width and invisible characters shown escaped
(`\x1b`, `<U+202E>`, `<U+200B>`); nod's facts, always present and in this
order: **Programa**, **Carpeta**, **Secretos** (`ninguno` when empty), **Root**
(`no`/`sí`); one masked field per secret plus the sudo password when collected;
**Denegar** and **Ejecutar**.

Keys: **Denegar has the focus**. Enter alone never approves. **Ctrl+Enter** or a
mouse click on **Ejecutar** approves (a keyboard-triggered click is ignored);
**Esc**, **Denegar** and closing the window deny. Ejecutar stays disabled while
any masked field is empty. Values travel from the page to Go only through the
webview binding (`nodApprove`), never in the URL or the HTML, and are never
logged.

Levels (S8): the core looks the request identity up in the repeat store before
opening. A **repeated** call is **medium** (band `REPETIDO`, 1 s cooldown); a
new one is **heavy** (band `NUEVO`, 3 s cooldown) and each new fact (Programa,
Carpeta, Secretos, Root) is marked «◆ nuevo», strongly highlighted in heavy.
When each value was seen before but not together, the band reads
`NUEVO · combinación nueva` with no fact marked. An undeterminable command, or a
store that cannot be opened, is always heavy. The identity is recorded only
after a successful approval. The response never carries the level. Gates in the
page (`window.nodGates`, all must return true): **cooldown** (Ejecutar shows a
countdown, e.g. `Ejecutar (3)`; it closes when the window loses focus and
restarts from the full value when it regains it) and **scroll** (a command that
overflows its box must be scrolled to its end; the page says so in the status
line). `Ctrl+Enter` respects the gates too. Page data attributes on `<body>`:
`data-level`, `data-cooldown-ms`, `data-require-scroll`; Go side:
`window.Page.Level`, `LevelLabel`, `CooldownMS`, `RequireScroll`, `Fact.New`.
T7 restyles the page (the ids are what the script uses).

Requirements: Linux needs `webkit2gtk-4.1` (Debian/Ubuntu
`libwebkit2gtk-4.1-0`, Fedora `webkit2gtk4.1`, Arch `webkit2gtk-4.1`) and a
graphical session; Windows needs the Microsoft Edge WebView2 Runtime; macOS uses
the system WebKit. The window runs on the main thread: `nod exec` calls it from
the main goroutine (go-webview locks it to the main thread at init).

Tests never open a window: `core/internal/testguard` replaces `window.Open`
with a fake, and the real opener refuses to run inside any test binary unless
`NOD_TEST_REAL_WINDOW=1`. The test suites that build the nod binary and drive
it with fake dialog programs (`core/cmd/nod`) need a build with
`-tags nodtestchain`, which makes `prompt.CollectApproval` use the old
system-dialog chain; no run-time switch exists, and release builds never set
that tag.

Manual check with a real window (not run by the tests):

```sh
cd core && go build -o /tmp/nod-win ./cmd/nod && printf '%s' \
  '{"version":2,"adapter":{"name":"manual","version":"0"},"reason":"manual window check","command":"echo ok $T","cwd":"'"$HOME"'","secrets":["T"]}' \
  | /tmp/nod-win exec 2>/tmp/nod-win.stderr; echo "exit=$?"; wc -c /tmp/nod-win.stderr
```

Expect the window, then a JSON response. On Linux `/tmp/nod-win.stderr` holds one
harmless WebKit line, `Overriding existing handler for signal 10. Set
JSC_SIGNAL_FOR_GC if you want WebKit to use a different signal`: JavaScriptCore
warns because the Go runtime already handles every signal it could use. Nothing
else should appear (see the signal notes in [docs/architecture.md](../docs/architecture.md#the-approval-window)).

## Collecting values through a native prompt (system-dialog chain, being removed in T9)

The section below describes the system-dialog chain that preceded the core
window. `prompt.CollectApproval` no longer reaches it (S7, S9): it stays in the
tree, tested directly, until T9 deletes the old dialog paths.


Every request that names secrets or asks for sudo opens the core's approval
window: the core collects the values itself through a configured prompt program
— a native masked dialog such as `zenity` — so a value never transits an
adapter or an agent; only the redacted output comes back. The window shows the
reason and the requesting adapter above the full detail (see below), then one
masked field per value. Concurrent requests are serialized by a per-user file
lock: at most ONE approval window is open at a time, and a second window waits
until the first one closes (the lock lives in a per-user directory under the OS
temp dir, `<tmp>/nod-<uid>/window.lock`, 0700, and is held only while the
window is open).

- The prompt program is configured by the environment variable
  `NOD_ASKPASS_PROGRAM`, never by the request: an agent cannot choose an
  arbitrary program. When unset, the core uses the system's default dialog,
  the first available on `PATH` of:
  - macOS: `osascript` (one NSAlert window through JXA);
  - Windows: `powershell.exe` (one WinForms window);
  - WSL: the Windows `powershell.exe` through interop, else the Linux chain;
  - Linux: `pinentry` (only in a graphical session, `WAYLAND_DISPLAY` or
    `DISPLAY` set, since its terminal variants need a tty the core does not
    have), then the desktop's tool — `kdialog` then `zenity` when
    `XDG_CURRENT_DESKTOP` contains `KDE`, otherwise `zenity` then `kdialog` —
    then `systemd-ask-password`.

  A `pinentry` that resolves (symlinks followed) to a terminal-only variant,
  `pinentry-curses` or `pinentry-tty`, is skipped by this default chain and
  the next program is used; `NOD_ASKPASS_PROGRAM` set explicitly is never
  filtered.

  The choice is by availability only: cancelling the chosen dialog never
  falls through to the next program. With none available the command is not
  run and the error is `the approval window could not be opened: no prompt
  program available: install pinentry, zenity, kdialog or
  systemd-ask-password, or set NOD_ASKPASS_PROGRAM` (`error_code:
  "window_unavailable"`).
- Known programs get their native invocation, described per backend under
  [The approval dialog](#the-approval-dialog). Any other program (the generic
  contract, `NOD_ASKPASS_PROGRAM`) keeps the per-value collection: `program
  <title> <prompt>`, and it prints the value as the first line of stdout.
  `pkexec` is deliberately not a default: it authenticates through polkit but
  never returns a secret to its caller; it can still be used behind
  `NOD_ASKPASS_PROGRAM` with a wrapper script following the generic contract.
- A failed or cancelled prompt names the program and the outcome:
  `the approval window could not be opened (<program>: <reason>)` for a program
  that failed (`error_code: "window_unavailable"`),
  `approval was denied (<program>: <reason>)` for a Deny or cancel
  (`error_code: "denied"`), `prompt timed out` for the dialog's own limit
  (`error_code: "timeout"`). The value never appears in an error.
- The program's stdout is captured in memory and its stderr is discarded; the
  value never reaches stdout, stderr or the response, and it is redacted from
  the command output like any other secret. A collected sudo password keeps the
  served-once askpass-socket behaviour described below.
- Deny, cancel, an empty value or a prompt failure means the command is NOT
  run: the response has `ok: false`, `exit_code: -1`, its `error_code` and an
  error that says so without leaking anything.

### The approval dialog

The first (and only) window of a request shows the full detail before any
value is typed, so you approve exactly what runs, in one window:

- the reason the agent wrote, labelled as what the agent says
  (`Agent says: <reason>`), above the command;
- the requesting adapter (name and version);
- the exact, full command (multi-line kept where the backend allows);
- the cwd and the secret NAMES (never values);
- `sudo: yes` or `no`, and a `⚠ runs as root` warning when sudo;
- then one masked field per secret and, last, the sudo password;
- **Run** and **Deny**.

It fires for every request that names secrets or asks for sudo — the core is
the only place values are collected, from every agent.

**Fixed limit.** The command is always shown in full or not at all: at most
800 bytes (`MaxCommandBytes`) and 20 lines (`MaxCommandLines`), and the whole
rendered detail (reason, adapter, command, cwd, names, sudo, warning) at most
900 bytes. A command over the limit is refused before any dialog with an error
naming its length and the limit (`command is N bytes, over the 800-byte limit:
split the command …`); nothing runs. Split it into shorter commands.

**Characters.** The command is shown literally: markup is escaped, and control,
bidi and invisible characters are shown visibly (`\x1b`, `<U+202E>`) in the
shown text only — the executed command is unchanged.

**Cancel = Deny = nothing runs.** Deny, cancel, an empty value, any dialog
failure or an over-limit command runs nothing. **One window at a time:**
concurrent `nod exec` processes serialize on a per-user file lock, so a second
window waits until the first one closes; the wait honors the request's context
(cancel/timeout).

Per backend:

| Backend | Shape and limits |
| --- | --- |
| `zenity` | one `--forms` window: detail text, one password field per value, Run/Deny; any exit other than 0 (Run) is a deny |
| `pinentry` | one Assuan session: `SETDESC` carries the detail (percent-encoded), one `GETPIN` per value; the first `ERR` (deny) stops the session |
| `kdialog` | the detail with ONE masked field: a request with more than one value is refused before any dialog (use pinentry, zenity or systemd-ask-password) |
| `systemd-ask-password` | terminal fallback: the detail printed in the prompt text, one prompt per value |
| `osascript` (macOS) | one NSAlert window via JXA: read-only detail plus one secure field per value |
| `powershell.exe` (Windows, WSL) | one WinForms form: read-only detail plus one masked box per value |

On Windows there is no sudo password field: UAC confirms the elevation, but
the dialog still shows `sudo: yes` and the warning.

The kdialog, macOS and Windows/WSL windows are built from the platform
documentation and tested through fake programs; their real rendering is
unverified on real hardware (no real KDE, macOS or Windows run yet).

## sudo

On Windows an elevation request wraps the command with `sudo` or `gsudo` and UAC
confirms it (see [Platforms](#platforms)); the rest of this section is the
Linux/macOS/WSL mechanism. With `sudo: true`, the core collects the password
through the approval window and creates a private `0700` temporary directory
holding:

- a unix socket that serves the password **once**;
- an askpass script that runs `nod askpass <socket>`;
- a `sudo` shim that runs the real sudo with `-A`.

The shell command is then wrapped so it always runs as root, even when its text
does not start with `sudo`: the real sudo (`-A`) runs the shell, and the shim
inside the command keeps a nested `sudo …` working (as root it asks nothing).
The request's command text is unchanged and is what the approval window shows.

The shim directory goes first on `PATH` and `SUDO_ASKPASS` points at the
script, so `sudo …` in the command asks the core instead of a terminal. The
password never appears on argv or in the command's environment, and the
directory is removed when the command ends.

Serving once means a wrong password costs one failed attempt, not three, so
`pam_faillock` does not lock the account. With the right password, sudo caches
the credential for the shell that ran it (no terminal, so the cache is tied to
that parent process) and later `sudo` calls in the same command do not ask
again. Limits:

- `/usr/bin/sudo` called by absolute path bypasses the shim; use `sudo -A` or
  plain `sudo`.
- `sudo` nested in another shell (`bash -c 'sudo …'`) after the first one has
  a different parent and gets no password.

`nod askpass` is internal; it is not part of the usage text.

## Redaction

Every secret value, and the sudo password, is replaced in the output and in
`error`. Multi-line values (keys, certificates) are also redacted line by line
for lines of 4 characters or more. Besides the literal value, the core redacts base64 (three alignments,
standard and URL-safe, with or without padding; the whole surrounding base64
run goes), URL-encoded and JSON-escaped forms, for secrets of 8 bytes or more.
The marker is `[REDACTED:NAME]`. Hex, reversed text, hashes and other
transforms are not redacted: that is outside the threat model (accidental
leakage).

## Declared limits

- Threat model: an accidental leak by an honest agent, not a malicious agent.
- Files the command writes are not covered; the agent can read them later.
- Chaining a network call with a secret is out of scope, and so is hex or
  reversed-text redaction.
- Any process of the same user can run `nod exec`; the window is the gate.
- The window's environment-derived paths (temp dir, cache dir, config dir, from
  `TMPDIR`, `XDG_*`, `HOME`, `AppData`) are not a defence against a hostile
  agent.
- Approving without reading stays possible; the design makes it harder, not
  impossible.
- Tested on Linux only. macOS, Windows and WSL are implemented but untested.

## Repeat state (`core/repeat`)

Remembers which request identities were approved, to tell repeated from new.
It keeps only HMAC-SHA256 hashes (random per-state key in the same file) of each
identity and of each field, never plain folders, programs or secret names. The
file `repeat.json` sits in a per-user directory under the OS temp dir
(`nod-<uid>`, 0700 on Unix; the file is 0600 and replaced atomically), so a
reboot clears it. Entries unused for 4 hours expire; to change it set
`{"repeat_ttl": "30m"}` (a Go duration) in `config.json` in the user config
directory: Linux `~/.config/nod/config.json`, macOS
`~/Library/Application Support/nod/config.json`, Windows
`%AppData%\nod\config.json`. A missing, malformed or non-positive value falls
back to 4 hours. `NOD_REPEAT_TTL` has no effect: the TTL is not a plain variable in the
agent's environment. This is not a guarantee against a hostile agent: the
config directory itself is found through `XDG_CONFIG_HOME`/`HOME` (`AppData` on
Windows) and the state directory through the temp dir, all inherited from the
agent's process. That is within the threat model (accidental leak, not a
malicious agent), and a repeated call still shows the full window.
A corrupt file counts as empty. Undeterminable identities are never repeated or
stored.

## Test

```sh
go test ./...
```
