//go:build windows

package osadapter

import (
	"context"
	"os/exec"
	"testing"
)

// T1: the windows adapter is a stub whose every operation fails with a clear
// error; T2 implements it.
func TestWindowsAdapterIsANotSupportedStub(t *testing.T) {
	a := AdapterFor(PlatformWindows)
	if a.Platform() != PlatformWindows {
		t.Fatalf("Platform() = %q, want %q", a.Platform(), PlatformWindows)
	}
	want := "nod: Windows is not supported yet"
	if _, err := a.ShellArgv("echo hi"); err == nil || err.Error() != want {
		t.Errorf("ShellArgv error = %v, want %q", err, want)
	}
	if _, _, err := a.PrepareSudo(context.Background(), "pw"); err == nil || err.Error() != want {
		t.Errorf("PrepareSudo error = %v, want %q", err, want)
	}
	if _, err := a.PromptCandidates(func(string) string { return "" }); err == nil || err.Error() != want {
		t.Errorf("PromptCandidates error = %v, want %q", err, want)
	}
	if err := a.ConfigureProcess(exec.Command("true")); err == nil || err.Error() != want {
		t.Errorf("ConfigureProcess error = %v, want %q", err, want)
	}
}
