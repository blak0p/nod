package prompt

import "errors"

// Sentinels for the outcomes the approval path distinguishes. The runner
// maps them onto the protocol error codes (denied, window_unavailable,
// timeout); each site below already tells the outcomes apart, so the sentinels
// only make that distinction machine-readable without inventing new outcome
// detection.
var (
	// ErrDenied: the user denied the approval window (Deny, Esc or closing the window).
	ErrDenied = errors.New("approval was denied")
	// ErrWindowUnavailable: the approval window could not be opened or
	// stayed unusable (missing webview runtime, the window failed, the lock failed).
	ErrWindowUnavailable = errors.New("the approval window could not be opened")
	// ErrPromptTimeout: the approval did not answer within its limit.
	ErrPromptTimeout = errors.New("prompt timed out")
)
