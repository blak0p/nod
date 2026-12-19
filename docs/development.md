# Development

## Prerequisites

| Tool | For | Version |
|------|-----|---------|
| Go | the core | the one in `core/go.mod` (`go 1.27.4`) |
| Node | adapters and their tests | 24 (what CI uses; the Pi tests run `.ts` files directly with `node --test`) |
| `sh` + `python3` | `test/install/install_test.sh` | its fake release server uses `python3 -m http.server` |

## Build and run

```sh
cd core
go build -o ~/.local/bin/nod ./cmd/nod
nod version
```

Adapters find the core on `PATH`, or at the path in `NOD_BIN`.

To install Claude Code and Antigravity from your checkout instead of from a
release, set `NOD_REPO=/path/to/nod` when you run `nod setup`. The other
agents install from npm.

## Tests

Run what CI runs, from the repo root.

| Suite | Command |
|-------|---------|
| Core | `cd core && go vet ./... && go test ./...` |
| Formatting | `cd core && test -z "$(gofmt -l .)"` |
| Installer | `sh test/install/install_test.sh` |
| Pi adapter | `cd adapters/pi && npm test` |
| OpenCode adapter | `cd adapters/opencode && npm test` |
| Codex adapter | `cd adapters/codex && npm test` |
| Claude Code adapter | `cd adapters/claude-code && npm test` |
| Antigravity adapter | `cd adapters/antigravity && npm test` |
| Release scripts | `sh test/release/versions_test.sh` |

CI (`.github/workflows/ci.yml`) runs the core on Ubuntu, Windows, Fedora, Arch
and WSL, the installer on Ubuntu and macOS, the release version scripts, and
the five adapters' tests (the Codex one runs with `CI=1`, see below). macOS has only the cross-build
(`GOOS=darwin go build ./...`).

## The fake-sudo caveat

Tests that exercise elevation must **never** reach the real `sudo`. The core
tests install a package-wide fake `sudo` first (`core/runner/fakesudo_unix_test.go`).
Without it a test would run the system `sudo` with a fake password, failed
attempts pile up, and a cached credential could really run a command as root.
The Codex adapter's integration test does the same with a stub `sudo` first on
`PATH`. If you write a test that sends a sudo request, put a fake `sudo` on
`PATH` first.

That Codex test (`real nod: cancel kills the command's process tree`) also needs
a real `nod` on `PATH` and a human to approve the native window. It is skipped
without `nod`, and whenever the `CI` environment variable is set (as in CI), so
it only runs locally.

## The window guard

No test may open a real approval window. Every core test package that can
reach it (`core/runner`, `core/cmd/nod`, `core/prompt`) starts with
`testguard.Install()` (`core/internal/testguard`) in its `TestMain`. It unsets
`DISPLAY`, `WAYLAND_DISPLAY`, `DBUS_SESSION_BUS_ADDRESS` and `SUDO_ASKPASS`,
sets `XDG_SESSION_TYPE=tty`, replaces `window.Open` with a fake that approves
with `fake-test-password`, and puts tripwire programs named `pinentry`,
`zenity`, `kdialog`, `systemd-ask-password`, `osascript` and `powershell`
first on `PATH`: the core runs none of them (S9), so any execution is recorded
(`testguard.Called()`) and fails the test that checks it. The test binary exits
if a tripwire resolves elsewhere. `TestNoTestCanReachARealDialogProgram`
repeats the check. The CLI suites build the binary with `-tags nodtestwindow`,
which only swaps the webview opener for the fake. A new test package that calls
`runner.Run`, `prompt.CollectApproval` or `nod exec` needs the same `TestMain`
call.

## Next

[CONTRIBUTING.md](../CONTRIBUTING.md): how to send the change.
