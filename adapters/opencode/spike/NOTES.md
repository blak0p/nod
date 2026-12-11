# OpenCode adapter spike notes (T1, S5)

Evidence date: 2026-12-09. Installed binary: `/usr/bin/opencode`, `opencode --version` → `opencode v2.5.0`.

Primary evidence = OpenCode source at tag `v2.5.0` (github.com/anomalyco/opencode, shallow clone in a fresh
`/tmp` dir; all `path:line` citations below are at that tag). Secondary evidence = a throwaway plugin loaded by
the real installed v2.5.0 from a fresh `/tmp` project dir with its own `opencode.json` (the user's
`~/.config/opencode` was only read by OpenCode itself, never modified by this spike).

Commands run (all observed):

- `opencode --version` → `opencode v2.5.0`
- `git clone --depth 1 --branch v2.5.0 https://github.com/anomalyco/opencode.git <tmp>` → ok (exit 0)
- `opencode plugin list --print-logs --log-level info` (in the throwaway project dir) → listed the global
  plugins only on first run; on a later run also `nod-spike  local  /tmp/nod-spike-plugin.rxNAAa` (exit 0)
- `opencode debug config` → config sources include the global `~/.config/opencode/opencode.json` **and** the
  project `<dir>/opencode.json` (exit 0)
- `opencode api plugin.list -H "x-opencode-directory: <urlencoded project dir>"` → the throwaway plugin appears
  as `{"id":"nod-spike","source":{"type":"local","path":"/tmp/nod-spike-plugin.rxNAAa"},"features":{"server":true},"state":{"status":"active"}}` (exit 0)
- `opencode debug paths` → log dir `~/.local/share/opencode/log`; that log contains
  `msg="loading plugin" id=/tmp/nod-spike-plugin.rxNAAa entrypoint=file:///tmp/nod-spike-plugin.rxNAAa/index.js`
- throwaway plugin `setup(ctx)` wrote (observed in its own log file after the directory watcher hot-reloaded it):
  `appVersion: "2.5.0"`; ctx keys `agent,aisdk,app,command,credential,event,experimental,generate,integration,location,mcp,model,options,permission,plugin,provider,reference,rpc,session,shell,skill,storage,tool,vcs,websearch,worktree`; `ctx.tool` keys `reload,list,transform,hook`; `ctx.permission` keys `hook,list,get,reply,assert`; `ctx.tool.transform(editor => editor.add({name:"nod_run",...}))` ran without throwing.
- No model-backed `opencode run` was performed: none of (a)–(f) needs a model call, a run would spend provider
  quota, and the prompt-rendering items are answered from TUI source. Runtime confirmation of the permission
  flow remains for T3 (manual, user).

Scratch dirs created by this spike (to be removed by the parent; the worker does not delete):
`/tmp/nod-spike-src.hXDSwH` (source clone), `/tmp/nod-spike-proj.h5DfiA` (throwaway project),
`/tmp/nod-spike-plugin.rxNAAa` (throwaway plugin). The background OpenCode server holds a watcher on the
project/plugin paths until they are deleted; watch failures are logged and ignored
(`core/src/plugin/module.ts:85-92`).

---

## (a) Package/import name and local plugin loading

**Finding.** The package is `@opencode/plugin` (v2.5.0). The main entry re-exports everything as a namespace:
`import { Plugin } from "@opencode/plugin"` and then `Plugin.define({ id, setup })` — there is no default
export of the package, and `define` is the identity function (`return plugin`), so the module's `export
default` is just `{ id, setup(ctx) }`. The loader validates the module structurally: `default` must have
`id: string` and either `setup` or `effect` as a function.

A local plugin is loaded from the `plugins` key of `opencode.json`/`opencode.jsonc` (project or global config
document). Values are an array of strings or `{ package, options }`; a string starting with `-` removes a
plugin. For the server loader, a target is local **iff it is an absolute path**; a directory is resolved like
a package (package.json `name` + `exports`, else conventional root files `index`/`server`), a standalone file
is admitted as legacy. Relative specs and bare names are treated as npm package specs (`Npm.add`), not local
paths; `file://` and `./`-relative forms are resolved as local only on the TUI listing side. Configured local
plugin directories are watched and hot-reloaded on change. Directories named `plugin`/`plugins` under a config
root are auto-discovered (that is how the user's global `~/.config/opencode/plugins/*.ts` plugins load without
a `plugins` key).

