# nod-v0.2 — approval that forces reading

nod v0.2 changes the approval so the human reads what they approve: the core draws its own window (system
webview, no cgo) for every agent, tells repeated calls from new ones, and redacts common encodings of secrets.
Protocol v2 replaces v1 with no compatibility. Design decisions were taken in the 2026-12-15 session (Log L2-L8).

## Specs

- S1 Protocol v2 (L1, L2): «Protocolo v1 pasa a la versión nueva, sin compatibilidad entre versiones. Cada lado comprueba la versión al hablar y, si no coincide, se niega e indica cuál actualizar.» Request: `{version: 2, adapter: {name, version}, reason, command, cwd, secrets: [names], sudo: bool, timeout_seconds}`. Response: `{version, ok, exit_code, output, truncated, error, error_code}`. Value-carrying fields are removed (v1 `secrets` map with values, `sudo_password`): only the core collects values. `cwd` is required and absolute. `error_code` values include `version_mismatch`, `missing_reason`, `denied`, `window_unavailable`, `timeout`. The core reads only `version` before strictly decoding the rest, so a v1 request gets the version error, not an unknown-field error. A version mismatch names what to update: `nod update` for the core, or the agent's own channel for the adapter. The response never tells the agent the approval level.
- S2 Reason (L1, L2): «Motivo obligatorio escrito por el agente en cada llamada, mostrado encima del comando. Sin motivo, se rechaza.» One line, at most 200 characters, no newlines or control characters; a missing, empty or invalid reason is refused with `error_code: "missing_reason"` and nothing runs. Every adapter tool schema gets a required `reason` argument.
- S3 One window at a time (L2): concurrent requests are serialized by a core lock; a second window waits until the first one closes.
- S4 Redaction (L1, L7): «Redactado de base64, URL-encoded y JSON escapado, además del reemplazo literal.» Base64: the three alignment offsets of the secret, edge characters stripped to a stable core, standard and URL-safe alphabets, with and without padding; a match redacts the whole surrounding base64 run (e.g. `Authorization: Basic <base64(user:token)>`). URL: query and path escaping, upper and lower hex. JSON: common encoder variants (with/without HTML escaping, with/without `\/`, `\uXXXX` for non-ASCII). Encoded variants only for secrets of 8 bytes or more; the literal is always redacted. Redaction runs before truncation, and a trailing partial secret at the cut is removed. The marker becomes `[REDACTED:NAME]` (e.g. `[REDACTED:GITHUB_TOKEN]`, `[REDACTED:sudo]`). Hex and reversed text stay out of scope.
- S5 Sameness (L1, L5): «"Lo mismo" es secreto + programa + carpeta de trabajo. […] Si no se puede determinar, se trata como nuevo.» Identity = sorted secret names (sudo counts as `root`) + the set of all programs in the command + folder. Parsed with `mvdan.cc/sh`, never regex. Unwrapped: `sh`/`bash`/`zsh`/`dash -c`, `env` (skipping `VAR=value` and its flags), `sudo`, `nice`, `nohup`, `timeout`, `time`, `command`, `exec`, `stdbuf`. Non-executing builtins (`cd`, `export`…) are ignored. Folder = the git repository root when inside one (found by walking up for `.git`), else the exact cwd. Undeterminable (→ heavy): `$VAR` as the command, `eval`, `source`/`.`, `$(…)` in command position, inline scripts nod cannot read.
- S6 Repeat state (L1, L5): «El estado es un resumen irreversible en un fichero temporal legible solo por el usuario, que desaparece al reiniciar. Nunca contiene el valor del secreto.» It stores hashes of each identity and of each single field (so the window can mark which field is new without storing previous values). Expiry: 4 hours without use by default, configurable. Location (L9): a per-user directory under the OS temp dir (`os.TempDir()`), created with user-only permissions, so a reboot clears it and it takes no lasting space.
- S7 Core window (L1, L6): «Ventana propia del núcleo en Go […] Es la única aprobación, incluido Pi. Si no arranca, nod se niega a ejecutar y explica por qué.» The window is embedded HTML in the system webview through `github.com/abemedia/go-webview` (purego, `CGO_ENABLED=0` cross-compile kept). Fixed layout, top to bottom: level band (color and the text NUEVO/REPETIDO) with the adapter name; «El agente dice» with the reason; the full command, monospace, never truncated, with invisible, control, bidi and zero-width characters shown escaped; nod's facts in fixed order, always present: Programa, Carpeta, Secretos, Root (showing "ninguno"/"no"); the new field marked «◆ nuevo»; masked value fields; Denegar and Ejecutar. Missing runtime (WebKitGTK `webkit2gtk-4.1` on Linux, WebView2 on Windows) fails closed with a clear error and `error_code: "window_unavailable"`. The prebuilt native library is pinned and verified (checksums or built in CI). The window keeps stderr clean (WebKit signal 10 handler checked against the core's signal handling; clean shutdown order). Visual design is a separate pass (T7).
- S8 Levels and interaction (L1, L4, L8): medium for repeated calls — repeated color, 1 s cooldown; heavy for new calls — new color, the new field strongly highlighted, 3 s cooldown. No typed word and no extra choice in either level (L4 supersedes «teclear el nombre de lo nuevo»). Both: «Denegar tiene el foco por defecto. Enter por sí solo no aprueba.» Approve only with Ctrl+Enter or a click; Esc and closing the window deny; Ejecutar stays disabled during the cooldown with a visible countdown; a command that does not fit requires scrolling to its end before Ejecutar enables; the cooldown restarts when the window loses and regains focus. One mode for everyone, no profiles.
- S9 Same window in every agent (L1, L3): «Pi usa la ventana del núcleo, también en modo RPC.» Pi drops its in-terminal approval modal and every adapter drops its own approval path; until S7 lands, Pi uses the core's existing system dialogs like the other agents.
- S10 Local measurement (L1): «Medición local: durante el uso, nod apunta cuánto tarda el humano en aprobar una pesada. Nada sale de la máquina.» Acceptance: «Tras una semana de uso, la mediana de aprobación de una pesada permite confirmar que se lee. Si no, el diseño se revisa.» (A product check, not a CI test.)
- S11 Declared limits and docs (L1, L2): README states the threat model (accidental leak, not a malicious agent), that files the command writes are not covered, that chaining network + secret and hex/reversed redaction are out of scope, that any same-user process can run `nod exec` (the window is the gate), and «Probado solo en Linux. macOS, Windows y WSL, implementados pero sin probar, y así se dice.» Help text and docs updated for every changed command, option and message.
- S12 Checks before building (L1): «Que `update` también actualiza los adaptadores instalados por el canal de cada agente.» «Que el fichero temporal del estado tiene permisos solo de usuario en los tres sistemas.» Windows tested in a VM; macOS secure input and Windows input protection checked in Apple/Microsoft documentation and recorded.

