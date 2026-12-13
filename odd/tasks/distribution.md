# distribution — release nod: binaries, `nod setup` installer, published adapters, `nod update`, launch post

nod today installs by hand from the repo. This feature ships it: CI-built core binaries, a one-line installer,
a `nod setup` command that lets the user pick which agents to configure, every adapter published where its agent
loads plugins from, a `nod update` updater with a new-version notice, and a launch post.

## Specs

- S1 Installer CLI to choose agents (L1 «hacer instaladores con cli para elegir agentes»; L2 «nod setup en el binario»): a `nod setup` subcommand of the core binary detects which agents are installed (Claude Code, OpenCode, Codex, Pi, Antigravity), lets the user choose which ones to configure (interactive multi-select; a non-interactive form for scripts), and installs/configures the nod adapter for each chosen agent using that agent's own install mechanism. Re-running it is safe (idempotent).
- S2 One-line bootstrap: a `curl -fsSL …/install.sh | sh` (and a Windows PowerShell equivalent) downloads the right core binary from GitHub Releases, verifies its checksum, installs it on the user's PATH, then offers `nod setup`.
- S3 Core binaries (memory nod/distribution-plan): CI builds `nod` for linux/darwin/windows (amd64, arm64) on a core release tag and attaches them with checksums to a GitHub Release. Shared contract (installer and `nod update` depend on it): tag `core-vX.Y.Z`; assets are raw binaries named `nod-<goos>-<goarch>` (`.exe` on windows) plus `checksums.txt` (sha256, `sha256sum` format); the binary's version (`nod version` → `"nod"`) is set at build time with `-ldflags "-X main.nodVersion=X.Y.Z"`; "latest" = GitHub's latest release of blak0p/nod whose tag starts with `core-v`.
- S4 Publish each adapter (L1 «publicar cada cosa en pi el paquete en opencode el plugin el mod etc»): from the monorepo, npm packages `@blak0p/nod-pi` (L12), `nod-opencode`, `nod-codex`, `nod-claude-code`, `nod-antigravity` (L2 names, unscoped) published by CI on per-package tags with provenance; Claude Code plugin/marketplace and Antigravity plugin distributed through whatever mechanism those agents load from (to research).
- S5 Updater (L1 «un actualizador antes de lanzar versiones importante un comando o la misma cli ofrezca»; L2 «nod update + aviso»): `nod update` updates the core binary and the adapters installed by `nod setup`; nod tells the user when a newer version exists (without updating on its own). Must exist before the first public release.
- S6 License MIT (L2) and package metadata (license, repository, files) on every published package.
- S7 Launch post (L1 «y despues post»): after the release, a launch post; channel and wording decided by the user.

## Tasks

- T1 [S6] LICENSE (MIT) + package metadata on the five adapters — done (`private: true` stays until T5/T7 so nothing can be published by accident)
- T2 [S3] Release workflow: core binaries + checksums on a GitHub Release — done, 7f749a5 (not run: no tag until T7)
- T3 [S2] install.sh / install.ps1 bootstrap — done, 7f749a5 (test/install/install_test.sh passes locally)
- T4 [S1] `nod setup`: detect agents, choose, configure each — done, befff0c + fix commit `fix(core): harden nod setup config edits` (verifier: header variants, CRLF, /dev/null; review advisories: atomic write, absolute NOD_REPO, CLI timeout, pi idempotency). Claude Code and Antigravity install from NOD_REPO until T5 decides their published channel
- T5 [S4] npm publish workflow per package; Claude Code + Antigravity distribution (research) — pending
- T4b [S1] review/verify follow-ups — done, 78780de + 946450f (reviews review-d51afd80845bbc16, review-01e81685c845b7a8 whole branch, review-188c44a67f6f0b0d: approved). Open, non-blocking: npm names unclaimed + `npx -y nod-codex` unpinned (supply chain; decide at T5/T7: reserve names or pin a version); `--agents` with a skipped agent exits 0; a dangling symlinked config.toml is replaced by a file; no test for the CLI-timeout grandchild path.
- T6 [S5] `nod update` + new-version notice — pending (must also re-pin an existing unpinned `args = ["-y", "nod-codex"]` and refuse an empty/non-semver AdapterVersion — verifier mxlmtlkz-2-mvgk, review review-bfe65a6337150db7)
- T7 [S3-S6] First release (user: version, npm token secret, go-ahead to publish) — pending
- T8 [S7] Launch post (user: channel) — pending

## Log