**Evidence.**

- `packages/plugin/package.json:3-4` — `"name": "@opencode/plugin"`, `"version": "2.5.0"`; `packages/plugin/package.json:17` — `".": "./src/promise/index.ts"`.
- `packages/plugin/src/promise/index.ts:3` — `export * as Plugin from "./plugin.js"`.
- `packages/plugin/src/promise/plugin.ts:69-76` — `interface Plugin { id, setup(context) }`; `export function define(plugin) { return plugin }`.
- `packages/core/src/plugin/module.ts:97-107` — `Module` schema: default must be `{id, setup}` or `{id, effect}` functions; `:194-198` — LoadError "Plugin must export a default definition with an id and an effect or setup function." (observed verbatim in the live registry for an unrelated broken global plugin `rtk.ts`, state `failed`).
- `packages/schema/src/config.ts:110-112` — `plugins:` key; `packages/schema/src/config/plugin.ts:6-14` — `Entry {package, options?}` union with `Schema.String`, array.
- `packages/core/src/config/discovery.ts:13` — config file names `["opencode.json", "opencode.jsonc"]`.
- `packages/core/src/config/plugin/source.ts:117-124` — `parse`: `-target` removes; string → `{type:"add", target}`.
- `packages/core/src/plugin/module.ts:123-135` — `const local = path.isAbsolute(operation.target)`; non-local → `npm.add/resolve`; local file → single-file entrypoint; local dir → `Host.resolve({directory})`.
- `packages/plugin/src/host.ts:25-60` — `resolve`: package.json `name`+`exports` when present, else `entry(["server",""])` → conventional `index` file at the directory root.
- `packages/plugin/src/source.ts:57-62` — `localSource` (TUI side): `file://`, `./`, `../`, absolute → local URL.
- `packages/core/src/plugin/source-directory.ts:7` — auto-discovery dir names `["plugin", "plugins"]`.
- Runtime: server log line `msg="loading plugin" id=/tmp/nod-spike-plugin.rxNAAa entrypoint=file:///tmp/nod-spike-plugin.rxNAAa/index.js` (dir without package.json → `index.js`, matching `host.ts:25-60`); registry state `active` (command output above).

**Consequences.**

- S1: import is `import { Plugin } from "@opencode/plugin"`; `export default Plugin.define({ id: "nod", setup(ctx) })` is correct as written (define is identity, loader only checks shape).
- S7 README: install via absolute path in the project `opencode.json` `plugins` array (verified form). Relative paths are NOT supported server-side (they become npm specs) — document absolute paths only.
- S6: because `define` is identity and the loader is structural, tests can exercise the plugin object with a fake `ctx` without importing `@opencode/plugin` at all (same posture as `adapters/pi`).
- The plugin needs no bundled dependency on `@opencode/plugin` at runtime (the throwaway plugin imported nothing and loaded fine); importing it is only needed for types. If the adapter imports it, resolution must work from the install location (node_modules or the OpenCode install) — prefer a type-only dependency.

## (b) `ctx.tool.transform`/`editor.add` and the `execute` context fields

**Finding.** `ctx.tool` exposes `transform`, `list`, `reload`, `hook` (runtime-observed). `transform(callback)`
hands the callback a `ToolEditor` with `add/update/remove/namespace/list/get`; `editor.add` takes
`{ name, description, input, execute, output?, freeform?, options? }`. The `execute(input, context)` context
carries `sessionID`, `agent`, `messageID`, `id` (the tool-call ID), `codemode?`, `automation?`, `tool` (nested
call helper), plus `signal` (AbortSignal) and `progress` — the effect-level `cancel` is removed for promise
plugins and folded into `signal`: reading `context.signal` opts the tool into cooperative stop, and the signal
aborts both on interruption and when the user stops the call.

