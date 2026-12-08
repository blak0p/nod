//go:build windows

package osadapter

import (
	"context"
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
// no new module dependency is needed.
func (windowsAdapter) ConfigureProcess(cmd *exec.Cmd) error {
	cmd.Cancel = func() error {
		return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	}
	return nil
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
// credential dialog, in preference order.
func (windowsAdapter) PromptCandidates(func(string) string) ([]string, error) {
	return []string{"pwsh", "powershell.exe"}, nil
}

// PromptArgv runs the native masked credential dialog through PowerShell
// with the title and the prompt as environment data, never inside the
// script source.
func (windowsAdapter) PromptArgv(program, title, prompt string) ([]string, []string, bool) {
	return windowsPromptArgv(program, title, prompt)
}
