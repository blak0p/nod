# nod

A secrets broker for coding agents. The agent asks to run a command that needs
`sudo` or a secret; you approve the exact command inside the agent's own UI and
type the secret into a masked field; the core runs it and hands the agent only
the redacted output and an exit status. The agent never sees the value.

Threat model (v1): **accidental leakage**. Approval lives in the agent UI and the
adapter talks to the core over a local pipe. It does not defend against a
malicious agent or prompt injection.

```
agent ──tool call──▶ adapter (approve + masked secret)
                        │ stdin: JSON request (protocol v1)
                        ▼
                     nod exec ──runs──▶ /bin/sh -c "<command>"
                        │ stdout: JSON response (redacted output)
                        ▼
agent ◀── ok / exit code / redacted output
```

## Layout

| Path | What |
|------|------|
| `core/` | Go core, binary `nod` |
| `adapters/pi/` | Pi extension (also covers Gentle Shell) |
| `adapters/claude-code/` | Claude Code mod (`nod_run` tool, approval in the chat with Deny first; secrets and the sudo password collected by the core in a native dialog) |
| `odd/tasks/` | Feature specifications and task tracking |

## Build and install the core

```sh
cd core
go test ./...
go build -o ~/.local/bin/nod ./cmd/nod
nod version
```

Adapters look for `nod` on `PATH`, or at the path in `NOD_BIN`.

See [core/README.md](core/README.md) for the protocol,
[adapters/pi/README.md](adapters/pi/README.md) for the Pi adapter and
[adapters/claude-code/README.md](adapters/claude-code/README.md) for the
Claude Code adapter.
