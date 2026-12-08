package osadapter

import (
	"errors"
	"fmt"
	"strings"
)

// This file holds every Windows decision the core makes — which shell runs
// the command, which tool elevates, how the credential dialog is launched —
// as pure functions over an injected PATH lookup, so they are tested on any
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
// reason is taskkill's combined output, trimmed — never just its exit status.
// When taskkill says the process is not found, the process already exited:
// there is nothing left to stop, no failure is reported (failed=false) and
// the message must not claim the command may still be running.
func windowsTaskkillFailure(combined []byte, err error) (error, bool) {
	if windowsTaskkillProcessGone(string(combined)) {
		return nil, false
	}
	reason := strings.TrimSpace(string(combined))
	if reason == "" {
		reason = err.Error()
	}
	return fmt.Errorf("taskkill: %s", reason), true
}

// windowsTaskkillProcessGone reports whether taskkill's output says the
// process was already gone ("not found", case-insensitively): an already
// exited process is a successful kill, not a failure.
func windowsTaskkillProcessGone(combined string) bool {
	return strings.Contains(strings.ToLower(combined), "not found")
}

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

// windowsCredentialDialogScript is the fixed PowerShell source of the
// native masked credential dialog (CredUI through
// $Host.UI.PromptForCredential). The title and the prompt travel as
// environment data (NOD_PROMPT_TITLE, NOD_PROMPT_TEXT), never inside this
// source, so no text can add a command. The user name is the fixed `nod`
// with a read-only field — the dialog never shows an empty editable
// user-name field. The call uses the six-argument PromptForCredential
// overload (caption, message, userName, targetName, allowedCredentialTypes,
// options): PSHostUserInterface has no other overload accepting options, a
// shorter call throws and the catch would turn every dialog into a cancel.
// A cancelled dialog (or a failed prompt) exits non-zero; the value is the
// first line of stdout.
//
// The dialog must run WITHOUT -NonInteractive: PowerShell refuses host
// prompts ($Host.UI.PromptForCredential) in NonInteractive mode, which
// would turn every dialog into a cancel, and pwsh 7 renders
// PromptForCredential as a console text prompt, not a GUI. The shell
// execution path (S4) keeps -NonInteractive.
const windowsCredentialDialogScript = "$ErrorActionPreference = 'Stop'\n" +
	"try {\n" +
	"  $cred = $Host.UI.PromptForCredential($env:NOD_PROMPT_TITLE, $env:NOD_PROMPT_TEXT, 'nod', '', [System.Management.Automation.PSCredentialTypes]::Generic, [System.Management.Automation.PSCredentialUIOptions]::ReadOnlyUserName)\n" +
	"  if ($null -eq $cred) { exit 1 }\n" +
	"  [Console]::WriteLine($cred.GetNetworkCredential().Password)\n" +
	"} catch {\n" +
	"  exit 1\n" +
	"}\n"

// windowsPromptArgv adapts the native dialog program: a PowerShell program
// runs the fixed credential-dialog script — exactly the program it is given,
// absolute paths kept — with the title and the prompt as environment data;
// every other program keeps the generic contract the prompt package applies.
func windowsPromptArgv(program, title, prompt string) (argv []string, env []string, ok bool) {
	switch strings.ToLower(windowsBaseName(program)) {
	case "pwsh", "pwsh.exe", "powershell", "powershell.exe":
		return []string{program, "-NoProfile", "-Command", windowsCredentialDialogScript},
			[]string{"NOD_PROMPT_TITLE=" + title, "NOD_PROMPT_TEXT=" + prompt},
			true
	}
	return nil, nil, false
}

// windowsBaseName returns the base name of a Windows path: the part after
// the last separator. Both / and \ separate path elements on Windows, and
// the decision must be tested on any host, where filepath.Base would not
// split a backslash path.
func windowsBaseName(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}

// WindowsPromptArgv is the Windows credential-dialog invocation for a
// PowerShell program: it runs exactly the given program (absolute paths
// kept) with the fixed script, and the title and the prompt travel as
// environment data, never inside the script source. ok is false for every
// other program. It exposes the decision on every build so tests and other
// packages can reach it without a Windows host.
func WindowsPromptArgv(program, title, prompt string) ([]string, []string, bool) {
	return windowsPromptArgv(program, title, prompt)
}
