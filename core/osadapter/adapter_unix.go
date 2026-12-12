//go:build !windows

package osadapter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// wslLookPath and wslFileExists locate the Windows powershell.exe for the
// WSL interop dialog (S7); tests replace them, production uses the real ones.
var (
	wslLookPath   = exec.LookPath
	wslFileExists = func(path string) bool { _, err := os.Stat(path); return err == nil }
)

// unixAdapter serves linux, darwin and wsl: the behaviour the core has
// always had on unix, kept here so the platform only chooses how the
// operations are named, never what they do.
type unixAdapter struct {
	platform Platform
}

// AdapterFor returns the adapter for a detected platform. Every unix build
// serves linux, darwin and wsl with the unix adapter; wsl runs everything as
// linux but opens its secret dialog on the Windows desktop through
// powershell.exe interop (S7), falling back to the Linux chain when
// powershell.exe is not reachable. The windows platform is not served here.
func AdapterFor(p Platform) Adapter {
	if p == PlatformWindows {
		return notSupportedAdapter{}
	}
	return unixAdapter{platform: p}
}

func (a unixAdapter) Platform() Platform { return a.platform }

// ShellArgv runs the command through /bin/sh, as the core always has.
func (unixAdapter) ShellArgv(command string) ([]string, error) {
	return []string{"/bin/sh", "-c", command}, nil
}

// ConfigureProcess puts the command in its own process group and kills the
// whole group on cancel, so a timeout leaves nothing behind. A failed group
// kill surfaces through the command's own error (Cancel returns it and exec
// wraps it).
//
// An elevated command (Elevate's `sudo -A ...`) shares sudo's process group
// but runs as root: nod cannot signal it and sudo does not relay a signal sent
// to its whole group, so a plain group kill would orphan it (T7). Its group is
// killed as root through the same sudo -A; the askpass helper still answers,
// so no dialog opens. Only if that fails does the plain group kill run; it
// may stop sudo alone, so the reporter returns the failed root kill and the
// runner says the command may still be running.
func (unixAdapter) ConfigureProcess(cmd *exec.Cmd) (func() error, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Written by Cancel and read by the reporter after Wait, which waits for
	// the cancel goroutine.
	var rootKillErr error
	cmd.Cancel = func() error {
		group := cmd.Process.Pid
		if isElevated(cmd) {
			if rootKillErr = killGroupAsRoot(cmd, group); rootKillErr == nil {
				return nil
			}
		}
		return syscall.Kill(-group, syscall.SIGKILL)
	}
	report := func() error {
		if rootKillErr != nil {
			return fmt.Errorf("root kill through sudo failed: %w", rootKillErr)
		}
		return nil
	}
	return report, nil
}

// isElevated reports whether cmd is the `sudo -A ...` argv Elevate built.
func isElevated(cmd *exec.Cmd) bool {
	return filepath.Base(cmd.Path) == "sudo" && len(cmd.Args) > 1 && cmd.Args[1] == "-A"
}

// killGroupAsRoot SIGKILLs the process group as root. The bound keeps a
// stuck sudo from hanging the cancel.
func killGroupAsRoot(cmd *exec.Cmd, group int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	kill := exec.CommandContext(ctx, cmd.Path, "-A", "kill", "-KILL", "--", "-"+strconv.Itoa(group))
	kill.Env = cmd.Env
	return kill.Run()
}

// Elevate serves the unix elevation setup: the password is served through
// the askpass helper over a private unix socket and the argv stays
// wrapped so the command runs as root even when its text does not start with
// sudo: the real sudo runs the shell with -A (a sudo inside the command still
// works through the shim, and as root it asks nothing). A request without
// sudo, or without a password, changes nothing and never fails.
func (unixAdapter) Elevate(ctx context.Context, sudo bool, argv []string, password string) ([]string, func(), []string, error) {
	noop := func() {}
	if !sudo || password == "" {
		return argv, noop, nil, nil
	}
	cleanup, env, err := prepareSudo(ctx, password)
	if err != nil {
		return argv, cleanup, env, err
	}
	realSudo, err := exec.LookPath("sudo")
	if err == nil {
		realSudo, err = filepath.Abs(realSudo)
	}
	if err != nil {
		cleanup()
		return argv, func() {}, nil, errors.New("sudo is not installed or not on PATH")
	}
	return append([]string{realSudo, "-A"}, argv...), cleanup, env, nil
}

// CollectsSudoPassword: unix platforms collect the sudo password through
// the prompt dialog.
func (unixAdapter) CollectsSudoPassword() bool { return true }

// PromptArgv: unix prompt programs follow the invocations the prompt
// package knows; the adapter gives them no platform-specific treatment —
// except on wsl, where a Windows PowerShell program is the S6 credential
// dialog run through interop: its texts reach the Windows process only when
// WSLENV lists them, so the command env carries the merged WSLENV entry too.
func (a unixAdapter) PromptArgv(program, title, prompt string, getenv func(string) string) ([]string, []string, bool) {
	if a.platform == PlatformWSL {
		if argv, textEnv, ok := windowsPromptArgv(program, title, prompt); ok {
			return argv, append(textEnv, wslDialogEnv(getenv)...), true
		}
	}
	return nil, nil, false
}

// PromptCandidates returns the default native prompt chain of the platform.
// On wsl the chain tries the Windows credential dialog first (S7): the
// interop powershell.exe when it is reachable, else the Linux chain.
func (a unixAdapter) PromptCandidates(env func(string) string) ([]string, error) {
	if a.platform == PlatformWSL {
		if program := wslPowerShellProgram(wslLookPath, wslFileExists); program != "" {
			return []string{program}, nil
		}
	}
	return defaultCandidates(a.platform, env), nil
}

// defaultCandidates is the fallback order when the prompt program
// environment variable is unset, picked by availability only: a cancel of the
// chosen program never falls through. macOS uses its native dialog through
// osascript. Elsewhere (linux, wsl and any other unix) pinentry comes first,
// but only in a graphical session (its tty variants would need a terminal
// the core does not have); then the desktop's own tool (kdialog on KDE,
// zenity otherwise, each the other's fallback); then
// systemd-ask-password. pkexec is deliberately absent: it authenticates
// through polkit but never returns a secret to its caller, so it cannot
// collect values.
func defaultCandidates(platform Platform, getenv func(string) string) []string {
	if platform == PlatformDarwin {
		return []string{"osascript"}
	}
	var out []string
	if getenv("WAYLAND_DISPLAY") != "" || getenv("DISPLAY") != "" {
		out = append(out, "pinentry")
	}
	if strings.Contains(strings.ToUpper(getenv("XDG_CURRENT_DESKTOP")), "KDE") {
		out = append(out, "kdialog", "zenity")
	} else {
		out = append(out, "zenity", "kdialog")
	}
	return append(out, "systemd-ask-password")
}