## Tasks

Route: inline unless a delegation trigger fires. One commit per task on branch `feat/v0.2`. T1 and T2 ship in the same release (no protocol compatibility).

- T1 [S1,S2,S3] core: protocol v2 types and validation, version-first decode, reason rules, error codes, window lock — done: 4bb2736, bd13d05 (Windows LockFileEx), and the lock-failure fail-closed commit (Risk item 3: protocol contract)
- T2 [S1,S2,S9] adapters (Codex/Antigravity MCP, OpenCode, Claude Code, Pi) speak v2: `reason` argument, names only, adapter name/version, mismatch messages; Pi drops its value-collecting modal and uses the core dialogs — in progress, one local-model worker at a time: T2a Codex+Antigravity+OpenCode (done, commit `feat(adapters): codex, antigravity and opencode speak protocol v2`), T2a fixes 5a6bbb7, T2b Claude Code (done, commit `feat(adapters)!: claude code speaks protocol v2`; RED 49 fail -> GREEN 73/73 with fake cores), T2c Pi (done, commit `feat(adapters)!: pi speaks protocol v2 and drops its modal`; RED observed, GREEN 88 pass/1 skipped real-window test) (Risk item 3)
- T3 [S4] core/redact: base64, URL and JSON variants, `[REDACTED:NAME]`, redact before truncation — done (see commit `feat(core): redact encoded secrets`; S4 covered by redact and runner tests) (Risk item 6 if coverage is thin)
- T4 [S5] core: sameness identity with `mvdan.cc/sh` (unwrapping, program set, git root, give-up cases) — done (commit `feat(core): add request identity`; package only, wired in T8) (Risk item 5: new dependency mvdan.cc/sh/v3 v3.15.0, pure Go, cross-compile checked)
- T5 [S6,S12] core: repeat state file (hashes only, user-only permissions, temp dir, per-field hashes, 4 h expiry) — done as package `core/repeat` (commit `feat(core): add the repeat state store`; wired in T8). S12 permissions checked on Linux only; Windows relies on the inherited %TEMP% ACL (VM check in T11), macOS shares the Unix path untested (Risk item 2)
- T6 [S7,S12] core window: webview integration, embedded page, fail-closed runtime check, pinned native library, signal/shutdown checks — code done in f583c23 (suite green without display); manual real-window check on Hyprland (stderr clean, signal 10, masked field and focus on Wayland) pending the user's go-ahead (Risk items 2 and 5)
- T7 [S7] visual design pass of the window (gentle-design) — blocked: the user takes it when the window work starts
- T8 [S8] levels and interaction wired to T4/T5: cooldowns, focus restart, Ctrl+Enter, scroll gate, highlight of the new field — code done: 710882c (worker; suite green), docs 6be7309; native review approved; independent headless verify 39/39 PASS (Chromium); WebKitGTK behaviour pending the manual real-window check (Risk item 6)
- T9 [S9] every adapter uses only the core window, also Pi in RPC mode; old dialog paths removed — pending
- T10 [S10] local approval-time measurement (local file, never sent) — pending
- T11 [S11,S12] README limits, docs, help text; `nod update` vs adapter channels; Windows VM run; macOS/Windows input-protection notes — pending

