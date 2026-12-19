// Package runner executes one protocol request and returns a redacted result.
package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"nod/core/osadapter"
	"nod/core/prompt"
	"nod/core/protocol"
	"nod/core/redact"
)

// MaxOutputBytes is the most output returned to the agent; the tail is kept.
const MaxOutputBytes = 64 * 1024

// maxCaptureBytes is how much output is held before redaction. It is far
// larger than MaxOutputBytes, so a secret cut at the capture boundary never
// survives into the returned tail.
const maxCaptureBytes = 4 * 1024 * 1024

// promptTimeout is how long the approval dialog waits for an answer before
// it is cancelled and nothing runs.
var promptTimeout = 5 * time.Minute

// Run validates req, collects every value through the approval dialog (the
// core always collects them: a request never carries values), runs the
// command through the platform's shell and returns the outcome with every
// secret value redacted and the error_code naming the outcome. Invalid
// requests never run; a denied, cancelled, empty or failed window also never
// runs.
func Run(ctx context.Context, req protocol.Request) protocol.Response {
	// values are everything that must never reach the agent: they arrive as
	// the core collects them through the dialog. fail reads it at call time,
	// so later failures redact collected values too.
	var values []redact.Secret
	fail := func(code, msg string, out string, truncated bool) protocol.Response {
		return protocol.Response{
			Version:   protocol.Version,
			ExitCode:  -1,
			Output:    out,
			Truncated: truncated,
			Error:     redact.Redact(msg, values),
			ErrorCode: code,
		}
	}
	if err := req.Validate(); err != nil {
		return fail(protocol.ErrorCodeOf(err), err.Error(), "", false)
	}

	timeout := req.TimeoutSeconds
	if timeout == 0 {
		timeout = protocol.DefaultTimeoutSeconds
	}

	// The approval dialog waits for the human on its own fixed limit; the
	// request's timeout bounds only the command and starts after Run.
	adapter := osadapter.Current()
	promptCtx, cancelPrompt := context.WithTimeout(ctx, promptTimeout)
	collected, sudoPassword, err := collectRequested(promptCtx, req, adapter)
	promptErr := promptCtx.Err()
	cancelPrompt()
	if err != nil {
		// The dialog outcome: a context that ended first (an adapter
		// cancelling, or the dialog's own limit) decides between those, and
		// otherwise the prompt's sentinel names the outcome.
		switch promptErr {
		case context.DeadlineExceeded:
			return fail(protocol.CodeTimeout, err.Error(), "", false)
		case context.Canceled:
			return fail(protocol.CodeCancelled, err.Error(), "", false)
		}
		return fail(collectErrorCode(err), err.Error(), "", false)
	}

	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	for name, value := range collected {
		values = append(values, redact.Secret{Name: name, Value: value})
	}
	if sudoPassword != "" {
		values = append(values, redact.Secret{Name: "sudo", Value: sudoPassword})
	}

	env := os.Environ()
	for name, value := range collected {
		env = append(env, name+"="+value)
	}

	argv, err := adapter.ShellArgv(req.Command)
	if err != nil {
		return fail(protocol.CodeInvalidRequest, err.Error(), "", false)
	}
	runArgv, cleanup, extraEnv, err := adapter.Elevate(ctx, req.Sudo, argv, sudoPassword)
	if err != nil {
		return fail(protocol.CodeInvalidRequest, "could not prepare sudo: "+err.Error(), "", false)
	}
	defer cleanup()
	env = append(env, extraEnv...)

	out := &tailBuffer{limit: maxCaptureBytes}
	cmd := exec.CommandContext(ctx, runArgv[0], runArgv[1:]...)
	cmd.Dir = req.Cwd
	cmd.Env = env
	cmd.Stdin = nil // /dev/null: secrets never travel on the command's stdin
	cmd.Stdout = out
	cmd.Stderr = out
	killReported, err := adapter.ConfigureProcess(cmd)
	if err != nil {
		return fail(protocol.CodeInvalidRequest, err.Error(), "", false)
	}
	cmd.WaitDelay = 2 * time.Second

	runErr := cmd.Run()
	output, truncated := finish(out.String(), out.dropped, values)

	// A failed tree kill (L7) must never hide behind the timeout or cancel
	// outcome: the command may still be running, so the failure is appended.
	var killErr error
	if killReported != nil {
		killErr = killReported()
	}

	if ctx.Err() == context.DeadlineExceeded {
		msg := fmt.Sprintf("command timed out after %ds", timeout)
		if killErr != nil {
			msg += killFailureNote(killErr, req.Sudo)
		}
		return fail(protocol.CodeTimeout, msg, output, truncated)
	}
	// Only a cancel that actually interrupted the command reports a cancel:
	// a command that finished on its own keeps its normal result even when
	// the context was cancelled around its finish (R3-002 race).
	if ctx.Err() == context.Canceled && runErr != nil {
		// The caller cancelled (an adapter cancelling a call signals the
		// core, which cancels its context): the tree kill already ran via
		// cmd.Cancel, so report a plain protocol cancel result.
		msg := "command cancelled"
		if killErr != nil {
			msg += killFailureNote(killErr, req.Sudo)
		}
		return fail(protocol.CodeCancelled, msg, output, truncated)
	}
	var exitErr *exec.ExitError
	switch {
	case runErr == nil:
		return protocol.Response{Version: protocol.Version, OK: true, Output: output, Truncated: truncated}
	case errors.As(runErr, &exitErr) && exitErr.ExitCode() >= 0:
		return protocol.Response{Version: protocol.Version, ExitCode: exitErr.ExitCode(), Output: output, Truncated: truncated}
	case cmd.Process == nil:
		return fail(protocol.CodeInvalidRequest, "could not start command: "+runErr.Error(), output, truncated)
	default:
		msg := "command failed: " + runErr.Error()
		if killErr != nil {
			msg += killFailureNote(killErr, req.Sudo)
		}
		return fail(protocol.CodeInvalidRequest, msg, output, truncated)
	}
}