Tools are registered keyed by their **effective name**: `options.namespace` is absent for `nod_run`, so the
registered/effective name is the normalized `nod_run` (`[^a-zA-Z0-9_-]` → `_`); a namespace would prefix it
`namespace_name`. (L3's "effective name includes the namespace" is only true when a namespace is set.)

**Evidence.**

- `packages/plugin/src/promise/tool.ts:11-19` — `ToolContext extends Omit<Tool.Context, "progress"|"cancel">` + `signal` + `progress`; doc comment on cooperative stop.
- `packages/schema/src/tool.ts:39-57` — `Context`: `sessionID`, `agent`, `messageID`, `id` (CallID), `progress`, `cancel?`, `codemode?`, `automation?`, `tool`.
- `packages/plugin/src/promise/tool.ts:34-51` — `ToolEditor` (`add`, `update`, `remove`, `namespace`, `list`, `get`); `:83-89` — `ToolDomain { transform, reload, list, hook }`.
- `packages/schema/src/tool.ts:147-159` — `Info { name, input, freeform?, description, execute, output?, options? }`.
- `packages/core/src/tool/runtime.ts:377-382` — `normalizedName` / `effectiveName` (namespace → `ns_name`).
- `packages/core/src/tool.ts:571` — registry keys tools by `effectiveName(tool)`.
- `packages/plugin/src/promise/adapter.ts:771-800` — `executePromiseTool`: strips `cancel`, synthesizes `signal` from interruption + user-stop, maps any throw to `Tool.Error`.
- Runtime: `ctx.tool` keys and a successful `transform`/`editor.add({name:"nod_run",...})` (setup log above).

**Consequences.**

- S1: `ctx.tool.transform` → `editor.add({ name: "nod_run", description, input, execute })` is exactly right; the effective name stays `nod_run`.
- S2: `ctx.permission.assert({ sessionID, agent, source: { type: "tool", messageID, id }, ... })` can be built entirely from the execute context fields — all four exist (`sessionID`, `messageID`, `id`, `agent`).
- S4: `context.signal` is the right abort source; on user stop the signal aborts and whatever the tool then
  returns/throws is still reported as the call's result (adapter.ts:771-800; `packages/plugin/src/promise/tool.ts:11-17`).
- S6: fake ctx must provide `tool.transform(cb)` invoking `cb(fakeEditor)` and an `execute` context with
  `sessionID/messageID/id/agent/signal`.

## (c) How the permission prompt renders `action`, `resources`, `metadata` — **spec contradiction**

**Finding.** The TUI prompt does **not** render `resources` or `metadata` for custom actions. Rendering is
hard-coded per known action (`edit`, `read`, `list`, `glob`, `grep`, `shell`, `subagent`, `webfetch`,
`websearch`, `lsp`, `external_directory`, `artifact_publish`, `doom_loop`); **everything else falls through to
a default branch that shows only** `Permission required` / `⚙ Call tool <action>` / `Tool: <action>`. So for
`action: "nod_run"` the user would see the action name but **not** the exact command from `resources`, not the
secret NAMES/sudo/cwd from `metadata`, and not the tool call's input (the input is read from the session
message but only consumed by the known-action branches). `request.message` is likewise not rendered anywhere
in the prompt. The `shell` branch renders `$ <command>` from the tool input — but only for `action: "shell"`.

Truncation/overflow: the non-fullscreen dialog is capped at `maxHeight: 15` rows and the body is plain
`<text>` lines (no scrollbox), so long content is clipped unless the user toggles fullscreen; lines are not
ellipsized in source. For reference, `shell` commands are shown complete as one `$ ...` line (wrapped by the
text renderer). **This item cannot be confirmed by eye headlessly — source answer; "to confirm in T3".**

**Evidence.**

- `packages/tui/src/util/permission.ts:147-151` — default branch: `{ icon: "⚙", title: "Call tool <action>", lines: ["Tool: <action>"] }`; known-action branches at `:32-145` (`shell` at `:66-70` renders `$ ${command}` from tool input).
- `packages/tui/src/routes/session/permission.tsx:122-132` — `source()` reads the tool part input/metadata from the session message; `:154-190` — `permissionPresentation` + body renders only `current.lines`/`current.title`; `:198-207` — header "Permission required"; no use of `request.message` or `request.resources` outside the known branches.
- `packages/tui/src/routes/session/permission.tsx:518` — dialog `maxHeight: 15` (fullscreen toggle at `:455-462`).
- `packages/tui/src/util/permission.ts:154-160` — "always" preview lines (`save` patterns), confirming `save` is the only per-request extra shown.

**Consequence (correction for S2 — parent to apply).** S2's premise "shows OpenCode's own prompt with the
exact, complete command, the secret NAMES and whether sudo is needed" is **false for a custom action**: the
default renderer shows only the action name. Options for T2 (parent decides): accept a minimal prompt
(`Permission required: Call tool nod_run`) and rely on the out-of-band core dialog for command details; or
find another display channel. There is no hook or field that changes the default rendering.

