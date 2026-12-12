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

// windowsPromptCandidates returns the default dialog candidates: only
// powershell.exe (S6 review advisory R3-001/R4). pwsh 7 renders
// PromptForCredential as a console text prompt, not a GUI, so it is never a
// default; an explicit NOD_ASKPASS_PROGRAM naming pwsh is still honoured as
// the user's choice (the prompt package resolves it and windowsPromptArgv
// still adapts it).
func windowsPromptCandidates() []string {
	return []string{"powershell.exe"}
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

// windowsApprovalEnvNames are the environment entries the full-detail
// approval dialog reads: the rendered detail (command, cwd, secret names,
// sudo, warning) and the JSON array of the field labels. They are the only
// carriers of request text: the script source never interpolates them (S4).
func windowsApprovalEnvNames() []string {
	return []string{windowsApprovalDetailEnv, windowsApprovalFieldsEnv}
}

// The environment entries the approval dialog reads.
const (
	windowsApprovalDetailEnv = "NOD_APPROVAL_DETAIL"
	windowsApprovalFieldsEnv = "NOD_APPROVAL_FIELDS"
)

// windowsApprovalDialogScript is the fixed PowerShell source of the ONE
// full-detail approval window (T3, L20: «one PowerShell WinForms form with
// the command read-only and PasswordChar fields»): a Form (TopMost,
// CenterScreen, FixedDialog) with the full detail in a read-only multiline
// Consolas TextBox with scrollbars, one labelled UseSystemPasswordChar
// TextBox per value, a Run button (DialogResult OK, AcceptButton) and a Deny
// button (DialogResult Cancel, CancelButton); ShowDialog. On OK the values
// go to stdout as UTF-8 JSON and the process exits 0; on Deny/cancel or any
// failure it exits non-zero with no output. The request texts are read from
// the environment (NOD_APPROVAL_DETAIL, NOD_APPROVAL_FIELDS), never inside
// this source, so no text can add a command (S4).
//
// The dialog runs with -NoProfile -NonInteractive and, for Windows
// PowerShell, -STA (WinForms needs a single-apartment thread; pwsh 7 starts
// STA already). Unlike the CredUI credential dialog, ShowDialog is a direct
// WinForms call, not a host prompt, so -NonInteractive does not turn it
// into a cancel.
//
// Built from the Microsoft docs: TextBox.UseSystemPasswordChar
// (https://learn.microsoft.com/dotnet/api/system.windows.forms.textbox.usesystempasswordchar).
// NOT verified on a real Windows desktop from the spike machine (L20: no
// hardware); the Windows CI job parses the script and runs the Go tests.
// windowsApprovalFieldsLine reads the field labels. The [string[]] cast
// (not `@(... | ConvertFrom-Json)`) is required: Windows PowerShell 5.1 emits
// a parsed JSON array as ONE pipeline object, which @() would wrap into a
// single element holding every label.
const windowsApprovalFieldsLine = "  $fields = [string[]](ConvertFrom-Json -InputObject $env:NOD_APPROVAL_FIELDS)\n"

// windowsApprovalDetailLine reads the detail and turns its LF line breaks
// into CRLF ([Environment]::NewLine on Windows): the multiline WinForms
// TextBox breaks lines only on CRLF.
const windowsApprovalDetailLine = "  $detail = $env:NOD_APPROVAL_DETAIL -replace '\\r?\\n', [Environment]::NewLine\n"

const windowsApprovalDialogScript = "$ErrorActionPreference = 'Stop'\n" +
	"try {\n" +
	"  Add-Type -AssemblyName System.Windows.Forms\n" +
	"  [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)\n" +
	windowsApprovalDetailLine +
	windowsApprovalFieldsLine +
	"  $form = New-Object System.Windows.Forms.Form\n" +
	"  $form.Text = 'nod · approve command'\n" +
	"  $form.TopMost = $true\n" +
	"  $form.StartPosition = [System.Windows.Forms.FormStartPosition]::CenterScreen\n" +
	"  $form.FormBorderStyle = [System.Windows.Forms.FormBorderStyle]::FixedDialog\n" +
	"  $form.MaximizeBox = $false\n" +
	"  $form.MinimizeBox = $false\n" +
	"  $width = 640\n" +
	"  $y = 12\n" +
	"  $detailBox = New-Object System.Windows.Forms.TextBox\n" +
	"  $detailBox.Multiline = $true\n" +
	"  $detailBox.ReadOnly = $true\n" +
	"  $detailBox.ScrollBars = [System.Windows.Forms.ScrollBars]::Both\n" +
	"  $detailBox.Font = New-Object System.Drawing.Font('Consolas', 9)\n" +
	"  $detailBox.Text = $detail\n" +
	"  $detailBox.SetBounds(12, $y, $width - 24, 220)\n" +
	"  $form.Controls.Add($detailBox)\n" +
	"  $y += 232\n" +
	"  $inputs = @()\n" +
	"  foreach ($label in $fields) {\n" +
	"    $lbl = New-Object System.Windows.Forms.Label\n" +
	"    $lbl.Text = [string]$label\n" +
	"    $lbl.SetBounds(12, $y, $width - 24, 18)\n" +
	"    $form.Controls.Add($lbl)\n" +
	"    $y += 20\n" +
	"    $box = New-Object System.Windows.Forms.TextBox\n" +
	"    $box.UseSystemPasswordChar = $true\n" +
	"    $box.SetBounds(12, $y, $width - 24, 24)\n" +
	"    $form.Controls.Add($box)\n" +
	"    $inputs += $box\n" +
	"    $y += 34\n" +
	"  }\n" +
	"  $okButton = New-Object System.Windows.Forms.Button\n" +
	"  $okButton.Text = 'Run'\n" +
	"  $okButton.DialogResult = [System.Windows.Forms.DialogResult]::OK\n" +
	"  $okButton.SetBounds($width - 200, $y + 8, 90, 28)\n" +
	"  $form.Controls.Add($okButton)\n" +
	"  $cancelButton = New-Object System.Windows.Forms.Button\n" +
	"  $cancelButton.Text = 'Deny'\n" +
	"  $cancelButton.DialogResult = [System.Windows.Forms.DialogResult]::Cancel\n" +
	"  $cancelButton.SetBounds($width - 102, $y + 8, 90, 28)\n" +
	"  $form.Controls.Add($cancelButton)\n" +
	"  $form.AcceptButton = $okButton\n" +
	"  $form.CancelButton = $cancelButton\n" +
	"  $form.ClientSize = New-Object System.Drawing.Size($width, $y + 48)\n" +
	"  if ($inputs.Count -gt 0) { $inputs[0].Focus() }\n" +
	"  if ($form.ShowDialog() -ne [System.Windows.Forms.DialogResult]::OK) {\n" +
	"    exit 1\n" +
	"  }\n" +
	"  $values = @()\n" +
	"  foreach ($box in $inputs) {\n" +
	"    $values += $box.Text\n" +
	"  }\n" +
	"  if ($values.Count -eq 1) {\n" +
	"    [Console]::Out.WriteLine((ConvertTo-Json @($values[0]) -Compress))\n" +
	"  } else {\n" +
	"    [Console]::Out.WriteLine((ConvertTo-Json $values -Compress))\n" +
	"  }\n" +
	"  exit 0\n" +
	"} catch {\n" +
	"  exit 1\n" +
	"}\n"

// windowsApprovalArgv adapts a PowerShell program to the ONE full-detail
// approval window: the fixed script runs with -NoProfile -NonInteractive
// (-STA added for Windows PowerShell, whose WinForms needs an STA thread),
// and the detail and the JSON field labels travel as environment data,
// never inside the script source (S4). ok is false for every other program,
// which keep the generic contract.
func windowsApprovalArgv(program, detail string, fields []string) (argv []string, env []string, ok bool) {
	switch strings.ToLower(windowsBaseName(program)) {
	case "pwsh", "pwsh.exe", "powershell", "powershell.exe":
		args := []string{program, "-NoProfile", "-NonInteractive"}
		if base := windowsBaseName(program); strings.EqualFold(base, "powershell") || strings.EqualFold(base, "powershell.exe") {
			args = append(args, "-STA")
		}
		args = append(args, "-Command", windowsApprovalDialogScript)
		return args,
			[]string{
				windowsApprovalDetailEnv + "=" + detail,
				windowsApprovalFieldsEnv + "=" + approvalFieldsJSON(fields),
			},
			true
	}
	return nil, nil, false
}

// approvalFieldsJSON renders the field labels as a JSON array, so any label
// (spaces, quotes, unicode) reaches the script verbatim and the script can
// parse it with ConvertFrom-Json. The labels are names, never values.
func approvalFieldsJSON(fields []string) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(jsonQuote(f))
	}
	b.WriteByte(']')
	return b.String()
}

// jsonQuote renders s as a JSON string: the escapes JSON requires, plus the
// ones PowerShell's ConvertFrom-Json also accepts. It never escapes the
// content beyond what JSON needs, so the labels arrive literal.
func jsonQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			b.WriteString("\\\"")
		case c == '\\':
			b.WriteString("\\\\")
		case c == '\n':
			b.WriteString("\\n")
		case c == '\r':
			b.WriteString("\\r")
		case c == '\t':
			b.WriteString("\\t")
		case c < 0x20:
			fmt.Fprintf(&b, "\\u%04x", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// WindowsApprovalArgv is the ONE full-detail approval window invocation for
// a PowerShell program: it runs exactly the given program (absolute paths
// kept) with the fixed WinForms script, and the detail and the field labels
// travel as environment data, never inside the script source. ok is false
// for every other program. It exposes the decision on every build so tests
// and other packages can reach it without a Windows host.
func WindowsApprovalArgv(program, detail string, fields []string) ([]string, []string, bool) {
	return windowsApprovalArgv(program, detail, fields)
}
