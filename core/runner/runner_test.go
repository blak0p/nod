package runner

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"nod/core/protocol"
)

// skipOnWindows skips a test of Unix-only behaviour.
func skipOnWindows(t *testing.T, reason string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("unix-only: " + reason)
	}
}

// pick returns the command valid in the host's default shell: /bin/sh
// syntax by default, PowerShell syntax on Windows.
func pick(unix, windows string) string {
	if runtime.GOOS == "windows" {
		return windows
	}
	return unix
}

// lines normalizes Windows CRLF line ends.
func lines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

func run(t *testing.T, req protocol.Request) protocol.Response {
	t.Helper()
	if req.Version == 0 {
		req.Version = protocol.Version
	}
	return Run(context.Background(), req)
}

func TestRunReturnsOutputAndOK(t *testing.T) {
	res := run(t, protocol.Request{Command: pick("echo hello; echo oops >&2", "echo hello; [Console]::Error.WriteLine('oops')")})
	if !res.OK || res.ExitCode != 0 || res.Error != "" {
		t.Fatalf("unexpected response: %+v", res)
	}
	if lines(res.Output) != "hello\noops\n" {
		t.Fatalf("output = %q", res.Output)
	}
	if res.Version != protocol.Version {
		t.Fatalf("version = %d", res.Version)
	}
}

func TestRunReportsExitCode(t *testing.T) {
	res := run(t, protocol.Request{Command: "echo failing; exit 3"})
	if res.OK || res.ExitCode != 3 || lines(res.Output) != "failing\n" || res.Error != "" {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestRunInjectsSecretsAsEnvAndRedactsThem(t *testing.T) {
	res := run(t, protocol.Request{
		Command: pick(`test "$API_TOKEN" = "tok-12345" && echo "using $API_TOKEN"`, `if ($env:API_TOKEN -eq 'tok-12345') { echo "using $env:API_TOKEN" } else { exit 1 }`),
		Secrets: map[string]string{"API_TOKEN": "tok-12345"},
	})
	if !res.OK || lines(res.Output) != "using [REDACTED]\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestRunRedactsSecretPrintedByFailingCommand(t *testing.T) {
	res := run(t, protocol.Request{
		Command: pick(`echo "error: bad password $DB_PASS" >&2; exit 1`, `[Console]::Error.WriteLine("error: bad password $env:DB_PASS"); exit 1`),
		Secrets: map[string]string{"DB_PASS": "hunter2-db"},
	})
	if res.OK || res.ExitCode != 1 {
		t.Fatalf("unexpected response: %+v", res)
	}
	if strings.Contains(res.Output, "hunter2-db") || lines(res.Output) != "error: bad password [REDACTED]\n" {
		t.Fatalf("output leaked or wrong: %q", res.Output)
	}
}

func TestRunDoesNotLeakSecretsToCommandStdin(t *testing.T) {
	skipOnWindows(t, "cat reads stdin; PowerShell cat is Get-Content")
	res := run(t, protocol.Request{Command: "cat", Secrets: map[string]string{"S": "value-xyz"}})
	if !res.OK || res.Output != "" {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestRunUsesCwd(t *testing.T) {
	dir := t.TempDir()
	res := run(t, protocol.Request{Command: pick("pwd", "(Get-Location).Path"), Cwd: dir})
	want, _ := filepath.EvalSymlinks(dir)
	if runtime.GOOS == "windows" {
		// Short (8.3) and long spellings of one directory are the same directory.
		got, err := os.Stat(strings.TrimSpace(res.Output))
		w, _ := os.Stat(dir)
		if !res.OK || err != nil || !os.SameFile(got, w) {
			t.Fatalf("unexpected response: %+v (want %s)", res, dir)
		}
		return
	}
	if !res.OK || strings.TrimSpace(res.Output) != want {
		t.Fatalf("unexpected response: %+v (want %s)", res, want)
	}
}

func TestRunRejectsInvalidRequestWithoutRunning(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	res := Run(context.Background(), protocol.Request{Version: 9, Command: "touch " + marker})
	if res.OK || res.ExitCode != -1 || res.Error != "unsupported protocol version 9 (this nod speaks 1)" {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("command ran despite invalid request")
	}
}

func TestRunTimesOut(t *testing.T) {
	res := run(t, protocol.Request{Command: pick("echo started; sleep 5", "echo started; Start-Sleep 5"), TimeoutSeconds: 1})
	if res.OK || res.Error != "command timed out after 1s" || lines(res.Output) != "started\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestRunTruncatesLongOutputKeepingTail(t *testing.T) {
	skipOnWindows(t, "head/tr pipeline and exact LF byte accounting")
	res := run(t, protocol.Request{Command: "head -c 200000 /dev/zero | tr '\\0' a; echo END"})
	if !res.OK || !res.Truncated || len(res.Output) != MaxOutputBytes || !strings.HasSuffix(res.Output, "END\n") {
		t.Fatalf("unexpected: ok=%v truncated=%v len=%d", res.OK, res.Truncated, len(res.Output))
	}
}

func TestRunReportsMissingCwd(t *testing.T) {
	res := run(t, protocol.Request{Command: "true", Cwd: "/nonexistent/nod-dir"})
	if res.OK || res.ExitCode != -1 || !strings.HasPrefix(res.Error, "could not start command:") {
		t.Fatalf("unexpected response: %+v", res)
	}
}