## (d) `ctx.permission.hook("evaluate")` event shape; forcing `ask` after "always"

**Finding.** Domain `"permission"`, hook name `"evaluate"`. Event object (mutable): `{ sessionID, agent?,
action, resources, metadata?, source?, effect, message? }` — callbacks mutate `event.effect` in place; hooks
run in registration order on the same event object. Evaluation order inside `evaluateInput`: (1) configured
agent/session rules — a `deny` there returns **before** the hook fires, so configured denies are final and the
hook never sees them; (2) managed policy (`tool.use`/`experimental.tool.auto` denies); (3) saved "always" rules
(project-scoped) are merged as fallback; (4) the `evaluate` hook fires with the current `effect`; (5) the
hook's `effect` is what is returned (unless unattended rules intervene). Because saved rules are merged at
step 3 and the hook rewrites the result at step 4, **a hook that turns `allow` into `ask` defeats a saved
"always"** — every subsequent call asks again. Also note: an "always" reply only persists a rule when the
request carried a non-empty `save` array (`permission.ts:425-430`); without `save`, "always" behaves like
"once". So the adapter gets ask-every-time either by omitting `save` or by forcing `ask` in the hook (or both).

**Evidence.**

- `packages/plugin/src/promise/permission.ts:8-20` — `PermissionEvaluation` shape (`effect` mutable, `message?`), `PermissionHooks { evaluate }`; `:22-32` — `PermissionDomain { hook, list, get, reply, assert }`.
- `packages/core/src/plugin/hooks.ts:94-104` — `trigger` passes the same event object to each callback and returns it (mutation visible to later steps).
- `packages/core/src/permission.ts:248-292` — `evaluateInput`: base deny early-return `:251-252`; saved-policy fallback `:256`; `hooks.trigger("permission", "evaluate", {...})` `:258-266`; `if (event.effect !== "ask" || unattended === undefined) return { effect: event.effect, ... }` `:278-279`.
- `packages/core/src/permission.ts:217-227` — `savedPolicy` = saved project rules as `allow`.
- `packages/core/src/permission.ts:425-430` — "always" saves only `existing.request.save?.length`.
- `packages/core/src/permission.ts:344-350` — `ask` creates a pending request and publishes `permission.asked` only when effect is `ask`.

**Consequences.**

- S2/S6: the hook contract for tests is "mutate `event.effect`"; fake ctx `hook(name, cb)` must call `cb(event)` synchronously with a mutable event. Forcing `ask` only for `action === "nod_run"` leaves other actions and configured denies untouched (denies never reach the hook — a test asserting "deny left alone" passes trivially).
- S1-S4: recommend the adapter also omit `save` (belt-and-braces: even if a saved rule exists from elsewhere, the hook forces `ask`).

## (e) `ctx.permission.assert` under `opencode run` (non-interactive) and on dismiss

**Finding.**

- `assert` resolves when allowed; a deny rule rejects with `BlockedError`; a plain user rejection rejects with
  `DeclinedError`, which `assert` converts to a **defect** (`Effect.die`) so tools cannot turn a "no" into
  model-visible output (`permission.ts:369`); a rejection **with feedback** rejects with typed `CorrectedError`
  (`permission.ts:403-407`) which stays a typed failure the model can see and continue from.
- TUI dismiss: `escapeKey="reject"` sends a plain `reject` (permission.tsx:241) → `DeclinedError` → the step
  marks the tool call aborted with message "The user declined this tool call" and **interrupts the step**
  (the turn ends; `step.ts:352-359`, `:412-416`). For a promise-plugin tool the decline surfaces through the
  adapter wrapper as a `Tool.Error` carrying the decline (`adapter.ts:771-800` catch → `toolError`;
  `model-request.ts:617-635` recovers declines "as Promise plugin tools do"); the exact model-visible message
  string is **to confirm in T3**. Session delete settles pending asks by rejecting them
  (`permission.ts:469-471`); server/location close rejects all pending asks (`permission.ts:202-211`).
