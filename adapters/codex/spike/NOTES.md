# Codex adapter spike notes (T1, S5)

Evidence date: 2026-12-10. Installed binary: `/home/linuxbrew/.linuxbrew/bin/codex`,
`codex --version` → `codex-cli 0.175.0`; `codex doctor` header → `Codex Doctor v0.175.0`.

Primary evidence = Codex source at tag `rust-v0.175.0` (github.com/openai/codex, shallow clone in a fresh
`/tmp` dir; all `path:line` citations below are at that tag). Secondary evidence = protocol/runtime checks
against the real installed 0.175.0 with a throwaway `CODEX_HOME` under `/tmp` and a throwaway MCP stdio
server (the user's `~/.codex` was never modified; one `codex exec` attempt used the real `CODEX_HOME`
auth via `-c` overrides only and failed on a broken login — see "Model-backed runs" below).

Commands run (all observed):

- `codex --version` → `codex-cli 0.175.0`
- `codex --help`, `codex mcp --help`, `codex mcp add --help`, `codex exec --help`, `codex plugin --help`,
  `codex features --help`, `codex debug --help` → subcommand inventory (exit 0)
- `git clone --depth 1 --branch rust-v0.175.0 https://github.com/openai/codex.git <tmp>` → ok (exit 0)
- `CODEX_HOME=<throwaway> codex mcp list` (throwaway `config.toml` registering `[mcp_servers.nod_spike]`
  with `command`/`args`/`startup_timeout_sec`/`tool_timeout_sec`/`default_tools_approval_mode = "prompt"`
  and `[mcp_servers.nod_spike.tools.nod_spike_run] approval_mode = "prompt"`, `output_token_limit`) →
  `nod_spike  node  /tmp/.../mcp-server.mjs  -  -  enabled  Unsupported` (exit 0): the config loads and the
  server is registered.
- Same config with `default_tools_approval_mode = "bogus"` → `Error: failed to load configuration ...
  unknown variant 'bogus', expected one of 'auto', 'prompt', 'writes', 'approve'` — proves the key exists
  and the four approval modes (matches `AppToolApproval` in `codex-rs/config/src/mcp_types.rs:28-35`).
- `codex features list` (throwaway home) → `tool_call_mcp_elicitation  stable  true`,
  `hooks  stable  true`, `auth_elicitation  stable  true`, `mcp_lazy_stdio_startup  stable  true`,
  `multi_environment_mcp  under development  false`.
- `codex doctor` (throwaway home) → runs, reports no credentials (expected: throwaway home), does NOT
  connect to the throwaway MCP server (no server log lines, no server process afterwards) — consistent
  with lazy stdio startup (`mcp_lazy_stdio_startup` stable/true).
- `codex exec --ephemeral --skip-git-repo-check --json -c 'mcp_servers.nod_spike.command="node"' -c
  'mcp_servers.nod_spike.args=[...]' -c 'mcp_servers.nod_spike.default_tools_approval_mode="prompt"' ...`
  (real `CODEX_HOME`, no config change) → **failed before any model call**:
  `{"type":"error","message":"Your access token could not be refreshed because your refresh token was
  already used. Please log out and sign in again."}` / `turn.failed`. The user's Codex login is broken
  (needs `codex login` again); the throwaway server was never started (lazy startup) and no quota was
  spent. A second model-backed run (live TUI PTY approval check) is therefore **blocked by the same
  auth failure** — the visual items below stay source-answered and move to T3.

Scratch dir created by this spike (to be removed by the parent; the worker does not delete):
`/tmp/nod-codex-spike.0YC5P8` (source clone `codex-src/`, throwaway `home/` CODEX_HOME, throwaway
`proj/`, `mcp-server.mjs`, run logs `exec-out.jsonl`/`exec-err.txt`). No processes left running
(verified with `pgrep -f mcp-server.mjs` → none).

---

## Model-backed runs

1 attempted, 0 quota spent. The only `codex exec` attempt failed at token refresh before the model was
called (auth error above; the user must run `codex login`). The planned live-TUI PTY approval check was
not attempted: same blocker. Everything below is source evidence at `rust-v0.175.0` plus the
protocol-level config checks above; the visual/runtime confirmations are listed under "Remaining for T3".

---

## (a) Extension mechanisms in 0.175 and which can register a custom `nod_run` tool

**Finding.** The mechanisms present in 0.175.0:

1. **MCP servers** — `[mcp_servers.<name>]` tables in `config.toml` (stdio via `command`/`args`/`env`,
   or streamable HTTP via `url`), managed by `codex mcp add|list|get|remove|login|logout` (`codex mcp
   add <NAME> (--url <URL> | -- <COMMAND>...)`, `--env KEY=VALUE` only for stdio). Config layers include
   the user `~/.codex/config.toml` (+ profiles `$CODEX_HOME/<profile>.config.toml`), **the project's
   `.codex` directory** (`ConfigLayerSource::Project { dot_codex_folder }`, file `config.toml` inside
   it), system/MDM/enterprise layers and session `-c` overrides. Verified live: `codex mcp list` in the
   throwaway home.
2. **Plugins** — `codex plugin add|list|remove|marketplace` (marketplace-based distribution; a plugin can
   declare MCP servers: `parse_plugin_mcp_declarations`/`parse_plugin_mcp_config`,
   `codex-rs/codex-mcp/src/plugin_config.rs:47-80`). Requires marketplace infrastructure; overkill for a
   local adapter.
3. **Hooks** — `features.hooks` (stable, default true in this install), Claude-style hook engine with
   events `session_start`, `user_prompt_submit`, `pre_tool_use`, `permission_request`, `post_tool_use`,
   `stop`, `interrupt`, `compact`, `session_end` (`codex-rs/hooks/src/events/`). The `permission_request`
   hook runs **before** guardian/user approval UI and can return a concrete allow/deny verdict (any deny
   wins; no verdict → normal flow continues) (`codex-rs/hooks/src/events/permission_request.rs:1-16`).
   Hooks are external processes needing persisted hook trust (`codex exec
   --dangerously-bypass-hook-trust` exists for automation). They **cannot register tools** — they only
   observe/decide.
4. **Skills / AGENTS.md / docs** — instructions and context, not tools (`docs/skills.md`,
   `docs/slash_commands.md`).

**Consequence for S1.** An **MCP stdio server** registered in config is the only mechanism that exposes a
custom `nod_run` tool to the model as a first-class tool. Hooks are an optional extra gate (deny), not a
replacement. Plugins are rejected (marketplace dependency). Registration candidates for the README: the
user's `~/.codex/config.toml` `[mcp_servers.nod]` table, the project `.codex/config.toml` (project layer),
or `codex mcp add nod -- node /abs/path/to/adapter.js` — all write config, so installation is a documented
manual step (T3), not something the adapter does silently.

**Evidence.** `codex-rs/config/src/config_layer_source.rs:9-29` (layer enum incl. `Project {
dot_codex_folder }`); `codex-rs/config/src/diagnostics.rs:287-293` (project layer file =
`<dot_codex>/config.toml`); `codex mcp add --help` (observed); `codex-rs/config/src/config_toml.rs:309-310`
(`pub mcp_servers: HashMap<String, McpServerConfig>`); `codex-rs/hooks/src/events/permission_request.rs:1-16`;
`codex-rs/codex-mcp/src/plugin_config.rs:47-80`; `codex features list` output above; runtime `codex mcp
list` output above.

## (b) Approval: per-call prompting, exact command visibility, no remembering

**Finding.**

- **Approval is per MCP tool call, controlled per server/tool.** Each server has
  `default_tools_approval_mode` and each tool `tools.<name>.approval_mode` of type `AppToolApproval`
  (`auto` | `prompt` | `writes` | `approve`, default `auto`) (`codex-rs/config/src/mcp_types.rs:28-35,87,289`;
  resolved per tool in `codex-rs/codex-mcp/src/server.rs:564-570` and
  `codex-rs/core/src/mcp_tool_call.rs:2232-2246` `mcp_tool_approval_policy`).
- In **`auto`** mode, approval depends on tool annotations: `readOnlyHint: true` → **no approval at
  all**; otherwise approval required unless `destructiveHint == false` AND `openWorldHint == false`
  (`requires_mcp_tool_approval`, `codex-rs/core/src/mcp_tool_call.rs:2991-3004`). Do NOT set
  `readOnlyHint: true` on `nod_run` — it would skip approval entirely.
- In **`prompt`** mode, **every call prompts**, unconditionally (`requires_mcp_tool_approval_for_mode`
  `Prompt => true`, `mcp_tool_call.rs:3006-3018`).