// collectErrorCode maps a dialog error onto the response error_code, from
// the sentinels the prompt package raises at the outcomes it distinguishes
// (deny, window unavailable, timeout); any other dialog failure — an
// over-limit command, a backend refusal — is an invalid request.
func collectErrorCode(err error) string {
	switch {
	case errors.Is(err, prompt.ErrDenied):
		return protocol.CodeDenied
	case errors.Is(err, prompt.ErrWindowUnavailable):
		return protocol.CodeWindowUnavailable
	case errors.Is(err, prompt.ErrPromptTimeout):
		return protocol.CodeTimeout
	default:
		return protocol.CodeInvalidRequest
	}
}

// killFailureNote extends a timeout or cancel message with a failed tree
// kill: the command may still be running, so the failure has to be visible
// instead of hidden behind the timeout/cancel outcome. It names the request
// elevated only when elevation was requested; otherwise it says "command".
func killFailureNote(killErr error, sudoRequested bool) string {
	kind := "command"
	if sudoRequested {
		kind = "elevated command"
	}
	return fmt.Sprintf("; could not stop the %s (%s); it may still be running", kind, killErr)
}

// collectRequested collects every value the request needs through ONE
// full-detail native approval dialog: the dialog shows the reason the agent
// wrote (S2) and the requesting adapter above the exact command, the cwd, the
// secret NAMES, sudo yes/no and the runs-as-root warning, then one masked
// field per value, with Run/Deny. Deny, cancel, any dialog failure, an empty
// value or a command over the fixed limit (checked inside CollectApproval
// before any dialog opens) means nothing is collected and nothing runs. It
// returns the collected secret values by name and the sudo password (empty
// when none was requested). The window lock (S3) inside CollectApproval keeps
// at most one approval window open at a time across concurrent processes. A
// platform that confirms the elevation through the OS (Windows UAC) never
// opens a sudo password dialog: Elevate wraps the command with the platform's
// elevation tool instead.
func collectRequested(ctx context.Context, req protocol.Request, adapter osadapter.Adapter) (secrets map[string]string, sudoPassword string, err error) {
	if len(req.Secrets) == 0 && !req.Sudo {
		return nil, "", nil
	}
	// The sudo password is collected only on platforms whose elevation needs
	// it; elsewhere the OS confirms (UAC) and no dialog opens for it. The
	// requested elevation travels separately (Elevated), so the dialog still
	// shows sudo yes and the runs-as-root warning on those platforms even
	// though no password field is added (R1-001).
	sudo := req.Sudo && adapter.CollectsSudoPassword()
	if len(req.Secrets) == 0 && !sudo {
		return nil, "", nil
	}
	return prompt.CollectApproval(ctx, prompt.Approval{
		Reason:   req.Reason,
		Adapter:  prompt.Adapter{Name: req.Adapter.Name, Version: req.Adapter.Version},
		Command:  req.Command,
		Cwd:      req.Cwd,
		Secrets:  req.Secrets,
		Sudo:     sudo,
		Elevated: req.Sudo,
	})
}

// finish redacts the captured output, then keeps at most MaxOutputBytes of it.
// Redaction runs before the cut, so the cut never splits a secret that is
// still whole; when the capture already lost its head, a partial secret left
// at the start is removed first.
func finish(captured string, dropped bool, secrets []redact.Secret) (string, bool) {
	if dropped {
		captured = redact.StripCutHead(captured, secrets)
	}
	s := redact.Redact(captured, secrets)
	if len(s) > MaxOutputBytes {
		return s[len(s)-MaxOutputBytes:], true
	}
	return s, dropped
}

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	mu      sync.Mutex
	buf     []byte
	limit   int
	dropped bool
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > 2*b.limit {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.limit:]...)
		b.dropped = true
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.buf) > b.limit {
		b.dropped = true
		return string(b.buf[len(b.buf)-b.limit:])
	}
	return string(b.buf)
}
