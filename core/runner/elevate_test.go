package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"nod/core/osadapter"
	"nod/core/protocol"
)

// elevateCall records one Elevate invocation.
type elevateCall struct {
	sudo     bool
	password string
	argv     []string
}

// nonCollectingAdapter mimics a platform that confirms elevation through the
// OS (Windows UAC): it never collects a sudo password through a dialog and
// elevates by wrapping the command's argv with its own tool.
type nonCollectingAdapter struct {
	tool  string // elevation tool path; empty means "not installed"
	calls []elevateCall
}

func (nonCollectingAdapter) Platform() osadapter.Platform { return osadapter.PlatformWindows }

func (nonCollectingAdapter) ShellArgv(command string) ([]string, error) {
	return []string{"/bin/sh", "-c", command}, nil
}

func (nonCollectingAdapter) ConfigureProcess(*exec.Cmd) (func() error, error) { return nil, nil }

func (nonCollectingAdapter) CollectsSudoPassword() bool { return false }

func (nonCollectingAdapter) PromptCandidates(func(string) string) ([]string, error) {
	return []string{"no-such-dialog"}, nil
}

func (nonCollectingAdapter) PromptArgv(string, string, string, func(string) string) ([]string, []string, bool) {
	return nil, nil, false
}

func (a *nonCollectingAdapter) Elevate(_ context.Context, sudo bool, argv []string, password string) ([]string, func(), []string, error) {
	a.calls = append(a.calls, elevateCall{sudo: sudo, password: password, argv: argv})
	noop := func() {}
	if !sudo {
		return argv, noop, nil, nil
	}
	if a.tool == "" {
		return nil, noop, nil, errors.New("Windows elevation needs sudo (the Windows 11 built-in) or gsudo (for Windows 10), but neither is on PATH")
	}
	return append([]string{a.tool}, argv...), noop, nil, nil
}

// installElevationTool writes a fake elevation tool that dumps its
// environment to envDump and then runs the command.
func installElevationTool(t *testing.T, dir, envDump string) string {
	t.Helper()
	tool := filepath.Join(dir, "fake-sudo")
	script := "#!/bin/sh\nprintenv > " + shellQuote(envDump) + "\nexec \"$@\"\n"
	if err := os.WriteFile(tool, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return tool
}

// S5: a sudo request on a platform that confirms the elevation through the OS
// never opens a password dialog: the command still runs, wrapped with the
// platform's elevation tool, and no prompt program is launched.
func TestRunSudoWithoutPasswordCollectionNeverPrompts(t *testing.T) {
	skipOnWindows(t, "the fake adapter and tools run through /bin/sh")
	dir := t.TempDir()
	promptLog := filepath.Join(dir, "prompt.log")
	prompt := filepath.Join(dir, "fake-prompt")
	script := "#!/bin/sh\necho touched >> " + shellQuote(promptLog) + "\nprintf '%s\\n' should-not-be-asked\n"
	if err := os.WriteFile(prompt, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NOD_ASKPASS_PROGRAM", prompt)

	tool := installElevationTool(t, dir, filepath.Join(dir, "unused.env"))
	a := &nonCollectingAdapter{tool: tool}
	t.Cleanup(osadapter.SetAdapter(a))

	res := run(t, protocol.Request{Command: "echo elevated-ok", Sudo: true})
	if !res.OK || res.Output != "elevated-ok\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(promptLog); err == nil {
		t.Fatal("a password dialog opened for a sudo request")
	}
	if len(a.calls) != 1 || !a.calls[0].sudo || a.calls[0].password != "" {
		t.Fatalf("elevation calls = %+v, want one sudo call without a password", a.calls)
	}
}

// S5: a sudo request on a platform that confirms the elevation through the OS
// never carries a password: the command runs wrapped through the platform's
// elevation tool, and no password artefact enters the command's environment.
func TestRunSudoOnOSConfirmPlatformCarriesNoPassword(t *testing.T) {
	skipOnWindows(t, "the fake adapter and tools run through /bin/sh")
	dir := t.TempDir()
	envDump := filepath.Join(dir, "env.dump")
	tool := installElevationTool(t, dir, envDump)
	a := &nonCollectingAdapter{tool: tool}
	t.Cleanup(osadapter.SetAdapter(a))

	res := run(t, protocol.Request{Command: "echo elevated-ok", Sudo: true})
	if !res.OK || res.Output != "elevated-ok\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
	dump, err := os.ReadFile(envDump)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dump), "SUDO_ASKPASS=") || strings.Contains(string(dump), "password") {
		t.Fatalf("a password artefact entered the command's environment:\n%s", dump)
	}
}

// A request without sudo never reaches the elevation tool, on any platform.
func TestRunWithoutSudoNeverElevates(t *testing.T) {
	skipOnWindows(t, "the fake adapter and tools run through /bin/sh")
	a := &nonCollectingAdapter{} // no tool: wrapping would fail
	t.Cleanup(osadapter.SetAdapter(a))

	res := run(t, protocol.Request{Command: "echo plain"})
	if !res.OK || res.Output != "plain\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
	if len(a.calls) != 1 || a.calls[0].sudo || a.calls[0].password != "" {
		t.Fatalf("elevation calls = %+v, want one non-sudo call", a.calls)
	}
}

// installFakeSudo puts a fake `sudo` first on PATH: tests that run the real
// unix adapter with an elevation must never touch the system sudo (it would
// call the test binary as its askpass and recurse). The fake shifts -A and
// runs the argv, so the command still executes as the fake elevation would.
func installFakeSudo(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = -A ]; then shift; fi\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "sudo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// S3: a sudo request elevates a command whose text does not start with sudo:
// the real sudo wraps the shell with -A, and the askpass env still travels.
func TestRunSudoRequestElevatesCommandWithoutSudoText(t *testing.T) {
	skipOnWindows(t, "fake sudo runs through /bin/sh")
	dir := t.TempDir()
	argvLog := filepath.Join(dir, "argv.log")
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + shellQuote(argvLog) + "\nprintf 'askpass=%s\\n' \"$SUDO_ASKPASS\" >> " + shellQuote(argvLog) + "\nif [ \"$1\" = -A ]; then shift; fi\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "sudo"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	res := run(t, protocol.Request{Command: "echo as-root", Sudo: true})
	if !res.OK || res.Output != "as-root\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
	b, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatalf("the command did not go through sudo: %v", err)
	}
	got := string(b)
	if !strings.HasPrefix(got, "-A\n/bin/sh\n-c\necho as-root\n") || !strings.Contains(got, "askpass=/") {
		t.Fatalf("sudo argv/env = %q, want -A /bin/sh -c 'echo as-root' with SUDO_ASKPASS", got)
	}
}

// S3: a command that already starts with sudo still runs.
func TestRunSudoRequestWithSudoTextStillWorks(t *testing.T) {
	skipOnWindows(t, "fake sudo runs through /bin/sh")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "sudo"), []byte("#!/bin/sh\nif [ \"$1\" = -A ]; then shift; fi\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	res := run(t, protocol.Request{Command: "sudo echo nested", Sudo: true})
	if !res.OK || res.Output != "nested\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
}
