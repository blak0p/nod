//go:build !windows

package osadapter

import (
	"context"
	"os/exec"
	"strings"
	"syscall"
)

// unixAdapter serves linux, darwin and wsl: the behaviour the core has
// always had on unix, kept here so the platform only chooses how the
// operations are named, never what they do.
type unixAdapter struct {
	platform Platform
}

// AdapterFor returns the adapter for a detected platform. Every unix build
// serves linux, darwin and wsl with the unix adapter (wsl behaves exactly
// like linux until its Windows-side dialog lands); the windows platform is
// not served here.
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
// wraps it), so there is no kill failure left to report: the reporter is nil.
func (unixAdapter) ConfigureProcess(cmd *exec.Cmd) (func() error, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return nil, nil
}

// Elevate serves the unix elevation setup: the password is served through
// the askpass helper over a private unix socket and the argv stays
// unchanged. A request without sudo, or without a password, changes
// nothing and never fails.
func (unixAdapter) Elevate(ctx context.Context, sudo bool, argv []string, password string) ([]string, func(), []string, error) {
	noop := func() {}
	if !sudo || password == "" {
		return argv, noop, nil, nil
	}
	cleanup, env, err := prepareSudo(ctx, password)
	return argv, cleanup, env, err
}

// CollectsSudoPassword: unix platforms collect the sudo password through
// the prompt dialog.
func (unixAdapter) CollectsSudoPassword() bool { return true }

// PromptArgv: unix prompt programs follow the invocations the prompt
// package knows; the adapter gives them no platform-specific treatment.
func (unixAdapter) PromptArgv(string, string, string) ([]string, []string, bool) {
	return nil, nil, false
}

// PromptCandidates returns the default native prompt chain of the platform.
func (a unixAdapter) PromptCandidates(env func(string) string) ([]string, error) {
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
