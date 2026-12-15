# Adapters

An adapter is the small piece that lives inside an agent and talks to the core
(see [architecture.md](architecture.md)). `nod setup` installs it with the
agent's own mechanism. `<version>` below is the version of the `nod` binary
running setup: core and adapters are released together, and every npm install
is pinned to it, never to `latest`.

## How each agent is wired

| Agent (setup name) | Package / source | What `nod setup` runs | Tools |
|--------------------|------------------|-----------------------|-------|
| Claude Code (`claude-code`) | marketplace `nod` in `.claude-plugin/marketplace.json`, plugin in `adapters/claude-code/nod` | `claude plugin marketplace add blak0p/nod#core-v<version>`, then `claude plugin install nod@nod` | `nod_sudo`, `nod_secrets` |
| OpenCode (`opencode`) | `nod-opencode` | `opencode plugin add nod-opencode@<version>` | `nod_sudo`, `nod_secrets` |
| Codex (`codex`) | `nod-codex` (an MCP server) | `codex mcp add nod -- npx -y nod-codex@<version>`, then adds the settings Codex needs to `[mcp_servers.nod]` in `~/.codex/config.toml` | `sudo`, `secrets` |
| Pi (`pi`) | `@blak0p/nod-pi` | `pi install npm:@blak0p/nod-pi@<version>` | `nod_sudo`, `nod_secrets` |
| Gentle Shell (`gentle-shell`) | the same Pi package | `gentle-shell -- install npm:@blak0p/nod-pi@<version>` | `nod_sudo`, `nod_secrets` |
| Antigravity (`antigravity`) | `nod-antigravity` (plugin) + `nod-codex` (the MCP server) | `npm pack nod-antigravity@<version>`, then writes the plugin to `~/.gemini/config/plugins/nod/` with the server `npx -y nod-codex@<version>`; needs `npm` | `sudo`, `secrets` |

Useful `nod setup` flags: `--agents a,b`, `--all-detected`, `--dry-run`,
`--upgrade` (used by `nod update`: re-pins agents that already have nod).

Per-adapter details (arguments, modes, limits) are in each adapter's README:
[Pi](../adapters/pi/README.md), [Claude Code](../adapters/claude-code/README.md),
[OpenCode](../adapters/opencode/README.md), [Codex](../adapters/codex/README.md),
[Antigravity](../adapters/antigravity/README.md).

## Developing against a checkout

Set `NOD_REPO=/path/to/nod` and run `nod setup`: Claude Code installs through a
local marketplace (`nod-local`) and Antigravity uses the checkout's Codex
server. Each adapter README also describes installing it by hand.

## Add a new adapter

1. Create `adapters/<agent>/` with a `package.json` (name, license, repository,
   `files`, `"test"` script, and `private: true`: the release workflow drops
   it in CI only) and a README that links back here.
2. Make the adapter call `nod exec` (find it at `$NOD_BIN`, else `nod` on
   `PATH`), check the protocol version when you speak (`nod version` must
   report protocol 2; on a mismatch refuse and say what to update — the agent's
   own channel for the adapter), send secret names with `secrets` and `sudo`,
   the required one-line `reason`, your adapter identity (`name` and `version`)
   and an absolute `cwd`, and never log or store values. Redact the output
   again on your side. Reject unknown tool arguments.
3. Teach `nod setup` about it in `core/setup/setup.go`: add it to the `agents`
   list (setup name + the CLI that proves it is installed), a branch in
   `configure` and the usage text. Add its `--upgrade` handling in
   `core/setup/upgrade.go`. Write the tests first.
4. Add the directory to the publish loop in `.github/workflows/release.yml`.
5. Add its test command to [development.md](development.md) (and CI if you can).
6. Add a row to this table and to the README.