- `opencode run` (non-interactive): the CLI subscribes to `permission.asked` events and **auto-rejects** with
  feedback "This non-interactive run cannot ask the user for permission, so the request was rejected. Continue
  without this action." → typed `CorrectedError` → the tool call fails with that feedback and the model
  continues (the command is not run). **Caveat/correction for S2:** with `opencode run --auto`, requests are
  auto-approved `once` **unless** `metadata.required === true` (`noninteractive.ts:98-110`) — so under
  `--auto` a nod_run ask without `required` metadata would be auto-approved. The core service itself has an
  `Unattended` reference: when set, asks that nobody can answer become denies
  ("Permission <action> needs approval, and nobody is present to give it", `permission.ts:267-276`), but the
  interactive/run paths leave it unset — the run-mode behavior above is the CLI's, not the service's.

**Evidence.**

- `packages/core/src/permission.ts:351-380` — `assert` (deny → `blocked`, allow → ok, ask → create + await; `catchTag("Permission.DeclinedError") → Effect.die` at `:369`).
- `packages/core/src/permission.ts:403-423` — reject handling: with message → `CorrectedError`, without → `DeclinedError`; batch-rejects sibling asks of the same message.
- `packages/tui/src/routes/session/permission.tsx:236-247` — options once/always/reject (always only when `save` non-empty, `:233`), `escapeKey="reject"` `:241`.
- `packages/core/src/session/runner/step.ts:352-359` — decline → `failTool(..., "The user declined this tool call")`; `:412-416` — declines interrupt the step.
- `packages/cli/src/run/noninteractive.ts:57-58` — the feedback string; `:97-110` — `replyPermission`: `approve = input.auto && metadata?.required !== true`, replies `once` or `reject` + feedback; `:154-156` — auto-replies on `permission.asked` for owned sessions.
- `packages/core/src/permission.ts:72-74` — `Unattended` reference (default `undefined`); `:267-276` — unattended deny message.

**Consequences.**

- S2: "anything but explicit approval → not run" holds for TUI reject/dismiss and plain `opencode run`; it does **not** hold under `opencode run --auto` (auto-approve `once`). Either document that, or have the adapter treat `--auto` as out of scope. T3 should test: TUI approve/reject/escape, `opencode run` auto-reject.
- S2: permission errors propagate — in TUI plain-reject the step is interrupted (not returned as tool output); the core is never spawned because `assert` rejects before `execute` proceeds.
- S6: fake `permission.assert` should reject with a `DeclinedError`-like value for the "rejection spawns nothing" test; the adapter must not catch it into tool output.

## (f) What the model and the session store see of the tool result

**Finding.**

- Tool result contract: `{ output?, content?: string | Content[], metadata? }` where `Content` is `{type:"text",text}` or `{type:"file",uri,mime,name?}`. A thrown `Tool.Error` becomes an error result.
- Session store: the assistant message's tool part transitions to `state: { status: "completed", input, content, metadata, time }` (or `{ status: "error", error, input, content?, metadata? }`). **`metadata` is stored but never sent to the model.**
- Model: on the next request the stored part becomes a tool-result part — single text content → `{ type: "text", value }`, otherwise `{ type: "content", value: [...] }`; errors → `result: { error, content }` with `resultType: "error"`. So the model sees exactly `content` (plus the error object on failure), nothing else.
- Output is truncated before publication: max 2 000 lines / 50 KiB; overflow bytes are written to a retained
  file (7-day retention) and the model gets the path instead. Redacted core output therefore reaches the model
  verbatim within those limits.
- User declines never appear as tool output text (see (e)); they settle the call as aborted/error.

**Evidence.**

- `packages/schema/src/tool.ts:122-145` — `TextContent`, `FileContent`, `Content`, `Result { output?, content?, metadata? }`.
- `packages/core/src/tool/runtime.ts:66-87` — `settle`: normalizes content, enforces declared output schema.
- `packages/core/src/session/message-updater.ts:363-381` — `session.tool.success` → `ToolStateCompleted { input, content, metadata? }`; `:382-399` — `session.tool.failed` → `ToolStateError { error, input, content?, metadata? }`.
- `packages/core/src/session/runner/to-llm-message.ts:143-168` — stored part → `ToolResultPart` (text/content/error); `metadata` not included.
- `packages/core/src/session/runner/step.ts:167` — `Effect.flatMap(toolOutput.truncate)` before publishing.
- `packages/core/src/tool-output.ts:13-16` — `MAX_LINES = 2_000`, `MAX_BYTES = 50 KiB`, `RETENTION = 7 days`, overflow saved to retained file (`save` at `:33-34`).

**Consequences.**

