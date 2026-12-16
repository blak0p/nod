# Architecture

nod has one **core** (a Go binary, `nod`) and one thin **adapter** per agent.
The core does everything that matters for safety; adapters only translate an
agent's tool call into a core request.

```mermaid
flowchart LR
    Agent -->|tool call: reason + command + secret names| Adapter
    Adapter -->|JSON request, names only| Core["nod exec"]
    Core -->|approval: reason + detail + masked fields| Window["native window"]
    Window -->|Run + values| Core
    Core -->|runs| Shell["OS shell"]
    Core -->|JSON response on stdout, redacted| Adapter
    Adapter --> Agent
```

## Core and adapters

| Part | Where | Job |
|------|-------|-----|
| Core | `core/cmd/nod` | Subcommands `version`, `exec`, `setup`, `update` (and the internal `askpass`) |
| Protocol | `core/protocol` | Request/response types and validation |
| Runner | `core/runner` | Runs the command, timeouts, process-tree kill, redaction of the output |
| Prompt | `core/prompt` | The approval window and masked fields, one backend per dialog program |
| OS adapters | `core/osadapter` | Everything that differs per OS |
| Identity | `core/identity` | What makes two requests "the same": secret names (sudo as `root`), the programs the command runs (parsed with `mvdan.cc/sh`, wrappers unwrapped), and the folder (git root or cwd) |
| Repeat | `core/repeat` | Per-user state file (temp dir, 0600, atomic) of keyed HMAC-SHA256 hashes of each identity and each field, 4 h expiry (`NOD_REPEAT_TTL`); not wired yet |
| Redact | `core/redact` | Replaces secret values, literal or encoded, with `[REDACTED:NAME]` |
| Setup | `core/setup` | `nod setup`: detect agents, picker, install each adapter |
| Update | `core/update` | `nod update` and the new-version notice |
| Adapters | `adapters/<agent>/` | One package per agent, see [adapters.md](adapters.md) |

## The exec protocol

An adapter starts `nod exec`, writes one JSON request on stdin and reads one
JSON response on stdout. The protocol version is `2` (`nod version` prints
`{"nod":…,"protocol":2}`); every side checks the version when it speaks, and
on a mismatch refuses and says what to update — `nod update` for the core, the
agent's own channel for the adapter. Protocol v2 has no compatibility with v1.

The request carries the `command`, the required absolute `cwd`, the agent's
required one-line `reason` (shown above the command in the window), the
adapter identity (`adapter: {name, version}`), the secret **names** (`secrets`)
and `sudo`, plus an optional `timeout_seconds`. Values are never carried: the
core always collects them through its own approval window. A request without
secrets and without sudo is refused: nod is only for commands that need sudo or
a secret. The response has `ok`, `exit_code`, the redacted `output` (at most
64 KiB, tail kept), an `error` for anything that is not a plain non-zero exit
and an `error_code` naming the outcome (`version_mismatch`, `missing_reason`,
`invalid_request`, `not_needed`, `denied`, `window_unavailable`, `timeout`,
`cancelled`).

Full field table: [core/README.md](../core/README.md#protocol-v2).

## Prompt and askpass flow

Every agent sends names only; the core is the only place values are collected.
For each request the core:

1. shows **one approval window** with the agent's reason (labelled as what the
   agent says, above the command), the requesting adapter, the exact command,
   the cwd, the secret names and `sudo: yes/no` (with a root warning);
2. shows one masked field per value, the sudo password last;
3. on **Run**, runs the command. On Deny, cancel, an empty value or any dialog
   failure, nothing runs.

Concurrent requests show at most one window at a time: a per-user file lock
serializes them, and a second window waits until the first one closes. The
lock is held only while the window is open, never while the command runs.

The dialog program is chosen by availability (table below) or by the
`NOD_ASKPASS_PROGRAM` environment variable. A request can never choose it.

For `sudo`, the core creates a private `0700` temp directory with a unix
socket that serves the password **once**, an askpass script
(`nod askpass <socket>`) and a `sudo` shim, then runs the command under
`sudo -A`. The password never appears in argv or in the command's environment.
Limits and details: [core/README.md](../core/README.md#sudo).

## Redaction

Every secret value is replaced by `[REDACTED:NAME]` (the sudo password by
`[REDACTED:sudo]`) in the output and in `error`, including multi-line values
line by line (lines of 4+ characters). For values of 8 bytes or more, the
encodings a secret takes by accident are redacted too:

- base64, standard and URL-safe, at any byte alignment, with or without
  padding; a match replaces the whole surrounding base64 run (e.g. the
  `user:token` payload of `Authorization: Basic …`);
- URL escaping, query and path forms, upper and lower hex;
- JSON string escaping as common encoders write it (with or without HTML
  escaping, with or without `\/`, `\uXXXX` for non-ASCII).

Redaction runs before the output is cut to its limit, and when the capture
already lost its head, a partial secret left at the start is removed. Hex,
hashes, reversed text and other deliberate transforms are not redacted: they
belong to a malicious agent, which is outside the threat model (accidental
leakage only). Adapters redact once more on their side.

## One adapter per OS (`core/osadapter`)

The core never branches on the OS. `Detect` picks a platform once; its adapter
supplies the shell, the process-tree kill, the elevation and the default dialog.

| Platform | Shell | Kill | `sudo: true` | Default dialog |
|----------|-------|------|--------------|----------------|
| Linux | `/bin/sh -c` | process group | `sudo -A` + nod askpass | pinentry → kdialog/zenity → systemd-ask-password |
| macOS | `/bin/sh -c` | process group | as Linux | osascript |
| Windows | `pwsh`, else `powershell.exe` | `taskkill /T /F` | Windows 11 `sudo`, else `gsudo`; UAC confirms | PowerShell credential dialog |
| WSL | `/bin/sh -c` | process group | as Linux | Windows dialog via interop, else Linux chain |

How to add a platform: [core/README.md](../core/README.md#adding-an-os-adapter).

## Threat model

Version 2 defends against **accidental leakage**. It does not defend against a
malicious agent or prompt injection. Known gap: an unelevated `taskkill` on
Windows may not stop an elevated command.
