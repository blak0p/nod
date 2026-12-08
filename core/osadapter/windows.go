package osadapter

import (
	"errors"
	"fmt"
	"path/filepath"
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

// windowsTaskkillCancelError reports a failed tree kill: an unelevated
// taskkill can be denied against an elevated command (nod never invents
// elevation for the kill), so the failure must be visible and must say the
// command may still be running.
func windowsTaskkillCancelError(err error) error {
	return fmt.Errorf("could not stop the elevated command (taskkill: %v); it may still be running", err)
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
// source, so no text can add a command. A cancelled dialog (or a failed
// prompt) exits non-zero; the value is the first line of stdout.
//
// The dialog must run through Windows PowerShell powershell.exe (5.1,
// always present on Windows) WITHOUT -NonInteractive: PowerShell refuses
// host prompts ($Host.UI.PromptForCredential) in NonInteractive mode, which
// would turn every dialog into a cancel, and pwsh 7 renders
// PromptForCredential as a console text prompt, not a GUI. The shell
// execution path (S4) keeps -NonInteractive.
const windowsCredentialDialogScript = "$ErrorActionPreference = 'Stop'\n" +
	"try {\n" +
	"  $cred = $Host.UI.PromptForCredential($env:NOD_PROMPT_TITLE, $env:NOD_PROMPT_TEXT, '', '')\n" +
	"  if ($null -eq $cred) { exit 1 }\n" +
	"  [Console]::WriteLine($cred.GetNetworkCredential().Password)\n" +
	"} catch {\n" +
	"  exit 1\n" +
	"}\n"

// windowsPromptArgv adapts the native dialog program: a PowerShell program
// runs the fixed credential-dialog script through Windows PowerShell
// powershell.exe (the CredUI GUI, no -NonInteractive) with the title and the
// prompt as environment data; every other program keeps the generic contract
// the prompt package applies.
func windowsPromptArgv(program, title, prompt string) (argv []string, env []string, ok bool) {
	switch strings.ToLower(filepath.Base(program)) {
	case "pwsh", "powershell", "powershell.exe":
		return []string{"powershell.exe", "-NoProfile", "-Command", windowsCredentialDialogScript},
			[]string{"NOD_PROMPT_TITLE=" + title, "NOD_PROMPT_TEXT=" + prompt},
			true
	}
	return nil, nil, false
}
