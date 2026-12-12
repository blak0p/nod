# split-nod-tools — two nod tools (sudo, secrets), approval only in nod's window

Today every harness exposes one tool `nod_run` with a `sudo` flag and a `secrets` list, and most harnesses ask
"Allow/Reject" before nod's own native window asks "Run/Deny" again. This feature splits nod into two tools —
one for a command run with sudo, one for a command run with named secrets — and removes the harness-side
prompt, because every call of either tool opens nod's native window with Run/Deny.

## Specs

- S1 Two tools, one server/plugin (L1, L3): every adapter exposes exactly two nod tools instead of `nod_run` — a sudo tool (arguments: the command, optional timeout) and a secrets tool (arguments: the command, the secret NAMES, optional timeout). MCP adapters (Codex, Antigravity) expose them as two tools of the one `nod` server (e.g. `sudo` and `secrets`, shown as `nod/sudo`, `nod/secrets`); plugin adapters (OpenCode, Claude Code, Pi) register them with the same `nod_` prefix (e.g. `nod_sudo`, `nod_secrets`). No combined sudo+secrets tool and no plain-command tool (L1 «nada mas»).
- S2 Every call opens nod's window: the sudo tool always requests the sudo password, the secrets tool always requests at least one named value, so every call goes through nod's native Run/Deny window (on Pi in UI mode, Pi's own masked modal, which is the L1 dialog of native-approval-dialog). The core refuses a request that neither collects nor carries a secret or a sudo password, with an error telling the agent nod is only for sudo or secrets and to use its normal shell tool; nothing runs (L2, L4).
- S3 The sudo tool runs the command as root (L5): the command is executed elevated even when its text does not start with `sudo`, so the window's "runs as root" is always true; a command that already starts with `sudo` still works. The dialog shows the command exactly as the agent sent it.
- S4 No harness-side prompt (L1, L3): remove the harness approval for nod tools in every adapter — OpenCode (`ctx.permission.assert` and the forced-ask `permission.evaluate` hook), Codex (`default_tools_approval_mode = "prompt"` in the documented config and in this machine's `~/.codex/config.toml`), Claude Code (its approval/hook for nod), Antigravity (the `force_ask` PreToolUse hook), Pi (any extra confirm before its own modal) — so the only question is nod's own window. Deny/cancel in nod's window still runs nothing.
- S5 Tests per adapter through each adapter's public seams (tool list/registration exposes exactly the two tools with their schemas; each tool builds the right core request; no harness prompt is requested), core tests for S2/S3 (refusal leaves nothing run; sudo tool elevates a command without `sudo`), and the existing gates (limit, Deny, fail-closed) still pass.
- S6 Docs: core/README.md and every adapter README describe the two tools, that nod's window is the only approval, and remove the per-harness prompt sections; install configs (Codex config snippet, agy plugin) updated; reinstall on this machine (Codex config, agy plugin, OpenCode plugin path unchanged, Claude Code plugin reads from the repo).

## Tasks

- T1 [S2,S3,S5] core: refuse requests without secret/sudo; elevate the sudo command — done: refusal in `cmd/nod execRequest` via `Request.HasSecretOrSudo`, `Elevate` wraps argv with the real `sudo -A`; `go test ./...` ok; commit b84d306 (Risk item 2 + 3: approval gate and the protocol contract; native review approved, lineage review-11318bd7e7cdfa09; independent gentle-ai-verify PASS S2,S3,S5; advisory: refusal precedes Validate so malformed plain requests lose their specific error)
- T2 [S1,S4,S5,S6] MCP server (Codex + Antigravity): two tools, no prompt mode, agy hook removed; READMEs — done: 6d2acf9 (codex, review-e50a4ff4ca87d7d7 approved), 34f872b (antigravity, review-6e82d5bccec05943 approved)
- T3 [S1,S4,S5,S6] OpenCode plugin: two tools, no permission prompt; README — done: 0914d1e, 26/26 tests, review-450fdbaf72e96466 approved
- T4 [S1,S4,S5,S6] Claude Code mod: two tools, no extra approval; README — done: 9684912, 58/58 `npm test`, review-ca0cc74937543e11 approved
- T5 [S1,S4,S5,S6] Pi extension: two tools; README — done: 158/158 `npm test`; commit 9e16c2b, review-5ca41b72778e6e95 approved (Pi's NO_UI_MESSAGE keeps the verbatim broker-v1 string on purpose)
- T6 [S6] core/README + reinstall on this machine + manual e2e (user) — partial: core/README updated; `~/.codex/config.toml` approve mode + agy plugin reinstalled without hooks; e2e run by the agent (user: one core, testing once suffices): plain command refused and nothing ran; `nod_sudo whoami` → root; `nod_secrets` delivered the value; note: timeout_seconds also counts the time the dialog is open (pre-existing)
- T7 [S3] follow-up from review R3: timeout/cancel must kill the elevated sudo-tool process tree — done: reproduced live (root `sleep 317` survived a cancel: it shares sudo's process group, nod cannot signal root, sudo does not relay a group signal); fix kills the group as root through the same `sudo -A` (askpass, no new dialog); unit test with fake sudo + live e2e `sleep 319` timeout left nothing behind
- T8 [S4,S5,S6] follow-ups from the per-commit reviews (all advisory) — pending:
  - antigravity: `install.sh` never removes a stale `hooks.json`/`hooks/` from an older install, so the force_ask prompt survives an upgrade; README claims it is replaced (this machine is clean). Fix: remove them in install.sh + an upgrade-path test.
  - codex, opencode, claude-code: tool parsers silently ignore undeclared args (`secrets` on the sudo tool runs without the secret; `sudo:true` on the secrets tool runs unelevated). Reject unknown keys + tests.
  - pi: README says unsafe-char/secret-name checks run before spawn in every mode, but the TUI path only runs them in RPC mode; pre-aborted RPC signal path lost its test; NO_UI_MESSAGE names the removed `nod_run`.
  - claude-code: no test proves each registered tool.call hook routes to its own handler.
  - codex: dead no-op spread in the invalid-input test; restore the readOnlyHint safety comment.
  - core (T1 verify): refusal precedes Validate, so malformed plain requests lose their specific error.

## Log

- L1 (user, verbatim, 2026-12-12): «quiero que simplemente partas en dos tools una para sudo y comando y otra para secretos nada mas y quitamos esto mira [Image #1: OpenCode "Permission required · Call tool nod_run · Tool: nod_run · Allow once / Reject"] porque si te das cuenta aqui lo volvemos a decir [Image #2: nod's native window "sudo password · Command: whoami · cwd: /home/alejandro/dev/dotfiles · secrets: none · sudo: yes · ⚠ runs as root · Contraseña · Deny / Run"] y asi es mas autonomo»
- L2 (user, verbatim, earlier in the same decision): «digo que lo de la tool que pregunta denyo run eso es una gilipollez ya que la propia ventana de nod ya tiene deny o run»; scope answer: «Todos (Recomendada)» (all harnesses).
- L3 (user, verbatim): «osea como un mcp que tiene sub tools pues aqui lo mismo o eso no se puede? o si no se» — yes: one MCP server with two tools; plugins register two prefixed tools.
- L4 (user decision, verbatim choice): «nod los rechaza (Recomendada)» — nod_run only accepts requests with secrets or sudo, so nod's window with Deny/Run always appears; a plain command goes through the agent's normal shell.
- L5 (parent decision, stated to the user, open to veto): Image #2 shows the agent sending `whoami` (no `sudo`) to the sudo path again while the window says "runs as root" (same defect as native-approval-dialog L24); with a dedicated sudo tool the command runs as root regardless, so the window is always true.
- L7 (user, verbatim): «1» — review the five adapter commits one by one after the whole-branch review hit lens_context_budget_exceeded; all five approved with advisory findings only (T8).
- L8 (user, verbatim): «no hace falta en cada agente ya qeu usan el mismo core con que lo prurebes tu sobra»
- L9 (user): first consent for the 15add38 review was skipped by mistake (thought it was the in-flight T8 worker change); user: «a entoces si» — review relaunched: approved review-61d236b513bbf6ba; advisory R3/R4 (silent fallback when the root kill fails) fixed: the kill reporter now returns the failed root kill so the runner says "it may still be running".
