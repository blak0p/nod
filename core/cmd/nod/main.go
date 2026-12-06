// Command nod is the secrets broker core. Adapters call `nod exec` with one
// JSON request on stdin and read one JSON response from stdout.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"nod/core/protocol"
	"nod/core/runner"
)

// nodVersion is the release of this binary, independent of the protocol.
const nodVersion = "0.1.0"

// maxRequestBytes bounds the request read from stdin.
const maxRequestBytes = 1 << 20

const usage = "usage: nod <version|exec>\n" +
	"  version  print the binary and protocol versions as JSON\n" +
	"  exec     read one JSON request on stdin, run it, print one JSON response\n"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		writeJSON(map[string]any{"nod": nodVersion, "protocol": protocol.Version})
	case "exec":
		writeJSON(execRequest(os.Stdin))
	default:
		if handled := runSubcommand(os.Args[1]); handled {
			return
		}
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}

// runSubcommand handles internal subcommands added by later tasks.
var runSubcommand = func(string) bool { return false }

func execRequest(r io.Reader) protocol.Response {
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
	return runner.Run(context.Background(), req)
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
