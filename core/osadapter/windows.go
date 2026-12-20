package osadapter

import (
	"errors"
	"fmt"
	"strings"
)

// This file holds every Windows decision the core makes — which shell runs
// the command, which tool elevates — as pure functions over an injected PATH lookup, so they are tested on any
// host. Only the exec/syscall glue lives behind the windows build tag.

// windowsShellArgv returns the program and arguments that run command
// through PowerShell: pwsh when it is on PATH, else powershell.exe.
func windowsShellArgv(lookPath func(string) (string, error), command string) []string {
	program := "powershell.exe"
	if _, err := lookPath("pwsh"); err == nil {
		program = "pwsh"
	}
	return []string{program, "-NoProfile", "-NonInteractive", "-Command", command}
}

// windowsTaskkillFailure reports a failed tree kill to the runner (L7): an
// unelevated taskkill can be denied against an elevated command (nod never
// invents elevation for the kill), so the failure must be visible. The
// reason is taskkill's combined output, trimmed — never just its exit
// status.
//
// The already-exited decision is made by taskkill's EXIT CODE, never by its
// text (S4 review advisory R1-001/R3-002): localized Windows renders "not
// found" in other languages, and a partial tree can mix an "Access is
// denied" line with a not-found line — matching the English text would hide
// the denial. Exit code 128 (process not found) alone means the process
// already exited: there is nothing left to stop, no failure is reported
// (failed=false) and the message must not claim the command may still be
// running. Any other failure is a kill failure.
func windowsTaskkillFailure(combined []byte, exitCode int, err error) (error, bool) {
	if exitCode == windowsTaskkillProcessNotFound {
		return nil, false
	}
	reason := strings.TrimSpace(string(combined))
	if reason == "" {
		reason = err.Error()
	}
	return fmt.Errorf("taskkill: %s", reason), true
}

// windowsTaskkillProcessNotFound is taskkill's exit code for "the process
// was not found": an already exited process is a successful kill.
const windowsTaskkillProcessNotFound = 128

// errNoWindowsElevation fails a sudo request before anything runs when
// neither elevation tool is installed. It names both tools and the Windows
// version each belongs to.
var errNoWindowsElevation = errors.New("Windows elevation needs sudo (the Windows 11 built-in) or gsudo (for Windows 10), but neither is on PATH")

// windowsElevationTool picks the elevation tool: the Windows 11 built-in
// sudo when it is on PATH, else gsudo.
func windowsElevationTool(lookPath func(string) (string, error)) (string, error) {
	if _, err := lookPath("sudo"); err == nil {
		return "sudo", nil
	}
	if _, err := lookPath("gsudo"); err == nil {
		return "gsudo", nil
	}
	return "", errNoWindowsElevation
}

// windowsElevateArgv wraps argv with the elevation tool, so the command runs
// elevated and the OS confirms it through UAC: nod collects no sudo password
// on Windows. The command's own argv stays untouched behind the tool.
func windowsElevateArgv(lookPath func(string) (string, error), argv []string) ([]string, error) {
	tool, err := windowsElevationTool(lookPath)
	if err != nil {
		return nil, err
	}
	return append([]string{tool}, argv...), nil
}
