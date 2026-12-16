package runner

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"nod/core/protocol"
	"nod/core/redact"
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
	// v2 required fields: tests that do not care about the reason, the
	// adapter or the cwd get a valid default (the validation itself is
	// tested in the protocol package and in the dedicated cases below).
	if req.Reason == "" {
		req.Reason = "test reason"
	}
	if req.Adapter.Name == "" {
		req.Adapter = protocol.Adapter{Name: "test-adapter", Version: "0.0.0"}
	}
	if req.Cwd == "" {
		req.Cwd = t.TempDir()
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
	skipOnWindows(t, "values are collected through the fake prompt program, a /bin/sh script")
	setFakePrompt(t, fakePromptOpts{value: "tok-12345"})
	res := run(t, protocol.Request{
		Command: `test "$API_TOKEN" = "tok-12345" && echo "using $API_TOKEN"`,
		Secrets: []string{"API_TOKEN"},
	})
	if !res.OK || lines(res.Output) != "using [REDACTED:API_TOKEN]\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestRunRedactsSecretPrintedByFailingCommand(t *testing.T) {
	skipOnWindows(t, "values are collected through the fake prompt program, a /bin/sh script")
	setFakePrompt(t, fakePromptOpts{value: "hunter2-db"})
	res := run(t, protocol.Request{
		Command: `echo "error: bad password $DB_PASS" >&2; exit 1`,
		Secrets: []string{"DB_PASS"},
	})
	if res.OK || res.ExitCode != 1 {
		t.Fatalf("unexpected response: %+v", res)
	}
	if strings.Contains(res.Output, "hunter2-db") || lines(res.Output) != "error: bad password [REDACTED:DB_PASS]\n" {
		t.Fatalf("output leaked or wrong: %q", res.Output)
	}
}

func TestRunDoesNotLeakSecretsToCommandStdin(t *testing.T) {
	skipOnWindows(t, "cat reads stdin, and the fake prompt program is a /bin/sh script")
	setFakePrompt(t, fakePromptOpts{value: "value-xyz"})
	res := run(t, protocol.Request{Command: "cat", Secrets: []string{"S"}})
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
	res := Run(context.Background(), protocol.Request{
		Version: 9,
		Adapter: protocol.Adapter{Name: "test-adapter", Version: "0.0.0"},
		Reason:  "test reason",
		Command: "touch " + marker,
		Cwd:     t.TempDir(),
		Secrets: []string{"TOKEN"},
	})
	if res.OK || res.ExitCode != -1 || res.Error != "unsupported protocol version 9 (this nod speaks 2)" || res.ErrorCode != protocol.CodeInvalidRequest {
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

// S4: redaction runs before the cut, so a value straddling the cut never
// leaves its tail in the output; and when the capture already lost its head,
// a partial value at the start is removed.
func TestFinishRedactsBeforeCutAndStripsCutHead(t *testing.T) {
	vals := []redact.Secret{{Name: "GITHUB_TOKEN", Value: "abcdefgh12345678"}}
	captured := "abcdefgh12345678" + strings.Repeat("y", MaxOutputBytes-6)
	out, truncated := finish(captured, false, vals)
	if !truncated || len(out) != MaxOutputBytes || strings.Contains(out, "5678") {
		t.Fatalf("finish leaked the value tail or cut wrong: truncated=%v len=%d head=%q", truncated, len(out), out[:20])
	}
	out, truncated = finish("12345678 tail\n", true, vals)
	if !truncated || out != " tail\n" {
		t.Fatalf("finish(cut head) = %q, %v; want %q, true", out, truncated, " tail\n")
	}
}
