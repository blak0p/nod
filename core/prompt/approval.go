package prompt

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Fixed limits of the full-detail approval dialog (S1; the user's decision
// L13 «un comando nunca va a tener mas de 100 palabras» and the spike
// conclusion L14): the core never shows a command it cannot show fully. A
// command over MaxCommandBytes or MaxCommandLines is refused BEFORE any
// dialog opens, with an error naming its length and the limit and telling
// the agent to split the command; nothing runs. One limit for all backends:
// the same check fires on every platform and program.
//
// The numbers keep the whole pinentry SETDESC — the detail text (command,
// cwd, secret names, sudo, warning) after makeVisible renders control/bidi/
// invisible characters visibly and after Assuan percent-encoding — under the
// 1000-byte Assuan line limit (assuanMaxLine = 990) with margin:
//
//	800 command bytes render at worst 4 bytes per input byte (a C0/DEL byte
//	becomes "\xNN", a 2-byte C1 control becomes "<U+0085>"):   3200 bytes
//
// That alone can exceed the line, so CheckCommandLimit also measures the
// exact rendered detail (command + cwd + names + sudo + warning) after
// percent-encoding and refuses anything over detailMaxLineBytes, the budget
// that leaves the SETDESC line under assuanMaxLine with margin:
//
//	detailMaxLineBytes = 900
//	SETDESC line worst case = len("SETDESC ") (8) + 900 encoded bytes
//	                       = 908 < assuanMaxLine (990)  -> margin kept.
//
// 800 bytes / 20 lines bound the commands real requests carry (a command
// over them is refused with the length and the limit named); 900 bytes is
// the hard guarantee that no dialog text is ever truncated, because a
// truncated approval is not an approval (S2: a backend that cannot show all
// fields is refused instead of showing a partial dialog).
const (
	MaxCommandBytes    = 800
	MaxCommandLines    = 20
	detailMaxLineBytes = 900
)

// approvalTitle is the dialog title of the approval window.
const approvalTitle = "nod · approve command"

// Adapter identifies the requesting agent adapter in the approval dialog.
type Adapter struct {
	Name    string
	Version string
}

// Approval is one full-detail approval dialog request: the reason the agent
// wrote (shown above the command, labelled as what the agent says) and the
// requesting adapter, the exact command and cwd to show, the secret NAMES and
// the sudo password to collect as masked fields, in that order (the sudo
// password last). Values are collected, never shown in the dialog text.
type Approval struct {
	// Reason is the one-line reason the agent wrote for this call (S2).
	Reason string
	// Adapter names the agent adapter that sent the request.
	Adapter Adapter
	Command string
	Cwd     string
	Secrets []string // secret NAMES, in request order
	Sudo    bool     // also collect the sudo password
	// Elevated reports the command runs elevated even when no sudo password
	// field is collected (the platform confirms the elevation through the OS,
	// R1-001): the detail then still shows sudo yes and the runs-as-root
	// warning, while no password field is added.
	Elevated bool
}

// fields names the masked fields in dialog order: one per secret name, then
// the sudo password when sudo is requested.
func (a Approval) fields() []string {
	out := append([]string(nil), a.Secrets...)
	if a.Sudo {
		out = append(out, "sudo password")
	}
	return out
}

// collectApprovalChain is the system-dialog chain CollectApproval used before
// the core window (S7): NOT reachable from CollectApproval any more — the
// window is the only approval (S7, S9) and a window that cannot open refuses.
// The backends stay until T9 removes the old dialog paths; their tests drive
// this function directly. It opens the ONE full-detail approval dialog of a
// collect request and returns the collected secret values by name and the sudo
// password. Deny, cancel, any dialog failure, an empty value, or a command
// over the fixed limit means nothing is collected and the caller runs
// nothing. The returned errors never contain a value.
//
// Dispatch is by the resolved prompt program, so each platform's own dialog
// is used where the chain picks it:
//
//   - pinentry: one Assuan session — SETTITLE, SETDESC (the percent-encoded
//     detail), SETOK Run, SETCANCEL Deny, then one SETPROMPT/GETPIN per
//     value; an ERR reply is a deny.
//   - zenity: one --forms window — the Pango-escaped detail in --text, Run
//     and Deny labels, one --add-password per value, an explicit
//     --separator, values parsed by count.
//   - kdialog: the detail as dialog text with one --password field. kdialog
//     cannot show several masked fields in one window, so a request with
//     more than one value is refused before any dialog. Shape documented in
//     the code: not verified on a real KDE desktop (L10).
//   - systemd-ask-password: the terminal fallback — the detail printed in
//     the prompt text, one prompt per value; an empty value (EOF/SIGINT exit
//     0 with no value, L9) is a deny.
//   - osascript (macOS): ONE JXA NSAlert window — the constant script runs
//     with -l JavaScript -e, the detail and the field labels travel as argv
//     items read in run(argv), Run prints a JSON array of the values and
//     exits 0; Deny/cancel exits non-zero with no output. The parse is
//     strict: malformed output, a wrong value count or a non-zero exit fail
//     closed with no values.
//   - PowerShell programs (powershell.exe / pwsh, Windows): ONE WinForms
//     window — the fixed script from the osadapter runs with -NoProfile
//     -NonInteractive (-STA for Windows PowerShell), the detail and the JSON
//     field labels travel as environment data, never inside the script
//     source; Run prints a UTF-8 JSON array and exits 0, otherwise the
//     process exits non-zero with no output. Same strict parse.
//
// Any other program — the generic contract — keeps the per-value collection
// it had.
func collectApprovalChain(ctx context.Context, ap Approval) (map[string]string, string, error) {
	fields := ap.fields()
	if len(fields) == 0 {
		return nil, "", errors.New("approval request has no values to collect")
	}
	if err := CheckCommandLimit(ap); err != nil {
		return nil, "", err
	}
	program, err := resolve()
	if err != nil {
		return nil, "", err
	}
	// The window lock (S3): at most one approval window at a time across
	// concurrent nod exec processes. The lock is held ONLY while the dialog
	// is open, never while the command runs; the wait honors ctx.
	unlock, err := acquireWindowLock(ctx)
	if err != nil {
		// A cancel/timeout while waiting keeps its context error; any other
		// lock failure means the window cannot open: fail closed (S7).
		if ctx.Err() == nil {
			err = fmt.Errorf("%w: %v", ErrWindowUnavailable, err)
		}
		return nil, "", err
	}
	defer unlock()
	switch base := filepath.Base(program); {
	case isPinentry(program):
		return collectApprovalPinentry(ctx, program, ap, fields)
	case base == "zenity":
		return collectApprovalZenity(ctx, program, ap, fields)
	case base == "kdialog":
		if len(fields) > 1 {
			return nil, "", fmt.Errorf("kdialog cannot collect %d masked values in one dialog; use pinentry, zenity or systemd-ask-password, or set %s to a program that can", len(fields), EnvProgram)
		}
		return collectApprovalKdialog(ctx, program, ap, fields[0])
	case base == "systemd-ask-password":
		return collectApprovalSequential(ctx, ap, fields)
	case base == "osascript":
		return collectApprovalOsaScript(ctx, program, ap, fields)
	case isPowerShellProgram(base):
		return collectApprovalWindows(ctx, program, ap, fields)
	default:
		// The generic contract: one prompt per value, the detail as the
		// prompt text.
		return collectApprovalSequential(ctx, ap, fields)
	}
}

// isPowerShellProgram reports whether the resolved program is a PowerShell
// program: the same set the Windows dialog builders accept
// (osadapter.WindowsApprovalArgv). The check is on the base name the switch
// already computed, so an absolute path (Windows backslashes included) is
// matched by its last element.
func isPowerShellProgram(base string) bool {
	switch strings.ToLower(base) {
	case "pwsh", "pwsh.exe", "powershell", "powershell.exe":
		return true
	}
	return false
}

// CheckCommandLimit refuses a command the approval dialog cannot show fully,
// before any dialog opens (S1, L13/L14): over MaxCommandBytes, over
// MaxCommandLines, or over detailMaxLineBytes once rendered and
// percent-encoded. The error names the length and the limit and tells the
// agent to split the command; the caller runs nothing.
func CheckCommandLimit(ap Approval) error {
	command := ap.Command
	if len(command) > MaxCommandBytes {
		return fmt.Errorf("command is %d bytes, over the %d-byte limit: split the command into shorter commands and approve each", len(command), MaxCommandBytes)
	}
	if n := strings.Count(command, "\n") + 1; n > MaxCommandLines {
		return fmt.Errorf("command is %d lines, over the %d-line limit: split the command into shorter commands and approve each", n, MaxCommandLines)
	}
	// The rendered detail is what a backend shows and what pinentry carries
	// percent-encoded in one SETDESC line; measure it exactly.
	detail := assuanEncode(approvalDetail(ap))
	if len(detail) > detailMaxLineBytes {
		return fmt.Errorf("command needs %d bytes of dialog detail, over the %d-byte limit: split the command into shorter commands and approve each", len(detail), detailMaxLineBytes)
	}
	return nil
}

// approvalDetail renders the full approval detail: the reason the agent
// wrote (S2, above the command, labelled as what the agent says) and the
// requesting adapter, then the exact command (with control/bidi/invisible
// characters made visible, S4), the cwd, the secret NAMES, sudo yes/no and
// the "runs as root" warning when sudo is requested. Values are never part of
// it — only names. The reason and the adapter stay inside one line each
// (fieldVisible), so they can never fake dialog lines.
func approvalDetail(ap Approval) string {
	var b strings.Builder
	if ap.Reason != "" {
		b.WriteString("Agent says: ")
		b.WriteString(fieldVisible(ap.Reason))
		b.WriteString("\n")
	}
	if name := strings.TrimSpace(ap.Adapter.Name + " " + ap.Adapter.Version); name != "" {
		b.WriteString("adapter: ")
		b.WriteString(fieldVisible(name))
		b.WriteString("\n")
	}
	b.WriteString("Command:\n")
	b.WriteString(makeVisible(ap.Command))
	b.WriteString("\n\ncwd: ")
	if ap.Cwd == "" {
		b.WriteString("(the core's working directory)")
	} else {
		// The cwd sits inside one detail line: a newline in it must not
		// create a dialog line (A1), so it is rendered visibly.
		b.WriteString(fieldVisible(ap.Cwd))
	}
	if len(ap.Secrets) > 0 {
		b.WriteString("\nsecrets: ")
		// Names are protocol-validated identifiers; defensively they also
		// stay inside one line (A1).
		b.WriteString(fieldVisible(strings.Join(ap.Secrets, ", ")))
	} else {
		b.WriteString("\nsecrets: none")
	}
	// The warning follows the requested elevation, not the password field:
	// a platform that confirms the elevation itself (UAC) still runs as root.
	if ap.Sudo || ap.Elevated {
		b.WriteString("\nsudo: yes\n⚠ runs as root")
	} else {
		b.WriteString("\nsudo: no")
	}
	return b.String()
}

// collectApprovalSequential collects one value per prompt, each showing the
// full detail (the terminal fallback shape and the collection the core had
// for programs without a native full-detail dialog). A deny or failure
// anywhere collects nothing.
func collectApprovalSequential(ctx context.Context, ap Approval, fields []string) (map[string]string, string, error) {
	detail := approvalDetail(ap)
	var secrets map[string]string
	for _, name := range ap.Secrets {
		value, err := Collect(ctx, "nod · "+name, detail)
		if err != nil {
			return nil, "", fmt.Errorf("secret %s: %w", name, err)
		}
		if secrets == nil {
			secrets = map[string]string{}
		}
		secrets[name] = value
	}
	var sudo string
	if ap.Sudo {
		var err error
		sudo, err = Collect(ctx, "nod · sudo password", detail)
		if err != nil {
			return nil, "", fmt.Errorf("sudo password: %w", err)
		}
	}
	return secrets, sudo, nil
}
