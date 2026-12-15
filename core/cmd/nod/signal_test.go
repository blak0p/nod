package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

// processAlive reports whether pid is a running process. A zombie (killed but
// not yet reaped, e.g. reparented to a container PID 1 that never reaps) is
// dead: on Linux /proc/<pid>/stat state Z, or a missing entry, means dead.
// Elsewhere signal 0 decides.
func processAlive(pid int) bool {
	if runtime.GOOS == "linux" {
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return false
		}
		// Format: pid (comm) S ...; comm may hold spaces and parens, so the
		// state is the first field after the last ')'.
		i := strings.LastIndexByte(string(b), ')')
		if i < 0 || i+2 >= len(b) {
			return false
		}
		return b[i+2] != 'Z'
	}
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
			// The core collects the secret through the prompt program;
			// the fake one answers at once, so the command starts without
			// a human and the signal can land while it runs.
			prompt := filepath.Join(dir, "fake-prompt")
			if err := os.WriteFile(prompt, []byte("#!/bin/sh\nprintf '%s\\n' x\n"), 0o755); err != nil {
				t.Fatal(err)
			}

			cmd := exec.Command(bin, "exec")
			cmd.Env = append(os.Environ(), "NOD_ASKPASS_PROGRAM="+prompt)
			// A secrets field keeps the request acceptable to nod (a plain
			// command is refused); the command itself needs no secret.
			cmd.Stdin = strings.NewReader(`{"version":2,"adapter":{"name":"test-adapter","version":"0.0.0"},"reason":"signal test","command":"sleep 300 & echo $! > ` + shellQuote(pidfile) + `; wait","cwd":"` + dir + `","secrets":["TOKEN"]}`)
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
