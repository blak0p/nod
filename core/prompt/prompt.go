// Package prompt collects secret values and the sudo password through a
// native masked dialog launched by the core, so the value never transits an
// adapter or an agent.
package prompt

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"nod/core/osadapter"
)

// EnvProgram names the prompt program to use. It is configured by the
// environment, never by a request: an agent must not be able to choose an
// arbitrary program. When unset, the core falls back to the first available
// of the platform's default candidates.
const EnvProgram = "NOD_ASKPASS_PROGRAM"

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
		return collectPinentryValue(ctx, program, title, prompt)
	}
	args := argvFor(program, title, prompt)
	var env []string
	if argv, extraEnv, ok := osadapter.Current().PromptArgv(program, title, prompt, os.Getenv); ok && len(argv) > 0 {
		// The platform gives the program a native invocation (the Windows
		// credential dialog): the texts travel as environment data, never
		// inside a script source.
		program, args, env = argv[0], argv[1:], extraEnv
	}
	cmd, err := newCommand(ctx, program, args...)
	if err != nil {
		return "", err
	}
	if env != nil {
		// The adapter's entries extend any Env already set on the command
		// (R3-prompt-env-override): they never replace it.
		setExtraEnv(cmd, env)
	}
	cmd.Stdin = nil // /dev/null: the program never waits on input
	out := &firstLine{}
	cmd.Stdout = out
	if err := runPrompt(ctx, program, cmd); err != nil {
		return "", err
	}
	value := strings.TrimSuffix(string(out.buf), "\r")
	if value == "" {
		// An empty value is the terminal fallback's deny (EOF/SIGINT exit 0
		// with no value, L9): nothing was approved.
		return "", fmt.Errorf("%w: prompt returned an empty value", ErrDenied)
	}
	return value, nil
}

// setExtraEnv extends the command's environment with extra, which may be
// nil: with no Env set on the command the process inherits the environment,
// so os.Environ() is the base. An entry whose name the base already carries
// replaces that entry: the merged environment list a native dialog supplies
// must win over the inherited value, or the dialog process would never see
// the texts.
func setExtraEnv(cmd *exec.Cmd, extra []string) {
	if extra == nil {
		return
	}
	base := cmd.Env
	if base == nil {
		base = os.Environ()
	}
	cmd.Env = mergeEnv(base, extra)
}

// mergeEnv appends extra to base, replacing any base entry whose name extra
// also carries: the adapter's entries are authoritative for their names (the
// merged environment list its native dialog supplies must win over the
// inherited value), while every other base entry survives untouched.
func mergeEnv(base, extra []string) []string {
	out := make([]string, 0, len(base)+len(extra))
skip: // base entries the adapter replaces are dropped
	for _, b := range base {
		name, _, _ := strings.Cut(b, "=")
		for _, e := range extra {
			if en, _, _ := strings.Cut(e, "="); en == name {
				continue skip
			}
		}
		out = append(out, b)
	}
	return append(out, extra...)
}

// newCommand prepares a prompt program in its own process tree, so a
// cancelled context kills it and anything it spawned. Its stderr is
// discarded: the program's own errors never propagate. A program that cannot
// be prepared cannot open its window: the failure is ErrWindowUnavailable.
func newCommand(ctx context.Context, program string, args ...string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Stderr = nil
	if _, err := osadapter.Current().ConfigureProcess(cmd); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWindowUnavailable, err)
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd, nil
}

// runPrompt runs cmd and maps a timeout, a non-zero exit or a signal to an
// error that never contains the value. The timeout is ErrPromptTimeout (the
// runner reports it as code "timeout"); the failure or cancel is
// ErrWindowUnavailable (the window could not be delivered: the runner
// reports it as "window_unavailable").
func runPrompt(ctx context.Context, program string, cmd *exec.Cmd) error {
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("%w", ErrPromptTimeout)
	}
	if runErr != nil {
		return fmt.Errorf("%w (%s: %v)", ErrWindowUnavailable, filepath.Base(program), runErr)
	}
	return nil
}

// resolve finds the prompt program: EnvProgram when set, else the first
// available of the platform's default candidates.
func resolve() (string, error) {
	if p := os.Getenv(EnvProgram); p != "" {
		if _, err := exec.LookPath(p); err != nil {
			return "", fmt.Errorf("%w: prompt program %q not found", ErrWindowUnavailable, p)
		}
		return p, nil
	}
	candidates, err := osadapter.Current().PromptCandidates(os.Getenv)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrWindowUnavailable, err)
	}
	for _, name := range candidates {
		if p, err := exec.LookPath(name); err == nil {
			if name == "pinentry" && terminalOnlyPinentry(p) {
				continue
			}
			return p, nil
		}
	}
	return "", fmt.Errorf("%w: no prompt program available: install pinentry, zenity, kdialog or systemd-ask-password, or set %s", ErrWindowUnavailable, EnvProgram)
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
