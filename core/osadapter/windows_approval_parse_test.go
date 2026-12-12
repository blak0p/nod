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
