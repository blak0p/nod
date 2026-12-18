// Command nod is the secrets broker core. Adapters call `nod exec` with one
// JSON request on stdin and read one JSON response from stdout.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"time"

	"nod/core/measure"
	"nod/core/protocol"
	"nod/core/runner"
	"nod/core/setup"
	"nod/core/update"
)

// nodVersion is the release of this binary, independent of the protocol.
// It is a var so release builds can set it with -ldflags "-X main.nodVersion=X.Y.Z".
var nodVersion = "0.1.0"

// maxRequestBytes bounds the request read from stdin.
const maxRequestBytes = 1 << 20

const usage = "usage: nod <version|exec|setup|update|stats>\n" +
	"  version  print the binary and protocol versions as JSON\n" +
	"  exec     read one JSON request on stdin, run it, print one JSON response\n" +
	"  setup    detect installed agents and configure the nod adapter for the chosen ones\n" +
	"  update   update the nod binary and the adapters installed by setup (--check, --version X.Y.Z)\n" +
	"  stats    print the median time to approve in the last 7 days (local data, never sent)\n"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		notify()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		writeJSON(map[string]any{"nod": nodVersion, "protocol": protocol.Version})
	case "exec":
		writeJSON(execRequest(os.Stdin))
	case "setup":
		setup.AdapterVersion = nodVersion // adapters ship with the core's version
		code := setup.Run(os.Args[2:], os.Environ(), os.Stdin, os.Stdout, os.Stderr)
		notify()
		os.Exit(code)
	case "update":
		os.Exit(runUpdate(os.Args[2:]))
	case "stats":
		os.Exit(runStats(os.Stdout, os.Stderr))
	case "askpass": // internal: SUDO_ASKPASS helper spawned by sudo
		os.Exit(askpass(os.Args[2:]))
	default:
		fmt.Fprint(os.Stderr, usage)
		notify()
		os.Exit(2)
	}
}

func runUpdate(args []string) int {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "nod update: cannot locate the running binary:", err)
		return 1
	}
	return update.Run(args, update.Config{
		Exe: exe, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Current: nodVersion,
		APIURL: os.Getenv("NOD_UPDATE_API_URL"), BaseURL: os.Getenv("NOD_UPDATE_BASE_URL"),
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
	})
}

// notify prints the new-version hint on stderr. Only setup and the usage
// screen call it: exec, askpass and version output is parsed by adapters.
func notify() {
	dir, _ := os.UserCacheDir()
	if dir != "" {
		dir = filepath.Join(dir, "nod")
	}
	update.Notice(update.NoticeConfig{
		Current: nodVersion, APIURL: os.Getenv("NOD_UPDATE_API_URL"), CacheDir: dir,
		Stderr: os.Stderr, Disabled: os.Getenv("NOD_NO_UPDATE_NOTIFIER") == "1",
	})
}

func execRequest(r io.Reader) protocol.Response {
	// The core is signal-aware: when an adapter cancels a call it signals
	// this process, and the context must be cancelled so the runner's
	// existing cancel path kills the whole process tree (no orphans) and the
	// protocol cancel response is still printed. The askpass socket and any
	// temp state are cleaned up by runner.Run's deferred cleanup on that
	// path too.
	ctx, stop := signal.NotifyContext(context.Background(), cancelSignals()...)
	defer stop()

	data, err := io.ReadAll(io.LimitReader(r, maxRequestBytes+1))
	if err == nil && len(data) > maxRequestBytes {
		err = fmt.Errorf("request exceeds %d bytes", maxRequestBytes)
	}
	if err != nil {
		// Never echo the raw request: it may carry secret values.
		return invalidRequest(err)
	}
	// Version first (S1): read ONLY the version before anything else, so a
	// request of another protocol version gets the version error and not an
	// unknown-field error from the strict decode below.
	var head struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return invalidRequest(err)
	}
	if head.Version != protocol.Version {
		return protocol.Response{
			Version:   protocol.Version,
			ExitCode:  -1,
			ErrorCode: protocol.CodeVersionMismatch,
			Error:     versionMismatchError(head.Version),
		}
	}
	// The full request, strict: unknown fields are refused.
	var req protocol.Request
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return invalidRequest(err)
	}
	// A malformed request keeps its specific error; only a valid plain
	// command gets the refusal.
	if err := req.Validate(); err != nil {
		return protocol.Response{Version: protocol.Version, ExitCode: -1, ErrorCode: protocol.ErrorCodeOf(err), Error: err.Error()}
	}
	if !req.HasSecretOrSudo() {
		return protocol.Response{
			Version:   protocol.Version,
			ExitCode:  -1,
			ErrorCode: protocol.CodeNotNeeded,
			Error:     "nod is only for commands that need sudo or secrets; use your normal shell tool for this command",
		}
	}
	return runner.Run(ctx, req)
}

// invalidRequest builds the invalid-request response; the error never
// carries request bytes.
func invalidRequest(err error) protocol.Response {
	return protocol.Response{
		Version:   protocol.Version,
		ExitCode:  -1,
		ErrorCode: protocol.CodeInvalidRequest,
		Error:     "invalid request: " + safeError(err),
	}
}

// versionMismatchError names both versions and what to update: a request
// below the core's version means the adapter is older (update it through the
// agent's own channel); a request above it means the core is older (run
// `nod update`).
func versionMismatchError(requestVersion int) string {
	if requestVersion < protocol.Version {
		return fmt.Sprintf("protocol mismatch: the adapter speaks protocol %d and this core speaks protocol %d: update the nod adapter through your agent's channel", requestVersion, protocol.Version)
	}
	return fmt.Sprintf("protocol mismatch: the adapter speaks protocol %d and this core speaks protocol %d: the core is older, run `nod update`", requestVersion, protocol.Version)
}

// safeError describes a decode failure without quoting request bytes.
func safeError(err error) string {
	switch e := err.(type) {
	case *json.SyntaxError:
		return fmt.Sprintf("malformed JSON at byte %d", e.Offset)
	case *json.UnmarshalTypeError:
		return fmt.Sprintf("field %q has the wrong type", e.Field)
	default:
		return "could not read request"
	}
}

func writeJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(os.Stderr, "nod: could not write response:", err)
		os.Exit(1)
	}
}

// statsWindow is how far back `nod stats` looks.
const statsWindow = 7 * 24 * time.Hour

// runStats prints the local approval-time summary (S10): one line per level,
// heavy then medium. The data never leaves the machine.
func runStats(stdout, stderr io.Writer) int {
	dir, err := measure.Dir()
	if err != nil {
		fmt.Fprintln(stderr, "nod stats: cannot locate the cache directory:", err)
		return 1
	}
	sum := measure.Summary(dir, time.Now(), statsWindow)
	for _, level := range []string{"heavy", "medium"} {
		st, ok := sum[level]
		if !ok || st.Count == 0 {
			fmt.Fprintf(stdout, "%s: no approvals in the last 7 days\n", level)
			continue
		}
		noun := "approvals"
		if st.Count == 1 {
			noun = "approval"
		}
		fmt.Fprintf(stdout, "%s: %d %s, median %.1fs\n", level, st.Count, noun, st.Median.Seconds())
	}
	fmt.Fprintf(stdout, "This data stays on this machine and is never sent anywhere: %s\n", measure.File(dir))
	return 0
}
