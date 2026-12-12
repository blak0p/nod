//go:build windows

package osadapter

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// T3/S6: on a real Windows machine the fixed approval script must PARSE —
// the test runs it through [System.Management.Automation.Language.Parser]::
// ParseInput and fails on any parse error, WITHOUT showing any UI (the script
// is never executed, only parsed). The existing windows-latest CI job runs
// `go test ./...`, so this test is exercised there. The script travels as
// environment data, exactly like the dialog itself receives it.
func TestWindowsApprovalScriptParses(t *testing.T) {
	powershell, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("powershell.exe not on PATH:", err)
	}
	parse := `$ErrorActionPreference = 'Stop'
$tokens = $null
$errors = $null
$null = [System.Management.Automation.Language.Parser]::ParseInput($env:NOD_PARSE_SCRIPT, [ref]$tokens, [ref]$errors)
if ($errors -and $errors.Count -gt 0) {
  foreach ($e in $errors) { Write-Output ("PARSE ERROR: " + $e.Message + " at line " + $e.Extent.StartLineNumber) }
  exit 1
}
exit 0
`
	cmd := exec.Command(powershell, "-NoProfile", "-NonInteractive", "-Command", parse)
	cmd.Env = append(os.Environ(), "NOD_PARSE_SCRIPT="+windowsApprovalDialogScript)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the approval script does not parse: %v\n%s", err, out)
	}
	if strings.Contains(string(out), "PARSE ERROR") {
		t.Fatalf("parse errors:\n%s", out)
	}
}

// R3-003/R1-001 for real on Windows PowerShell 5.1: the script's own label
// and detail lines turn a two-label JSON array into two labels (not one
// joined label) and an LF-separated detail into CRLF lines. No UI is shown.
func TestWindowsApprovalFieldsAndDetailLinesRun(t *testing.T) {
	powershell, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("powershell.exe not on PATH:", err)
	}
	cases := []struct {
		fields string
		want   string
	}{
		{`["TOKEN","API_KEY"]`, "COUNT=2|TOKEN|API_KEY|"},
		{`["sudo password"]`, "COUNT=1|sudo password|"},
		{`["A","B","C"]`, "COUNT=3|A|B|C|"},
	}
	for _, c := range cases {
		probe := "$ErrorActionPreference = 'Stop'\n" +
			windowsApprovalFieldsLine + windowsApprovalDetailLine +
			"$s = 'COUNT=' + $fields.Count + '|'\n" +
			"foreach ($f in $fields) { $s += [string]$f + '|' }\n" +
			"Write-Output $s\n" +
			"if ($detail -ne (\"line1`r`nline2`r`nline3\")) { Write-Output 'BAD-DETAIL'; exit 1 }\n" +
			"exit 0\n"
		cmd := exec.Command(powershell, "-NoProfile", "-NonInteractive", "-Command", probe)
		cmd.Env = append(os.Environ(),
			windowsApprovalFieldsEnv+"="+c.fields,
			windowsApprovalDetailEnv+"=line1\nline2\r\nline3")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("fields %s: %v\n%s", c.fields, err, out)
		}
		if got := strings.TrimSpace(string(out)); got != c.want {
			t.Errorf("fields %s: got %q, want %q", c.fields, got, c.want)
		}
	}
}
