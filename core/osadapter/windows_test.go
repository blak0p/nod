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

// S6: the credential dialog runs through Windows PowerShell powershell.exe
// (5.1, always present, CredUI GUI) WITHOUT -NonInteractive — pwsh 7 and
// -NonInteractive both break the GUI dialog — with the title and the prompt
// as environment data. A title or prompt carrying quotes, $(...), backticks,
// semicolons or newlines never reaches the script source: the source is the
// fixed constant and the texts travel only in the environment.
func TestWindowsPromptArgv(t *testing.T) {
	hostile := "Ti\"tl$(whoami)`; rm -rf /\nline2"
	for _, program := range []string{"pwsh", "powershell", "powershell.exe", "PowerShell.EXE"} {
		argv, env, ok := windowsPromptArgv(program, hostile, hostile)
		if !ok {
			t.Fatalf("%s: ok = false, want the dialog invocation", program)
		}
		// The dialog always runs through powershell.exe, never pwsh, and
		// never with -NonInteractive (it would turn the dialog into a cancel).
		if len(argv) != 4 || argv[0] != "powershell.exe" ||
			argv[1] != "-NoProfile" || argv[2] != "-Command" {
			t.Errorf("%s: argv = %q, want powershell.exe with -NoProfile -Command (no -NonInteractive)", program, argv)
		}
		for _, a := range argv {
			if a == "-NonInteractive" || a == "pwsh" {
				t.Errorf("%s: the dialog argv must not contain %q: %q", program, a, argv)
			}
		}
		if argv[3] != windowsCredentialDialogScript {
			t.Errorf("%s: the script source is not the fixed constant", program)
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

// R1-001/R4-001/R3-windows-taskkill-elevated: when taskkill fails (an
// unelevated kill can be denied against an elevated command), the cancel
// error says clearly that the elevated command may still be running, naming
// the taskkill reason. Pure function, tested on any host.
func TestWindowsTaskkillCancelError(t *testing.T) {
	err := windowsTaskkillCancelError(errors.New("Access is denied."))
	want := "could not stop the elevated command (taskkill: Access is denied.); it may still be running"
	if err == nil || err.Error() != want {
		t.Errorf("windowsTaskkillCancelError = %v, want exactly %q", err, want)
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
