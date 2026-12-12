# antigravity-adapter — nod_run in Google Antigravity (agy CLI) as a native plugin

Antigravity draws no custom tool UI, so — like Codex, OpenCode and Claude Code — the nod core's OS-native
approval dialog is the interface; this adapter makes `nod_run` available in `agy` through Antigravity's own
plugin mechanism (bundled stdio MCP server + a PreToolUse hook), reusing the existing MCP server of the Codex
adapter (`adapters/codex/src/server.js`) instead of a second implementation.

## Specs

- S1 Native plugin: a plugin directory `adapters/antigravity/nod/` in Antigravity's documented plugin layout (`plugin.json`, `mcp_config.json`, `hooks.json` at the plugin root — `~/.gemini/antigravity-cli/builtin/skills/agy-customizations/docs/plugins.md`, https://antigravity.google/docs/plugins/) that registers the nod stdio MCP server (the Codex adapter's `server.js`, not a copy) so `nod_run` is available in `agy`.
- S2 Ask on every call: a `PreToolUse` hook returns `{"decision":"force_ask", ...}` for every nod tool call (eager `mcp_nod_*` and lazy `call_mcp_tool` with ServerName `nod`), so Antigravity prompts every time and ignores cached "Always allow" grants (hooks docs: `force_ask` "always prompts… ignoring cached permissions"); every other tool call gets a pass-through decision that changes nothing. The hook must be tiny and robust because user-level hook failures fail open (hooks docs); its behavior is tested through its public stdin/stdout contract.
- S3 Native dialog reachable: the nod core spawned through the plugin's MCP server must see the display environment (DISPLAY, WAYLAND_DISPLAY, XDG_RUNTIME_DIR, DBUS_SESSION_BUS_ADDRESS) so the OS-native approval dialog opens; verify on this machine (names only, never values) and pass them through `mcp_config.json` `env` only if they are missing.
- S4 Spike first, on this machine (agy 1.5.30, Arch/Hyprland): verify with evidence in the Log, before implementation — the effective tool name of a plugin MCP tool, that the hook fires and `force_ask` prompts, whether a plain stdio server inherits the display env, and whether the plugin and the existing global `agy mcp add nod` entry clash (the global entry is removed when the plugin replaces it).
- S5 Install: documented install (copy or symlink the plugin into `~/.gemini/config/plugins/nod/`, or the documented agy plugin install command if one exists), replacing the global `nod` MCP entry added on 2026-12-12 with `agy mcp add nod node …/adapters/codex/src/server.js`.
- S6 Docs: `adapters/antigravity/README.md` in the style of the Codex/OpenCode/Claude Code READMEs (install, how approval works, the approval window, limits), and the root/core docs that list adapters mention Antigravity.

## Tasks

- T1 [S4] spike: verify plugin tool name, hook firing, force_ask, env inheritance, global-entry clash — record evidence in the Log — pending
- T2 [S1-S3,S5] plugin: plugin.json, mcp_config.json, hooks.json, hook script + tests of the hook contract; install on this machine — pending (Risk item 2: the hook is the approval gate for nod_run in agy)
- T3 [S6] docs: adapters/antigravity/README.md and the adapter lists — pending
- T4 manual e2e (user) in agy: prompt on every call, native dialog with the full command, Deny runs nothing — user — pending

## Log

- L1 (user, verbatim, 2026-12-12): «tambien estaria bien tenerlo en antigravity»
- L2 (user, verbatim): «mira como se puede hacer de manera nativa»
- L3 (research, gentle-ai-explore, 2026-12-12): most native option = an agy plugin bundling the nod stdio MCP server plus a `PreToolUse` hook returning `force_ask` (closest to the Claude Code plugin with hooks). Evidence: plugin layout `plugins/<name>/` with `plugin.json`, `mcp_config.json`, `hooks.json` at the plugin root (`~/.gemini/antigravity-cli/builtin/skills/agy-customizations/docs/plugins.md`, https://antigravity.google/docs/plugins/; example `~/.gemini/config/plugins/gentle-ai-engram/`); hooks only `type: "command"`, JSON on stdin/stdout, events SessionStart/PreToolUse/PostToolUse/PreInvocation/PostInvocation/Stop (`.../docs/hooks.md`, https://antigravity.google/docs/hooks/); unconfigured MCP tools run in Ask mode, Deny > Ask > Allow, Turbo preset allows MCP without asking (https://antigravity.google/docs/permissions/); `ask` respects "Always Allow", `force_ask` ignores cached permissions; matcher `call_mcp_tool|mcp_.*`, `call_mcp_tool` carries ServerName/ToolName/Arguments; user-level hook failures fail open; no in-process tool API or custom UI in the CLI. Unverified: plugin tool naming, force_ask under Turbo, env inheritance (the language server spawns MCP processes).
- L4 (user, verbatim, after the native-approval-dialog merge, PR #30 / 597503b): «si todo bien si funciona bien aqui va bien en todos los lados usan el mismo nucleo de ahi la arquitectura dale con agy» — also confirms the real named-values dialog run of native-approval-dialog T5 (one window, both fields, values reached the command, lengths 4/4).
- L5 (user, verbatim): «primero actualizmelo por si acaso» — `agy update` → «You are already on the latest version.» (1.5.30).
