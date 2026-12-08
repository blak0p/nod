# nod core

The core runs one shell command per call and returns its output with every
secret value replaced by `[REDACTED]`. It stores nothing: secrets arrive in the
request and die with the process.

## Commands

| Command | What it does |
|---------|--------------|
| `nod version` | Prints `{"nod":"0.1.0","protocol":1}` |
| `nod exec` | Reads one JSON request on stdin, runs it, prints one JSON response |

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
| `command` | yes | Run with `/bin/sh -c` |
| `cwd` | no | Defaults to the core's working directory |
| `secrets` | no | Injected as environment variables. Refer to them as `$NAME` so the value never appears in the command text. Names use letters, digits and `_`; the `NOD_` prefix is reserved |
| `sudo_password` | no | Handed to `sudo` through an askpass helper, never on argv |
| `collect_secrets` | no | Secret NAMES the core collects itself through the configured prompt program (see below); same rules as `secrets`, and a name may not also appear in `secrets` |
| `collect_sudo_password` | no | The core collects the sudo password through the prompt program; may not be combined with `sudo_password` |
| `timeout_seconds` | no | Defaults to 600; covers the prompts and the command; the whole process group is killed on timeout |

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
- The command's stdin is `/dev/null`.

## Collecting values through a native prompt

With `collect_secrets` / `collect_sudo_password`, the core asks for the values
itself through a configured prompt program — a native masked dialog such as
`zenity` — instead of receiving them from the adapter. The prompt shows which
secret NAME (or `sudo password`) is asked and for which command. This is for
adapters whose UI cannot mask input (Claude Code): the value never transits
the adapter or the agent, only the redacted output comes back.

- The prompt program is configured by the environment variable
  `NOD_ASKPASS_PROGRAM`, never by the request: an agent cannot choose an
  arbitrary program. When unset, the core uses the system's default dialog,
  the first available on `PATH` of:
  - macOS: `osascript` (the native hidden-answer dialog);
  - elsewhere: `pinentry` (only in a graphical session, `WAYLAND_DISPLAY` or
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
- Known programs get their native invocation (`zenity --password --title …
  --text …`, `kdialog --title … --password …`, `systemd-ask-password …`,
  `osascript` with the title and prompt passed as argv items, never inside the
  script). Any program whose name starts with `pinentry` (default or set in
  `NOD_ASKPASS_PROGRAM`) is driven through its Assuan protocol: `SETTITLE`,
  `SETDESC` (the prompt, cut with `… (truncated)` past the protocol's
  1000-byte line limit), `SETPROMPT`, `GETPIN`, `BYE`, with `%` and every
  control character percent-encoded so no text can add a command; an `ERR`
  reply is a cancel. Any other program follows the
  generic contract: `program <title> <prompt>`, and it prints the value as the
  first line of stdout. `pkexec` is deliberately not a default: it
  authenticates through polkit but never returns a secret to its caller; it
  can still be used behind `NOD_ASKPASS_PROGRAM` with a wrapper script
  following the generic contract.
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

Old-style requests (values in `secrets` / `sudo_password`) behave exactly as
before and never launch a prompt.

## sudo

With `sudo_password` set, the core creates a private `0700` temporary
directory holding:

- a unix socket that serves the password **once**;
- an askpass script that runs `nod askpass <socket>`;
- a `sudo` shim that runs the real sudo with `-A`.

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
