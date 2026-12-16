package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"nod/core/protocol"
)

// fakePromptOpts configures the fake prompt program used by the collect
// tests: it logs its argv, prints value as its first stdout line (only when
// exitCode is 0) and exits with exitCode.
type fakePromptOpts struct {
	value    string
	exitCode int
	delay    string // sleep(1) argument before answering, e.g. "2"
}

// setFakePrompt installs a fake prompt program via NOD_ASKPASS_PROGRAM and
// returns the path of the file its argv is logged to.
func setFakePrompt(t *testing.T, o fakePromptOpts) string {
	t.Helper()
	skipOnWindows(t, "the fake prompt program is a /bin/sh script")
	dir := t.TempDir()
	log := filepath.Join(dir, "argv.log")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" >> %s\n", shellQuote(log))
	if o.delay != "" {
		script += "sleep " + o.delay + "\n"
	}
	if o.value != "" {
		script += "printf '%s\\n' " + shellQuote(o.value) + "\n"
	}
	if o.exitCode != 0 {
		script += "exit " + strconv.Itoa(o.exitCode) + "\n"
	}
	p := filepath.Join(dir, "fake-prompt")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NOD_ASKPASS_PROGRAM", p)
	return log
}

func readArgvLog(t *testing.T, log string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("prompt program was never invoked: %v", err)
	}
	return string(data)
}

// shellQuote single-quotes s for /bin/sh (the fake prompt programs are
// shell scripts).
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func TestRunCollectsSecretInjectsItAndRedactsIt(t *testing.T) {
	log := setFakePrompt(t, fakePromptOpts{value: "collected-tok-42"})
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
	// The prompt must show which secret is asked and for which command.
	argv := readArgvLog(t, log)
	if !strings.Contains(argv, "API_TOKEN") || !strings.Contains(argv, "using $API_TOKEN") {
		t.Fatalf("prompt did not name the secret and the command: %q", argv)
	}
}

func TestRunRedactsCollectedSecretPrintedByFailingCommand(t *testing.T) {
	setFakePrompt(t, fakePromptOpts{value: "collected-db-pass"})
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

func TestRunCancelledPromptDoesNotRunCommand(t *testing.T) {
	log := setFakePrompt(t, fakePromptOpts{exitCode: 1})
	marker := filepath.Join(t.TempDir(), "ran")
	res := run(t, protocol.Request{
		Command: "touch " + marker,
		Secrets: []string{"TOKEN"},
	})
	if res.OK || res.ExitCode != -1 {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("command ran despite cancelled prompt")
	}
	// The generic prompt contract has no deny of its own: a program that
	// exits non-zero (the user cancelling it) is a window that could not be
	// delivered, reported as window_unavailable and naming the secret.
	if !strings.Contains(res.Error, "TOKEN") || !strings.Contains(res.Error, "window could not be opened") {
		t.Fatalf("error does not report the failed window: %q", res.Error)
	}
	if res.ErrorCode != protocol.CodeWindowUnavailable {
		t.Fatalf("error_code = %q, want %q", res.ErrorCode, protocol.CodeWindowUnavailable)
	}
	readArgvLog(t, log) // the prompt was reached before the cancel
}

func TestRunEmptyPromptValueDoesNotRunCommand(t *testing.T) {
	setFakePrompt(t, fakePromptOpts{value: "", exitCode: 0})
	marker := filepath.Join(t.TempDir(), "ran")
	res := run(t, protocol.Request{
		Command: "touch " + marker,
		Secrets: []string{"TOKEN"},
	})
	if res.OK || res.ExitCode != -1 {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("command ran despite empty prompt value")
	}
	if !strings.Contains(res.Error, "empty") {
		t.Fatalf("error does not report the empty value: %q", res.Error)
	}
	// An empty value is the terminal fallback's deny: nothing was approved.
	if res.ErrorCode != protocol.CodeDenied {
		t.Fatalf("error_code = %q, want %q", res.ErrorCode, protocol.CodeDenied)
	}
}

func TestRunPromptFailureDoesNotRunCommand(t *testing.T) {
	setFakePrompt(t, fakePromptOpts{exitCode: 2})
	marker := filepath.Join(t.TempDir(), "ran")
	res := run(t, protocol.Request{
		Command: "touch " + marker,
		Secrets: []string{"TOKEN"},
	})
	if res.OK || res.ExitCode != -1 {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("command ran despite prompt failure")
	}
	if !strings.Contains(res.Error, "TOKEN") {
		t.Fatalf("error does not name the secret: %q", res.Error)
	}
}

func TestRunMissingPromptProgramFailsWithoutRunning(t *testing.T) {
	t.Setenv("NOD_ASKPASS_PROGRAM", filepath.Join(t.TempDir(), "no-such-prompt"))
	marker := filepath.Join(t.TempDir(), "ran")
	res := run(t, protocol.Request{
		Command: "touch " + marker,
		Secrets: []string{"TOKEN"},
	})
	if res.OK || res.ExitCode != -1 {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("command ran despite missing prompt program")
	}
	if !strings.Contains(res.Error, "not found") {
		t.Fatalf("error does not report the missing program: %q", res.Error)
	}
	// No dialog could open: the outcome is window_unavailable.
	if res.ErrorCode != protocol.CodeWindowUnavailable {
		t.Fatalf("error_code = %q, want %q", res.ErrorCode, protocol.CodeWindowUnavailable)
	}
}

// A request without secrets and without sudo never launches a prompt: the
// runner runs it as-is (the plain-command refusal lives in the core command,
// which rejects it before the runner).
func TestRunRequestWithoutSecretsOrSudoNeverLaunchesPrompt(t *testing.T) {
	log := setFakePrompt(t, fakePromptOpts{value: "should-not-happen"})
	res := run(t, protocol.Request{
		Command: "echo hi",
	})
	if !res.OK || res.Output != "hi\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("prompt program was launched for a request without values to collect")
	}
}

// The request's timeout_seconds bounds only the command: the time the human
// takes in the approval dialog is not taken from it.
func TestRunSlowApprovalDoesNotSpendTheCommandTimeout(t *testing.T) {
	setFakePrompt(t, fakePromptOpts{value: "tok", delay: "2"})
	res := run(t, protocol.Request{
		Command:        `test -n "$TOKEN" && echo ran`,
		Secrets:        []string{"TOKEN"},
		TimeoutSeconds: 1,
	})
	if !res.OK || res.Output != "ran\n" {
		t.Fatalf("a 2s approval used up the 1s command timeout: %+v", res)
	}
}

// The approval dialog has its own fixed limit: an unanswered dialog times out
// and nothing runs.
func TestRunUnansweredApprovalTimesOutOnItsOwnLimit(t *testing.T) {
	old := promptTimeout
	promptTimeout = 500 * time.Millisecond
	t.Cleanup(func() { promptTimeout = old })
	marker := filepath.Join(t.TempDir(), "ran")
	setFakePrompt(t, fakePromptOpts{value: "tok", delay: "5"})
	res := run(t, protocol.Request{
		Command:        "touch " + shellQuote(marker),
		Secrets:        []string{"TOKEN"},
		TimeoutSeconds: 60,
	})
	if res.OK || res.Error != "secret TOKEN: prompt timed out" || res.ErrorCode != protocol.CodeTimeout {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the command ran without an approval")
	}
}
