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
	"strings"
	"syscall"
	"time"
)

// EnvProgram names the prompt program to use. It is configured by the
// environment, never by a request: an agent must not be able to choose an
// arbitrary program. When unset, the core falls back to the first available
// of defaultPrograms.
const EnvProgram = "NOD_ASKPASS_PROGRAM"

// defaultPrograms is the fallback order when EnvProgram is unset. pkexec is
// deliberately absent: it authenticates through polkit but never returns a
// secret to its caller, so it cannot collect values; it stays available via
// EnvProgram with a wrapper script that follows the generic contract below.
var defaultPrograms = []string{"zenity", "systemd-ask-password"}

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
	cmd := exec.CommandContext(ctx, program, argvFor(program, title, prompt)...)
	cmd.Stdin = nil  // /dev/null: the program never waits on input
	cmd.Stderr = nil // discarded: the program's own errors never propagate
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	out := &firstLine{}
	cmd.Stdout = out
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", errors.New("prompt timed out")
	}
	if runErr != nil {
		return "", fmt.Errorf("prompt was cancelled or failed (%v)", runErr)
	}
	value := strings.TrimSuffix(string(out.buf), "\r")
	if value == "" {
		return "", errors.New("prompt returned an empty value")
	}
	return value, nil
}

// resolve finds the prompt program: EnvProgram when set, else the first
// available of defaultPrograms.
func resolve() (string, error) {
	if p := os.Getenv(EnvProgram); p != "" {
		if _, err := exec.LookPath(p); err != nil {
			return "", fmt.Errorf("prompt program %q not found", p)
		}
		return p, nil
	}
	for _, name := range defaultPrograms {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("no prompt program available: install zenity or systemd, or set %s", EnvProgram)
}

// argvFor builds the program's arguments. Known programs get their native
// invocation; any other program follows the generic contract: argv[1] is the
// title, argv[2] the full prompt text, and the value is printed on stdout.
func argvFor(program, title, prompt string) []string {
	switch filepath.Base(program) {
	case "zenity":
		return []string{"--password", "--title", title, "--text", prompt}
	case "systemd-ask-password":
		return []string{prompt}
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
