# nod core

The core runs one shell command per call and returns its output with every
secret value replaced by `[REDACTED]`. It stores nothing: secrets arrive in the
request and die with the process.

## Commands

| Command | What it does |
|---------|--------------|
| `nod version` | Prints `{"nod":"0.1.0","protocol":1}` |
| `nod exec` | Reads one JSON request on stdin, runs it, prints one JSON response |
| `nod setup` | Detects installed agents and configures the nod adapter for the chosen ones (`--agents a,b`, `--all-detected`, `--dry-run`; see the top-level README). Exit 0 success, 1 an agent failed, 2 usage error |

Any other argument prints the usage to stderr and exits with code 2.

## Protocol v1

Request (stdin):

```json
{
  "version": 1,
  "command": "curl -H \"Authorization: Bearer $API_TOKEN\" https://example.com",
  "cwd": "/path/to/project",
  "secrets": { "API_TOKEN": "the value" },
  "sudo_password": "the sudo password",
  "collect_secrets": ["API_TOKEN"],
  "collect_sudo_password": true,
  "timeout_seconds": 600
}
```

| Field | Required | Notes |
|-------|----------|-------|
| `version` | yes | Must be `1` |
| `command` | yes | Run through the platform's shell (see [Platforms](#platforms)): `/bin/sh -c` on Linux, macOS and WSL |
| `cwd` | no | Defaults to the core's working directory |
| `secrets` | no | Injected as environment variables. Refer to them as `$NAME` so the value never appears in the command text. Names use letters, digits and `_`; the `NOD_` prefix is reserved |
| `sudo_password` | no | Handed to `sudo` through an askpass helper, never on argv |
| `collect_secrets` | no | Secret NAMES the core collects itself through the configured prompt program (see below); same rules as `secrets`, and a name may not also appear in `secrets` |
| `collect_sudo_password` | no | The core collects the sudo password through the prompt program; may not be combined with `sudo_password` |
| `timeout_seconds` | no | Defaults to 600; bounds only the command and starts after Run (the approval dialog waits up to 5 minutes on its own limit); the whole process tree is killed on timeout |

At least one of `secrets`, `collect_secrets`, `sudo_password` or
`collect_sudo_password` is required: nod exists only for sudo and secrets. A
plain command is refused with
`nod is only for commands that need sudo or secrets; use your normal shell tool for this command`
and nothing runs (no dialog, no process). Plain commands belong in the agent's
own shell tool.

Response (stdout):

```json
{ "version": 1, "ok": true, "exit_code": 0, "output": "…", "truncated": false, "error": "" }
```

- `ok` is true only when the command exited with code 0.
- `output` holds stdout and stderr interleaved, redacted, and at most 64 KiB
  (the tail is kept; `truncated` is then true).
- `error` explains failures that are not a plain non-zero exit: invalid request,
  cancelled/failed/empty prompt, timeout, or a command that could not start.
  `exit_code` is then `-1`.
- Cancelling an in-flight call — the adapter signals the `nod exec` process
  (`SIGTERM`, `SIGINT` or `SIGHUP`; on Windows the process is killed and the
  tree kill takes the command down with it) — cancels the command: the whole
  process tree is killed and the response reports `command cancelled`.
- The command's stdin is the null device (`/dev/null`).

## Platforms

Supported: Linux, macOS, Windows and WSL (a Linux whose
`/proc/sys/kernel/osrelease` contains `microsoft`, case-insensitive).

| Platform | Shell | Process-tree kill | `sudo: true` | Default secret dialog |
|----------|-------|-------------------|--------------|-----------------------|
| Linux | `/bin/sh -c` | process group (`SIGKILL`) | `sudo -A`, `SUDO_ASKPASS` served by nod | pinentry → kdialog/zenity → systemd-ask-password |
| macOS | `/bin/sh -c` | process group | as Linux | osascript |
| Windows | `pwsh` if on `PATH`, else `powershell.exe`, with `-NoProfile -NonInteractive -Command` | `taskkill /T /F` | Windows 11 `sudo` if on `PATH`, else `gsudo`, else the command is not run and the error names both; UAC confirms, no password is collected | `powershell.exe` credential dialog (CredUI), masked; title and prompt passed as environment data |
| WSL | `/bin/sh -c` | process group | as Linux | the Windows dialog through `powershell.exe` interop (found on `PATH` or at `/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe`); falls back to the Linux chain when unreachable |

`NOD_ASKPASS_PROGRAM` overrides the dialog on every platform (see below). On
Windows `collect_sudo_password` opens no dialog: UAC confirms the elevation.

