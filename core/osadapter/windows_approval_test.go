package osadapter

import (
	"reflect"
	"strings"
	"testing"
)

// approvalFields is the field-label list the approval tests drive: one
// secret name and the sudo password, in dialog order.
var approvalFields = []string{"TOKEN", "sudo password"}

// S1/S4: the Windows approval dialog runs the program it is given — exactly
// it, absolute paths kept — with -NoProfile -NonInteractive and, for Windows
// PowerShell (powershell.exe / powershell), -STA (WinForms needs a single
// apartment thread; pwsh 7 already starts STA). The request texts travel only
// as environment data (NOD_APPROVAL_DETAIL, NOD_APPROVAL_FIELDS), never inside
// the script source: a command or cwd carrying quotes, $(...), backticks or
// newlines cannot add a command. Run/Deny, the masked fields and the UTF-8
// JSON output are pinned in the fixed script constant.
func TestWindowsApprovalArgv(t *testing.T) {
	hostile := "deploy \"--prod\" $(touch /tmp/pwned) ` $env:PATH\nline2"
	detail := "Command:\n" + hostile + "\n\ncwd: /srv\nsecrets: TOKEN\nsudo: yes\n⚠ runs as root"

	for _, program := range []string{"pwsh", "pwsh.exe", "powershell", "powershell.exe", "PowerShell.EXE", `C:\Tools\pwsh.exe`, `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`} {
		argv, env, ok := WindowsApprovalArgv(program, detail, approvalFields)
		if !ok {
			t.Fatalf("%s: ok = false, want the approval dialog invocation", program)
		}
		// The dialog runs exactly the program it is given (absolute paths
		// kept) with the fixed flags and the fixed script.
		if argv[0] != program {
			t.Errorf("%s: argv[0] = %q, want the program as given", program, argv[0])
		}
		wantFlags := []string{"-NoProfile", "-NonInteractive"}
		base := strings.ToLower(windowsBaseName(program))
		if base == "powershell" || base == "powershell.exe" {
			wantFlags = append(wantFlags, "-STA")
		}
		wantFlags = append(wantFlags, "-Command", windowsApprovalDialogScript)
		if !reflect.DeepEqual(argv[1:], wantFlags) {
			t.Errorf("%s: argv flags = %q, want %q", program, argv[1:], wantFlags)
		}
		// The texts travel only as environment data.
		wantEnv := []string{
			"NOD_APPROVAL_DETAIL=" + detail,
			"NOD_APPROVAL_FIELDS=[\"TOKEN\",\"sudo password\"]",
		}
		if !reflect.DeepEqual(env, wantEnv) {
			t.Errorf("%s: env = %q, want %q", program, env, wantEnv)
		}
		// No hostile fragment reaches any argv item, the script included.
		for _, a := range argv {
			for _, frag := range []string{"pwned", "`", "$(", "$env:PATH", "line2"} {
				if strings.Contains(a, frag) {
					t.Errorf("%s: hostile fragment %q reached the argv/script: %q", program, frag, a)
				}
			}
		}
	}
	// Every other program keeps the generic contract.
	if argv, env, ok := WindowsApprovalArgv("my-askpass.exe", "D", approvalFields); ok || argv != nil || env != nil {
		t.Errorf("other programs must keep the generic contract, got %q %q %v", argv, env, ok)
	}
}