- **No remembering in `prompt` mode, structurally.** The session/always approval keys are only created in
  `auto` mode: `session_mcp_tool_approval_key` returns `None` when `approval_mode != Auto`
  (`mcp_tool_call.rs:2149-2157`), so the prompt carries **no persist meta**, and the TUI therefore offers
  **only "Allow" and "Cancel"** for tool approvals — "Allow for this session" and "Always allow" rows
  appear only when the corresponding persist mode is in the meta
  (`codex-rs/tui/src/bottom_pane/mcp_server_elicitation.rs:249-280`). Belt-and-braces: even if a
  session/always decision arrived, `normalize_approval_decision_for_mode` downgrades
  `ApprovedForSession`/`ApprovedMcpPolicyAmendment` to plain `Approved` in `prompt`/`writes` mode
  (`mcp_tool_call.rs:2757-2772`), so nothing is stored and nothing is written to config. (In `auto` mode,
  "Always allow" **persists a config amendment** via `persist_non_app_mcp_tool_approval`,
  `mcp_tool_call.rs:2884+` — another reason to pin `prompt`.)
- **Prompt content.** With `tool_call_mcp_elicitation` (stable, default true) the approval goes through an
  `ElicitationRequest` event whose meta carries `tool_name`, `tool_title`, `tool_description`, the
  **full tool arguments** (`codex/mcp/toolParams`) and a display list
  (`codex-rs/core/src/mcp_tool_call.rs:2498-2629`, especially `:2612-2627`). The TUI renders the message
  plus **up to 3 tool params (`APPROVAL_TOOL_PARAM_DISPLAY_LIMIT = 3`), each string value
  whitespace-collapsed and truncated to 60 graphemes (`APPROVAL_TOOL_PARAM_VALUE_TRUNCATE_GRAPHEMES =
  60`)** (`mcp_server_elicitation.rs:81-82,465-507`). The fallback question text (non-elicitation path)
  is only `Allow the <server> MCP server to run tool "<tool>"?` — no params at all
  (`mcp_tool_call.rs:2454-2471`). Consequential-tool templates that render named params exist **only for
  known connectors** (require `connector_id`, `mcp_tool_approval_templates.rs:95-104`) — not usable for a
  custom server.
- **This contradicts S2's "shows the exact command" premise in full**: a command longer than 60
  graphemes is cut in the approval prompt, and a multi-line command is flattened onto one line (same
  class of limitation as OpenCode L4.1/L11, but Codex shows *some* params instead of none). The complete
  arguments ARE stored in the session transcript item (`McpToolCallItem.arguments`,
  `codex-rs/protocol/src/items.rs:488-496`) and visible in the transcript view, just not in full inside
  the prompt. **User decision needed** (options in the feature doc L2): accept the 60-grapheme truncation,
  or have the adapter additionally expose the full command through another channel. No hook or template
  changes the TUI rendering for custom servers.
- Decision mapping: Accept → run; Cancel → `ElicitationAction::Cancel` → `ReviewDecision::Abort`
  (nothing runs); interrupt/no reply → `None` → `Abort`; missing-reply and Cancel both carry a
  cancellation reason (`mcp_tool_call.rs:2062-2075,2677-2694`). `approval_policy = never` → immediate
  denied "MCP tool call requires approval, but approval policy is never" (`mcp_tool_call.rs:2179-2188`).
  There is also a PermissionRequest **hook** path before the user prompt (`mcp_tool_call.rs:1913-1916`
  comment; `hooks/src/events/permission_request.rs`) — optional extra deny gate, not required.

**Consequence for S2.** Register `nod_run` with `default_tools_approval_mode = "prompt"` (or per-tool
`approval_mode = "prompt"`) and annotations `{readOnlyHint: false, destructiveHint: true,
openWorldHint: true}` (or omit annotations — `auto` would also prompt, but `prompt` removes the
session/always rows entirely). Every call asks; only Allow runs; Cancel/interrupt/anything else spawns
nothing; nothing is remembered. The exact-command requirement needs a user decision because of the 60
grapheme cap.

## (c) Non-interactive `codex exec` — fail closed

