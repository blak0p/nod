# os-agnostic-core — one core, one adapter per OS

The nod core (`core/`) is Unix-only today: `/bin/sh -c`, process-group kill (`Setpgid`, `syscall.Kill`), a Unix-socket askpass + `sudo -A` shim, and a Linux/macOS prompt chain. Make the core OS-agnostic: it only detects the OS and delegates every OS-specific operation to that OS's adapter, so adding or fixing an OS means adding or fixing its adapter without touching the core.

## Specs

- S1 The core detects the platform once — `linux`, `darwin`, `windows`, `wsl` (Linux whose `/proc/sys/kernel/osrelease` contains `microsoft`, case-insensitive) — and selects one OS adapter. Every OS-specific operation goes through the adapter interface: run a command through the OS shell, kill the whole process tree on cancel/timeout, elevate (`sudo: true`), and open the native masked secret dialog. Outside the adapters, `core/` has no `runtime.GOOS` branches, no `syscall` process calls and no hardcoded shell paths. Adding an OS = adding one adapter file set + one detection case.
- S2 Linux and macOS behaviour is unchanged (pure refactor for them): `/bin/sh -c`, process-group kill, `sudo -A` + `SUDO_ASKPASS` served over the Unix socket, and the native prompt chain of `odd/tasks/pi-rpc-mode.md` S7, S8, S9, S12, S13 (osascript on macOS; pinentry → kdialog/zenity → systemd-ask-password on Linux). All existing tests keep passing unchanged in meaning.
- S3 The core builds and vets for `GOOS=linux`, `GOOS=darwin` and `GOOS=windows` (`go build ./...` and `go vet ./...` succeed for each). CI (`.github/`) runs `go test ./...` for real on each supported system: Windows (`windows-latest`), macOS (`macos-latest`), Linux on several distros — Ubuntu, Fedora and Arch — and WSL on the Windows runner, so a regression on any of them fails the PR.
- S4 Windows shell: commands run through PowerShell — `pwsh` when it is on `PATH`, otherwise `powershell.exe` — with `-NoProfile -NonInteractive -Command <command>`. Cancel/timeout kills the whole process tree.
- S5 Windows elevation (`sudo: true`): use the Windows 11 built-in `sudo` when it is on `PATH`; otherwise `gsudo` when it is on `PATH`; otherwise fail before running anything with a clear error naming both (`sudo` for Windows 11, `gsudo` for Windows 10) — the command is not run. No password is collected by nod on Windows: elevation is confirmed by the OS (UAC).
- S6 Windows secret dialog: the native Windows credential dialog (PowerShell `Get-Credential` / CredUI) with a masked field, showing the title and the prompt text. The title and prompt are passed as data (arguments/environment), never interpolated into PowerShell source. Cancel → cancel (command not run, same error contract as `pi-rpc-mode.md` S13, naming the program); `NOD_ASKPASS_PROGRAM` still overrides the default.
- S7 WSL: commands run as on Linux (`/bin/sh`, Linux `sudo -A`), but the secret dialog opens on the Windows desktop through `powershell.exe` interop with the S6 dialog; when `powershell.exe` is not reachable, fall back to the Linux chain (S2). `NOD_ASKPASS_PROGRAM` still overrides.
- S8 Docs: `core/README.md` and the root `README.md` describe supported platforms (Linux, macOS, Windows, WSL), the per-OS shell, elevation and dialog, and how to add an OS adapter.

## Tasks

- T1 [S1,S2,S3] Introduce the OS-adapter seam in `core/` (interface + platform detection incl. WSL + unix adapter holding today's shell/kill/sudo/prompt-chain code, build-tagged so the package compiles for windows with a stub windows adapter that returns a clear "not supported yet" error); pure refactor for linux/darwin; tests for detection (injected osrelease reader) and that existing tests still pass; cross-build check for darwin/windows — subagent — done — commit: 22390ab
- T2 [S4,S5,S6] Windows adapter: PowerShell shell, tree kill, sudo→gsudo elevation, Get-Credential dialog; unit tests with fakes (argv/env built, no interpolation, elevation selection and error) — subagent — done — commit: 4dee22b, 6149dff, e677357 (review follow-ups)
- T3 [S7] WSL adapter: Linux run + Windows-side dialog via `powershell.exe`, fallback to Linux chain; tests with fakes — subagent — done — commit: 993a226
- T4 [S3] CI matrix: `core` job on windows-latest, macos-latest, ubuntu-latest, Fedora and Arch (containers on an ubuntu runner) and WSL on windows-latest (Risk item 5, own commit) — subagent — done (verifier: S3 met locally) — commit: 4569b8c, 92c22be, 80282fa, 4f7e2e9
- T5 [S8] README docs — subagent — done — commit: (this commit)
- T6 [S4-S7] manual test on real Windows / WSL / macOS — user — dropped (no machines; L8) — commit:

## Log

- L1 (user, verbatim, Spanish): «que funcione en mac linux y win y lo de separarlo cada eso como si fuera un adaptador me gusta por si salen so o hay alguno que no funciona bien añadirlo rapido osea un nucleo que solo distinga entre so y diga ok este es win y lo mande al adaptador que es el que sabe de win». Platforms (multi-select answer): Linux, macOS, Windows and WSL.
- L2 (user, verbatim): «perfe vamos con las tareas esas y despues primero hacemos qeu el nucleo sea agnostico de el sistema»
- L3 (user decisions, 2026-12-08): Windows elevation — «sudo de win y para win 10 el otro es que no se cual es» → Win11 built-in `sudo`, then `gsudo` (Windows 10); Windows shell — PowerShell (pwsh or powershell.exe); Windows dialog — Get-Credential / CredUI; WSL dialog — on Windows via powershell.exe.
- L4 (user, verbatim): «y ahora abra que hacer .github que compruebe bien eso e que isntalae maquina windows y pruebe etc igual con linux varias distros ubutu fedora arch y mac igual»
- L5 (user, verbatim): «pues haz que tambien actuaize el so para tenerlo actualizado creo qeu es mejor para que no se separe mucho los paquetes» → Fedora/Arch CI containers (digest-pinned) run a full OS upgrade before installing prerequisites.
- L6 (user decision): main ruleset must require all six `core (<platform>)` checks instead of `core (go test)`; applied when the PR opens.
- L7 Known limitation (reviews of 4dee22b): on Windows an unelevated `taskkill /T /F` may be denied against an elevated command; nod reports it and the T6 manual test checks it.
- L8 (user, verbatim): «no tengo ninguna de esas maquinas asi que eso lo dejaremos sin probar ya vendran issues» → no manual test on Windows/WSL/macOS; CI is the only real-platform evidence; docs (T5) must say the native dialogs and elevation on Windows/WSL/macOS are not yet tested on real machines and invite issues.
- L9 CI fix: the `core (wsl)` job failed with `cd: C:/Program Files/Git/mnt/d/a/nod/nod/core: No such file or directory` because Git Bash (MSYS) rewrote the `/mnt/...` argument for wsl.exe; fixed by setting `MSYS_NO_PATHCONV=1 MSYS2_ARG_CONV_EXCL='*'` on that invocation (4f7e2e9). GitGuardian on PR #19 flags the test fixture `testSudoPassword` in core/osadapter/sudo_unix_test.go: false positive, not a required check.
- L10 CI fix: inside WSL the Windows checkout has CRLF endings, so the Go version read from go.mod kept a trailing `\r` (`no published sha256 for go1.27.4\r.linux-amd64.tar.gz`); the version is now read with carriage returns stripped.
