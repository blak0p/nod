# broker-v1 — Secrets broker for agents (core + Pi adapter first)

Go core binary `nod` runs commands with sudo or secrets injected after the user's approval; the agent only sees redacted output.
This slice delivers the core and the Pi adapter (covers Gentle Shell). Claude Code and OpenCode come later.

## Specs

- S1 Core: "Núcleo que ejecuta el comando con el secreto inyectado y devuelve al agente solo la salida, limpia de secretos, y un ok"
- S2 "El secreto se pide siempre, no se guarda"
- S3 "La ventana de aprobación muestra el comando exacto y completo"
- S4 "La aprobación vive en la UI de cada agente, para no salir del chat" (Pi first: "dale primero con pi que asi lo probamos y tal aqui nativament4")
- S5 "El núcleo es un binario aparte, y cada adaptador comprueba que está instalado y da un error claro si no"
- S6 "Protocolo núcleo-adaptador pequeño y versionado"
- S7 Acceptance: "Un sudo pedido por el agente pasa por una ventana con el comando completo, sin salir del chat"
- S8 Acceptance: "El valor no aparece ni en la salida ni en el transcript ni en los logs de sesión"
- S9 Acceptance: "Un error que imprime el secreto se redacta antes de llegar al agente"
- S10 Acceptance: "Si denegas, el agente recibe un rechazo explícito"
- S11 Acceptance: "Sin el núcleo instalado, el adaptador falla con mensaje claro"
- S12 Threat model (user decision): "Fuga accidental" — approval lives in the agent UI, local stdio channel, no channel auth.
- S13 Core language: Go (agent decision, user had no preference).
- S14 Approval UI (user, after first real test): "mira funciona perfectamente pero la ui ahi no me gusta [...] me gustaria tipo en el centro algo tipo esto [command palette overlay] mas menos pero que coja la estetica de el pi que el chaval tenga configurado". Asking the secret every time stays (S2).

Design decisions derived from verification (see Log L3):
- Secrets are injected as environment variables; the agent references them as `$NAME`, so the value never appears in the command text or argv.
- sudo password reaches sudo through an askpass helper served once over a private unix socket; never in argv or the command's env. No `sudo -k`: without a tty the sudo ticket is tied to the command's parent shell, which dies with the run (see L5).
- Pi has no masked `ctx.ui.input`; masked entry is a custom `ctx.ui.custom()` component.
- Without an interactive TUI (subagents, print/json mode) the Pi tool always refuses.

## Tasks

- T1 [S5,S6] scaffold monorepo (core/, adapters/pi) — inline — commit: bb24a27
- T2 [S1,S6,S9] core: protocol v1, `nod version`, `nod exec` with env secrets and redaction — inline — commit: b314a2d (674 lines, over the ~400 slice; boundary recorded here)
- T3 [S1,S7] core: sudo via askpass socket served once — inline — commit: fb5427d
- T4 [S2,S3,S4,S5,S8,S10,S11,S12] Pi adapter: core detection, tool, approval, masked input, wiring — subagent (user asked: "podes usar sub agentes que quiero probar el modelo local que le puse") — commit: a7d46a3
- T5 [S7,S8] manual end-to-end test in Pi (user) + session file grep — user — done: sudo whoami → root via modal; secret TEST_TOKEN injected (len 6) and redacted in stdout and stderr; session file holds no sudo_password or secret values
- T7 [S3,S8,S9] fix review findings R1-001, R1-002, R3 chunked input, R3 test — subagent (local model) — commit: 40d2073
- T6 [S2,S3,S10,S14] centered themed approval modal — subagent (local model) — commit: 727e90e (abort-while-running message changed by parent to a distinct "Cancelled: ...")
- T8 [S3,S14] Pi modal follow-ups: overlay height scrolling and kitty-protocol keys (R3-overlay-height-clipping) — subagent — commit: 3e1f541 (621 lines incl. tests, over the ~400 slice; boundary recorded here)
- T9 [S3,S14] Pi modal: show each command line on its own row — subagent — commit: 57487c0 ("feat(pi): show each command line on its own row in the approval modal"), follow-up fix bb8b08d ("fix(pi): never allow approval while the command is hidden")
- T10 [S3,S14] dedupe approval-blocked height formula (review finding R3-blocked-formula-duplicated) — subagent — commit: ec9b230
- T11 [S3,S14] fail-closed approval before a bounded render + verifier probe tests — subagent — commit: 0728c77
- T12 [S3,S10] Escape does nothing in Pi modals (user report) — subagent investigation — no code change: not reproducible on 0728c77; stale extension in the user's Pi session, fixed by /reload
- T13 [S3,S14] treat non-finite render height as unknown (verifier advisory on T11) — subagent — done — commit: 455c523

