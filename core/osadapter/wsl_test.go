//go:build !windows

package osadapter

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// S7: wsl runs commands exactly as linux — /bin/sh, the process-group kill
// and the Linux sudo -A askpass — and the sudo password is collected by the core window.
func TestWSLRunsAsLinux(t *testing.T) {
	wsl, linux := AdapterFor(PlatformWSL), AdapterFor(PlatformLinux)
	argv, err := wsl.ShellArgv("echo hi")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(argv, []string{"/bin/sh", "-c", "echo hi"}) {
		t.Errorf("ShellArgv = %q, want the linux /bin/sh invocation", argv)
	}
	if !wsl.CollectsSudoPassword() {
		t.Error("wsl must collect the sudo password through the core window")
	}

	// The sudo setup is the Linux one: the real sudo wraps the shell with -A
	// and SUDO_ASKPASS is served over a unix socket, exactly like linux.
	sudoDir := t.TempDir()
	sudoBin := filepath.Join(sudoDir, "sudo")
	if err := os.WriteFile(sudoBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", sudoDir)
	pin := AskpassProgram
	AskpassProgram = func() (string, error) { return "/usr/bin/true", nil }
	t.Cleanup(func() { AskpassProgram = pin })

	cmdArgv := []string{"/bin/sh", "-c", "true"}
	wantArgv := append([]string{sudoBin, "-A"}, cmdArgv...)
	wslRunArgv, wslCleanup, wslEnv, err := wsl.Elevate(context.Background(), true, cmdArgv, testSudoPassword)
	if err != nil {
		t.Fatal(err)
	}
	wslCleanup()
	linuxRunArgv, linuxCleanup, linuxEnv, err := linux.Elevate(context.Background(), true, cmdArgv, testSudoPassword)
	if err != nil {
		t.Fatal(err)
	}
	linuxCleanup()

	if !reflect.DeepEqual(wslRunArgv, wantArgv) || !reflect.DeepEqual(linuxRunArgv, wantArgv) {
		t.Errorf("wsl runArgv = %q, linux runArgv = %q; want %q (Linux sudo -A wraps the shell)", wslRunArgv, linuxRunArgv, wantArgv)
	}
	if len(wslEnv) != len(linuxEnv) || len(wslEnv) != 2 {
		t.Fatalf("wsl env = %q, linux env = %q; want the same two entries", wslEnv, linuxEnv)
	}
	wslNames, linuxNames := map[string]bool{}, map[string]bool{}
	for _, e := range wslEnv {
		name, _, _ := strings.Cut(e, "=")
		wslNames[name] = true
	}
	for _, e := range linuxEnv {
		name, _, _ := strings.Cut(e, "=")
		linuxNames[name] = true
	}
	if !reflect.DeepEqual(wslNames, linuxNames) || !wslNames["SUDO_ASKPASS"] || !wslNames["PATH"] {
		t.Errorf("wsl env entries = %q, want the Linux sudo setup (SUDO_ASKPASS, PATH)", wslEnv)
	}
	if strings.Contains(strings.Join(wslEnv, " "), testSudoPassword) {
		t.Error("the sudo password must never enter the environment")
	}
}