// S1/S4: the fixed Windows approval script pins the shape the user decided
// (L20): one WinForms Form (TopMost, CenterScreen, FixedDialog) with the full
// detail in a read-only multiline Consolas TextBox with scrollbars, one
// labelled UseSystemPasswordChar TextBox per value, a Run button (DialogResult
// OK, AcceptButton) and a Deny button (DialogResult Cancel, CancelButton),
// ShowDialog; on OK the values go to stdout as UTF-8 JSON and the process
// exits 0, otherwise it exits non-zero with no output. The request texts are
// read from the environment, never interpolated.
func TestWindowsApprovalScriptShape(t *testing.T) {
	script := windowsApprovalDialogScript
	for _, want := range []string{
		"Add-Type -AssemblyName System.Windows.Forms",
		"$env:NOD_APPROVAL_DETAIL",
		"$env:NOD_APPROVAL_FIELDS",
		"ConvertFrom-Json",
		"New-Object System.Windows.Forms.Form",
		".TopMost = $true",
		"StartPosition]::CenterScreen",
		"FixedDialog",
		"Multiline = $true",
		"ReadOnly = $true",
		"ScrollBars = ",
		"Consolas",
		"UseSystemPasswordChar = $true",
		".DialogResult = [System.Windows.Forms.DialogResult]::OK",
		".DialogResult = [System.Windows.Forms.DialogResult]::Cancel",
		".AcceptButton = ",
		".CancelButton = ",
		"ShowDialog()",
		"[Console]::OutputEncoding",
		"System.Text.UTF8Encoding",
		"ConvertTo-Json",
		"exit 0",
		"exit 1",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("the approval script misses %q:\n%s", want, script)
		}
	}
	// The script never interpolates request text: it only reads the two
	// environment variables and writes values to stdout.
	for _, banned := range []string{"Command:", "runs as root"} {
		if strings.Contains(script, banned) {
			t.Errorf("the approval script must not carry request text (%q):\n%s", banned, script)
		}
	}
}

// S1: the approval field labels travel as a JSON array, so any label (spaces,
// quotes, unicode) reaches the script verbatim and the script can parse it
// with ConvertFrom-Json.
func TestWindowsApprovalFieldsJSON(t *testing.T) {
	fields := []string{`we"ird\name`, "sudo password", "clé-ü"}
	_, env, ok := WindowsApprovalArgv("powershell.exe", "D", fields)
	if !ok {
		t.Fatal("ok = false")
	}
	want := `NOD_APPROVAL_FIELDS=["we\"ird\\name","sudo password","clé-ü"]`
	if env[1] != want {
		t.Errorf("fields env = %q, want %q", env[1], want)
	}
}

// WSL: the approval texts reach the Windows dialog process only when WSLENV
// lists them, so the WSL approval invocation carries the merged WSLENV entry
// (existing entries kept, never duplicated) on top of the fixed env.
func TestWindowsApprovalArgvWSLMerge(t *testing.T) {
	// The merge itself is the wsl seam; pin the names the approval dialog
	// needs and that the merge keeps an existing value.
	names := windowsApprovalEnvNames()
	if !reflect.DeepEqual(names, []string{"NOD_APPROVAL_DETAIL", "NOD_APPROVAL_FIELDS"}) {
		t.Fatalf("windowsApprovalEnvNames = %q", names)
	}
	merged := wslMergeNames("FOO/u", names)
	if merged != "FOO/u:NOD_APPROVAL_DETAIL:NOD_APPROVAL_FIELDS" {
		t.Errorf("merged = %q", merged)
	}
	if again := wslMergeNames(merged, names); again != merged {
		t.Errorf("merging twice must not duplicate: %q", again)
	}
}

// R3-003: Windows PowerShell 5.1 (the powershell.exe candidate) does not
// unroll a JSON array piped through ConvertFrom-Json, so `@(... |
// ConvertFrom-Json)` yields ONE element holding every label — one field for
// N values, and every multi-field request fails. R1-001: the multiline
// WinForms TextBox breaks lines only on CRLF, so the LF-separated detail must
// be normalized before it is shown. The script must use the two fixed lines
// that do both (exercised for real by the windows-tagged test on CI).
func TestWindowsApprovalScriptParsesFieldsAndCRLF(t *testing.T) {
	if strings.Contains(windowsApprovalDialogScript, "| ConvertFrom-Json") {
		t.Errorf("the labels must not be piped through ConvertFrom-Json (5.1 does not unroll arrays)")
	}
	for _, line := range []string{windowsApprovalFieldsLine, windowsApprovalDetailLine} {
		if !strings.Contains(windowsApprovalDialogScript, line) {
			t.Errorf("the script must contain the fixed line %q", line)
		}
	}
	if !strings.Contains(windowsApprovalDialogScript, "$detailBox.Text = $detail\n") {
		t.Errorf("the detail box must show the normalized $detail")
	}
}
