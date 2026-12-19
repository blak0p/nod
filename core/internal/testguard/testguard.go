// Package testguard keeps the core's test binaries away from real approval
// windows and dialogs. A test that reaches runner.Run, prompt.CollectApproval
// or `nod exec` would otherwise open a real window on the developer's
// desktop.
//
// Install is called first in a package's TestMain. It replaces the webview
// opener with a fake, neutralizes the display environment, and puts tripwire
// programs named like the old system dialogs (zenity, kdialog, pinentry,
// osascript, powershell...) first on PATH: the core no longer runs any of
// them (S9), and Called reports the ones that ran.
package testguard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"nod/core/window"
)

// Programs is every system dialog program name the removed chain used to
// pick. They stay as tripwires on PATH so a reintroduced fallback is caught.
var Programs = []string{
	"pinentry", "zenity", "kdialog", "systemd-ask-password", "osascript",
	"powershell", "powershell.exe", "pwsh",
}

// Password is what the fake window answers to every masked field.
const Password = "fake-test-password"

// tripwire is what every fake dialog program runs: the core has no code path
// that launches a system dialog (S9), so any call is a bug. The program
// records its own name and fails, so nothing is ever drawn or answered.
const tripwire = `#!/bin/sh
printf '%s\n' "$(basename "$0")" >> "$(dirname "$0")/called"
exit 1
`

// Called lists the dialog programs that were executed in this process since
// Install (always empty while the core is correct).
func Called() []string {
	if Dir == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(Dir, "called"))
	if err != nil {
		return nil
	}
	return strings.Fields(string(b))
}

// FakeWindow is the opener tests get instead of the real webview: it
// approves with Password for every masked field and draws nothing.
func FakeWindow(_ context.Context, p window.Page) (window.Result, error) {
	values := make([]string, len(p.Fields))
	for i := range values {
		values[i] = Password
	}
	return window.Result{Approved: true, Values: values}, nil
}

// Dir is the fake dialog directory of this process, empty before Install.
var Dir string

// Install guards the test binary and returns the cleanup to run before exit.
// It exits the process with status 1 on any failure, so a filtered
// `go test -run` is guarded as well as a full run.
func Install() (cleanup func()) {
	fail := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, "testguard: "+format+"\n", a...)
		os.Exit(1)
	}
	// No graphical session, no D-Bus session, no inherited override.
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS", "WAYLAND_SOCKET", "NOD_ASKPASS_PROGRAM", "SUDO_ASKPASS"} {
		os.Unsetenv(k)
	}
	os.Setenv("XDG_SESSION_TYPE", "tty")
	// The approval window is the webview: tests get a fake opener (the real
	// one also refuses to run inside a test binary).
	window.Open = FakeWindow
	if runtime.GOOS == "windows" {
		// The dialog is powershell.exe, which the tests never reach: they
		// skip every path that would (their fake programs are /bin/sh).
		return func() {}
	}
	dir, err := os.MkdirTemp("", "nod-fake-dialog-")
	if err != nil {
		fail("%v", err)
	}
	cleanup = func() { os.RemoveAll(dir) }
	for _, name := range Programs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(tripwire), 0o755); err != nil {
			cleanup()
			fail("%v", err)
		}
	}
	Dir = dir
	os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := Check(); err != nil {
		cleanup()
		fail("%v", err)
	}
	return cleanup
}

// Check reports the first dialog program that resolves outside the fake dir.
func Check() error {
	if runtime.GOOS == "windows" {
		return nil
	}
	if Dir == "" {
		return fmt.Errorf("fake dialog directory not installed")
	}
	for _, name := range Programs {
		path, err := exec.LookPath(name)
		if err != nil || !strings.HasPrefix(path, Dir+string(os.PathSeparator)) {
			return fmt.Errorf("dialog program %s resolves to %q (%v), want the fake in %s", name, path, err, Dir)
		}
	}
	return nil
}