### T6 detail (centered approval modal, `adapters/pi/`)

Replace the `ctx.ui.confirm` + bottom masked prompts with ONE centered overlay per call:
- Open with `ctx.ui.custom<Result>(factory, { overlay: true, overlayOptions: { anchor: "center", width: "60%", minWidth: 50, maxHeight: "80%" } })` (verified: OverlayAnchor includes "center"; width/maxHeight accept number or "N%"; minWidth is a number).
- Look like Pi's own command palette: a rounded box (╭╮╰╯│─) drawn in `theme.fg("accent", …)`, title in the top border (`nod · approve command`), hint top-right `esc`. Colors ONLY through the injected `theme` so the user's configured Pi theme applies: use `theme.fg("accent" | "muted" | "warning", text)` and `theme.bold(text)`; no hard-coded ANSI colors.
- Content: section `Command` with the exact full command wrapped (never truncated: S3) with `wrapTextWithAnsi(text, width)` from `@earendil-works/pi-tui`; then muted lines `cwd`, `secrets`, `sudo`; when sudo is true a warning line `runs as root`.
- Fields: one masked field per secret name, then one for the sudo password (reuse MaskedInput state). The focused field shows `› NAME  •••••` plus a cursor; Tab / Shift+Tab or Up/Down move between fields; Enter on the last field submits only when every field is non-empty (otherwise moves focus to the first empty one).
- Without fields (no secrets, no sudo): two buttons `[ Run ]  [ Deny ]`, Left/Right/Tab move, Enter chooses.
- Esc anywhere = deny: the tool throws exactly `Denied by the user: the command was not run.` (S10).
- Footer in muted: `tab next • enter run • esc deny`.
- Every line is padded/truncated to the box width with `visibleWidth` / `truncateToWidth` from `@earendil-works/pi-tui` (no line wider than `width`).
- Put rendering + key handling in a pure module `src/approval-modal.ts` that takes a minimal theme interface `{ fg(color, text), bold(text) }` and a width function, so it is tested with `node --test` using a fake theme (no Pi imports in the pure module; inject `wrap`, `visibleWidth` and `truncate` helpers or implement simple local ones for tests). `src/index.ts` only wires it to `ctx.ui.custom` and `decodeKittyPrintable`.
- Also: pass the tool's `signal` so an aborted tool call stops waiting (call `done` with deny on abort) and kill the `nod exec` child on abort if `runExec` can take a signal.

### T4 detail (Pi adapter, `adapters/pi/`)

Core contract: see `core/README.md` (protocol v1). Find the core as `$NOD_BIN` if set, else `nod` on PATH. Detection runs `nod version` and checks `protocol === 1`.

