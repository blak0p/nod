package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nod/core/osadapter"
	"nod/core/protocol"
)

// killFailAdapter mimics a platform whose tree kill can fail (Windows: an
// unelevated taskkill denied against an elevated command, L7): cmd.Cancel
// fails and the process keeps running. The runner must surface that failure
// instead of hiding it behind the timeout/cancel outcome.
type killFailAdapter struct{}

func (killFailAdapter) Platform() osadapter.Platform { return osadapter.PlatformWindows }

func (killFailAdapter) ShellArgv(command string) ([]string, error) {
	return []string{"/bin/sh", "-c", command}, nil
}

func (killFailAdapter) ConfigureProcess(cmd *exec.Cmd) (func() error, error) {
	cmd.Cancel = func() error { return nil }
	return func() error { return errors.New("taskkill: Access is denied.") }, nil
}

func (killFailAdapter) Elevate(_ context.Context, _ bool, argv []string, _ string) ([]string, func(), []string, error) {
	return argv, func() {}, nil, nil
}

func (killFailAdapter) CollectsSudoPassword() bool { return false }

func (killFailAdapter) PromptCandidates(func(string) string) ([]string, error) {
	return nil, nil
}

func (killFailAdapter) PromptArgv(string, string, string, func(string) string) ([]string, []string, bool) {
	return nil, nil, false
}

// S4/L7: a timeout whose tree kill failed says the command may still be
// running, naming the kill reason — the timeout alone must not hide it.
func TestRunTimeoutWithFailedTreeKillSaysMayStillBeRunning(t *testing.T) {
	skipOnWindows(t, "the fake adapter runs commands through /bin/sh")
	t.Cleanup(osadapter.SetAdapter(killFailAdapter{}))
	res := Run(context.Background(), protocol.Request{
		Version: protocol.Version, Command: "sleep 30", TimeoutSeconds: 1,
		Adapter: protocol.Adapter{Name: "test-adapter", Version: "0.0.0"},
		Reason:  "test reason", Cwd: t.TempDir(),
	})
	want := "command timed out after 1s; could not stop the command (taskkill: Access is denied.); it may still be running"
	if res.Error != want {
		t.Fatalf("Error = %q, want exactly %q", res.Error, want)
	}
}

// S4/L7: a cancelled context whose tree kill failed says the command may
// still be running, naming the kill reason. The cancel lands while the
// command runs (an already-done context never starts a command at all).
func TestRunCancelWithFailedTreeKillSaysMayStillBeRunning(t *testing.T) {
	skipOnWindows(t, "the fake adapter runs commands through /bin/sh")
	t.Cleanup(osadapter.SetAdapter(killFailAdapter{}))
	marker := filepath.Join(t.TempDir(), "up")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(marker); err == nil {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	res := Run(ctx, protocol.Request{
		Version: protocol.Version, Command: "touch " + shellQuote(marker) + "; sleep 30",
		Adapter: protocol.Adapter{Name: "test-adapter", Version: "0.0.0"},
		Reason:  "test reason", Cwd: t.TempDir(),
	})
	for _, want := range []string{"may still be running", "taskkill: Access is denied."} {
		if res.OK || !strings.Contains(res.Error, want) {
			t.Fatalf("Error = %q, want it to contain %q", res.Error, want)
		}
	}
}

// S4/L7: the note says "elevated command" only when the request asked for
// elevation; otherwise it says "command".
func TestRunFailedTreeKillNoteDependsOnElevation(t *testing.T) {
	skipOnWindows(t, "the fake adapter runs commands through /bin/sh")
	t.Cleanup(osadapter.SetAdapter(killFailAdapter{}))
	res := Run(context.Background(), protocol.Request{
		Version: protocol.Version, Command: "sleep 30", TimeoutSeconds: 1, Sudo: true,
		Adapter: protocol.Adapter{Name: "test-adapter", Version: "0.0.0"},
		Reason:  "test reason", Cwd: t.TempDir(),
	})
	want := "command timed out after 1s; could not stop the elevated command (taskkill: Access is denied.); it may still be running"
	if res.Error != want {
		t.Fatalf("Error = %q, want exactly %q", res.Error, want)
	}
}

// PRESERVE: when the kill succeeds (or no kill failure is reported), the
// timeout error is unchanged: no "may still be running" claim.
func TestRunTimeoutWithSuccessfulKillIsUnchanged(t *testing.T) {
	skipOnWindows(t, "the fake adapter runs commands through /bin/sh")
	t.Cleanup(osadapter.SetAdapter(killSuccessAdapter{}))
	res := Run(context.Background(), protocol.Request{
		Version: protocol.Version, Command: "echo started; sleep 5", TimeoutSeconds: 1,
		Adapter: protocol.Adapter{Name: "test-adapter", Version: "0.0.0"},
		Reason:  "test reason", Cwd: t.TempDir(),
	})
	if res.Error != "command timed out after 1s" || res.Output != "started\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
}

// killSuccessAdapter reports no kill failure: the normal case, whose message
// must stay byte-identical (the unix adapter never reports one).
type killSuccessAdapter struct{ killFailAdapter }

func (killSuccessAdapter) ConfigureProcess(cmd *exec.Cmd) (func() error, error) {
	cmd.Cancel = func() error { return nil }
	return nil, nil
}

// The message builder: the note names the request elevated only when
// elevation was requested, and carries the kill reason verbatim.
func TestKillFailureNote(t *testing.T) {
	killErr := errors.New("taskkill: ERROR: Access is denied.")
	if got := killFailureNote(killErr, false); got != "; could not stop the command (taskkill: ERROR: Access is denied.); it may still be running" {
		t.Errorf("killFailureNote(false) = %q", got)
	}
	if got := killFailureNote(killErr, true); got != "; could not stop the elevated command (taskkill: ERROR: Access is denied.); it may still be running" {
		t.Errorf("killFailureNote(true) = %q", got)
	}
}