- L1 (user, verbatim, 2026-12-12): «y ahora abria que publicar hacer instaladores con cli para elegir agentes mas publicar cada cosa en pi el paquete en opencode el plugin el mod etc y despues de todo eso tambien hacer un actuaizador antes de lanzar versiones importante un comando o la misma cli ofrezca y despues post»
- L2 (user choices, verbatim): installer «nod setup en el binario (Recomendada)»; npm names «nod-pi, nod-opencode… (Recomendada)»; license «MIT (Recomendada)»; updater «nod update + aviso (Recomendada)».
- L3 (context): npm names nod-pi, nod-opencode, nod-codex, nod-claude-code, nod-antigravity free on 2026-12-12; `nod` and `nod-cli` taken. Prior plan: memory `nod/distribution-plan` (monorepo, npm from subdirectories, GitHub Releases for the core, per-package tags).
- L4 (user, verbatim): «la publicacion de los paquetes lo ultimo para asegurarnos d etodo» — workflows and scripts are built and tested, but nothing is tagged, released or published until T7 with the user's go-ahead.
- L5 (user, verbatim): «me tengo que ir para todo prfa» — both workers cancelled mid-run; their unverified partial work is in git stash "distribution WIP…" (not committed).
- L6 (user, verbatim, 2026-12-13): «sigue lo que teniamos que hascer» — T2/T3 had been finished and committed in 7f749a5; T4 had only its test. Its idempotency check contradicted its first-run expectations (list queries) and its fakes used `cat` off the test PATH; both fixed, implementation written.
- L7 (evidence, 2026-12-13): verifier mxlm3hop-1-ofrk found a blocker (`[mcp_servers.nod] # x`, quoted or spaced headers produced a duplicate table); fixed in 78780de with tests. install.sh mapped `--version v1.2.3` to `core-1.2.3`; fixed in 946450f.
- L8 (user, verbatim, 2026-12-13): «pero eso es una puta mierda yo queiro una cli de verdad bonita que selecciones osea una tui mas que nada sabe» / «y tambine se maneje con jk» / «yo no uso pi uso gentle shell y no lo detecta» / «hay que hacer una animacion sencilla» — `nod setup` now opens a styled picker (arrows and j/k, space, a, enter, q), shows a spinner per agent while installing, and supports Gentle Shell (`gentle-shell -- install npm:nod-pi`). Bubble Tea was tried and dropped: its package init queries the terminal background, so every nod command (nod exec included) wrote an OSC query to a terminal; the picker reads keys in raw mode with golang.org/x/term and styles with lipgloss (no init-time terminal I/O).
- L9 (evidence): picker commit 672f16b + correction f84a206 (restored `<agent>: failed: <err>`), review review-7afbc09568adec96 approved. Open, non-blocking: keys batched after an arrow sequence are dropped; picker escapes go to stdout even when only stdin is a terminal; no end-to-end test of the raw-mode picker/spinner. User (verbatim): «me gusta pero tiene qeu estar en ingles e» — nod's text is English; only the demo wrapper was Spanish.
- L10 (user choice, verbatim): «Fijar versión y reservar los nombres ya (Recomendada)» — every npm install in `nod setup` is pinned to the running core's version (core and adapters share one version per release); the five npm names are reserved now with code-free placeholder packages (`0.0.0-reserved.0`, dist-tag `reserved`), a deliberate exception to L4 limited to name reservation.
- L11 (evidence): f968b8b pinning — review review-bfe65a6337150db7 approved; verifier mxlmtlkz-2-mvgk PASS on all checks.
- L12 (evidence + user choice, verbatim «@blak0p/nod-pi (Recomendada)»): npm reserved nod-opencode, nod-codex, nod-claude-code, nod-antigravity (PUT 202, `0.0.0-reserved.0`) but refused nod-pi: «Package name too similar to existing package nodpi; try renaming your package to '@blak0p/nod-pi'». The Pi package is renamed @blak0p/nod-pi (publishConfig access public); nod setup installs npm:@blak0p/nod-pi@<version>.
- L13 (evidence, 2026-12-13): all five names are reserved under maintainer blak0p at 0.0.0-reserved.0 (dist-tags latest and reserved): @blak0p/nod-pi, nod-opencode, nod-codex, nod-claude-code, nod-antigravity. Since the packages now exist, T5 can use npm trusted publishing (GitHub OIDC, configured per package on npmjs.com by the user at T7) instead of a long-lived NPM_TOKEN.
