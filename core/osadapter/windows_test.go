package osadapter

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// onlyOnPath builds a PATH lookup where exactly the named programs exist,
// so the pure Windows decisions are tested on any host.
func onlyOnPath(names ...string) func(string) (string, error) {
	have := map[string]bool{}
	for _, n := range names {
		have[strings.ToLower(n)] = true
	}
	return func(name string) (string, error) {
		if have[strings.ToLower(name)] {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("executable file not found in $PATH")
	}
}

// S4: the Windows shell is pwsh when it is on PATH, else powershell.exe,
// with -NoProfile -NonInteractive -Command.
func TestWindowsShellArgv(t *testing.T) {
	cases := []struct {
		name   string
		onPath []string
		want   string
	}{
		{"pwsh on path", []string{"pwsh"}, "pwsh"},
		{"powershell.exe only", nil, "powershell.exe"},
		{"pwsh preferred over powershell.exe", []string{"pwsh", "powershell.exe"}, "pwsh"},
	}
	for _, c := range cases {
		argv := windowsShellArgv(onlyOnPath(c.onPath...), "echo hi")
		want := []string{c.want, "-NoProfile", "-NonInteractive", "-Command", "echo hi"}
		if !reflect.DeepEqual(argv, want) {
			t.Errorf("%s: ShellArgv = %q, want %q", c.name, argv, want)
		}
	}
}

// S5: elevation prefers the Windows 11 built-in sudo, then gsudo, and fails
// with an exact error naming both when neither is installed; the wrapper
// keeps the command's argv untouched behind the tool.
func TestWindowsElevationOrderAndError(t *testing.T) {
	tool, err := windowsElevationTool(onlyOnPath("sudo", "gsudo"))
	if err != nil || tool != "sudo" {
		t.Errorf("with sudo and gsudo: tool = %q, err = %v; want sudo", tool, err)
	}
	tool, err = windowsElevationTool(onlyOnPath("gsudo"))
	if err != nil || tool != "gsudo" {
		t.Errorf("with gsudo only: tool = %q, err = %v; want gsudo", tool, err)
	}
	_, err = windowsElevationTool(onlyOnPath())
	want := "Windows elevation needs sudo (the Windows 11 built-in) or gsudo (for Windows 10), but neither is on PATH"
	if err == nil || err.Error() != want {
		t.Errorf("with neither: err = %v, want exactly %q", err, want)
	}
	runArgv, err := windowsElevateArgv(onlyOnPath("gsudo"), []string{"powershell.exe", "-NoProfile", "-Command", "echo hi"})
	wantArgv := []string{"gsudo", "powershell.exe", "-NoProfile", "-Command", "echo hi"}
	if err != nil || !reflect.DeepEqual(runArgv, wantArgv) {
		t.Errorf("windowsElevateArgv = %q, %v; want %q", runArgv, err, wantArgv)
	}
}

// S6: the credential dialog runs the program it is given — exactly it,
// absolute paths kept — WITHOUT -NonInteractive (that would turn the dialog
// into a cancel), with the title and the prompt as environment data. A title
// or prompt carrying quotes, $(...), backticks, semicolons or newlines never
// reaches the script source: the source is the fixed constant and the texts
// travel only in the environment. The dialog also pins a read-only user name
// (nod) instead of showing an empty editable field.
func TestWindowsPromptArgv(t *testing.T) {
	hostile := "Ti\"tl$(whoami)`; rm -rf /\nline2"
	for _, program := range []string{"pwsh", "pwsh.exe", "powershell", "powershell.exe", "PowerShell.EXE", `C:\Tools\pwsh.exe`} {
		argv, env, ok := windowsPromptArgv(program, hostile, hostile)
		if !ok {
			t.Fatalf("%s: ok = false, want the dialog invocation", program)
		}
		// The dialog runs exactly the program it is given (absolute paths
		// kept) and never with -NonInteractive (it would turn the dialog
		// into a cancel).
		if len(argv) != 4 || argv[0] != program ||
			argv[1] != "-NoProfile" || argv[2] != "-Command" {
			t.Errorf("%s: argv = %q, want the given program with -NoProfile -Command (no -NonInteractive)", program, argv)
		}
		for _, a := range argv {
			if a == "-NonInteractive" {
				t.Errorf("%s: the dialog argv must not contain %q: %q", program, a, argv)
			}
		}
		if argv[3] != windowsCredentialDialogScript {
			t.Errorf("%s: the script source is not the fixed constant", program)
		}
		// S6 UX: the user-name field is read-only and fixed to nod, never an
		// empty editable field. PSHostUserInterface.PromptForCredential has
		// only the 4-arg and the 6-arg overload, so the call must pin all six
		// arguments in order — a 5-arg call has no overload, throws, and the
		// catch would turn every dialog into a cancel.
		wantCall := "$Host.UI.PromptForCredential($env:NOD_PROMPT_TITLE, $env:NOD_PROMPT_TEXT, 'nod', '', [System.Management.Automation.PSCredentialTypes]::Generic, [System.Management.Automation.PSCredentialUIOptions]::ReadOnlyUserName)"
		if !strings.Contains(windowsCredentialDialogScript, wantCall) {
			t.Errorf("the dialog script must call PromptForCredential with exactly these six arguments in order:\n%s\nscript:\n%s", wantCall, windowsCredentialDialogScript)
		}
		// No hostile text reaches any argv item, the script included.
		for _, a := range argv {
			for _, frag := range []string{"whoami", "rm -rf", "`", "$(", ";"} {
				if strings.Contains(a, frag) {
					t.Errorf("%s: hostile fragment %q reached the argv/script: %q", program, frag, a)
				}
			}
		}
		wantEnv := []string{"NOD_PROMPT_TITLE=" + hostile, "NOD_PROMPT_TEXT=" + hostile}
		if !reflect.DeepEqual(env, wantEnv) {
			t.Errorf("%s: env = %q, want %q", program, env, wantEnv)
		}
	}
	// Every other program keeps the generic contract.
	if argv, env, ok := windowsPromptArgv("my-askpass.exe", "T", "P"); ok || argv != nil || env != nil {
		t.Errorf("other programs must keep the generic contract, got %q %q %v", argv, env, ok)
	}
}

// R1-001/R4-001/R3-windows-taskkill-elevated (L7): when taskkill fails, the
// failure reported to the runner names taskkill and its reason — the trimmed
// combined output, never just the exit status. When taskkill says the process
// is not found, it already exited: nothing may still be running and no
// failure is reported. Pure functions, tested on any host.
func TestWindowsTaskkillFailure(t *testing.T) {
	// A real failure: the reason is taskkill's combined output, trimmed.
	err, failed := windowsTaskkillFailure([]byte("ERROR: Access is denied.\r\n"), errors.New("exit status 1"))
	if !failed || err == nil || err.Error() != "taskkill: ERROR: Access is denied." {
		t.Errorf("windowsTaskkillFailure = %v, %v; want \"taskkill: ERROR: Access is denied.\", true", err, failed)
	}
	// The process already exited: taskkill's "not found" is a success.
	if err, failed := windowsTaskkillFailure([]byte("ERROR: The process \"1234\" not found."), errors.New("exit status 1")); failed || err != nil {
		t.Errorf("windowsTaskkillFailure(not found) = %v, %v; want nil, false", err, failed)
	}
	if err, failed := windowsTaskkillFailure([]byte("ERROR: The process \"1234\" NOT FOUND."), errors.New("exit status 1")); failed || err != nil {
		t.Errorf("windowsTaskkillFailure(NOT FOUND) = %v, %v; want nil, false (case-insensitive)", err, failed)
	}
	// No output at all: the reason falls back to the run error.
	err, failed = windowsTaskkillFailure(nil, errors.New("exit status 1"))
	if !failed || err == nil || err.Error() != "taskkill: exit status 1" {
		t.Errorf("windowsTaskkillFailure(empty output) = %v, %v; want \"taskkill: exit status 1\", true", err, failed)
	}
}

// The empty-password contract (R3-stub-sudo-misleading): a request without
// sudo never fails in the elevation step, on any platform.
func TestElevateWithoutSudoNeverFails(t *testing.T) {
	ctx := context.Background()
	argv := []string{"/bin/sh", "-c", "true"}
	for _, p := range []Platform{PlatformLinux, PlatformDarwin, PlatformWindows, PlatformWSL} {
		runArgv, cleanup, env, err := AdapterFor(p).Elevate(ctx, false, argv, "")
		if err != nil {
			t.Errorf("%s: Elevate without sudo failed: %v", p, err)
		}
		if !reflect.DeepEqual(runArgv, argv) {
			t.Errorf("%s: runArgv = %q, want the argv unchanged", p, runArgv)
		}
		if env != nil {
			t.Errorf("%s: env = %q, want nil", p, env)
		}
		cleanup() // always safe to call
	}
}
