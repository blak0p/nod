package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"nod/core/protocol"
)

// waitForPIDFile reads the grandchild pid the command writes, retrying until
// it appears or the deadline passes.
func waitForPIDFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("grandchild pid never appeared in %s", path)
	return 0
}

// processAlive reports whether pid exists (signal 0 probes without delivering).
func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

// TestExecSignalKillsProcessTree verifies the core is signal-aware: a SIGTERM
// (or SIGHUP) to `nod exec` cancels its context so the runner's existing
// cancel path kills the whole process tree — a background grandchild
// (`sleep 300 & … wait`) must not survive as an orphan — and the stdout
// response stays a well-formed protocol cancel result.
func TestExecSignalKillsProcessTree(t *testing.T) {
	// Unix-only shape: the orphan scenario and SIGTERM/SIGHUP delivery apply
	// to /bin/sh process groups. On Windows the tree kill is taskkill-based
	// and Console.ctrl handles interrupt; the signal shape does not apply.
	skipOnWindows(t, "SIGTERM/SIGHUP tree-kill shape is unix-only")

	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			bin := buildNod(t)
			dir := t.TempDir()
			pidfile := filepath.Join(dir, "pid")

			cmd := exec.Command(bin, "exec")
			cmd.Stdin = strings.NewReader(`{"version":1,"command":"sleep 300 & echo $! > ` + shellQuote(pidfile) + `; wait"}`)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
				_ = cmd.Wait()
			})

			pid := waitForPIDFile(t, pidfile)
			if !processAlive(pid) {
				t.Fatalf("grandchild %d is not running before the signal", pid)
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}

			// The grandchild must be gone within a few seconds.
			deadline := time.Now().Add(5 * time.Second)
			for processAlive(pid) && time.Now().Before(deadline) {
				time.Sleep(100 * time.Millisecond)
			}
			if processAlive(pid) {
				t.Fatalf("grandchild %d survived %s (orphaned)", pid, sig)
			}

			// The response on stdout is still a well-formed cancel result.
			done := make(chan protocol.Response, 1)
			go func() {
				var res protocol.Response
				dec := json.NewDecoder(stdout)
				_ = dec.Decode(&res)
				done <- res
			}()
			select {
			case res := <-done:
				if res.OK || res.ExitCode != -1 || !strings.Contains(res.Error, "cancelled") {
					t.Fatalf("unexpected response after %s: %+v", sig, res)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("no response after %s", sig)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("nod exited badly after %s: %v", sig, err)
			}
		})
	}
}