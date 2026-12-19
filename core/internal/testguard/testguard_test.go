//go:build !windows

package testguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Check refuses when no fake directory is installed, and when a dialog
// program resolves outside it: the guard must fail closed, not pass silently.
func TestCheckRefusesRealDialogPrograms(t *testing.T) {
	saved := Dir
	t.Cleanup(func() { Dir = saved })

	Dir = ""
	if err := Check(); err == nil {
		t.Fatal("Check passed with no fake directory installed")
	}

	fakes := t.TempDir()
	other := t.TempDir()
	for _, name := range Programs {
		if err := os.WriteFile(filepath.Join(fakes, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A "real" zenity shadows the fake one: Check must name it.
	if err := os.WriteFile(filepath.Join(other, "zenity"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	Dir = fakes
	t.Setenv("PATH", other+string(os.PathListSeparator)+fakes)
	err := Check()
	if err == nil || !strings.Contains(err.Error(), "zenity") {
		t.Fatalf("Check = %v, want a refusal naming zenity", err)
	}

	t.Setenv("PATH", fakes)
	if err := Check(); err != nil {
		t.Fatalf("Check with only fakes on PATH = %v, want nil", err)
	}
}
