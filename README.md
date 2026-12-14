# nod

**nod lets an AI coding agent run `sudo` commands and use secrets without ever seeing your password or your secrets.**

Coding agents (Claude Code, OpenCode, Codex, Pi, Antigravity) sometimes need
root to install a package, or an API token to call a service. Giving the agent
your password or your token is risky. nod is the middle step: the agent asks,
a native window shows you the exact command, you type the secret there and
press **Run** or **Deny**. The agent gets back only the command's output, with
every secret replaced by `[REDACTED]`.

## How it works

```mermaid
sequenceDiagram
    participant A as Agent
    participant N as nod
    participant Y as You
    A->>N: run this command as root / with secret API_TOKEN
    N->>Y: window: exact command, Run or Deny, masked field
    Y->>N: Run + the secret value
    N->>N: runs the command
    N->>A: exit code + output (secrets shown as [REDACTED])
```

The agent only ever sends the command and the secret *names*. The values go
from your keyboard to nod, never through the agent.

## Install

One step. Linux, macOS and WSL:

```sh
curl -fsSL https://raw.githubusercontent.com/blak0p/nod/main/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/blak0p/nod/main/install.ps1 | iex
```

> **No release is published yet.** These lines start working with the first
> `core-v*` release. Until then, build from source: see
> [docs/development.md](docs/development.md).

The installer downloads the right binary from GitHub Releases, checks its
SHA-256 checksum and puts `nod` in `~/.local/bin` (Windows:
`%LOCALAPPDATA%\nod\bin`, added to your user PATH). Open a new terminal if
`nod` is not found.

## Connect your agents

```sh
nod setup
```

nod looks for the agents installed on your machine and opens a picker. The
ones it finds are preselected.

| Key | Action |
|-----|--------|
| `↑`/`k`, `↓`/`j` | move |
| `space` | toggle an agent |
| `a` | select all |
| `enter` | install |
| `q` | quit |

Then it configures each chosen agent with that agent's own plugin mechanism
and shows a spinner and a result line per agent. Running it again is safe:
what is already set up is left alone.

In scripts: `nod setup --agents codex,claude-code`, `nod setup --all-detected`,
and `--dry-run` to preview. Start a new agent session afterwards so it loads nod.

| Agent | Needs on `PATH` | Tools the agent gets |
|-------|-----------------|----------------------|
| Claude Code | `claude` | `nod_sudo`, `nod_secrets` |
| OpenCode | `opencode` | `nod_sudo`, `nod_secrets` |
| Codex | `codex` (and Node 20+) | `sudo`, `secrets` |
| Pi | `pi` | `nod_sudo`, `nod_secrets` |
| Gentle Shell | `gentle-shell` (uses the Pi package) | `nod_sudo`, `nod_secrets` |
| Antigravity | `agy`, `npm` (and Node 20+) | `sudo`, `secrets` |

How each one is wired: [docs/adapters.md](docs/adapters.md).

## Try it

Ask your agent, in plain words:

- *"Use nod to run `apt update` as root."* A window shows the command with a root warning. Press **Run** and enter your sudo password.
- *"Use nod to call my API with the secret `API_TOKEN`."* The agent writes the command with `$API_TOKEN`. nod asks you for the value and fills it in.

Everything that needs neither root nor a secret keeps using the agent's normal
shell tool. nod refuses those on purpose.

## Supported platforms

| Platform | Secret / password window |
|----------|--------------------------|
| Linux | pinentry, kdialog or zenity, else a terminal prompt (`systemd-ask-password`) |
| macOS | system dialog (`osascript`) |
| Windows | PowerShell credential dialog; `sudo` runs through Windows 11 `sudo` or `gsudo` and UAC confirms |
| WSL | the Windows dialog, else the Linux ones |

The native windows on macOS, Windows and WSL have not been tried on real
machines yet. If something fails, please open an issue with your OS version
and the error. Details: [docs/architecture.md](docs/architecture.md).

## Update

```sh
nod update            # download, verify and replace the binary, then re-pin the adapters
nod update --check    # only say whether a newer release exists
```

nod also prints a one-line notice on stderr after `nod setup` and on the usage
screen when a newer version exists. It never updates on its own, checks at most
once a day and stays silent on errors. Turn it off with
`NOD_NO_UPDATE_NOTIFIER=1`.

## Uninstall

nod has no uninstall command. Remove it by hand:

1. Remove the plugin with each agent's own plugin command, or delete what
   `nod setup` wrote: for Codex the `[mcp_servers.nod]` table in
   `~/.codex/config.toml`; for Antigravity the folder
   `~/.gemini/config/plugins/nod/`.
2. Delete the binary (`~/.local/bin/nod`, or `%LOCALAPPDATA%\nod\bin\nod.exe`)
   and the update-check cache (the `nod` folder in your user cache directory).

## FAQ

**Is it safe?** nod protects against *accidental* leakage: secrets staying out
of the chat, the logs and the transcript. It does not defend against a
malicious agent or a prompt injection that tricks you into pressing Run. Always
read the command in the window before you approve.

**Does the agent see my password or secrets?** No. The window is opened by
nod, not by the agent, and the output is redacted before it goes back. The
exception is Pi in its terminal mode, where Pi's own masked modal collects the
value for nod; Pi never stores it and redacts it again.

**What if I have no desktop (SSH, server)?** On Linux nod falls back to
`systemd-ask-password` in the terminal. If no prompt program exists, the
command is not run and the error says which to install. You can also point
`NOD_ASKPASS_PROGRAM` at your own program.

**`nod: command not found`.** Open a new terminal, or add `~/.local/bin` to your `PATH`.

**`nod setup` skipped an agent.** Its command (`claude`, `codex`…) was not
found on `PATH`, or `npm` is missing for Antigravity.

## Learn more

- [docs/](docs/README.md): architecture, development, adapters, releasing.
- [CONTRIBUTING.md](CONTRIBUTING.md): how to help.
- [LICENSE](LICENSE): MIT.
