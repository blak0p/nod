package prompt

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// zenitySeparator is the explicit field separator of the zenity --forms
// dialog. TAB, not the default "|": a single-line entry cannot carry a typed
// TAB (it moves focus), so a value containing the separator — the common
// case, e.g. "TOKEN|name" — still parses by count. A value that carries the
// separator anyway (a paste) makes the output ambiguous; the parse then
// fails closed (deny) instead of assigning values to the wrong fields.
const zenitySeparator = "\t"

// collectApprovalZenity opens the ONE --forms dialog of the request: the
// Pango-escaped full approval detail in --text, Run/Deny labels, one
// --add-password per value, an explicit --separator. Exit 0 is Run (values
// on stdout, parsed by count), 1 is Deny, anything else — the SIGSEGV exit
// 139 seen on Wayland (L11) included — is a Deny with an error. Nothing is
// collected unless every field comes back with a value.
func collectApprovalZenity(ctx context.Context, program string, ap Approval, fields []string) (map[string]string, string, error) {
	args := []string{
		"--forms",
		"--title", approvalTitle,
		"--ok-label", "Run",
		"--cancel-label", "Deny",
		// B1: real zenity runs --text through g_strcompress, which eats
		// everything after a C-style escape — a literal \000 in the command
		// truncated the rest of the dialog detail (verified on zenity 4.2.2
		// under Xvfb). Doubling every backslash after makeVisible and the
		// Pango escaping makes the text render literally: \000, a\nb,
		// a\\b and \x1b all survive as what they are.
		"--text", pangoEscape(doubleBackslashes(approvalDetail(ap))),
		"--separator", zenitySeparator,
	}
	for _, name := range fields {
		args = append(args, "--add-password", name)
	}
	cmd, err := newCommand(ctx, program, args...)
	if err != nil {
		return nil, "", err
	}
	cmd.Stdin = nil
	out := &boundedBuffer{max: len(fields)*maxPromptValueBytes + 4096}
	cmd.Stdout = out
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, "", fmt.Errorf("%w", ErrPromptTimeout)
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1 {
			return nil, "", fmt.Errorf("%w (Deny)", ErrDenied)
		}
		return nil, "", fmt.Errorf("%w (%s: %v)", ErrDenied, filepath.Base(program), runErr)
	}
	values := splitBySeparator(strings.TrimSuffix(string(out.buf), "\n"))
	if len(values) != len(fields) {
		return nil, "", fmt.Errorf("%w: approval dialog returned %d values for %d fields (a value may contain the separator); nothing was approved", ErrWindowUnavailable, len(values), len(fields))
	}
	var secrets map[string]string
	for i, name := range ap.Secrets {
		if values[i] == "" {
			return nil, "", fmt.Errorf("%w: approval returned an empty value for %s; nothing was approved", ErrDenied, name)
		}
		if secrets == nil {
			secrets = map[string]string{}
		}
		secrets[name] = values[i]
	}
	var sudo string
	if ap.Sudo {
		sudo = values[len(ap.Secrets)]
		if sudo == "" {
			return nil, "", fmt.Errorf("%w: approval returned an empty value for the sudo password; nothing was approved", ErrDenied)
		}
	}
	return secrets, sudo, nil
}

// doubleBackslashes doubles every backslash, so a text passed through a
// C-escape processor (zenity's g_strcompress, B1) renders literally.
func doubleBackslashes(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	return strings.ReplaceAll(s, `\`, `\\`)
}

// splitBySeparator splits s by the dialog separator, keeping empty fields:
// the field count is the dialog's contract, so a value carrying the
// separator shows up as a count mismatch (fail closed) instead of a
// silently wrong assignment.
func splitBySeparator(s string) []string {
	if s == "" {
		return []string{""}
	}
	return strings.Split(s, zenitySeparator)
}

// collectApprovalKdialog shows the full approval detail as the dialog text
// with one --password field: kdialog carries one masked field per window, so
// CollectApproval refuses a request with more than one value before any
// dialog. Shape documented as not verified on a real KDE desktop (L10):
// kdialog is not installed on the spike machine; the tests drive a fake
// executable. Exit 0 is Run (the value on stdout), anything else — cancel,
// Deny, ESC — is a deny; nothing is collected.
//
// B1 conclusion: the backslash doubling is zenity-specific. kdialog is a Qt
// program — its dialog text is not run through GLib's g_strcompress, so a
// literal \000 in the text is shown as-is and cannot truncate the detail;
// doubling would instead show a doubled backslash. kdialog is absent on this
// machine (L10), so this conclusion is documented, not verified: if a real
// KDE test ever shows escape processing, apply doubleBackslashes here too.
func collectApprovalKdialog(ctx context.Context, program string, ap Approval, field string) (map[string]string, string, error) {
	title := approvalTitle + " · " + field
	args := []string{"--title", title, "--password", pangoEscape(approvalDetail(ap))}
	cmd, err := newCommand(ctx, program, args...)
	if err != nil {
		return nil, "", err
	}
	cmd.Stdin = nil
	out := &firstLine{}
	cmd.Stdout = out
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, "", fmt.Errorf("%w", ErrPromptTimeout)
	}
	if runErr != nil {
		return nil, "", fmt.Errorf("%w (%s: %v)", ErrDenied, filepath.Base(program), runErr)
	}
	value := strings.TrimSuffix(string(out.buf), "\r")
	if value == "" {
		return nil, "", fmt.Errorf("%w: approval returned an empty value for %s; nothing was approved", ErrDenied, field)
	}
	if ap.Sudo {
		return nil, value, nil
	}
	return map[string]string{field: value}, "", nil
}
