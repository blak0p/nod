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

Design decisions derived from verification (see Log L3):
- Secrets are injected as environment variables; the agent references them as `$NAME`, so the value never appears in the command text or argv.
- sudo password reaches sudo through an askpass helper served once over a private unix socket; never in argv or the command's env. No `sudo -k`: without a tty the sudo ticket is tied to the command's parent shell, which dies with the run (see L5).
- Pi has no masked `ctx.ui.input`; masked entry is a custom `ctx.ui.custom()` component.
- Without an interactive TUI (subagents, print/json mode) the Pi tool always refuses.

## Tasks

- T1 [S5,S6] scaffold monorepo (core/, adapters/pi) — inline — commit: bb24a27
- T2 [S1,S6,S9] core: protocol v1, `nod version`, `nod exec` with env secrets and redaction — inline — commit: b314a2d (674 lines, over the ~400 slice; boundary recorded here)
- T3 [S1,S7] core: sudo via askpass socket + `sudo -k` — inline — commit: pending
- T4 [S3,S4,S5,S10,S11,S12] Pi adapter: core detection, tool, approval, masked input, wiring — inline — commit: pending
- T5 [S7,S8] manual end-to-end test in Pi (user) + session file grep — user — pending

## Log

- L1 (user, original request): "# Broker de secretos para agentes, v1 … Un núcleo (Go o Rust) que ejecuta comandos con sudo o secretos tras tu aprobación, sin que el agente vea nunca el valor, más un adaptador nativo por agente. … quiero hacer algo asi pero no se como mas menos oseas la idea es eso y eso si vamos hacerlo a partirlo mucho porfa"
- L2 (user decisions): threat model "Fuga accidental (Recomendado)"; language "la verdad no se en que lenguaje hacerlo" → Go; partition "Verificaciones primero".
- L3 (verification): Pi `ctx.ui.input` has no mask option (dist/core/extensions/types.d.ts:89); `ctx.ui.custom()` allows a custom component; tool results persist to the session file; Gentle Shell tool_call handlers do not block third-party tools in the primary session. Claude Code 2.1.318 has the mods API. OpenCode 2.4.4 has no masked input (secret must be collected outside OpenCode).
- L4 (user): "dale primero con pi que asi lo probamos y tal aqui nativament4"
- L5 (decision): sudo password served once so a wrong password costs one attempt (pam_faillock); `sudo -k` dropped because ticket is ppid-scoped without a tty.