## Log

- L1 (user, original request, verbatim):

  # nod v0.2: aprobación que obliga a leer

  ## Qué se construye
  Un cambio en la aprobación de nod para que el humano no apruebe sin leer. El núcleo dibuja su propia ventana y distingue entre lo repetido y lo nuevo. El redactado cubre además las codificaciones que pueden aparecer sin querer.

  ## Objetivo y modelo de amenaza
  - Objetivo de esta versión: que el humano lea lo que aprueba, y que el redactado cubra más casos.
  - Amenaza: fuga accidental (un agente honesto cuyo secreto acaba en logs de terceros). No se defiende contra un agente malicioso.
  - Esta versión no cubre la fuga por ficheros que el comando deja escritos. Es un límite declarado.

  ## Alcance
  - Ventana propia del núcleo en Go, con una librería gráfica de Go. Es la única aprobación, incluido Pi. Si no arranca, nod se niega a ejecutar y explica por qué.
  - Motivo obligatorio escrito por el agente en cada llamada, mostrado encima del comando. Sin motivo, se rechaza.
  - Formato fijo: motivo, comando completo, y debajo secreto, programa, carpeta y si es root, siempre en el mismo sitio.
  - Dos niveles, iguales para root y para tokens:
    - Media, para lo repetido: color, cooldown de un segundo, sin teclear.
    - Pesada, para lo nuevo: color en lo que cambió, cooldown de 3 segundos, teclear el nombre de lo nuevo.
  - Denegar tiene el foco por defecto. Enter por sí solo no aprueba.
  - "Lo mismo" es secreto + programa + carpeta de trabajo. El programa se obtiene desenvolviendo intérpretes y envoltorios conocidos (sh, bash, env, sudo) y tomando el primer ejecutable real. Si no se puede determinar, se trata como nuevo.
  - Las aprobaciones de lo repetido caducan tras un tiempo sin uso (ajustable). El estado es un resumen irreversible en un fichero temporal legible solo por el usuario, que desaparece al reiniciar. Nunca contiene el valor del secreto.
  - Redactado de base64, URL-encoded y JSON escapado, además del reemplazo literal.
  - Medición local: durante el uso, nod apunta cuánto tarda el humano en aprobar una pesada. Nada sale de la máquina.
  - Protocolo v1 pasa a la versión nueva, sin compatibilidad entre versiones. Cada lado comprueba la versión al hablar y, si no coincide, se niega e indica cuál actualizar.

  ## Fuera de alcance
  - Defensa contra agente malicioso: encadenar comandos con red + secreto, y redactado de hex o texto invertido. Límite declarado en el README.
  - Ficheros que el comando deja escritos y que el agente puede leer después.
  - Niveles de aprobación según lo que toca el comando: los gestiona cada agente.
  - Distinguir tokens críticos de los que no. Todos se tratan igual.
  - Compatibilidad entre versiones del protocolo.

  ## Decisiones técnicas
  - La ventana propia sustituye al modal nativo de Pi y a los diálogos del sistema. Por defecto, ventana del núcleo para todos. Se reabre si, usándola, se pierde demasiado flow.
  - Los números (cooldowns, caducidad, qué se teclea) son ajustes fáciles de cambiar hasta probarlos con uso real.

  ## Criterios de aceptación
  - [ ] Una llamada repetida sale con el nivel medio y una nueva con el pesado.
  - [ ] Cambiar el programa, la carpeta o el secreto convierte la llamada en nueva.
  - [ ] Un comando ejecutado a través de un intérprete se evalúa por el programa real, no por el intérprete.
  - [ ] Si no se puede determinar el programa, sale la ventana pesada.
  - [ ] La aprobación repetida caduca tras el tiempo configurado.
  - [ ] Enter por sí solo no aprueba.
  - [ ] Sin motivo del agente, la llamada se rechaza.
  - [ ] Una salida con el secreto en base64, URL-encoded o JSON escapado sale redactada.
  - [ ] Si la ventana no puede abrirse, nod no ejecuta y da un error claro.
  - [ ] Con núcleo y adaptador en versiones distintas, ambos se niegan e indican cuál actualizar.
  - [ ] Pi usa la ventana del núcleo, también en modo RPC.
  - [ ] Tras una semana de uso, la mediana de aprobación de una pesada permite confirmar que se lee. Si no, el diseño se revisa.

  ## Verificar antes de construir
  - Qué librería de Go, que no exija cgo y que mantenga la compilación cruzada.
  - Que el campo enmascarado y el foco funcionan en Wayland (Hyprland).
  - Windows: probar en máquina virtual, sabiendo que no equivale a un Windows real.
  - macOS: sin probar. Comprobar en la documentación de Apple si hay que activar la entrada segura.
  - Windows: comprobar en la documentación de Microsoft qué protege realmente la entrada de otros procesos del mismo nivel.
  - Que `update` también actualiza los adaptadores instalados por el canal de cada agente.
  - Que el fichero temporal del estado tiene permisos solo de usuario en los tres sistemas.

  ## Notas
  - Probado solo en Linux. macOS, Windows y WSL, implementados pero sin probar, y así se dice.
  - Aprobar sin leer sigue siendo posible con la pesada. El diseño lo dificulta, no lo impide.
  - Es una versión grande que mezcla ventana propia, niveles y protocolo. Si se atasca la ventana, se puede entregar antes lo que no depende de ella: motivo, formato, redactado y comprobación de versión.