Known limitation: on Windows an unelevated `taskkill` may be denied against an
elevated command. nod reports it in the timeout/cancel error (`could not stop
the elevated command (taskkill: …); it may still be running`).

Testing status: CI runs the test suite on Linux (Ubuntu, Fedora, Arch),
Windows and WSL. macOS is covered by the darwin cross-build
(`GOOS=darwin go build ./...`) until a macOS runner is available. The native
dialogs, UAC elevation and killing elevated commands on Windows, WSL and macOS
have **not** been tested on real machines yet. Please open an issue with your
OS version and the error.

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

## Collecting values through a native prompt

With `collect_secrets` / `collect_sudo_password`, the core asks for the values
itself through a configured prompt program — a native masked dialog such as
`zenity` — instead of receiving them from the adapter. The request opens ONE
approval window with the full detail (see below), then one masked field per
value. This is for
adapters whose UI cannot mask input (Claude Code, Codex, Antigravity): the value never transits
the adapter or the agent, only the redacted output comes back.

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
  run and the error is `no prompt program available: install pinentry,
  zenity, kdialog or systemd-ask-password, or set NOD_ASKPASS_PROGRAM`.
- Known programs get their native invocation, described per backend under
  [The approval dialog](#the-approval-dialog). Any other program (the generic
  contract, `NOD_ASKPASS_PROGRAM`) keeps the per-value collection: `program
  <title> <prompt>`, and it prints the value as the first line of stdout.
  `pkexec` is deliberately not a default: it authenticates through polkit but
  never returns a secret to its caller; it can still be used behind
  `NOD_ASKPASS_PROGRAM` with a wrapper script following the generic contract.
- A failed or cancelled prompt names the program:
  `prompt was cancelled or failed (<program>: <reason>)`, e.g.
  `(pinentry: exit status 2)`, `(pinentry: returned an error)` for an Assuan
  `ERR`, `(zenity: exit status 1)`. The value never appears in an error.
- The program's stdout is captured in memory and its stderr is discarded; the
  value never reaches stdout, stderr or the response, and it is redacted from
  the command output like an adapter-supplied secret. A collected sudo password
  keeps the served-once askpass-socket behaviour described below.
- Cancel (non-zero exit), an empty value or a prompt failure means the command
  is NOT run: the response has `ok: false`, `exit_code: -1` and an error that
  says so without leaking anything.

### The approval dialog

The first (and only) window of a request shows the full detail before any
value is typed, so you approve exactly what runs, in one window:

- the exact, full command (multi-line kept where the backend allows);
- the cwd and the secret NAMES (never values);
- `sudo: yes` or `no`, and a `⚠ runs as root` warning when sudo;
- then one masked field per secret and, last, the sudo password;
- **Run** and **Deny**.

It fires only for `collect_secrets` / `collect_sudo_password`. The Pi adapter
in UI mode collects the values itself in its own modal and sends them in
`secrets` / `sudo_password`, so the core opens no dialog for it (in RPC mode
Pi sends `collect_*` and this is the only dialog).

**Fixed limit.** The command is always shown in full or not at all: at most
800 bytes (`MaxCommandBytes`) and 20 lines (`MaxCommandLines`), and the whole
rendered detail (command, cwd, names, sudo, warning) at most 900 bytes. A
command over the limit is refused before any dialog with an error naming its
length and the limit (`command is N bytes, over the 800-byte limit: split the
command …`); nothing runs. Split it into shorter commands.

**Characters.** The command is shown literally: markup is escaped, and control,
bidi and invisible characters are shown visibly (`\x1b`, `<U+202E>`) in the
shown text only — the executed command is unchanged.

**Cancel = Deny = nothing runs.** Deny, cancel, an empty value, any dialog
failure or an over-limit command runs nothing.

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

Old-style requests (values in `secrets` / `sudo_password`) behave exactly as
before and never launch a prompt.

## sudo

On Windows an elevation request wraps the command with `sudo` or `gsudo` and UAC
confirms it (see [Platforms](#platforms)); the rest of this section is the
Linux/macOS/WSL mechanism. With a sudo password (provided in `sudo_password` or
collected through `collect_sudo_password`), the core creates a private `0700`
temporary directory holding:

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
for lines of 4 characters or more. Redaction matches exact bytes: a command that
transforms a secret (base64, hashing, reversing) can still print a derived form.
That is outside the v1 threat model (accidental leakage).

## Test

```sh
go test ./...
```
