# Architecture

nod has one **core** (a Go binary, `nod`) and one thin **adapter** per agent.
The core does everything that matters for safety; adapters only translate an
agent's tool call into a core request.

```mermaid
flowchart LR
    Agent -->|tool call: command + secret names| Adapter
    Adapter -->|JSON request on stdin| Core["nod exec"]
    Core -->|approval + masked fields| Window["native window"]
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
| Redact | `core/redact` | Replaces secret values with `[REDACTED]` |
| Setup | `core/setup` | `nod setup`: detect agents, picker, install each adapter |
| Update | `core/update` | `nod update` and the new-version notice |
| Adapters | `adapters/<agent>/` | One package per agent, see [adapters.md](adapters.md) |

## The exec protocol

An adapter starts `nod exec`, writes one JSON request on stdin and reads one
JSON response on stdout. The protocol version is `1` (`nod version` prints
`{"nod":…,"protocol":1}`); adapters refuse to run unless the core reports
protocol 1.

The request carries the `command`, an optional `cwd` and `timeout_seconds`,
and either the values (`secrets`, `sudo_password`) or only the **names** to be
collected (`collect_secrets`, `collect_sudo_password`). A request with none of
these is refused: nod is only for commands that need sudo or a secret. The
response has `ok`, `exit_code`, the redacted `output` (at most 64 KiB, tail
kept) and an `error` for anything that is not a plain non-zero exit.

Full field table: [core/README.md](../core/README.md#protocol-v1).

## Prompt and askpass flow

Adapters whose agent cannot mask input send names only. The core then:

1. shows **one approval window** with the exact command, the cwd, the secret
   names and `sudo: yes/no` (with a root warning);
2. shows one masked field per value, the sudo password last;
3. on **Run**, runs the command. On Deny, cancel, an empty value or any dialog
   failure, nothing runs.

The dialog program is chosen by availability (table below) or by the
`NOD_ASKPASS_PROGRAM` environment variable. A request can never choose it.

For `sudo`, the core creates a private `0700` temp directory with a unix
socket that serves the password **once**, an askpass script
(`nod askpass <socket>`) and a `sudo` shim, then runs the command under
`sudo -A`. The password never appears in argv or in the command's environment.
Limits and details: [core/README.md](../core/README.md#sudo).

## Redaction

Every secret value and the sudo password is replaced by `[REDACTED]` in the
output and in `error`, including multi-line values line by line (lines of 4+
characters). Matching is by exact bytes, so a command that transforms a secret
(base64, hash) can still print a derived form. That is outside the threat model
(accidental leakage only). Adapters redact once more on their side.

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

Version 1 defends against **accidental leakage**. It does not defend against a
malicious agent or prompt injection. Known gap: an unelevated `taskkill` on
Windows may not stop an elevated command.
