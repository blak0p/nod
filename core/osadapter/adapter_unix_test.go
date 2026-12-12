//go:build !windows

package osadapter

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// S1/S2: each unix platform gets its own adapter, which reports its platform.
func TestAdapterForUnixPlatforms(t *testing.T) {
	for _, p := range []Platform{PlatformLinux, PlatformDarwin, PlatformWSL} {
		a := AdapterFor(p)
		if a.Platform() != p {
			t.Errorf("AdapterFor(%q).Platform() = %q, want %q", p, a.Platform(), p)
		}
	}
}

// S2: unix commands run through /bin/sh, unchanged.
func TestUnixShellArgv(t *testing.T) {
	argv, err := AdapterFor(PlatformLinux).ShellArgv("echo hi")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/bin/sh", "-c", "echo hi"}; !reflect.DeepEqual(argv, want) {
		t.Fatalf("ShellArgv = %q, want %q", argv, want)
	}
}

// S2: a cancelled command is killed as a whole process tree (own process
// group, group kill).
func TestUnixConfigureProcessKillsWholeTree(t *testing.T) {
	cmd := exec.Command("true")
	if _, err := AdapterFor(PlatformLinux).ConfigureProcess(cmd); err != nil {
		t.Fatal(err)
	}
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
		t.Fatalf("command must run in its own process group, attr: %+v", cmd.SysProcAttr)
	}
	if cmd.Cancel == nil {
		t.Fatal("cancel must kill the whole process tree")
	}
}

// S1: the windows platform has no adapter on unix builds; every operation
// fails with the clear not-supported error instead.
func TestWindowsPlatformIsNotSupportedOnUnixBuilds(t *testing.T) {
	a := AdapterFor(PlatformWindows)
	want := "nod: Windows is not supported yet"
	if _, err := a.ShellArgv("echo hi"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("ShellArgv error = %v, want it to say %q", err, want)
	}
	if _, _, _, err := a.Elevate(context.Background(), true, []string{"/bin/sh", "-c", "true"}, "pw"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Elevate error = %v, want it to say %q", err, want)
	}
	if _, err := a.PromptCandidates(func(string) string { return "" }); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("PromptCandidates error = %v, want it to say %q", err, want)
	}
	if _, err := a.ConfigureProcess(exec.Command("true")); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("ConfigureProcess error = %v, want it to say %q", err, want)
	}
}

// processAlive reports whether pid is a running process. A zombie (killed but
// not yet reaped, e.g. reparented to a container PID 1 that never reaps) is
// dead: on Linux /proc/<pid>/stat state Z, or a missing entry, means dead.
// Elsewhere kill(pid, 0) decides.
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
	return syscall.Kill(pid, 0) == nil
}

// R3-kill-untested: cancelling a command started through the unix adapter
// kills the whole process tree — the shell and the child (grandchild of the
// test) it spawned — not just the direct child.
func TestUnixConfigureProcessKillsWholeTreeBehaviour(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 30 & echo $! > "+shellQuote(pidFile)+"; wait")
	if _, err := AdapterFor(PlatformLinux).ConfigureProcess(cmd); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	// Wait until the shell has written its child's pid.
	var childPID int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && childPID == 0 {
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
				childPID = pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if childPID == 0 {
		t.Fatal("the child process never started")
	}

	cancel()
	_ = cmd.Wait()

	gone := func(pid int) bool {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if !processAlive(pid) {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}
	if !gone(childPID) {
		t.Errorf("the grandchild process %d survived the cancel", childPID)
	}
	if !gone(cmd.Process.Pid) {
		t.Errorf("the shell process %d survived the cancel", cmd.Process.Pid)
	}
}

// S7/S12: the default prompt program chain, pinned by platform, so the tests
// pass on any host. (Moved from core/prompt with the code.)
func TestDefaultCandidates(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cases := []struct {
		name     string
		platform Platform
		env      map[string]string
		want     []string
	}{
		{"darwin", PlatformDarwin, map[string]string{"DISPLAY": ":0"}, []string{"osascript"}},
		{"kde", PlatformLinux, map[string]string{"WAYLAND_DISPLAY": "w", "XDG_CURRENT_DESKTOP": "KDE"}, []string{"pinentry", "kdialog", "zenity", "systemd-ask-password"}},
		{"gnome x11", PlatformLinux, map[string]string{"DISPLAY": ":0", "XDG_CURRENT_DESKTOP": "ubuntu:GNOME"}, []string{"pinentry", "zenity", "kdialog", "systemd-ask-password"}},
		{"headless", PlatformLinux, map[string]string{}, []string{"zenity", "kdialog", "systemd-ask-password"}},
		{"wsl runs the linux chain", PlatformWSL, map[string]string{"DISPLAY": ":0", "XDG_CURRENT_DESKTOP": "ubuntu:GNOME"}, []string{"pinentry", "zenity", "kdialog", "systemd-ask-password"}},
	}
	for _, c := range cases {
		if got := defaultCandidates(c.platform, env(c.env)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: candidates = %v, want %v", c.name, got, c.want)
		}
	}
}

// T7 (split-nod-tools): an elevated command shares sudo's process group but
// runs as root, so nod cannot signal it and sudo does not relay a group
// signal. A cancel kills the group as root through the same sudo -A.
func TestUnixConfigureProcessKillsElevatedGroupAsRoot(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "kill.log")
	fake := filepath.Join(dir, "sudo")
	script := "#!/bin/sh\nshift\nif [ \"$1\" = kill ]; then printf '%s ' \"$@\" > " + shellQuote(log) + "; fi\nexec \"$@\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, fake, "-A", "/bin/sh", "-c", "sleep 30")
	if _, err := AdapterFor(PlatformLinux).ConfigureProcess(cmd); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	_ = cmd.Wait()
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("the cancel did not kill the group through sudo -A: %v", err)
	}
	if want := "kill -KILL -- -" + strconv.Itoa(cmd.Process.Pid) + " "; string(b) != want {
		t.Fatalf("root kill argv = %q, want %q", b, want)
	}
}

// T7 review R3/R4: when the root kill fails, the plain group kill can still
// "succeed" against sudo alone and orphan the root command, so the failure is
// reported (the runner turns it into "it may still be running").
func TestUnixConfigureProcessReportsFailedRootKill(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "sudo")
	script := "#!/bin/sh\nshift\nif [ \"$1\" = kill ]; then echo 'sudo: no askpass' >&2; exit 1; fi\nexec \"$@\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, fake, "-A", "/bin/sh", "-c", "sleep 30")
	report, err := AdapterFor(PlatformLinux).ConfigureProcess(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	_ = cmd.Wait()
	if report == nil {
		t.Fatal("a failed root kill must be reportable")
	}
	if kerr := report(); kerr == nil || !strings.Contains(kerr.Error(), "root kill through sudo failed") {
		t.Fatalf("report() = %v, want the failed root kill", kerr)
	}
}
