package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nod/core/protocol"
	"nod/core/window"
)

func TestRunCollectsSecretInjectsItAndRedactsIt(t *testing.T) {
	skipOnWindows(t, "the command is /bin/sh syntax")
	rec := setFakeWindow(t, fakeWindowOpts{value: "collected-tok-42"})
	res := run(t, protocol.Request{
		Command: `test "$API_TOKEN" = "collected-tok-42" && echo "using $API_TOKEN"`,
		Secrets: []string{"API_TOKEN"},
	})
	if !res.OK || res.ExitCode != 0 || res.Error != "" || res.Output != "using [REDACTED:API_TOKEN]\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
	if strings.Contains(res.Output, "collected-tok-42") {
		t.Fatalf("collected value leaked: %q", res.Output)
	}
	// The window must show which secret is asked and for which command.
	page := rec.last(t)
	if len(page.Fields) != 1 || page.Fields[0].Label != "API_TOKEN" || !strings.Contains(page.Command, "using $API_TOKEN") {
		t.Fatalf("window did not name the secret and the command: %+v", page)
	}
	if rec.calls() != 1 {
		t.Fatalf("%d windows opened, want 1", rec.calls())
	}
}

func TestRunRedactsCollectedSecretPrintedByFailingCommand(t *testing.T) {
	skipOnWindows(t, "the command is /bin/sh syntax")
	setFakeWindow(t, fakeWindowOpts{value: "collected-db-pass"})
	res := run(t, protocol.Request{
		Command: `echo "error: bad password $DB_PASS" >&2; exit 1`,
		Secrets: []string{"DB_PASS"},
	})
	if res.OK || res.ExitCode != 1 {
		t.Fatalf("unexpected response: %+v", res)
	}
	if strings.Contains(res.Output, "collected-db-pass") || res.Output != "error: bad password [REDACTED:DB_PASS]\n" {
		t.Fatalf("output leaked or wrong: %q", res.Output)
	}
}

// The sudo password collection is verified end to end in cmd/nod's tests:
// prepareSudo serves the password through the real `nod askpass` binary,
// which the in-package runner cannot stand in for.

// Deny, Esc and a closed window are the denied outcome and nothing runs.
func TestRunDeniedWindowDoesNotRunCommand(t *testing.T) {
	setFakeWindow(t, fakeWindowOpts{deny: true})
	marker := filepath.Join(t.TempDir(), "ran")
	res := run(t, protocol.Request{Command: "touch " + shellQuote(marker), Secrets: []string{"TOKEN"}})
	if res.OK || res.ExitCode != -1 || res.ErrorCode != protocol.CodeDenied {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("command ran despite the denial")
	}
}

// An empty value is a deny: nothing was approved.
func TestRunEmptyWindowValueDoesNotRunCommand(t *testing.T) {
	setFakeWindow(t, fakeWindowOpts{values: []string{""}})
	marker := filepath.Join(t.TempDir(), "ran")
	res := run(t, protocol.Request{Command: "touch " + shellQuote(marker), Secrets: []string{"TOKEN"}})
	if res.OK || res.ExitCode != -1 || res.ErrorCode != protocol.CodeDenied || !strings.Contains(res.Error, "empty") {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("command ran despite the empty value")
	}
}

// A window that cannot open (missing runtime, no display, any init failure)
// fails closed with window_unavailable, naming what to install, and nothing
// runs: there is no fallback approval (S7).
func TestRunWindowUnavailableFailsClosedWithoutRunning(t *testing.T) {
	setFakeWindow(t, fakeWindowOpts{err: errors.Join(window.ErrUnavailable, errors.New("libwebkit2gtk-4.1.so.0 missing; install webkit2gtk-4.1"))})
	marker := filepath.Join(t.TempDir(), "ran")
	res := run(t, protocol.Request{Command: "touch " + shellQuote(marker), Secrets: []string{"TOKEN"}})
	if res.OK || res.ExitCode != -1 || res.ErrorCode != protocol.CodeWindowUnavailable {
		t.Fatalf("unexpected response: %+v", res)
	}
	if !strings.Contains(res.Error, "window could not be opened") || !strings.Contains(res.Error, "webkit2gtk-4.1") {
		t.Fatalf("error does not report the failed window: %q", res.Error)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("command ran despite the failed window")
	}
}

// A window answering with the wrong number of values never approves.
func TestRunWindowWrongValueCountDoesNotRunCommand(t *testing.T) {
	for _, values := range [][]string{{"only-one"}, {"a", "b", "c"}} {
		setFakeWindow(t, fakeWindowOpts{values: values})
		marker := filepath.Join(t.TempDir(), "ran")
		res := run(t, protocol.Request{Command: "touch " + shellQuote(marker), Secrets: []string{"A", "B"}})
		if res.OK || res.ErrorCode != protocol.CodeWindowUnavailable {
			t.Fatalf("values %q: unexpected response: %+v", values, res)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("command ran despite a wrong value count")
		}
	}
}

// A request without secrets and without sudo never opens a window: the
// runner runs it as-is (the plain-command refusal lives in the core command,
// which rejects it before the runner).
func TestRunRequestWithoutSecretsOrSudoNeverOpensWindow(t *testing.T) {
	rec := setFakeWindow(t, fakeWindowOpts{value: "should-not-happen"})
	res := run(t, protocol.Request{Command: "echo hi"})
	if !res.OK || lines(res.Output) != "hi\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
	if rec.calls() != 0 {
		t.Fatal("a window opened for a request without values to collect")
	}
}

// The request's timeout_seconds bounds only the command: the time the human
// takes in the approval window is not taken from it.
func TestRunSlowApprovalDoesNotSpendTheCommandTimeout(t *testing.T) {
	skipOnWindows(t, "the command is /bin/sh syntax")
	setFakeWindow(t, fakeWindowOpts{value: "tok", delay: 1200 * time.Millisecond})
	res := run(t, protocol.Request{
		Command:        `test -n "$TOKEN" && echo ran`,
		Secrets:        []string{"TOKEN"},
		TimeoutSeconds: 1,
	})
	if !res.OK || res.Output != "ran\n" {
		t.Fatalf("a 1.2s approval used up the 1s command timeout: %+v", res)
	}
}

// The approval window has its own fixed limit: an unanswered window is
// closed through its context and nothing runs.
func TestRunUnansweredApprovalTimesOutOnItsOwnLimit(t *testing.T) {
	old := promptTimeout
	promptTimeout = 300 * time.Millisecond
	t.Cleanup(func() { promptTimeout = old })
	marker := filepath.Join(t.TempDir(), "ran")
	setFakeWindow(t, fakeWindowOpts{value: "tok", delay: 5 * time.Second})
	res := run(t, protocol.Request{
		Command:        "touch " + shellQuote(marker),
		Secrets:        []string{"TOKEN"},
		TimeoutSeconds: 60,
	})
	if res.OK || res.ErrorCode != protocol.CodeTimeout {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the command ran without an approval")
	}
}

// An adapter cancelling the call closes the window and reports a cancel.
func TestRunCancelledWhileWindowOpenReportsCancel(t *testing.T) {
	setFakeWindow(t, fakeWindowOpts{value: "tok", delay: 5 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	marker := filepath.Join(t.TempDir(), "ran")
	res := Run(ctx, protocol.Request{
		Version: protocol.Version, Reason: "r", Adapter: protocol.Adapter{Name: "a", Version: "1"},
		Command: "touch " + shellQuote(marker), Cwd: t.TempDir(), Secrets: []string{"TOKEN"},
	})
	if res.OK || res.ErrorCode != protocol.CodeCancelled {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the command ran after a cancel")
	}
}