**Finding.** `codex exec` runs non-interactively and **immediately rejects approval requests it receives**
— stated verbatim in its own warning: "WARNING: This thread is configured to ask a human for approval.
`codex exec` runs non-interactively and immediately rejects approval requests it receives."
(`codex-rs/exec/src/approval_warning.rs:12-20`). At protocol level the elicitation reply never arrives →
`None` → `ReviewDecision::Abort` → the tool call fails, nothing runs (`mcp_tool_call.rs:2062-2075,2677-2686`).
`--dangerously-bypass-approvals-and-sandbox` sets `approval_policy = never`
(`codex-rs/exec/src/lib.rs:654`), and MCP approval under `never` is **immediately denied** with
"MCP tool call requires approval, but approval policy is never" (`mcp_tool_call.rs:2179-2188`) — so even
the bypass flag fails closed for MCP tools (the sandbox is what gets bypassed, not the approval).
**Caveat:** `--approve-for-me` routes approval requests through automatic review (`codex exec --help`:
"Route approval requests through the workspace-write sandbox using automatic review") — a reviewer, not a
human, would decide; that mode must be treated as out of scope for nod (documented), since a non-human
approver violates S2. There is no `--full-auto` flag in 0.175 (the old flag is gone; sandbox selection is
`-s read-only|workspace-write|danger-full-access`).

**Consequence for S2.** Default `codex exec` fails closed (reject → nothing spawned). Document that
`--approve-for-me` and `--dangerously-bypass-approvals-and-sandbox` are out of scope; the adapter itself
adds no bypass. (Live confirmation moved to T3 because of the auth failure.)

## (d) MCP elicitation rendering in the TUI; masked fields

**Finding.** Codex 0.175 renders MCP elicitation requests in the TUI as a form overlay
(`codex-rs/tui/src/bottom_pane/mcp_server_elicitation.rs`, ~3000 lines): the `message` text plus schema
driven fields — string (text input), boolean (True/False select), enum/single-select (option rows),
number (`parse_field`, `:509-560+`). The tool-approval flow uses a **message-only** schema (empty object
properties, `mcp_tool_call.rs:2489-2496`) rendered as the Allow/Cancel option list of (b).
**Masked fields:** the TUI has masking capability (`render_with_mask(area, buf, Some('*'))`,
`mcp_server_elicitation.rs:1389-1390`) and the field input carries a `secret: bool` (`:130`), **but no
production code path sets `secret: true`** — the string-schema parser hardcodes `secret: false`
(`:524`); `secret: true` appears only in a unit test (`:926-929`). So an MCP server cannot obtain a masked
input from Codex 0.175. This matches the expectation: **secret values stay with the core's native dialog**
(S3 unchanged); the adapter must never put values in elicitation content.

**Evidence as cited.** Note the elicitation path also means Codex sends the approval request as an
`ElicitationRequest` **event to the client** (TUI/app-server), not to the MCP server itself
(`codex-rs/core/src/session/mcp.rs:789-857` — `EventMsg::ElicitationRequest` + await oneshot;
`resolve_elicitation` at `:861-889` only falls through to the server runtime when no pending client entry
exists). The throwaway server therefore never sees the approval request; it only sees `tools/call` after
approval.

## (e) Cancellation and timeouts

**Finding.**

- **Cancel notification:** when an in-flight MCP request's future is dropped (user interrupt/stop, turn
  abort), `rmcp-client` sends `notifications/cancelled` with `{"requestId": <id>, "reason": "MCP request
  cancelled by caller"}` to the server (`CancelOnDrop` + `notify_cancelled`,
  `codex-rs/rmcp-client/src/request_cancellation.rs:90-135`; observed shape also in
  `user_verification_dispatch_tests.rs:84`). The approval wait itself is cancelled too: a missing elicitation
  reply is classified as `Interrupted` (`mcp_tool_call.rs:2067-2070`), and a user Cancel carries
  `CANCELLATION_REASON_KEY = User` (`mcp_server_elicitation.rs:1252-1259`).
- **Timeouts:** per-server `tool_timeout_sec` (config, `mcp_types.rs:285,438`) is the effective cap for
  `tools/call` (`effective_timeout = min(server, requested)`, `codex-rs/codex-mcp/src/binding.rs:470-475`);
  on expiry the call fails with `request_timeout_error("tools/call", timeout)` (`binding.rs:489-497`) and
  the dropped request future triggers the same `notifications/cancelled`. Elicitations pause command
  timeouts (`codex-rs/core/src/elicitation.rs:6-12,27-33`), so a pending approval does not eat the timeout
  budget.