- S1: returning only `{ content: [{type:"text", text: redactedOutput}], metadata: { exitCode, ok, ... } }` matches the Pi tool contract; exit code/ok flags must go in `content` (model-visible) — `metadata` alone is store-only and invisible to the model.
- S3: nothing in the result path can leak secret values the adapter never puts in `content`.
- S6: pass-through test should assert the redacted text lands in `content`, and that metadata stays out of any model-visible field if the test mirrors `to-llm-message`.

---

# Follow-up spike: OpenCode forms (L5 decision — own form instead of permission.assert)

User decision (L5): approval does **not** use `ctx.permission.assert`; the plugin opens its own OpenCode form
(`ctx.session.form.create`) showing the full command, secret NAMES, sudo and cwd, with a Deny / Run choice
(Deny first). Evidence below is at tag `v2.5.0` plus a live HTTP lifecycle check against the throwaway project
server (commands and observed outputs inline).

## (g) Plugin form API: create, fields, awaiting, answer shape, cancel

**Finding.** The promise plugin's `ctx.session.form` exposes exactly `list`, `create`, `get`, `reply`,
`cancel` (`packages/plugin/src/promise/adapter.ts:722-726`). `create({ sessionID, title, metadata?, fields,
id? })` returns `Promise<Form.Info>` **immediately** — there is no awaiting method in the promise API (the
effect-core service has `Form.ask` = create + await + cancel-on-interrupt, `core/src/form.ts:154-162`, but it
is not exposed to promise plugins). The plugin must await itself by either polling `get({ sessionID, formID })`
→ `Form.Detail` (`{ ...info, state }`) or subscribing to the events `form.replied` / `form.cancelled` via
`ctx.event.subscribe`. `reply({ sessionID, formID, answer })` validates the answer against the field
definitions and fails `FormAlreadySettledError` on a settled form; `cancel({ sessionID, formID, message? })`
settles it as cancelled and hands `message` to the asker. There is **no timeout**: a pending form is kept
indefinitely (`Duration.infinity` TTL), settled forms 10 minutes (`core/src/form.ts:10-11,115-116`); it is
only settled by reply, cancel, session delete (`core/src/form.ts:231-236`) or server/location close
(`core/src/form.ts:217-226,148`).

Field shapes (`packages/schema/src/form.ts`): `string` (with `format`, `minLength`, `maxLength`, `pattern`,
`placeholder`, `default`, `options: {value,label,description?}[]`, `custom` — `:52-64`), `number`
(`:66-76`), `integer` (`:78-88`), `boolean` (`default` — `:90-96`; TUI renders Yes/No rows), `multiselect`
(`:98-108`), `external` (`url`, acknowledge-only — `:110-117`). Common: `key`, `title?`, `description?`,
`required?`, `hidden?`, `when?` (visibility conditions, `:41-49`). A string field **with `options` and without
`custom` is closed**: answers outside the options are rejected (`core/src/form.ts:299-301`). Answers are
`Record<key, string|number|boolean|string[]>` (`schema/src/form.ts:132-136`); state is
`pending | answered{answer} | cancelled{message?}` (`:139-147`).

**Runtime evidence** (throwaway project server, session `ses_da4ac1a99ffeghepwlVJn93GN3`, all via
`opencode api` with the `x-opencode-directory` header):

- `opencode api POST /api/session/<id>/form -d '{"title":"nod_run approval","metadata":{...},"fields":[{"key":"decide","type":"string","title":"Run this command?","description":"sudo rm -rf /very/long/command --with --many --flags","required":true,"options":[{"value":"deny","label":"Deny","description":"Do not run"},{"value":"run","label":"Run","description":"Execute the command now"}]}]}'` → `frm_25b5400ce001I6tjEJOkUEfx3Y` (200).
- `GET /api/session/<id>/form/<formID>` → `{"status":"pending"}`.
- `POST .../reply -d '{"answer":{"decide":"maybe"}}'` → `HTTP 400` `FormInvalidAnswerError` "Invalid option for form field: decide" (closed options enforced).
- `POST .../reply -d '{"answer":{"decide":"run"}}'` → 204; `GET` → `{"status":"answered","answer":{"decide":"run"}}`.
- second form + `DELETE .../form/<formID2>?message=user+closed+the+form` → 204; `GET` → `{"status":"cancelled","message":"user closed the form"}`.
- `GET /api/session/<id>/form` (list) → only the pending form.
- double reply on the answered form → `HTTP 409` `FormAlreadySettledError`.

**Consequences for S2/S6.**

