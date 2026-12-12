# nod adapter for Antigravity (agy CLI)

A native Antigravity plugin that gives `agy` one tool, `nod_run`: run a shell
command with environment variables injected or through `sudo`. The plugin
bundles two things: the existing nod MCP server of the Codex adapter
(`adapters/codex/src/server.js`, not a copy) and a `PreToolUse` hook that makes
Antigravity ask before **every** nod call. The values you are asked for are
entered by you in the native masked dialog the nod core opens, so they never
reach Antigravity, the model, the adapter or the transcript.

Arguments: `command`, `secrets` (names only), `sudo`, `timeout_seconds`.

## Install

Requirements: `agy`, Node 20+ and the `nod` core binary **on the `PATH` of the
agy process** (or `NOD_BIN` set in its environment).

```sh
adapters/antigravity/install.sh
agy plugin list                       # nod (enabled) — 1 MCP server, 1 hook
agy plugin validate --strict ~/.gemini/config/plugins/nod
```

The script copies the plugin into `~/.gemini/config/plugins/nod/` and writes
`mcp_config.json` there with the absolute path of this checkout's
`adapters/codex/src/server.js` filled in. Plugin-relative paths in
`mcp_config.json` are undocumented, so the committed
`adapters/antigravity/nod/mcp_config.json` is a template
(`__NOD_CODEX_SERVER__`). Re-run the script after pulling to update the copy.

If you registered nod globally before (`agy mcp add nod …`), remove that entry:
`agy mcp remove nod`.

## Approval

- The hook (`nod/hooks/pretooluse.js`) runs only for calls that can be nod
  (matcher `call_mcp_tool|mcp_nod_.*|.*nod_run.*`) and answers
  `{"decision":"force_ask", …}` for every nod call (tool name `mcp_nod_*`,
  containing `nod_run`, or a `call_mcp_tool` whose arguments mention `nod` in
  any shape). `force_ask` always prompts and **ignores a cached "Always
  allow"**.
- The hook never answers `{}`: agy reads a missing decision as "allow". A
  matched call that is clearly not nod (another server through
  `call_mcp_tool`) gets `{"decision":"ask", …}`, the prompt an MCP tool gets
  by default.
- Only Allow runs the command; denying runs nothing.
- **Observed (T4):** in the one real agy run, agy listed the tool as
  `nod_nod/nod_run` and ran it **without** a harness prompt; nod's own native
  window still asked. Whether the hook fires inside agy is unverified (the
  prompt policy is being revisited, see `odd/tasks/antigravity-adapter.md` L20).
- Empty, unparseable or unknown hook input fails closed with `force_ask`, and
  the hook answers on its own after 3 s if its input never closes (agy's hook
  timeout fails open). The script always exits 0 with valid JSON.
- **Caveat — fail open:** a user-level hook that fails (non-zero exit, timeout,
  invalid JSON, missing `node`) lets the tool run unprompted. Keep `node` on
  the agy `PATH`.
- **Caveat — Turbo preset:** the Turbo permission preset allows MCP tools
  without asking; whether `force_ask` overrides it is unverified. Do not use
  Turbo or `--dangerously-skip-permissions` with nod; non-interactive `agy -p`
  is not supported.

## Approval window

When a request carries `secrets` or `sudo`, the nod core opens its OS-native
approval window — Antigravity's own dialog may not show the whole command —
showing the exact full command, the cwd, the secret names, `sudo` yes/no with a
"runs as root" warning, then the masked fields and Run/Deny. Cancel, Deny or
any failure runs nothing, and a command over the fixed limit (800 bytes / 20
lines) is refused before any dialog. Per-backend shape and limits:
[core/README.md](../../core/README.md#the-approval-dialog).

## Working directory

The request carries no `cwd`, so the command runs in the MCP server's working
directory, as set by Antigravity — not necessarily the project being edited.
`cd` inside the command if that matters.

## Limits and unverified

agy was unauthenticated while this was built, so no model call was possible.
Unverified until the manual e2e run (T4 in `odd/tasks/antigravity-adapter.md`):
the effective tool name of the plugin tool (the hook matches several shapes),
that the hook fires and prompts inside agy, `force_ask` under Turbo, and that
the agy-spawned server sees `DISPLAY`/`WAYLAND_DISPLAY`/`XDG_RUNTIME_DIR`/
`DBUS_SESSION_BUS_ADDRESS` (they are present in this shell; add them to the
installed `mcp_config.json` `env` if the dialog does not open).

## Tests

```sh
cd adapters/antigravity && npm test
```

`node --test`, no dependencies: the hook is run as a child process through its
stdin/stdout contract, plus checks of the plugin files.
