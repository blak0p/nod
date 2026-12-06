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
| `timeout_seconds` | no | Defaults to 600; the whole process group is killed on timeout |

Response (stdout):

```json
{ "version": 1, "ok": true, "exit_code": 0, "output": "…", "truncated": false, "error": "" }
```

- `ok` is true only when the command exited with code 0.
- `output` holds stdout and stderr interleaved, redacted, and at most 64 KiB
  (the tail is kept; `truncated` is then true).
- `error` explains failures that are not a plain non-zero exit: invalid request,
  timeout, or a command that could not start. `exit_code` is then `-1`.
- The command's stdin is `/dev/null`.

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
