//go:build !windows

package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"nod/core/osadapter"
	"nod/core/protocol"
)

// S4/PRESERVE: a cancelled context — an adapter cancelling a call signals the
// core, which cancels its context — produces a plain protocol cancel result
// when the tree kill succeeds, not "command failed: signal: killed". The
// command runs through the real unix adapter, whose cmd.Cancel kills the
// whole process group.
func TestRunCancelledContextReportsCancel(t *testing.T) {
	t.Cleanup(osadapter.SetAdapter(unixRealAdapter{}))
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
	if res.OK || res.ExitCode != -1 || res.Error != "command cancelled" || res.ErrorCode != protocol.CodeCancelled {
		t.Fatalf("unexpected response: %+v", res)
	}
}

// unixRealAdapter is the production unix behaviour, spelled out here so the
// test does not depend on which adapter the host detected: own process group,
// group kill on cancel.
type unixRealAdapter struct{ killFailAdapter }

func (unixRealAdapter) ConfigureProcess(cmd *exec.Cmd) (func() error, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return nil, nil
}
