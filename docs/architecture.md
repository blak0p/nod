# Architecture

nod has one **core** (a Go binary, `nod`) and one thin **adapter** per agent.
The core does everything that matters for safety; adapters only translate an
agent's tool call into a core request.

```mermaid
flowchart LR
    Agent -->|tool call: reason + command + secret names| Adapter
    Adapter -->|JSON request, names only| Core["nod exec"]
    Core -->|approval: reason + detail + masked fields| Window["native window"]
    Window -->|Run + values| Core
    Core -->|runs| Shell["OS shell"]
    Core -->|JSON response on stdout, redacted| Adapter
    Adapter --> Agent
```

## Core and adapters

| Part | Where | Job |
|------|-------|-----|
| Core | `core/cmd/nod` | Subcommands `version`, `exec`, `setup`, `update` (and the internal `askpass`) |
| Protocol | `core/protocol` | Request/response types and validation |
| Runner | `core/runner` | Runs the command, timeouts, process-tree kill, redaction of the output |
| Window | `core/window` | The approval window: embedded HTML in the system webview (`go-webview`, purego), page rendering, escaping of hidden characters, fail-closed opener, the pinned native library |
| Prompt | `core/prompt` | Builds the window data from a request (level from the repeat lookup, facts with the new ones marked, fields), records the identity after an approval, the window lock and the outcome mapping; the old system-dialog backends stay until T9 |
| OS adapters | `core/osadapter` | Everything that differs per OS |
| Identity | `core/identity` | What makes two requests "the same": secret names (sudo as `root`), the programs the command runs (parsed with `mvdan.cc/sh`, wrappers unwrapped), and the folder (git root or cwd) |
| Repeat | `core/repeat` | Per-user state file (temp dir, 0600, atomic) of keyed HMAC-SHA256 hashes of each identity and each field, 4 h expiry (`repeat_ttl` in the user config `config.json`; the environment is ignored); read by `core/prompt` to pick the level, recorded after an approval |
| Measure | `core/measure` | Local approval-time record (`approvals.jsonl` in the user cache dir, 0600: timestamp, level, milliseconds only; bounded; never sent); written by `core/prompt` after an approval, read by `nod stats` |
| Redact | `core/redact` | Replaces secret values, literal or encoded, with `[REDACTED:NAME]` |
| Setup | `core/setup` | `nod setup`: detect agents, picker, install each adapter |
| Update | `core/update` | `nod update` and the new-version notice |
| Adapters | `adapters/<agent>/` | One package per agent, see [adapters.md](adapters.md) |

## The exec protocol

An adapter starts `nod exec`, writes one JSON request on stdin and reads one
JSON response on stdout. The protocol version is `2` (`nod version` prints
`{"nod":…,"protocol":2}`); every side checks the version when it speaks, and
on a mismatch refuses and says what to update — `nod update` for the core, the
agent's own channel for the adapter. Protocol v2 has no compatibility with v1.

The request carries the `command`, the required absolute `cwd`, the agent's
required one-line `reason` (shown above the command in the window), the
adapter identity (`adapter: {name, version}`), the secret **names** (`secrets`)
and `sudo`, plus an optional `timeout_seconds`. Values are never carried: the
core always collects them through its own approval window. A request without
secrets and without sudo is refused: nod is only for commands that need sudo or
a secret. The response has `ok`, `exit_code`, the redacted `output` (at most
64 KiB, tail kept), an `error` for anything that is not a plain non-zero exit
and an `error_code` naming the outcome (`version_mismatch`, `missing_reason`,
`invalid_request`, `not_needed`, `denied`, `window_unavailable`, `timeout`,
`cancelled`).