- **Server lifetime:** the stdio server child is owned by Codex (`codex-rs/rmcp-client/src/local_stdio_transport.rs:1-3`
  "child lifetime for locally spawned MCP servers"; killed on shutdown, `:309`). When Codex exits, the
  adapter child dies with it — but the adapter must still kill its own `nod exec` grandchild on
  `notifications/cancelled`/SIGTERM, because the cancel notification can arrive while Codex lives (S4).

**Consequence for S4.** The adapter listens for `notifications/cancelled` (and process signals) and
terminates the `nod exec` child (the core kills the whole process tree); a pending approval that is
interrupted must never run later. Set a sane `tool_timeout_sec` on `[mcp_servers.nod]` so a hung command
cannot pin the session.

## (f) Sandbox and MCP server processes

**Finding.** The Codex sandbox (Seatbelt/bwrap/Windows restricted token) wraps **model-generated shell
commands**, not MCP servers: neither `codex-mcp` nor `rmcp-client` depends on the `sandboxing` crate
(`codex-rs/codex-mcp/Cargo.toml`, `codex-rs/rmcp-client/Cargo.toml` — no match), and stdio servers are
spawned directly by the CLI as ordinary child processes (`local_stdio_transport.rs`, via
`codex_utils_pty::Child`). `docs/sandbox.md` points to the security docs for "Codex sandboxing and
approvals" of commands; `codex sandbox` is a separate subcommand for running commands sandboxed. Hooks
"can run outside the sandbox after you trust them" (`codex-rs/tui/src/startup_hooks_review.rs:257`) —
consistent: external helpers are not sandboxed.

**Consequence.** The `nod` adapter (and therefore the `nod` core it spawns) runs **unsandboxed, with the
user's full permissions**: it can run `sudo`, open a native desktop dialog and reach `DISPLAY`/`WAYLAND`
exactly like the Pi/OpenCode/Claude-Code adapters' cores do. The sandbox does not interfere with S3.

## (g) What the model and the session transcript store

**Finding.**

- **Transcript:** each MCP call is a `TurnItem::McpToolCall` item storing `server`, `tool`, the **full
  `arguments`**, `status`, and on completion the `result: Option<CallToolResult>` (event-truncated) or
  `error` (`codex-rs/protocol/src/items.rs:488-528`; items built in
  `codex-rs/core/src/mcp_tool_call.rs:1206-1288`; persisted thread history renders them back,
  `codex-rs/tui/src/thread_transcript/tools.rs:204-260`). Sessions live under `~/.codex/sessions`
  (rollout/paginated thread history).
- **Model:** the tool result the model sees is the `CallToolResult` the tool returned, after
  `sanitize_mcp_tool_result_for_model` (drops image/audio blocks the model cannot take —
  `mcp_tool_call.rs:1151-1188`); event/stream copies are truncated to `DEFAULT_OUTPUT_BYTES_CAP` = 1 MiB
  (`mcp_tool_call.rs:143,1190-1204`; `codex-rs/utils/pty/src/lib.rs:25`).
- Since the adapter returns **only the core's redacted output** (plus exit code/ok flag in text), everything
  stored or replayed is redacted — secret values never exist anywhere in Codex (S3 holds by construction:
  the adapter sends only names/flags to the core, and the core's dialog is the only place values live).

**Consequence for S6/S1.** Result contract: one text content block with the redacted output, exit code and
ok flag (same shape as the Pi/OpenCode tools); `isError` for failures; no secret values in arguments,
result or meta. Tests assert pass-through and that no value-bearing field is ever constructed.

---

## Resolved vs remaining

- Resolved from source (+ config-level runtime checks): (a), (b) mechanism, (c), (d), (e), (f), (g).
- **Spec contradiction carried to the feature doc:** S2's "the prompt shows the exact command" is only
  true up to 60 graphemes per param, ≤3 params, whitespace-flattened (L2 of the feature doc records the
  options and the recommendation; user decides).
- Remaining for T3 (manual, interactive — blocked for the spike by the broken Codex login: "refresh token
  was already used"): (1) live TUI approval prompt appearance for `nod_run` (message + truncated params,
  Allow/Cancel rows); (2) `codex exec` fail-closed end-to-end (tool call rejected, server never receives
  `tools/call`); (3) cancel mid-approval → `notifications/cancelled` observed by the adapter and nothing
  runs; (4) cancel mid-command → `nod exec` child killed; (5) long/multi-line command behaviour in the
  transcript view; (6) sudo + secret flow through the native dialog; (7) confirm `codex login` works again
  before T3.
