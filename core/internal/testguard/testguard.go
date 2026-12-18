// Package testguard keeps the core's test binaries away from real approval
// and password dialogs. A test that reaches runner.Run, prompt.Collect or
// `nod exec` would otherwise open a real window on the developer's desktop
// (pinentry, zenity, kdialog, systemd-ask-password, osascript, powershell).
//
// Install is called first in a package's TestMain. It puts fake dialog
// programs first on PATH, neutralizes the display environment and fails when
// any program of the dialog chain still resolves outside the fake directory.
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

// Programs is every dialog program name the prompt chain can pick.
var Programs = []string{
	"pinentry", "zenity", "kdialog", "systemd-ask-password", "osascript",
	"powershell", "powershell.exe", "pwsh",
}

// Password is what the fake dialogs answer to every masked field.
const Password = "fake-test-password"

// fakeDialog answers deterministically: a `--forms` call (zenity approval)
// gets one Password per --add-password, tab separated; anything else gets one
// Password line. Nothing is drawn.
const fakeDialog = `#!/bin/sh
n=0
forms=0
for a in "$@"; do
  case "$a" in
    --forms) forms=1 ;;
    --add-password*) n=$((n+1)) ;;
  esac
done
if [ "$forms" = 1 ] && [ "$n" -gt 0 ]; then
  i=0
  while [ "$i" -lt "$n" ]; do
    [ "$i" -gt 0 ] && printf '\t'
    printf '%s' ` + "'" + Password + "'" + `
    i=$((i+1))
  done
  printf '\n'
else
  printf '%s\n' ` + "'" + Password + "'" + `
fi
`

// fakeWindow is the opener tests get instead of the real webview: it
// approves with Password for every masked field and draws nothing.
func fakeWindow(_ context.Context, p window.Page) (window.Result, error) {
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
	window.Open = fakeWindow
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
		if err := os.WriteFile(filepath.Join(dir, name), []byte(fakeDialog), 0o755); err != nil {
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
