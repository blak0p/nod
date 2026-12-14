// Command nod is the secrets broker core. Adapters call `nod exec` with one
// JSON request on stdin and read one JSON response from stdout.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"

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

const usage = "usage: nod <version|exec|setup|update>\n" +
	"  version  print the binary and protocol versions as JSON\n" +
	"  exec     read one JSON request on stdin, run it, print one JSON response\n" +
	"  setup    detect installed agents and configure the nod adapter for the chosen ones\n" +
	"  update   update the nod binary and the adapters installed by setup (--check, --version X.Y.Z)\n"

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

	var req protocol.Request
	data, err := io.ReadAll(io.LimitReader(r, maxRequestBytes+1))
	if err == nil && len(data) > maxRequestBytes {
		err = fmt.Errorf("request exceeds %d bytes", maxRequestBytes)
	}
	if err == nil {
		err = json.Unmarshal(data, &req)
	}
	if err != nil {
		// Never echo the raw request: it carries secret values.
		return protocol.Response{Version: protocol.Version, ExitCode: -1, Error: "invalid request: " + safeError(err)}
	}
	// A malformed request keeps its specific error; only a valid plain
	// command gets the refusal.
	if err := req.Validate(); err != nil {
		return protocol.Response{Version: protocol.Version, ExitCode: -1, Error: err.Error()}
	}
	if !req.HasSecretOrSudo() {
		return protocol.Response{
			Version:  protocol.Version,
			ExitCode: -1,
			Error:    "nod is only for commands that need sudo or secrets; use your normal shell tool for this command",
		}
	}
	return runner.Run(ctx, req)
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
