//go:build windows

package osadapter

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
)

// windowsAdapter serves the windows platform: PowerShell runs the command,
// a process-tree kill covers cancel and timeout, sudo/gsudo elevates with
// the UAC confirmation (nod collects no password) and the native masked
// credential dialog collects secrets. Every decision is a pure function in
// windows.go, tested on any host; this file is only the exec glue.
type windowsAdapter struct{}

// AdapterFor returns the adapter for a detected platform. The windows build
// serves the windows platform with the real Windows adapter; every other
// platform stays not supported here.
func AdapterFor(p Platform) Adapter {
	if p == PlatformWindows {
		return windowsAdapter{}
	}
	return notSupportedAdapter{}
}

func (windowsAdapter) Platform() Platform { return PlatformWindows }

// ShellArgv runs the command through PowerShell: pwsh when it is on PATH,
// else powershell.exe.
func (windowsAdapter) ShellArgv(command string) ([]string, error) {
	return windowsShellArgv(exec.LookPath, command), nil
}

// ConfigureProcess kills the whole process tree on cancel or timeout. The
// stdlib cannot create Windows job objects, so cmd.Cancel runs
// `taskkill /T /F` on the direct child, which takes its whole tree with it;
// no new module dependency is needed. nod never invents elevation for the
// kill, so an unelevated taskkill may be denied against an elevated command:
// the failure is recorded and reported through the returned reporter, and
// the runner appends it to the timeout/cancel outcome — the command may
// still be running (R1-001/R4-001/R3-windows-taskkill-elevated, L7). When
// taskkill's exit code says the process was not found (128), it already
// exited and the kill is a success: nothing is reported. The decision is the
// exit code, never taskkill's output text — localized Windows renders the
// message in other languages, and a partial tree can mix an "Access is
// denied" line with a not-found line (S4 review advisory R1-001/R3-002).
// Cancel itself returns nil: the failure travels only
// through the reporter, so the runner's message never carries a wrapped exec
// error or a duplicate. The reporter is read after the command's Run returns,
// which happens after Cancel completes (exec hands the result over a
// channel), so no lock is needed.
func (windowsAdapter) ConfigureProcess(cmd *exec.Cmd) (func() error, error) {
	var killErr error
	cmd.Cancel = func() error {
		out, err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).CombinedOutput()
		if err == nil {
			return nil
		}
		exitCode := -1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
		if fail, failed := windowsTaskkillFailure(out, exitCode, err); failed {
			killErr = fail
		}
		return nil
	}
	return func() error { return killErr }, nil
}

// Elevate wraps the command with the platform's elevation tool for a sudo
// request: the Windows 11 built-in sudo when on PATH, else gsudo. nod
// collects no sudo password on Windows — the OS confirms the elevation
// through UAC — so password is deliberately unused and never enters the
// environment. Without a sudo request nothing changes and nothing fails;
// with a sudo request and neither tool installed the command is not run and
// the error names both tools.
func (windowsAdapter) Elevate(_ context.Context, sudo bool, argv []string, _ string) ([]string, func(), []string, error) {
	noop := func() {}
	if !sudo {
		return argv, noop, nil, nil
	}
	runArgv, err := windowsElevateArgv(exec.LookPath, argv)
	if err != nil {
		return argv, noop, nil, err
	}
	return runArgv, noop, nil, nil
}

// CollectsSudoPassword reports false: UAC confirms the elevation, so a sudo
// request on Windows never opens a password dialog.
func (windowsAdapter) CollectsSudoPassword() bool { return false }

// PromptCandidates returns the PowerShell programs that can show the native
// credential dialog. powershell.exe is the only default candidate: Windows
// PowerShell 5.1 (always present) shows the CredUI GUI, while pwsh 7 renders
// PromptForCredential as a console text prompt (S6 review advisory
// R3-001/R4); an explicit NOD_ASKPASS_PROGRAM naming pwsh is still honoured.
func (windowsAdapter) PromptCandidates(func(string) string) ([]string, error) {
	return windowsPromptCandidates(), nil
}

// PromptArgv runs the native masked credential dialog through PowerShell
// with the title and the prompt as environment data, never inside the
// script source. getenv is unused here: Windows processes need no WSLENV
// merge.
func (windowsAdapter) PromptArgv(program, title, prompt string, _ func(string) string) ([]string, []string, bool) {
	return windowsPromptArgv(program, title, prompt)
}
