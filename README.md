# nod

**nod lets an AI coding agent run `sudo` commands and use secrets without ever seeing your password or your secrets.**

Coding agents (Claude Code, OpenCode, Codex, Pi, Antigravity) sometimes need
root to install a package, or an API token to call a service. Giving the agent
your password or your token is risky. nod is the middle step: the agent asks,
a native window shows you the exact command, you type the secret there and
press **Ejecutar** (run) or **Denegar** (deny). The agent gets back only the command's output, with
every secret replaced by a marker such as `[REDACTED:GITHUB_TOKEN]`.

## How it works

```mermaid
sequenceDiagram
    participant A as Agent
    participant N as nod
    participant Y as You
    A->>N: run this command as root / with secret API_TOKEN
    N->>Y: window: exact command, Ejecutar or Denegar, masked field
    Y->>N: Ejecutar + the secret value
    N->>N: runs the command
    N->>A: exit code + output (secrets shown as [REDACTED:NAME])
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

- *"Use nod to run `apt update` as root."* A window shows the command with a root warning. Press **Ejecutar** and enter your sudo password.
- *"Use nod to call my API with the secret `API_TOKEN`."* The agent writes the command with `$API_TOKEN`. nod asks you for the value and fills it in.

Everything that needs neither root nor a secret keeps using the agent's normal
shell tool. nod refuses those on purpose.

## Supported platforms

nod draws its own approval window with the system webview. It is the only
approval: if it cannot open, nod refuses and runs nothing.

| Platform | Needs |
|----------|-------|
| Linux | a graphical session and `webkit2gtk-4.1` |
| macOS | the system WebKit |
| Windows | the Microsoft Edge WebView2 Runtime (built into Windows 11); `sudo` does not work on Windows yet, secrets do |
| WSL | a graphical session (WSLg) and `webkit2gtk-4.1` |

Tested on Linux and on a clean Windows 11. macOS and WSL are implemented but
untested. If something fails, please open an issue with your OS version and the error.
Details: [docs/architecture.md](docs/architecture.md).

## Limits

- The threat model is an accidental leak by an honest agent, not a malicious
  agent or a prompt injection that tricks you into approving.
- Files the command writes are not covered: the agent can read them later.
- Chaining a network call with a secret is out of scope. So is redaction of hex
  or reversed text. Base64, URL-encoded and JSON-escaped forms are redacted.
- Any process of the same user can run `nod exec`. The window is the gate.
- The paths the window depends on (temp dir, cache dir, config dir, taken from
  `TMPDIR`, `XDG_*`, `HOME`, `AppData`) come from the agent's environment. They
  are not a defence against a hostile agent.
- You can still approve without reading. The window makes it harder (full
  command, a cooldown, a scroll gate, new parts marked), not impossible.
- `sudo` does not work on Windows yet.
- Tested on Linux and on a clean Windows 11. macOS and WSL are implemented but
  untested.

Platform notes: [docs/security.md](docs/security.md).

## Update

```sh
nod update            # replace the binary, then re-pin the adapters already installed
nod update --check    # only say whether a newer release exists
```

After replacing the binary, `nod update` runs `nod setup --upgrade`, which
re-pins nod to the new version in each agent where it is already set up,
through that agent's own command. If the binary is already the latest, it
still runs `nod setup --upgrade` (no download), so adapters pinned to an
older version are re-pinned to the core's version. It never adds nod to a
new agent. `--check` only reports and never re-pins. Details:
[core/README.md](core/README.md#nod-update).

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
malicious agent or a prompt injection that tricks you into pressing Ejecutar.
Always read the command in the window before you approve. See [Limits](#limits).

**Does the agent see my password or secrets?** No. The window is opened by
nod, not by the agent, and the output is redacted before it goes back. This
holds for every agent, Pi included: no adapter ever sees a value.

**What if I have no desktop (SSH, server)?** nod needs a graphical session.
Without one, or without the webview runtime, the command is not run and the
error (`window_unavailable`) says what is missing. There is no terminal
fallback.

**`nod: command not found`.** Open a new terminal, or add `~/.local/bin` to your `PATH`.

**`nod setup` skipped an agent.** Its command (`claude`, `codex`…) was not
found on `PATH`, or `npm` is missing for Antigravity.

## Learn more

- [docs/](docs/README.md): architecture, development, adapters, releasing.
- [CONTRIBUTING.md](CONTRIBUTING.md): how to help.
- [LICENSE](LICENSE): MIT.
