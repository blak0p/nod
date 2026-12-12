//go:build !windows

package osadapter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// wslFakes builds the interop fakes: lookPath answers for the named programs
// only, fileExists only for the named paths, so the WSL decisions are tested
// on any host (and stay deterministic on a real WSL host).
func wslFakes(onPath []string, existingFiles ...string) (func(string) (string, error), func(string) bool) {
	havePath := map[string]bool{}
	for _, n := range onPath {
		havePath[strings.ToLower(n)] = true
	}
	haveFile := map[string]bool{}
	for _, p := range existingFiles {
		haveFile[p] = true
	}
	return func(name string) (string, error) {
		if havePath[strings.ToLower(name)] {
			return "/usr/lib/wsl/system/bin/" + name, nil
		}
		return "", errors.New("executable file not found in $PATH")
	}, func(path string) bool { return haveFile[path] }
}

// withWSLInterop pins the WSL interop fakes for the duration of the test.
func withWSLInterop(t *testing.T, lookPath func(string) (string, error), fileExists func(string) bool) {
	t.Helper()
	oldLook, oldExists := wslLookPath, wslFileExists
	wslLookPath, wslFileExists = lookPath, fileExists
	t.Cleanup(func() { wslLookPath, wslFileExists = oldLook, oldExists })
}

// S7: on wsl the default prompt chain tries the Windows credential dialog
// first: powershell.exe when it is on PATH, else the fixed interop location
// when that file exists; only when neither is reachable does the chain fall
// back to the Linux chain. linux and darwin are unchanged.
func TestWSLPromptCandidates(t *testing.T) {
	linuxChain := []string{"pinentry", "zenity", "kdialog", "systemd-ask-password"}
	graphical := func(string) string { return ":0" }

	cases := []struct {
		name     string
		platform Platform
		onPath   []string
		files    []string
		want     []string
	}{
		{"powershell.exe on PATH wins", PlatformWSL, []string{"powershell.exe"}, nil, []string{"powershell.exe"}},
		{"fixed interop path when not on PATH", PlatformWSL, nil, []string{windowsPowerShellInteropPath}, []string{windowsPowerShellInteropPath}},
		{"PATH beats the interop file", PlatformWSL, []string{"powershell.exe"}, []string{windowsPowerShellInteropPath}, []string{"powershell.exe"}},
		{"unreachable falls back to the linux chain", PlatformWSL, nil, nil, linuxChain},
		{"linux never tries powershell", PlatformLinux, nil, []string{windowsPowerShellInteropPath}, linuxChain},
		{"darwin never tries powershell", PlatformDarwin, nil, []string{windowsPowerShellInteropPath}, []string{"osascript"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lookPath, fileExists := wslFakes(c.onPath, c.files...)
			withWSLInterop(t, lookPath, fileExists)
			a := AdapterFor(c.platform)
			got, err := a.PromptCandidates(graphical)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("PromptCandidates = %q, want %q", got, c.want)
			}
		})
	}
}

// S7: the wsl adapter gives the Windows dialog program the S6 invocation
// plus the WSLENV entry that lets the Windows process see the prompt texts;
// any other program keeps the generic contract.
func TestWSLPromptArgv(t *testing.T) {
	a := AdapterFor(PlatformWSL)
	t.Setenv("WSLENV", "FOO/u")
	argv, env, ok := a.PromptArgv("powershell.exe", "T", "P", os.Getenv)
	if !ok {
		t.Fatal("powershell.exe on wsl must get the Windows dialog invocation")
	}
	wantArgv, wantTextEnv, ok := WindowsPromptArgv("powershell.exe", "T", "P")
	if !ok {
		t.Fatal("WindowsPromptArgv must accept powershell.exe")
	}
	if !reflect.DeepEqual(argv, wantArgv) {
		t.Errorf("argv = %q, want the S6 invocation %q", argv, wantArgv)
	}
	wantEnv := append(append([]string{}, wantTextEnv...), "WSLENV=FOO/u:NOD_PROMPT_TITLE:NOD_PROMPT_TEXT")
	if !reflect.DeepEqual(env, wantEnv) {
		t.Errorf("env = %q, want %q", env, wantEnv)
	}
	// The absolute interop path keeps the same treatment.
	argv, _, ok = a.PromptArgv(windowsPowerShellInteropPath, "T", "P", os.Getenv)
	if !ok || argv[0] != windowsPowerShellInteropPath {
		t.Errorf("PromptArgv(interop path) = %q, %v; want the same invocation with the path kept", argv, ok)
	}
	// Other programs keep the generic contract.
	if argv, env, ok := a.PromptArgv("zenity", "T", "P", os.Getenv); ok || argv != nil || env != nil {
		t.Errorf("other programs must keep the generic contract, got %q %q %v", argv, env, ok)
	}
	// linux and darwin never adapt a program.
	for _, p := range []Platform{PlatformLinux, PlatformDarwin} {
		if argv, env, ok := AdapterFor(p).PromptArgv("powershell.exe", "T", "P", os.Getenv); ok || argv != nil || env != nil {
			t.Errorf("%s: PromptArgv = %q %q %v; want no adaptation", p, argv, env, ok)
		}
	}
}

// S7: the WSLENV merge appends the prompt-text names to any existing value,
// never drops existing entries, and never duplicates a name already listed
// (with or without its flags).
func TestWSLMergeWSLENV(t *testing.T) {
	cases := []struct {
		name     string
		existing string
		want     string
	}{
		{"empty", "", "NOD_PROMPT_TITLE:NOD_PROMPT_TEXT"},
		{"existing entry kept", "FOO/u", "FOO/u:NOD_PROMPT_TITLE:NOD_PROMPT_TEXT"},
		{"existing entry without flags kept", "FOO", "FOO:NOD_PROMPT_TITLE:NOD_PROMPT_TEXT"},
		{"one name already present", "NOD_PROMPT_TITLE:FOO/u", "NOD_PROMPT_TITLE:FOO/u:NOD_PROMPT_TEXT"},
		{"both names already present", "NOD_PROMPT_TITLE:NOD_PROMPT_TEXT/u", "NOD_PROMPT_TITLE:NOD_PROMPT_TEXT/u"},
		{"one name present with flags", "NOD_PROMPT_TITLE/p", "NOD_PROMPT_TITLE/p:NOD_PROMPT_TEXT"},
	}
	for _, c := range cases {
		if got := wslMergeWSLENV(c.existing); got != c.want {
			t.Errorf("%s: wslMergeWSLENV(%q) = %q, want %q", c.name, c.existing, got, c.want)
		}
	}
}

// S7: wsl runs commands exactly as linux — /bin/sh, the process-group kill
// and the Linux sudo -A askpass — and collects the sudo password through the
// same prompt chain, so the Windows-side dialog also serves the sudo dialog.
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
		t.Error("wsl must collect the sudo password through the prompt dialog")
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
