package prompt

import "errors"

// Sentinels for the outcomes the approval path distinguishes. The runner
// maps them onto the protocol error codes (denied, window_unavailable,
// timeout); each site below already tells the outcomes apart, so the sentinels
// only make that distinction machine-readable without inventing new outcome
// detection.
var (
	// ErrDenied: the user denied the approval window (Deny, cancel, an ERR
	// reply, or the empty value the terminal fallback reads as a deny).
	ErrDenied = errors.New("approval was denied")
	// ErrWindowUnavailable: the approval window could not be opened or
	// stayed unusable (no prompt program, the program failed, the Assuan
	// session stopped answering, the dialog program could not start).
	ErrWindowUnavailable = errors.New("the approval window could not be opened")
	// ErrPromptTimeout: the dialog did not answer within its limit.
	ErrPromptTimeout = errors.New("prompt timed out")
)
