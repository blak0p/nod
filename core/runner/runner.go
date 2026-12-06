// Package runner executes one protocol request and returns a redacted result.
package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"nod/core/protocol"
	"nod/core/redact"
)

// MaxOutputBytes is the most output returned to the agent; the tail is kept.
const MaxOutputBytes = 64 * 1024

// maxCaptureBytes is how much output is held before redaction. It is far
// larger than MaxOutputBytes, so a secret cut at the capture boundary never
// survives into the returned tail.
const maxCaptureBytes = 4 * 1024 * 1024

// Run validates req, runs its command through /bin/sh and returns the
// outcome with every secret value redacted. Invalid requests never run.
func Run(ctx context.Context, req protocol.Request) protocol.Response {
	secrets := req.SecretValues()
	fail := func(msg string, out string, truncated bool) protocol.Response {
		return protocol.Response{
			Version:   protocol.Version,
			ExitCode:  -1,
			Output:    out,
			Truncated: truncated,
			Error:     redact.Redact(msg, secrets),
		}
	}
	if err := req.Validate(); err != nil {
		return fail(err.Error(), "", false)
	}

	timeout := req.TimeoutSeconds
	if timeout == 0 {
		timeout = protocol.DefaultTimeoutSeconds
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	env := os.Environ()
	for name, value := range req.Secrets {
		env = append(env, name+"="+value)
	}

	cleanup, extraEnv, err := prepareSudo(ctx, req.SudoPassword)
	if err != nil {
		return fail("could not prepare sudo: "+err.Error(), "", false)
	}
	defer cleanup()
	env = append(env, extraEnv...)

	out := &tailBuffer{limit: maxCaptureBytes}
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", req.Command)
	cmd.Dir = req.Cwd
	cmd.Env = env
	cmd.Stdin = nil // /dev/null: secrets never travel on the command's stdin
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second

	runErr := cmd.Run()
	output, truncated := finish(out.String(), out.dropped, secrets)

	if ctx.Err() == context.DeadlineExceeded {
		return fail(fmt.Sprintf("command timed out after %ds", timeout), output, truncated)
	}
	var exitErr *exec.ExitError
	switch {
	case runErr == nil:
		return protocol.Response{Version: protocol.Version, OK: true, Output: output, Truncated: truncated}
	case errors.As(runErr, &exitErr) && exitErr.ExitCode() >= 0:
		return protocol.Response{Version: protocol.Version, ExitCode: exitErr.ExitCode(), Output: output, Truncated: truncated}
	case cmd.Process == nil:
		return fail("could not start command: "+runErr.Error(), output, truncated)
	default:
		return fail("command failed: "+runErr.Error(), output, truncated)
	}
}

// finish redacts the captured output, then keeps at most MaxOutputBytes of it.
func finish(captured string, dropped bool, secrets []string) (string, bool) {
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