- L2 (decision, protocol): user chose to remove value-carrying fields («Quitarlos»), one window at a time («Una detrás de otra»), reason «Una línea, máx. 200 caracteres», and not telling the agent the level («No»). Approval binding to the exact command is inherent (the same process draws the window and runs the command); adapter authentication is pointless because any same-user process can run `nod exec`.
- L3 (user): «lo de la ventana lo pasamos al nucleo no? osea que sea en todos igual ese es el objetivo no?» — confirmed: one core window for every agent.
- L4 (decision, friction): user: «lo que yo digo de contraproducente no es escribir lo que te ponga es qeu se haga muy pesado», «quiero el punto medio rapido pero tener seguridad», «No, un solo modo para todos». After research (typed confirmation is for rare irreversible actions; UAC/polkit use password + Yes/No; Firefox uses a short delay; Anderson et al. CHI 2015: polymorphic warnings resist habituation) the user accepted «me parece mejor mucho mejor»: no typed word, no pick-one; this supersedes «teclear el nombre de lo nuevo».
- L5 (decision, sameness): «Todos los programas», «Raíz del repositorio git», «4 horas».
- L6 (decision, GUI library): spikes on Hyprland — `modernc.org/tk9.0` works without cgo but is X11/XWayland only, ugly by default and ~32 MB; system webview through `abemedia/go-webview` floats, ~4 MB, native Wayland through GTK. User: «si lo veo bien y tiene menos dependencias me gusta mas». Gio/Fyne rejected (cgo, glibc coupling, per-OS builds).
- L7 (decision, redaction): «[REDACTED:NOMBRE]», «8 bytes o más».
- L9 (user): «el fichero de estado en tmp asi si se reinicia se va y no ocupa estapcio».
- L10 (evidence, slice): after 9961f80 the branch holds ~2051 authored lines in 4 commits (core v2, T1). Slice boundary: core T1 ends at 9961f80; the adapters (T2) start the next slice. Delivery shape (stacked PRs) is chosen when publishing.
- L11 (evidence, T2a): worker wrote Codex/Antigravity/OpenCode v2 (reason argument, names only, adapter name/version, mismatch and error_code messages; Antigravity passes `--adapter antigravity` to the reused Codex server). Tests green with CI=1 (codex 26 pass/1 skipped real-window test, antigravity 7, opencode 30); RED not captured (tests written after the code); only fake cores exercised. Release follow-up: `core/setup` `AdapterVersion` is still 0.1.0 and must be bumped with the v2 release (T11).
- L12 (review, T4 c7440b2): native review approved with advisories to fix before T8 wires identity: clustered wrapper options (`sudo -Eu postgres psql`) take the option value as the program; `trap` runs its string (make opaque); `builtin eval/source` not opaque; undeterminable and empty program fields look equal in Fields(); unwrap limits untested; folder tests assume TMPDIR is outside a git repo.
- L13 (user): «por cierto hay unos test que me abren la ventana de mi sistema no queiro eso» — no test opens a real approval window by default; real-window tests are opt-in with NOD_TEST_REAL_WINDOW=1 (codex in the T2a fix worker; Pi core tests and any Claude Code ones in T2b/T2c).
- L14 (evidence, T2a verify): S2 met, S9 met for the three adapters; S1 blocked by D1 (`core/setup` renderAgyMCP drops `--adapter antigravity` on a dev install); advisories: doubled version_mismatch text, timeout drops output, `--adapter` without a value. Fix worker launched.
- L15 (evidence): T2a fixes committed 5a6bbb7 (D1, doubled mismatch, timeout output, `--adapter` value, real-window test opt-in); native review approved with advisories for later: renderAgyMCP keeps extra args only after an arg containing `nod-codex`; on version_mismatch the adapter relies on the core text to name the update; timeout drops the exit code when output is empty.
- L16 (review, 4bb2736 alone, from a temporary detached worktree): approved. Advisories already fixed later: Windows LockFileEx nil OVERLAPPED (bd13d05) and lock setup failures reported as invalid_request (9961f80). Open for later: Windows lock dir has no ownership/reparse-point check or user-only ACL and `DOMAIN\user` nests the path (R1-001/R3-002); a stranger can pre-create `nod-<uid>` in a shared /tmp and block approvals (fail closed, workaround TMPDIR) (R1-002); outcome classification prefers the prompt context state over the error sentinel at the boundary, and no Run-level test covers the lock-wait timeout/cancel code (R3-001); window.lock opened without O_NOFOLLOW (R3-003, same-user only).
- L17 (evidence): T2b committed 62190de (review approved; advisory fixed in 408ecd4: the mod imports no Node builtin). T4 review advisories fixed in 2e341cd (review approved) and its own advisories in the next commit (unknown wrapper options undeterminable, NUL sentinel, broken depth case). gentle-ai-worker runs on Claude (it hit the Claude quota), so the one-local-worker rule does not apply to it: T2c and T5 run in parallel on disjoint surfaces.
- L18 (review, T5 eaf62f7): approved. To settle in T8 when wiring: (a) NOD_REPEAT_TTL comes from the agent-spawned process env, so the caller could stretch it; read it from user-owned config instead (R1-002); (b) Lookup can say not repeated with no new field when each value was seen in different identities: the window must still show heavy and mark the combination as new (R3-001); (c) a failed Record write leaves the in-memory state mutated (R3-002). Windows: the per-user temp dir (lock and repeat) needs a sanitized account name (DOMAIN\user nests), ownership/reparse-point checks and a user-only ACL before release (same gap as L16).
- L19 (incident, user with screenshot): «ha zque eso no lo haga mas» — the parent's `go test ./...` in core opened the real "sudo password" dialog (runner TestRunSudoRequestWithSudoTextStillWorks): runner/cmd tests fake sudo but not the dialog chain. A guard worker makes every core test package fake the dialog programs and refuse to start if a real one resolves. Until it lands, never run the core suite with a display environment.
- L20 (evidence): T2c committed 0109624; its native review cannot start (lens_context_budget_exceeded: ~2,800 deleted modal lines), so an independent verifier checks it instead. Windows hardening committed 66924af, review approved; for the VM check: an existing own directory keeps its old DACL (not re-applied); elevated runs accept Administrators-owned dirs without checking the DACL; a dir created elevated makes a later non-elevated run fail as "owned by another account"; old `nod-DOMAIN\user` dirs are orphaned.
- L21 (evidence): T2c verified independently (S1, S2, S9 met; no blockers). Advisories fixed in e7fe596 (fractional timeout floored, stale comment, root README no longer mentions Pi's modal). Core test guard f35a0cb + 3775211 (review approved). T2 is complete for all five adapters.
- L22 (evidence, T6 f583c23): explorer map: webview wired as the only exec approval (old dialog chain kept behind build tag `nodtestchain` until T9), S7 page layout done (level label/cooldown/scroll gate are T8 hooks), native libraries embedded with pinned SHA-256 checked on extraction (upstream equality is a manual recipe), shutdown order tested. Fixed a regression: the CLI test binary was built without `-tags nodtestchain`, so `TestExecSignalKillsProcessTree` got window_unavailable. Gaps: no explicit runtime probe (relies on go-webview's dlopen panic, only faked), `window/open.go` imports `testing` for `testing.Testing()`, signal/stderr findings are from reading only. Slice: branch at ~11.2k authored lines in 20 commits; T6 starts its own slice.
- L23 (evidence, T6 review + verify): native review of f583c23 approved (risk, resilience, reliability); advisories fixed in 3718c41 (Windows preloads the verified DLL with LoadLibraryEx by absolute path, PATH untouched; WEBVIEW_PATH restored after creation; upstream byte-equality test), whose own review approved with advisories fixed in the next commit (restore idempotent and deferred on every path; clearer test skips/messages). Independent verify of f583c23: no blockers, S7 met for paths checkable without a window, S12 open (T5/T11). Open advisories for T8/T11: extraction trusts an existing cache dir without an ownership check and follows a symlinked dir; panics after creation (SetHtml/Bind/Run) crash instead of window_unavailable (still fail closed); NBSP, combining marks and private-use chars not escaped; no CSP or navigation lock in the page; `window/open.go` imports `testing`; suggested tests: extraction perms/symlink, hostile-string render in every Page field, static approval.html checks (e.detail>0, ctrlKey, Esc deny, deny focus), runner window_unavailable runs nothing. Unverified until the real-window check: keyboard click detail in WebKitGTK, signal 10 and clean stderr, missing runtime with a display, masked field and focus on Hyprland.
- L24 (user): the whole-branch review candidate (base a9dd0a7, ~11k lines) is left unreviewed: «Dejarla sin revisar»; each risky commit is reviewed alone.
- L25 (evidence, T8 710882c): levels from the repeat store (medium REPETIDO 1 s, heavy NUEVO 3 s, «◆ nuevo» on facts, new combination heavy, record only after approval, store failure heavy); TTL from config.json repeat_ttl (L18a); JS cooldown with countdown, blur/focus restart, scroll gate. RED was compile failures, not per-test assertions. Review approved; advisory: the config dir still comes from XDG_CONFIG_HOME/HOME (agent env) — docs corrected in 6be7309, within the threat model. L18c (in-memory state after a failed Record) left as is: the store is reopened per approval.
- L26 (evidence, T8 verify): headless Chromium probe on rendered pages: countdown labels and timings (heavy 3 s, medium 1 s), blur/focus restart, Enter/Space never approve, Enter on Denegar and Esc deny, Ctrl+Enter only after the gates, detail-0 click ignored and mouse click approves, scroll gate with hint, «◆ nuevo» in the right dd — 39/39 PASS; suite green. Still for the real window (WebKitGTK/Hyprland): click detail for keyboard activation, real blur/focus events, initial focus and masked input on Wayland, overflow at real size/scaling, Ctrl+Enter/Esc reaching the page, stderr and signal 10. Optional later: port the probe to an opt-in NOD_TEST_BROWSER=1 test.
- L27 (decision, order): T9 removes the old dialog chain; it waits until the real-window check confirms the window works on Hyprland, because without the chain there is no other approval path (L1 Notas: deliver what does not depend on the window first). T10 goes first.
- L8 (decision, window format): «Ctrl+Enter o clic», «Scroll obligatorio», cooldown restarts on focus («Sí»). Visual design deferred: «lo de el diseño cuando lleguemos a eso».