Full field table: [core/README.md](../core/README.md#protocol-v2).

## Prompt and askpass flow

Every agent sends names only; the core is the only place values are collected.
For each request the core:

1. shows **one approval window** (the core's own, see below) with the agent's
   reason (labelled as what the agent says, above the command), the requesting
   adapter, the exact command and nod's facts (Programa, Carpeta, Secretos,
   Root);
2. shows one masked field per value, the sudo password last;
3. on **Ejecutar** (click or Ctrl+Enter), runs the command. On Denegar, Esc,
   closing the window, an empty value or any failure, nothing runs. If the
   window cannot open, nod refuses with `window_unavailable`: no fallback.

Concurrent requests show at most one window at a time: a per-user file lock
serializes them, and a second window waits until the first one closes. The
lock is held only while the window is open, never while the command runs.

The window is the only approval (S7, S9). The system-dialog chain (pinentry,
zenity, kdialog, osascript, PowerShell, `NOD_ASKPASS_PROGRAM`) is no longer
reachable from `nod exec`; its code stays until T9 removes it. The "Default
dialog" column in the platform table below describes that old chain.

For `sudo`, the core creates a private `0700` temp directory with a unix
socket that serves the password **once**, an askpass script
(`nod askpass <socket>`) and a `sudo` shim, then runs the command under
`sudo -A`. The password never appears in argv or in the command's environment.
Limits and details: [core/README.md](../core/README.md#sudo).

## The approval window

`core/window` shows `approval.html` with `github.com/abemedia/go-webview`
(Go bindings for [webview/webview](https://github.com/webview/webview) through
purego: no cgo, `CGO_ENABLED=0` cross-compiles for linux, darwin and windows,
amd64 and arm64). Layout and keys: [core/README.md](../core/README.md#the-approval-window-s7).

**Flow.** `prompt.CollectApproval` checks the request, takes the window lock
(S3), builds a `window.Page` (names only) and calls `window.Open`. `Open`
renders the page with `html/template` after the hidden-character escaping
(`window.Visible`, a pure function shared with the old dialogs), creates the
webview, binds `nodApprove(values)` and `nodDeny()`, runs the loop, and returns
the first answer. Outcomes: approved → values by field; Denegar/Esc/closed
window → `denied`; context cancel or timeout → the loop is terminated and the
context error returns; any failure to open → `window_unavailable`. Values only
travel through the binding and are never logged or put in an error.

**Levels and gates (S8).** Before opening, `CollectApproval` looks the identity
up in `core/repeat`. Repeated → medium (`REPETIDO`, 1 s cooldown); new →
heavy (`NUEVO`, 3 s) with each new fact marked «◆ nuevo»; each value seen but
not together → heavy, `NUEVO · combinación nueva`; undeterminable or no store →
heavy. The identity is recorded only after a successful approval. The page
keeps Ejecutar disabled until every gate passes: the cooldown (countdown in the
button; it closes on window blur and restarts from the full value on focus) and
the scroll gate (a command that overflows must be scrolled to its end). Denegar
has the initial focus; Enter alone never approves; Ctrl+Enter or a pointer click
does, both respecting the gates; Esc denies.

**Fail closed.** `window.Open` returns `ErrUnavailable` when there is no
graphical session (Linux without `DISPLAY` and `WAYLAND_DISPLAY`), when the
embedded library cannot be written or fails its checksum, or when go-webview
panics (library not found, symbol missing, window not created: recovered). The
message names what to install: `webkit2gtk-4.1` on Linux, the Microsoft Edge
WebView2 Runtime on Windows. The runner maps it to `window_unavailable`.

**Pinned native library.** go-webview at
`v0.0.0-20250327021345-7b06ad397f16` (pinned in `core/go.mod`, hashed in
`core/go.sum`) ships prebuilt `libwebview` libraries in its `embedded/`
directory (`VERSION.txt` 0.12.0). nod does not import `go-webview/embedded`:
its `init` writes the library to `<tmp>/webview-<version>` with mode 0777 at
every start and panics on failure. Instead the six libraries are copied byte
for byte to `core/window/native/<os>_<arch>/`, embedded per platform, and their
SHA-256 digests are compiled into the binary (`native_<os>_<arch>.go`) and
listed in `core/window/native/SHA256SUMS`. At the first window the library is
written (only if absent or different) to
`<user cache>/nod/webview-<digest prefix>/` created `0700` (refused when the
directory is group/world-writable), after checking the embedded bytes against
the digest. On Linux and macOS go-webview loads it by absolute path through
`WEBVIEW_PATH`, which nod sets only while the webview is created and then
restores, so the approved command never inherits it. On Windows go-webview
asks for `webview.dll` by bare name, which the DLL search order would also
look up in the current directory (the agent's project); nod first loads the
verified file by absolute path with `LoadLibraryEx`, and Windows reuses that
module for the bare name without searching. `PATH` is never changed.

`TestEmbeddedLibrariesMatchPinnedModule` (core/window) compares the committed
libraries byte for byte with go-webview's own embedded copies whenever the
module is in the module cache. The same check by hand:

```sh
cd core && go mod download github.com/abemedia/go-webview
D=$(go list -m -f '{{.Dir}}' github.com/abemedia/go-webview)/embedded
for f in $(awk '{print $2}' window/native/SHA256SUMS); do cmp "$D/$f" "window/native/$f"; done
(cd window/native && sha256sum -c SHA256SUMS)
```

`go mod verify` checks the module itself. The upstream CI builds these
libraries; nod does not rebuild them. Updating go-webview means repeating the
copy, the digests and this check, in one commit.

Digests at the pinned version:

```text
5fae8f91…  darwin_amd64/libwebview.dylib
834d3c07…  darwin_arm64/libwebview.dylib
0776fa4a…  linux_amd64/libwebview.so
955c28b6…  linux_arm64/libwebview.so
2709ebb7…  windows_amd64/webview.dll
8a0d225e…  windows_arm64/webview.dll
```

**Signals and stderr (S7 check).** Findings from reading, not from a run with a
real window (none was opened): the core handles only `SIGINT`, `SIGTERM` and
`SIGHUP` (`signal.NotifyContext`, `cmd/nod/signals_*.go`). `libwebview.so`
imports no signal functions itself; `libwebkit2gtk-4.1` and
`libjavascriptcoregtk-4.1` import `sigaction` (JavaScriptCore uses
`SIGUSR1`, signal 10, to suspend threads) and GTK imports `signal`. The core
never registers `SIGUSR1`, so the Go runtime's default handler for it is the
only possible clash: if WebKit replaces it without `SA_ONSTACK` the Go runtime
can report `non-Go code set up signal handler without SA_ONSTACK flag`. That
is the thing to look for in the manual check. The real-window check on
Hyprland showed no such report; stderr holds only JavaScriptCore's own notice
`Overriding existing handler for signal 10. Set JSC_SIGNAL_FOR_GC if you want
WebKit to use a different signal`, which is harmless and stays: the Go runtime
handles every signal JSC could pick instead, so `JSC_SIGNAL_FOR_GC` cannot
avoid it. A signal that
cancels the call (`SIGTERM`/`SIGHUP`/`SIGINT`) cancels the context, which
terminates the loop through `Dispatch(Terminate)`, so the window closes.
Shutdown order inside `window.open`: loop ends, the cancel watcher is stopped
and joined, `Destroy` runs, then `Open` returns, and only then the window lock
is released and the command (if approved) starts.

**Linux binary.** go-webview needs purego's `dlopen`, which on Linux without cgo
produces a dynamically linked executable (`libc.so.6`, `libdl`, `libpthread`);
the core is no longer a static binary there (glibc required; not checked on
musl).

## Redaction

Every secret value is replaced by `[REDACTED:NAME]` (the sudo password by
`[REDACTED:sudo]`) in the output and in `error`, including multi-line values
line by line (lines of 4+ characters). For values of 8 bytes or more, the
encodings a secret takes by accident are redacted too:

- base64, standard and URL-safe, at any byte alignment, with or without
  padding; a match replaces the whole surrounding base64 run (e.g. the
  `user:token` payload of `Authorization: Basic …`);
- URL escaping, query and path forms, upper and lower hex;
- JSON string escaping as common encoders write it (with or without HTML
  escaping, with or without `\/`, `\uXXXX` for non-ASCII).

Redaction runs before the output is cut to its limit, and when the capture
already lost its head, a partial secret left at the start is removed. Hex,
hashes, reversed text and other deliberate transforms are not redacted: they
belong to a malicious agent, which is outside the threat model (accidental
leakage only). Adapters redact once more on their side.

## One adapter per OS (`core/osadapter`)

The core never branches on the OS. `Detect` picks a platform once; its adapter
supplies the shell, the process-tree kill, the elevation and the default dialog.

| Platform | Shell | Kill | `sudo: true` | Default dialog |
|----------|-------|------|--------------|----------------|
| Linux | `/bin/sh -c` | process group | `sudo -A` + nod askpass | pinentry → kdialog/zenity → systemd-ask-password |
| macOS | `/bin/sh -c` | process group | as Linux | osascript |
| Windows | `pwsh`, else `powershell.exe` | `taskkill /T /F` | Windows 11 `sudo`, else `gsudo`; UAC confirms | PowerShell credential dialog |
| WSL | `/bin/sh -c` | process group | as Linux | Windows dialog via interop, else Linux chain |

How to add a platform: [core/README.md](../core/README.md#adding-an-os-adapter).

## Threat model

Version 2 defends against **accidental leakage**. It does not defend against a
malicious agent or prompt injection. Known gap: an unelevated `taskkill` on
Windows may not stop an elevated command.