- S2 rewrite: `execute` calls `ctx.session.form.create({ sessionID: <ctx.sessionID>, title, metadata: { message: full command, secrets: [names], sudo, cwd }, fields: [single string field, options [Deny, Run], no default] })`, then awaits by polling `ctx.session.form.get` (simple, no event plumbing) or event subscription; `answer.decide === "run"` → proceed, `"deny"`/`cancelled`/anything else → do not run. The full command can travel in `metadata.message` (rendered under the title) and/or the field `description` (rendered as the current-field heading).
- S6: fake ctx needs `session.form.{create,get,reply?,cancel?}`; tests assert create-then-await semantics: only `run` proceeds; `cancelled` (with or without message) and deny spawn nothing; a rejected/failed create propagates.
- No timeout exists — the await loop must be driven by `context.signal` (see (j)) or it hangs forever if no client ever answers.

## (h) TUI rendering of the form

**Finding.**

- Title: rendered in full, no truncation (`packages/tui/src/routes/session/form.tsx:777-779`).
  `metadata.message` (string) is rendered as a second line under the title (`form.tsx:780-785`, reader at
  `:96-99`) — the natural channel for the full command text.
- Current field heading: `description ?? title ?? key` — shown in full (`form.tsx:884-886`; label fallback
  `packages/tui/src/util/form.ts:15-17`). Option rows: `row.label` in full plus `row.description` as a muted
  sub-line (`form.tsx:944-972`); row labels are NOT truncated (only tab labels at 24 chars `form.tsx:820` and
  review labels at 40 chars `form.tsx:1084,1105` are truncated via `truncate()` `form.tsx:40-42`).
- Long/multi-line text: `<text>` nodes have no ellipsis in source; wrapping is whatever opentui's text
  renderer does inside the dialog box, which has **no height cap** (unlike the permission prompt's
  `maxHeight: 15`). The text-input textarea is capped at 6 rows (`form.tsx:906`); the review step uses a
  scrollbox capped at `height - 14` (`form.tsx:142,1066-1067`). Exact wrapping/overflow of a long multi-line
  command is **to confirm in T3**.
- Preselection/cursor: the draft starts on the first field, row 0, or the row matching that field's `default`
  (`form.tsx:80-88` + `packages/tui/src/util/form.ts:63-70` `formSelected`, `:19-32`
  `formInitialValues` pre-fills answers from `default`).
- Bare Enter: on a single-field form (boolean, or string-with-options — `form.tsx:113-119`) Enter selects the
  highlighted row and **immediately replies** (`pick` → `replySingle`, `form.tsx:281-295`). So with options
  `[Deny, Run]` and **no default**, a bare Enter picks **Deny** (row 0 preselected). Enter picks **Run**
  without arrow keys only if `default: "run"` preselects it — which contradicts the safe-first intent; keep no
  default. Number keys `1..n` jump to a row (`form.tsx:721-727`) but still need Enter. Multi-field forms step
  field-by-field (or tabs) to a Review/Submit step with inline validation (`form.tsx:515-539`).
- Escape/dismiss: `escape` → `cancel()` → `DELETE .../form/<id>` **without a message** (`form.tsx:469-473`,
  `:580-586`, `:759-762`) → the plugin receives `{ status: "cancelled" }` with **no message**. The TUI offers
  no reject-with-feedback path for forms.
- Only the first pending form of the session is shown (`packages/tui/src/routes/session/index.tsx:1858-1862`).

**Consequences.** Deny-first ordering + no `default` makes a stray Enter safe (selects Deny). The plugin must
treat `cancelled` (no message) exactly like Deny. Put the full command in `metadata.message` and/or the field
description — both render complete; verify wrapping visually in T3.

## (i) Non-interactive behaviour (no TUI attached)

**Finding.** The core form service never auto-answers and has no timeout (see (g)). Under `opencode run`
(non-interactive), the CLI subscribes to `form.created` for sessions it owns and **cancels the form
immediately**: question-kind forms get a feedback message; any other form is cancelled **without a message**
and the run records a failure "Cancelled a request that this run cannot answer: <title>" and fails the run
(`packages/cli/src/run/noninteractive.ts:158-161`, `:120-146` — `state.failure ??=` at `:137-140`; existing
forms are swept at startup `:226-234`). `--auto` does **not** change this — it only auto-approves permission
requests (`:98`); forms are always cancelled. With no client at all (pure API/headless server), a pending form
stays pending forever and the plugin's await hangs unless it binds to `context.signal`.

