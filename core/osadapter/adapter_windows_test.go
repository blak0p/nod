//go:build windows

package osadapter

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

// T2: the windows adapter is the real one — PowerShell shell, tree kill,
// sudo/gsudo elevation, credential dialog. The decisions themselves are
// pure functions tested on any host (windows_test.go); this test pins the
// glue on a real Windows machine.
func TestWindowsAdapter(t *testing.T) {
	a := AdapterFor(PlatformWindows)
	if a.Platform() != PlatformWindows {
		t.Fatalf("Platform() = %q, want %q", a.Platform(), PlatformWindows)
	}

	// S4: the shell is pwsh when on PATH, else powershell.exe.
	argv, err := a.ShellArgv("echo hi")
	if err != nil {
		t.Fatal(err)
	}
	if len(argv) != 5 || argv[1] != "-NoProfile" || argv[2] != "-NonInteractive" || argv[3] != "-Command" || argv[4] != "echo hi" {
		t.Fatalf("ShellArgv = %q, want the program with -NoProfile -NonInteractive -Command", argv)
	}
	if argv[0] != "pwsh" && argv[0] != "powershell.exe" {
		t.Fatalf("ShellArgv program = %q, want pwsh or powershell.exe", argv[0])
	}

	// S4: cancel kills the whole process tree through cmd.Cancel.
	cmd := exec.Command("cmd", "/c", "exit 0")
	if _, err := a.ConfigureProcess(cmd); err != nil {
		t.Fatal(err)
	}
	if cmd.Cancel == nil {
		t.Fatal("cancel must kill the whole process tree")
	}

	// S5: elevation wraps the argv with sudo or gsudo — or fails with an
	// error naming both; the password is never used (UAC confirms).
	runArgv, cleanup, env, err := a.Elevate(context.Background(), true, argv, "pw")
	cleanup()
	if err != nil {
		if !strings.Contains(err.Error(), "sudo") || !strings.Contains(err.Error(), "gsudo") {
			t.Errorf("Elevate error = %v, want it to name sudo and gsudo", err)
		}
	} else if len(runArgv) != len(argv)+1 || (runArgv[0] != "sudo" && runArgv[0] != "gsudo") {
		t.Errorf("runArgv = %q, want it wrapped with sudo or gsudo", runArgv)
	}
	if env != nil {
		t.Errorf("elevation must not add environment, got %q", env)
	}

	// S5: a request without sudo never fails in the elevation step.
	if _, _, _, err := a.Elevate(context.Background(), false, argv, ""); err != nil {
		t.Errorf("Elevate without sudo failed: %v", err)
	}

	// S5: Windows never collects a sudo password through a dialog.
	if a.CollectsSudoPassword() {
		t.Error("Windows must never collect a sudo password: UAC confirms the elevation")
	}

	// S6: the dialog candidates and invocation. powershell.exe is the only
	// default candidate: only Windows PowerShell 5.1 shows the CredUI GUI
	// (pwsh 7 renders it as a console text prompt); an explicit
	// NOD_ASKPASS_PROGRAM naming pwsh is still honoured as the user's choice.
	candidates, err := a.PromptCandidates(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0] != "powershell.exe" {
		t.Errorf("PromptCandidates = %q, want [powershell.exe]", candidates)
	}
	pArgv, pEnv, ok := a.PromptArgv("powershell.exe", "T", "P", func(string) string { return "" })
	if !ok || len(pArgv) != 4 || pArgv[0] != "powershell.exe" || pArgv[1] != "-NoProfile" || pArgv[2] != "-Command" || pArgv[3] != windowsCredentialDialogScript {
		t.Errorf("PromptArgv = %q, %v; want powershell.exe -NoProfile -Command <fixed dialog script>", pArgv, ok)
	}
	if len(pEnv) != 2 || pEnv[0] != "NOD_PROMPT_TITLE=T" || pEnv[1] != "NOD_PROMPT_TEXT=P" {
		t.Errorf("PromptArgv env = %q, want the texts as environment data", pEnv)
	}
	if _, _, ok := a.PromptArgv("some-other.exe", "T", "P", func(string) string { return "" }); ok {
		t.Error("other programs must keep the generic contract")
	}
}
