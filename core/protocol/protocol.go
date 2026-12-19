// Package protocol defines the versioned JSON messages exchanged between an
// agent adapter and the nod core. The adapter writes one Request to the core's
// stdin and reads one Response from its stdout. Protocol v2 has no
// compatibility with v1: every side checks the version when it speaks, and on
// a mismatch refuses and says what to update. Values are never carried in a
// request: the core always collects them through its own prompt/dialog path.
package protocol

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// Version is the protocol version this core speaks.
const Version = 2

// The error codes a Response can carry in ErrorCode, one per outcome the core
// distinguishes.
const (
	// CodeVersionMismatch: the request's protocol version is not this core's;
	// the message names what to update.
	CodeVersionMismatch = "version_mismatch"
	// CodeMissingReason: the agent's reason is missing, empty, more than one
	// line, carries a control character or is over MaxReasonRunes runes.
	CodeMissingReason = "missing_reason"
	// CodeInvalidRequest: any other validation or decode failure.
	CodeInvalidRequest = "invalid_request"
	// CodeNotNeeded: a plain command — nod is only for sudo and secrets.
	CodeNotNeeded = "not_needed"
	// CodeDenied: the user denied the approval window.
	CodeDenied = "denied"
	// CodeWindowUnavailable: the approval window could not be opened.
	CodeWindowUnavailable = "window_unavailable"
	// CodeTimeout: the approval window or the command ran out of time.
	CodeTimeout = "timeout"
	// CodeCancelled: the call was cancelled (an adapter cancelling signals
	// the core, which cancels the command).
	CodeCancelled = "cancelled"
)

// MaxReasonRunes is the reason bound: one line, at most this many characters
// (runes, not bytes).
const MaxReasonRunes = 200

// DefaultTimeoutSeconds is used when a request does not set a timeout.
const DefaultTimeoutSeconds = 600

// Adapter identifies the agent adapter that sent the request: its name and
// its own version. Both are required; the approval window shows the name.
type Adapter struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Request asks the core to run one shell command.
type Request struct {
	Version int     `json:"version"`
	Adapter Adapter `json:"adapter"`
	// Reason is the one-line reason the agent wrote for this call, shown
	// above the command in the approval window. Required: one line, at most
	// MaxReasonRunes runes, no newline and no control character. Without it
	// the request is refused with CodeMissingReason and nothing runs.
	Reason string `json:"reason"`
	// Command runs through the platform's shell.
	Command string `json:"command"`
	// Cwd is the working directory: required and absolute.
	Cwd string `json:"cwd"`
	// Secrets are the NAMES injected as environment variables; the command
	// refers to them as $NAME so their values never appear in the command
	// text. The core collects every value through its own prompt/dialog path;
	// a request never carries a value.
	Secrets []string `json:"secrets,omitempty"`
	// Sudo asks the command to run elevated (as root).
	Sudo bool `json:"sudo,omitempty"`
	// TimeoutSeconds bounds the command, from Run on (the approval dialog has
	// its own limit); zero means DefaultTimeoutSeconds.
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

// Response reports the outcome. Output is redacted of every secret value.
type Response struct {
	Version   int    `json:"version"`
	OK        bool   `json:"ok"`
	ExitCode  int    `json:"exit_code"`
	Output    string `json:"output"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"error,omitempty"`
	// ErrorCode names the outcome for the adapter: one of the Code*
	// constants. Empty on success.
	ErrorCode string `json:"error_code,omitempty"`
}

var secretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ReasonError marks a request refused for its reason (missing, empty, more
// than one line, a control character or over MaxReasonRunes runes): the
// response carries CodeMissingReason and nothing runs.
type ReasonError struct{ Msg string }

func (e *ReasonError) Error() string { return e.Msg }

// Validate checks the request before anything runs. A reason failure returns
// a *ReasonError (CodeMissingReason); every other failure is an invalid
// request.
func (r Request) Validate() error {
	if r.Version != Version {
		return fmt.Errorf("unsupported protocol version %d (this nod speaks %d)", r.Version, Version)
	}
	if strings.TrimSpace(r.Adapter.Name) == "" {
		return errors.New("adapter.name is required")
	}
	if strings.TrimSpace(r.Adapter.Version) == "" {
		return errors.New("adapter.version is required")
	}
	if reason := r.Reason; strings.TrimSpace(reason) == "" {
		return &ReasonError{Msg: "reason is required: the agent must write, in one line of at most 200 characters, why it needs this command"}
	} else if strings.ContainsFunc(reason, unicode.IsControl) {
		return &ReasonError{Msg: "reason must be one line without control characters: the agent must write, in one line of at most 200 characters, why it needs this command"}
	} else if n := utf8RuneCount(reason); n > MaxReasonRunes {
		return &ReasonError{Msg: fmt.Sprintf("reason is %d characters, over the %d limit: write it in one line of at most %d characters", n, MaxReasonRunes, MaxReasonRunes)}
	}
	if strings.TrimSpace(r.Command) == "" {
		return errors.New("command is empty")
	}
	if r.Cwd == "" {
		return errors.New("cwd is required")
	}
	if !filepath.IsAbs(r.Cwd) {
		return errors.New("cwd must be absolute")
	}
	seen := map[string]bool{}
	for _, name := range r.Secrets {
		if !secretName.MatchString(name) {
			return fmt.Errorf("invalid secret name %q: use letters, digits and _ and do not start with a digit", name)
		}
		if strings.HasPrefix(name, "NOD_") {
			return fmt.Errorf("invalid secret name %q: the NOD_ prefix is reserved", name)
		}
		if seen[name] {
			return fmt.Errorf("duplicate secret name %q", name)
		}
		seen[name] = true
	}
	if r.TimeoutSeconds < 0 {
		return errors.New("timeout_seconds must not be negative")
	}
	return nil
}

// utf8RuneCount counts the runes of s (the reason bound is characters, not
// bytes).
func utf8RuneCount(s string) int {
	n := 0
	for range s {
		n++
	}
	return n
}

// HasSecretOrSudo reports whether the request asks for a secret or elevation.
// nod exists only for those: a plain command is refused by the core so the
// caller uses its normal shell tool.
func (r Request) HasSecretOrSudo() bool {
	return len(r.Secrets) > 0 || r.Sudo
}

// ErrorCodeOf maps an error onto the response error_code: a *ReasonError
// carries CodeMissingReason, everything else is an invalid request. The
// dialog outcomes (denied, window_unavailable, timeout, cancelled) are set
// by the runner, where those outcomes are detected.
func ErrorCodeOf(err error) string {
	var reasonErr *ReasonError
	if errors.As(err, &reasonErr) {
		return CodeMissingReason
	}
	return CodeInvalidRequest
}
