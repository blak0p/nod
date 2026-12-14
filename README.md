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
                     nod exec ──runs──▶ the OS shell, "<command>"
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
| `adapters/opencode/` | OpenCode 2.x plugin (`nod_run` tool, approval through OpenCode's permission prompt on every call — "always" saves nothing; secrets and the sudo password collected by the core in a native dialog) |
| `adapters/codex/` | Codex CLI MCP server (`nod_run` tool, approval through Codex's own tool prompt on every call in `prompt` mode, Allow/Cancel only, nothing remembered; values and the sudo password collected by the core in a native dialog) |
| `adapters/antigravity/` | Antigravity (`agy`) plugin: the Codex MCP server (`nod_run` tool) plus a `PreToolUse` hook that forces Antigravity to ask on every call; values and the sudo password collected by the core in a native dialog |
| `odd/tasks/` | Feature specifications and task tracking |

## Supported platforms

Linux, macOS, Windows and WSL. The core detects the platform once and hands
every OS-specific step to that platform's adapter.

| Platform | Shell | Process-tree kill | `sudo: true` | Default secret dialog |
|----------|-------|-------------------|--------------|-----------------------|
| Linux | `/bin/sh -c` | process group | `sudo -A` with nod's askpass | pinentry → kdialog/zenity → systemd-ask-password |
| macOS | `/bin/sh -c` | process group | `sudo -A` with nod's askpass | osascript |
| Windows | `pwsh` if on `PATH`, else `powershell.exe` (`-NoProfile -NonInteractive -Command`) | `taskkill /T /F` | Windows 11 `sudo`, else `gsudo`, else a clear error and the command is not run; UAC confirms, nod collects no password | `powershell.exe` credential dialog |
| WSL | `/bin/sh -c` | process group | `sudo -A` with nod's askpass | the Windows dialog via `powershell.exe` interop, falling back to the Linux chain |

`NOD_ASKPASS_PROGRAM` overrides the dialog on every platform. Details:
[core/README.md](core/README.md).

### Known limitations

- On Windows an unelevated `taskkill` may not stop an elevated command. nod
  reports it in the error ("could not stop the … it may still be running").

### Testing status

CI runs the test suite on Linux (Ubuntu, Fedora, Arch), Windows and
WSL. macOS is covered by the darwin cross-build (`GOOS=darwin go build ./...`)
until a macOS runner is available. The native dialogs, UAC elevation and killing
elevated commands on Windows, WSL and macOS have **not** been tested on real
machines yet. If something fails for you, please open an issue with your OS
version and the error.

## Install

> **Releases are not published yet.** The one-line installers below become
> live with the first `core-v*` release (task T7); until then, build from
> source as shown in [Build and install the core](#build-and-install-the-core).

One line, Linux/macOS (WSL works too):

```sh
curl -fsSL https://raw.githubusercontent.com/blak0p/nod/main/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/blak0p/nod/main/install.ps1 | iex
```

The installer downloads the core binary for your OS/arch from the latest
`core-v*` GitHub Release, verifies it against `checksums.txt` (fails on any
mismatch), installs it to `~/.local/bin/nod` (Windows:
`%LOCALAPPDATA%\nod\bin`, added to your user PATH) and tells you the next
step:

```sh
nod setup
```

`nod setup` detects which agents are installed (Claude Code, OpenCode, Codex,
Pi, Gentle Shell, Antigravity), opens a picker to choose which ones to
configure (detected ones are preselected; `↑/k` `↓/j` move, `space` toggles,
`a` all, `enter` installs, `q` quits) and installs the nod adapter for each with that agent's own
mechanism. Re-running it is safe: anything already configured is left as is.
For scripts: `nod setup --agents codex,claude-code` or
`nod setup --all-detected`; add `--dry-run` to see what would change.

| Agent | What `nod setup` does |
|-------|-----------------------|
| Claude Code | `claude plugin marketplace add blak0p/nod#core-v<version>` (the marketplace `nod` in this repo's `.claude-plugin/`, pinned to the release tag), then `claude plugin install nod@nod` |
| OpenCode | `opencode plugin add nod-opencode@<version>` |
| Codex | `codex mcp add nod -- npx -y nod-codex@<version>`, then adds the required settings to `[mcp_servers.nod]` in `~/.codex/config.toml` |
| Pi | `pi install npm:@blak0p/nod-pi@<version>` |
| Gentle Shell | `gentle-shell -- install npm:@blak0p/nod-pi@<version>` (the same Pi package, in Gentle Shell's own home) |
| Antigravity | `npm pack nod-antigravity@<version>`, then writes the plugin (MCP server `npx -y nod-codex@<version>`) to `~/.gemini/config/plugins/nod/`; needs `npm` on `PATH` |

Every npm install is pinned to `<version>`, the version of the `nod` binary
running setup (core and adapters are released together), never to `latest`.

Neither Claude Code nor Antigravity needs a nod checkout: both install from
what a release publishes, pinned to `<version>`. For development, set
`NOD_REPO=/path/to/nod` and setup installs those two from the checkout instead
(Claude Code through the local marketplace `nod-local`, Antigravity with the
checkout's Codex server). Releases are not published yet, so every install here
fails until the first `core-v` tag.

Pin a version with `--version X.Y.Z` (or `NOD_INSTALL_VERSION`). For offline
or mirrored installs, set `NOD_INSTALL_BASE_URL` (release downloads) and
`NOD_INSTALL_API_URL` (release list); `NOD_INSTALL_DIR` overrides the install
directory.

### Updating

```sh
nod update            # download, verify (sha256) and replace the binary, then run `nod setup --upgrade`
nod update --check    # only report whether a newer release exists
nod update --version X.Y.Z
```

`nod update` resolves the latest `core-v*` release exactly like `install.sh`,
fails closed on a checksum mismatch (the installed binary is left untouched),
and then re-pins the adapters that `nod setup` installed. `NOD_UPDATE_API_URL`
and `NOD_UPDATE_BASE_URL` override the GitHub endpoints.

After `nod setup` and on the usage screen, nod prints a one-line notice on
stderr when a newer release exists (it never updates on its own). It checks at
most once every 24 hours (cached in your user cache directory under `nod`),
times out after 2 seconds and stays silent on errors. `nod exec`, `nod version`
and `nod askpass` never print it. Opt out with `NOD_NO_UPDATE_NOTIFIER=1`.

## Build and install the core

```sh
cd core
go test ./...
go build -o ~/.local/bin/nod ./cmd/nod
nod version
```

Adapters look for `nod` on `PATH`, or at the path in `NOD_BIN`.

CI (`.github/workflows/ci.yml`) runs five `core (<platform>)` jobs — ubuntu,
windows, fedora, arch and wsl — on every PR and every push to main.

See [core/README.md](core/README.md) for the protocol,
[adapters/pi/README.md](adapters/pi/README.md) for the Pi adapter,
[adapters/claude-code/README.md](adapters/claude-code/README.md) for the
Claude Code adapter and
[adapters/opencode/README.md](adapters/opencode/README.md) for the OpenCode
adapter, [adapters/codex/README.md](adapters/codex/README.md) for the Codex
adapter and [adapters/antigravity/README.md](adapters/antigravity/README.md) for
the Antigravity plugin.

## Releasing

Releases are made by hand: push a tag `core-vX.Y.Z` (plain semver; anything
else is rejected). `.github/workflows/release.yml` then runs, all at the same
`X.Y.Z`:

1. `version guard`: validates the tag and hands the version to the other jobs.
2. `core binaries`: builds `nod` for six targets and creates the GitHub Release
   as a **draft** (not visible to `install.sh` or `nod update` yet).
3. `publish adapters (npm)`: after the binaries exist, sets each adapter's
   `version` to `X.Y.Z`, removes `private: true` (only in the CI checkout; the
   repo keeps it so nothing publishes by accident) and runs
   `npm publish --provenance` for `@blak0p/nod-pi`, `nod-opencode`,
   `nod-codex`, `nod-claude-code` and `nod-antigravity`.
4. `publish the GitHub Release`: once every adapter is on npm, makes the draft
   release public and latest. A core is never served before the adapters its
   `nod setup` pins to exist.

npm uses [trusted publishing](https://docs.npmjs.com/trusted-publishers) (GitHub
Actions OIDC): there is no `NPM_TOKEN` secret. One-time step for the maintainer,
for **each of the five packages** on npmjs.com (package > Settings > Trusted
Publisher > GitHub Actions): organization/user `blak0p`, repository `nod`,
workflow filename `release.yml`, environment `npm`. The packages already exist
(reserved at `0.0.0-reserved.0`), so this can be done before the first tag.

Also once, on GitHub (repo > Settings > Environments > New environment `npm`):
add yourself as a required reviewer and limit deployments to tags matching
`core-v*`. Every npm publish then waits for your approval in the run.

If a package is not configured, its `npm publish` fails with a 404/401 and the
job stops; fix the setting and re-run the failed job. The re-run skips the
adapters already published at `X.Y.Z` (a version can only be published once)
and continues with the rest.

## License

MIT, see [LICENSE](LICENSE).
