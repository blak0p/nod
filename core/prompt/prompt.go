// Package prompt collects secret values and the sudo password through a
// native masked dialog launched by the core, so the value never transits an
// adapter or an agent.
package prompt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// EnvProgram names the prompt program to use. It is configured by the
// environment, never by a request: an agent must not be able to choose an
// arbitrary program. When unset, the core falls back to the first available
// of defaultCandidates.
const EnvProgram = "NOD_ASKPASS_PROGRAM"

// goos is the OS the default chain resolves for; tests pin it.
var goos = runtime.GOOS

// defaultCandidates is the fallback order when EnvProgram is unset, picked
// by availability only: a cancel of the chosen program never falls through.
// macOS uses its native dialog through osascript. Elsewhere pinentry comes
// first, but only in a graphical session (its tty variants would need a
// terminal the core does not have); then the desktop's own tool (kdialog on
// KDE, zenity otherwise, each the other's fallback); then
// systemd-ask-password. pkexec is deliberately absent: it authenticates
// through polkit but never returns a secret to its caller, so it cannot
// collect values.
func defaultCandidates(goos string, getenv func(string) string) []string {
	if goos == "darwin" {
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

// maxPromptValueBytes bounds one captured value; a program that prints more
// is cut at the bound, never grown without limit.
const maxPromptValueBytes = 64 * 1024

// Collect asks the configured prompt program for one value. title is a short
// label (a secret name or "sudo password"); prompt is the full text shown to
// the user, including the command the value is for. The value is the first
// line of the program's stdout. A non-zero exit, a signal or a timeout means
// the user cancelled or the prompt failed; an empty value means nothing was
// entered. The returned error never contains the value.
func Collect(ctx context.Context, title, prompt string) (string, error) {
	program, err := resolve()
	if err != nil {
		return "", err
	}
	if isPinentry(program) {
		return collectPinentry(ctx, program, title, prompt)
	}
	cmd := newCommand(ctx, program, argvFor(program, title, prompt)...)
	cmd.Stdin = nil // /dev/null: the program never waits on input
	out := &firstLine{}
	cmd.Stdout = out
	if err := runPrompt(ctx, program, cmd); err != nil {
		return "", err
	}
	value := strings.TrimSuffix(string(out.buf), "\r")
	if value == "" {
		return "", errors.New("prompt returned an empty value")
	}
	return value, nil
}

// newCommand prepares a prompt program in its own process group, so a
// cancelled context kills it and anything it spawned. Its stderr is
// discarded: the program's own errors never propagate.
func newCommand(ctx context.Context, program string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// runPrompt runs cmd and maps a timeout, a non-zero exit or a signal to an
// error that never contains the value.
func runPrompt(ctx context.Context, program string, cmd *exec.Cmd) error {
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return errors.New("prompt timed out")
	}
	if runErr != nil {
		return fmt.Errorf("prompt was cancelled or failed (%s: %v)", filepath.Base(program), runErr)
	}
	return nil
}

// resolve finds the prompt program: EnvProgram when set, else the first
// available of defaultCandidates.
func resolve() (string, error) {
	if p := os.Getenv(EnvProgram); p != "" {
		if _, err := exec.LookPath(p); err != nil {
			return "", fmt.Errorf("prompt program %q not found", p)
		}
		return p, nil
	}
	for _, name := range defaultCandidates(goos, os.Getenv) {
		if p, err := exec.LookPath(name); err == nil {
			if name == "pinentry" && terminalOnlyPinentry(p) {
				continue
			}
			return p, nil
		}
	}
	return "", fmt.Errorf("no prompt program available: install pinentry, zenity, kdialog or systemd-ask-password, or set %s", EnvProgram)
}

// terminalOnlyPinentry reports whether path resolves (symlinks followed) to a
// pinentry variant that needs a terminal the core does not have.
func terminalOnlyPinentry(path string) bool {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	switch filepath.Base(real) {
	case "pinentry-curses", "pinentry-tty":
		return true
	}
	return false
}

// argvFor builds the program's arguments. Known programs get their native
// invocation; any other program follows the generic contract: argv[1] is the
// title, argv[2] the full prompt text, and the value is printed on stdout.
func argvFor(program, title, prompt string) []string {
	switch filepath.Base(program) {
	case "zenity":
		return []string{"--password", "--title", title, "--text", prompt}
	case "kdialog":
		return []string{"--title", title, "--password", prompt}
	case "systemd-ask-password":
		return []string{prompt}
	case "osascript":
		// The texts are argv items read by the script, never part of its
		// source, so they cannot inject AppleScript.
		return []string{
			"-e", "on run argv",
			"-e", `text returned of (display dialog (item 2 of argv) with title (item 1 of argv) default answer "" with hidden answer)`,
			"-e", "end run",
			title, prompt,
		}
	default:
		return []string{title, prompt}
	}
}

// firstLine keeps only the first line written to it, bounded.
type firstLine struct {
	buf  []byte
	done bool
}

func (w *firstLine) Write(p []byte) (int, error) {
	if w.done {
		return len(p), nil
	}
	w.buf = append(w.buf, p...)
	if i := bytes.IndexByte(w.buf, '\n'); i >= 0 {
		w.buf = w.buf[:i]
		w.done = true
	}
	if len(w.buf) > maxPromptValueBytes {
		w.buf = w.buf[:maxPromptValueBytes]
		w.done = true
	}
	return len(p), nil
}