**Consequences for S2/S4/S6.** Under `opencode run` the nod form approach fails the run (form cancelled, no
answer) — the command is not run, consistent with S2's intent, but the run itself errors out; document that
nod approval requires an interactive client (TUI/mini/desktop/ACP). S4: on user stop the tool fiber is
interrupted; the plugin's await loop must cancel the form on abort (see (j)).

## (j) Creating a form mid-tool-call for the tool's own session; interaction with `context.signal`

**Finding.** Yes. `execute` receives `sessionID` (`packages/schema/src/tool.ts:40`); `ctx.session.form.create`
takes the session's ID in its input (path param `/api/session/:sessionID/form`,
`packages/protocol/src/groups/session.ts:868-882`; server handler maps `AlreadyExistsError`→409,
`InvalidFormError`→400, `server/src/handlers/session.ts:722-743`). There is no requirement tying the form to
the tool call's `messageID`/`id` — forms carry no source. The form is location-scoped and owned by the
session; `requireOwnedForm` only checks the form belongs to the path's session
(`server/src/handlers/session.ts:745-753`). Awaiting inside `execute` is fine (the tool fiber stays alive
while the call is pending — that is exactly how the built-in question tool blocks on a form,
`packages/core/src/tool/plugin/question.ts:76-77` sets `metadata.kind: "question"`). `context.signal` aborts
on interruption and on user stop (`packages/plugin/src/promise/adapter.ts:771-800`); the plugin must race its
await loop against `signal` and call `ctx.session.form.cancel` when aborted — nothing in the form service
cancels it on tool interruption (the effect-only `Form.ask` does, `core/src/form.ts:160`, but promise plugins
do not get `ask`). Session delete and server close cancel pending forms regardless
(`core/src/form.ts:217-236`).

**Consequences for S2/S4/S6.** S4 implementation: `await Promise.race([formSettled, abortPromise(signal)])`;
on abort → `form.cancel(id)` then terminate the child/throw. S6 fake ctx must emulate `create`/`get`(or event)
and assert the cancel-on-abort path.

## (k) Who else can see/answer a nod form (threat-model note)

**Finding.** Anything that can reach the OpenCode server API for that location can answer: the HTTP routes
`POST /api/session/:sid/form/:fid/reply` and `DELETE .../cancel` require no authentication beyond server
access (verified live in (g) — a plain `opencode api` call replied/cancelled). Any other loaded plugin can
call `ctx.session.form.reply`/`cancel` for the session (`ctx.session.form` is exposed to every promise
plugin, `adapter.ts:722-726`). The TUI shows the form to whoever watches the session; push notifications also
observe form events (`core/src/push/watcher.ts:245,261-262`). The **model** cannot answer a nod form
directly: there is no built-in tool that replies to arbitrary forms (the built-in `question` tool only creates
its own question forms, `core/src/tool/plugin/question.ts:76-77`), and a malicious/compelled model would have
to use some other tool (e.g. a shell/http tool) to hit the HTTP API — same exposure as any other server API.
This matches the broker-v1 "accidental leakage" threat model: forms carry only what the adapter puts in them
(command text, secret NAMES, sudo flag, cwd — never values), so an unintended answerer can approve/deny but
never learns secret values from the form itself.

**Consequence.** Keep the form payload minimal (names only); do not rely on the form as a secret channel; the
out-of-band core dialog (S3) remains the only place values exist.

## Resolved vs remaining

- Resolved from source + runtime: (a), (b), (d), (e), (f), (g), (i), (j), (k).
- (c) answered from TUI source with the **spec contradiction** noted in its section (custom-action permission
  prompts do not show resources/metadata) — visual confirmation still pending; L5 moves approval to a form.
- (h) resolved from TUI source (rendering locations, preselection, Enter/Escape semantics); the exact
  wrapping/overflow of long multi-line text in the form dialog is **to confirm in T3**.
- Remaining for T3 (manual, interactive): TUI prompt appearance for `nod_run` permission (c); end-to-end
  approve/reject/escape/`--auto`/`opencode run` permission behaviours (e); exact model-visible message for a
  plain TUI reject (e)/(f); form dialog wrapping of the long command (h); form flow end-to-end: Deny,
  Run, Escape→cancelled, `opencode run`→run fails with "Cancelled a request that this run cannot answer".