Pi extension API facts (verified, Pi 1.6.0; the worker cannot read Pi's install, so these are authoritative):
- Entry: `export default function (pi: ExtensionAPI) { ... }`, types from `@earendil-works/pi-coding-agent` (import type only), schemas with `import { Type } from "typebox"`. Loaded with jiti, TypeScript without build. Package manifest: `package.json` with `"pi": { "extensions": ["./src/index.ts"] }`. Do not list `@earendil-works/*` or `typebox` in dependencies (host-provided).
- `pi.registerTool({ name, label, description, promptSnippet?, promptGuidelines?: string[], parameters, async execute(toolCallId, params, signal, onUpdate, ctx) { return { content: [{ type: "text", text }], details: {} } } })`. Throwing from execute, or returning `isError: true`, reports an error to the model. Tool args, `content` AND `details` are persisted in the session file: none may hold a secret value.
- `promptGuidelines` bullets are appended flat to the system prompt; each must name the tool.
- `ctx.hasUI` false in print/json mode (subagents); `ctx.mode` is `"tui" | "rpc" | "json" | "print"`; `ctx.cwd` is the working directory.
- `await ctx.ui.confirm(title: string, message: string): Promise<boolean>`.
- `ctx.ui.input` has NO masking: do not use it for secrets.
- Masked entry: `await ctx.ui.custom<string | undefined>((tui, theme, keybindings, done) => ({ render(width: number): string[], handleInput(data: string): void, invalidate(): void }))`. `done(value)` closes it. `keybindings.matches(data, "tui.select.confirm")` / `"tui.select.cancel"` detect Enter/Escape. From `@earendil-works/pi-tui`: `matchesKey(data, "backspace" | "enter" | "escape")`, `decodeKittyPrintable(data): string | undefined`, `truncateToWidth(text, width)`. Pasted text may arrive as `\x1b[200~...\x1b[201~` (bracketed paste). `theme.fg("accent" | "muted" | "warning", text)` styles text. Call `tui.requestRender()` after state changes if available (guard with optional chaining).

Behavior:
1. Tool name `nod_run`, params: `command` (string, required), `secrets` (array of env-var names, optional), `sudo` (boolean, optional), `timeout_seconds` (number, optional). Guidelines tell the model: reference secrets as `$NAME` in the command and list the names in `secrets`; set `sudo: true` when the command uses sudo; never ask the user to paste a secret in chat; use nod_run instead of bash for anything needing sudo or a secret.
2. No UI (`!ctx.hasUI` or `ctx.mode !== "tui"`): refuse without running, error text `nod_run needs the interactive Pi UI to ask for approval; it never runs from subagents or print mode.`
3. Core missing or wrong protocol (S11): error `nod core not found: install it with \`cd core && go build -o ~/.local/bin/nod ./cmd/nod\` or set NOD_BIN.` (or a protocol-mismatch message naming both versions).
4. Approval (S3, S10): `ctx.ui.confirm` with the exact full command, cwd, secret names and whether sudo is used. Denied, or a masked prompt cancelled: return an error result `Denied by the user: the command was not run.`
5. Masked prompt per secret name and one for sudo (S2): shows the name and `•` per character; Enter submits (empty value is not accepted), Escape cancels, Backspace deletes. Values live only in memory for the call.
6. Spawn the core (`execFile`/`spawn` of `nod exec`), write the request JSON to stdin, parse the response. Before returning, redact the secret values again in the adapter (defense in depth). Result text: first line `ok (exit 0)` or `failed (exit N)` / `error: <error>`, then the output; `truncated` noted.
7. Pure logic (request building, response formatting, redaction, masked-input state machine, core detection parsing) lives in modules with no Pi imports, tested with `node --test` (Node 26 runs .ts directly).

### T7 detail (review findings on PR #2, `adapters/pi/`)

From the native review of PR #2 (lineage review-17e4e57cbb2c92c3), fix:
- R1-001: before rendering, escape C0/C1 control characters (U+0000-U+001F except none, U+007F, U+0080-U+009F) in the command and in every secret name shown in the modal, e.g. as `\x1b` style visible text (`\xNN`), so the approved text cannot differ from what runs. The value sent to the core stays unchanged. Tabs and newlines in the command are shown escaped too (`\t`, `\n`) so multi-line commands remain visible. Test: a command containing `\x1b[8m`, `\r` and `\n` renders with no raw control byte in any line and shows the escaped forms.
- R1-002: every error the tool throws or returns after the secrets are known (including the non-JSON core output error from runExec) passes through the same redaction as successful output. Test with a fake core that prints a secret to stderr and invalid JSON to stdout: the error message contains `[REDACTED]`, never the value.
- R3 chunked input: the modal must handle a multi-character chunk key by key: printable text goes to the focused field; an Enter, Tab or Esc inside the chunk acts as the modal key at that position (Enter submits or moves focus, Esc denies). Bracketed paste (`\x1b[200~...\x1b[201~`) is still one paste; newlines inside a bracketed paste are dropped, not treated as Enter. A MaskedInput used by the modal must never end in a finished state that ignores later input. Tests: `"token\r"` as one chunk fills the field and submits; `"abc\x1b"` denies; after `"ab\t"` focus moved and the first field still edits on refocus.
- R3 test-passes-for-wrong-reason: fix the test at approval-modal.test.ts ("after resolving, further input and deny() are ignored") so the modal is resolved by Enter before the later input and deny(), and assert the first result is the approval.
- Not in scope (follow-up): overlay height scrolling and kitty-protocol key matching (R3-overlay-height-clipping).

### T8 detail (Pi modal follow-ups, `adapters/pi/`)

Follow-ups from the review of PR #2 that were out of T7 scope (R3-overlay-height-clipping), approved by the user (L7):
- Height / scrolling (S3: the full command must always be reachable, never truncated): the overlay opens with maxHeight "80%" but the component never bounded its height, so a long command was cut off past 80% of the terminal height. `ApprovalModal.render(width, maxRows?)` (maxRows optional = unlimited, existing callers/tests unchanged): the box never returns more lines than maxRows. When content does not fit, the top border+title, the focused field/buttons area and the footer always stay visible, and the Command section becomes a scrollable viewport with a muted scroll indicator (`↑ 3 more` / `↓ 12 more`). PageUp/PageDown scroll the command viewport by a page; Up/Down keep moving between fields when there are fields (existing behavior) and scroll the command when there are no fields (buttons mode). `pgup/pgdn scroll` is added to the footer only when scrolling is possible. Minimal maxRows degrades sanely (a tiny maxRows still shows at least title, one command line, the focused field or buttons, footer; never throws). `src/index.ts` passes the real limit: 80% of `tui.terminal.rows` (optional chaining, fallback unlimited), matching the overlay maxHeight "80%".
- Kitty keyboard protocol: in `src/index.ts` translate raw input with Pi's helpers from `@earendil-works/pi-tui` (`parseKey(data)`, `matchesKey(data, keyId)`, `isKeyRelease(data)`, `decodeKittyPrintable(data)`); key ids include "up" "down" "left" "right" "tab" "shift+tab" "enter" "escape" "backspace" "pageUp" "pageDown". Key-release events are ignored. Recognized named keys map to the modal's key actions so Enter/Esc/Tab/Shift+Tab/arrows/PageUp/PageDown/Backspace work whether the terminal sends legacy sequences or kitty CSI-u sequences. The pure modules stay free of Pi imports: a new pure `src/keys.ts` normalizes kitty sequences to the legacy tokens the modal already handles and is tested with fake kitty sequences (`\x1b[13u` enter, `\x1b[27u` escape, `\x1b[9u` tab, `\x1b[9;2u` shift+tab, `\x1b[127u` backspace, and the release event `\x1b[13;1:3u`, which must be ignored). T7's chunked-input and bracketed-paste behavior must remain (existing tests stay green).
- Review fix R1-001 (lineage review-2607cbea528e4a81): fields collapse to the focused one with a counter when they don't fit; the command keeps ≥2 viewport rows; a too-small box shows a message and cannot approve.

### T9 detail (Pi modal: one command line per row, `adapters/pi/`)

After T8 each newline rendered as the literal `\n` and the command stayed one glued block; user decision (L8): "Cada línea en su renglón" — the `\n` becomes a real line break with a visible `↵` mark; `\r`, `\t` and the other control characters stay escaped.
- In the Command section, each `\n` of the command starts a new display row; the row that ends a line (the one before the break) shows a muted `↵` at its end, so a trailing newline and an empty line stay visible. Each logical line is still wrapped to the width (wrapped continuation rows keep the existing two-space indent).
- All other control characters keep the T7 escaping (`\r`, `\t`, `\xNN`, C1, DEL). In particular `\r` must never be emitted raw (it would let text overwrite earlier text); a `\r\n` sequence shows as `\r` + `↵` + break. No raw control byte appears in any rendered row (T7 test kept/extended).
- Secret names stay fully escaped as before (no line breaks in them).
- Scrolling (T8) works over the new rows: the indicator counts and PageUp/PageDown operate on display rows; the full command remains reachable.
- The value sent to the core is unchanged.

## Log

- L1 (user, original request): "# Broker de secretos para agentes, v1 … Un núcleo (Go o Rust) que ejecuta comandos con sudo o secretos tras tu aprobación, sin que el agente vea nunca el valor, más un adaptador nativo por agente. … quiero hacer algo asi pero no se como mas menos oseas la idea es eso y eso si vamos hacerlo a partirlo mucho porfa"
- L2 (user decisions): threat model "Fuga accidental (Recomendado)"; language "la verdad no se en que lenguaje hacerlo" → Go; partition "Verificaciones primero".
- L3 (verification): Pi `ctx.ui.input` has no mask option (dist/core/extensions/types.d.ts:89); `ctx.ui.custom()` allows a custom component; tool results persist to the session file; Gentle Shell tool_call handlers do not block third-party tools in the primary session. Claude Code 2.1.318 has the mods API. OpenCode 2.4.4 has no masked input (secret must be collected outside OpenCode).
- L4 (user): "dale primero con pi que asi lo probamos y tal aqui nativament4"
- L6 (evidence): T4 built by gentle-ai-worker on llama.cpp/qwen4-35b-a3b after fixing llama-server.service (running a deleted b13026 binary). 26/26 adapter tests pass; core-not-found message corrected to `cd core && go build -o ~/.local/bin/nod ./cmd/nod` (old command failed from repo root, go.mod lives in core/). src/index.ts glue reviewed by parent, untested until T5.
- L5 (decision): sudo password served once so a wrong password costs one attempt (pam_faillock); `sudo -k` dropped because ticket is ppid-scoped without a tty.
- L7 (user): "dale" — approved T8 (modal follow-ups: overlay scroll, kitty keys).
- L8 (user): T8 manual test passed in Pi (modal bounded, ↓ N more indicator, PageDown reached the last line). Decision: "Cada línea en su renglón" — \n becomes a real line break with a visible ↵ mark; \r, \t and other control characters stay escaped.
- L9 (evidence): T9 implemented in 57487c0 ("feat(pi): show each command line on its own row in the approval modal"); follow-up fix bb8b08d ("fix(pi): never allow approval while the command is hidden") prevents approving while the command is hidden — security-relevant guard (Risk: item 2); native review pending.
- L10 (evidence): T10 resolves review finding R3-blocked-formula-duplicated — `approvalBlocked` was a second hand-copy of render()'s `needCollapsed` height budget. Both now derive from one shared helper `minHeightShowingCommand(nFields)` in `adapters/pi/src/approval-modal.ts` (pure refactor, behavior identical). New boundary tests pin "command shown ⇔ Enter approves" through the public interface at the exact threshold and ±1 for 0/1/2/3 fields; the tests were shown to catch a one-row desync in both directions (RED: "Enter must approve while the command is shown" at +1, "Enter must NOT approve while the command is hidden" at −1) before the refactor. Adapter suite 86/86 green; no typecheck script exists in adapters/pi/package.json.
- L11 (evidence + user decisions): T11 closes verifier advisory 1 on ec9b230 — `lastMaxRows` was `undefined` until a render, so `approvalBlocked` returned false then and `new ApprovalModal(...).handleInput("\r")` approved with no render; a render with unknown height re-opened the hole while the overlay `maxHeight:"80%"` still clips. Fail closed: approval requires the most recent render to have a known, bounded height that shows the command; the unknown-height box says why and that Esc cancels. User decisions: "Sí, que no apruebe (recomendado)" (Enter must not approve until a render with a known height; Esc keeps denying) and "Sí, agregarlos (recomendado)" (add the extra verifier probe tests: kitty/keypad Enter, Enter on Deny in the small box, resize).
- L12 (user report + evidence): user reported verbatim "t por cierto el esacape no va" — Escape does nothing in both the approval modal and the masked input ("No pasa nada"). A worker could not reproduce on 0728c77 through the real pi-tui path incl. a real pty: legacy \x1b and kitty \x1b[27u Escape variants all deny. Pi loads the extension from adapters/pi and only re-reads it on /reload; the pre-T8 (3e1f541) code did not handle kitty CSI-u Escape, so the user's session had the stale pre-T8 extension. After the user ran /reload, Escape denied the approval modal (user: "ahora si pues vaya"). No code change (T12).
- L13 (verifier advisory + user decision): verifier on T11 (0728c77) found `render(w, NaN)` leaves `lastMaxRows` as NaN in adapters/pi/src/approval-modal.ts, so `NaN < minHeightShowingCommand(...)` is false and Enter approves although the command is not properly shown; index.ts cannot produce NaN today (its `rows > 0` guard), but the guard must fail closed for any caller. User decision (verbatim): "Primero el arreglo del NaN, después merge". T13: any non-finite or non-positive maxRows (NaN, Infinity, -Infinity, 0, negatives) now counts as an unknown height — approval blocked, unknown-height hint lines shown; tests through the public interface cover NaN/±Infinity/0/negatives, all four Enter forms (\r, \n, \x1b[13u, \x1b[57414u]) across bounded/unknown/too-small renders, and re-enabling after a bounded render.
