package prompt

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// assuanMaxLine bounds one protocol line we send, below the Assuan limit of
// 1000 bytes, so a long prompt is cut instead of rejected by pinentry.
const assuanMaxLine = 990

// truncatedMarker ends a text that was cut to fit one protocol line.
const truncatedMarker = "… (truncated)"

// isPinentry reports whether program speaks the pinentry Assuan protocol.
func isPinentry(program string) bool {
	return strings.HasPrefix(filepath.Base(program), "pinentry")
}

// collectPinentry asks pinentry for one value through its Assuan protocol:
// the whole conversation is written to its stdin, and the value is the
// percent-decoded D line of its reply. An ERR reply is a cancel; no D line
// is an empty value. The returned error never contains the value.
func collectPinentry(ctx context.Context, program, title, prompt string) (string, error) {
	conversation := assuanLine("SETTITLE", title) +
		assuanLine("SETDESC", prompt) +
		"SETPROMPT Value:\n" +
		"GETPIN\n" +
		"BYE\n"
	cmd, err := newCommand(ctx, program)
	if err != nil {
		return "", err
	}
	cmd.Stdin = strings.NewReader(conversation)
	out := &boundedBuffer{max: 4*maxPromptValueBytes + 4096}
	cmd.Stdout = out
	if err := runPrompt(ctx, program, cmd); err != nil {
		return "", err
	}
	var data strings.Builder
	for _, line := range strings.Split(string(out.buf), "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.HasPrefix(line, "ERR"):
			return "", fmt.Errorf("prompt was cancelled or failed (%s: returned an error)", filepath.Base(program))
		case strings.HasPrefix(line, "D "):
			data.WriteString(line[2:])
		}
	}
	value := assuanDecode(data.String())
	if i := strings.IndexByte(value, '\n'); i >= 0 {
		value = value[:i]
	}
	value = strings.TrimSuffix(value, "\r")
	if len(value) > maxPromptValueBytes {
		value = value[:maxPromptValueBytes]
	}
	if value == "" {
		return "", errors.New("prompt returned an empty value")
	}
	return value, nil
}

// assuanLine renders "COMMAND text\n" with text percent-encoded and cut on a
// UTF-8 boundary, with truncatedMarker, so the line fits assuanMaxLine.
func assuanLine(command, text string) string {
	budget := assuanMaxLine - len(command) - 1
	encoded := assuanEncode(text)
	if len(encoded) > budget {
		budget -= len(truncatedMarker)
		var b strings.Builder
		for _, r := range text {
			enc := assuanEncode(string(r))
			if b.Len()+len(enc) > budget {
				break
			}
			b.WriteString(enc)
		}
		encoded = b.String() + truncatedMarker
	}
	return command + " " + encoded + "\n"
}

// assuanEncode percent-encodes "%" and every control byte (CR and LF would
// end the line; NUL, ESC and the rest never reach pinentry raw).
func assuanEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c == '%' || c < 0x20 || c == 0x7f {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// assuanDecode reverses any %XX escape; a malformed escape stays as is.
func assuanDecode(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// boundedBuffer keeps at most max bytes written to it.
type boundedBuffer struct {
	buf []byte
	max int
}

func (w *boundedBuffer) Write(p []byte) (int, error) {
	if room := w.max - len(w.buf); room > 0 {
		if len(p) > room {
			w.buf = append(w.buf, p[:room]...)
		} else {
			w.buf = append(w.buf, p...)
		}
	}
	return len(p), nil
}

// collectApprovalPinentry drives the ONE Assuan session of the approval
// dialog: SETTITLE, SETDESC carrying the percent-encoded full approval
// detail, SETOK Run, SETCANCEL Deny, then one SETPROMPT naming the field and
// one GETPIN per value (secret names first, the sudo password last), then
// BYE. An ERR reply anywhere is a deny; the D lines are percent-decoded back
// to the values, which never appear in any error.
func collectApprovalPinentry(ctx context.Context, program string, ap Approval, fields []string) (map[string]string, string, error) {
	conversation := assuanLine("SETTITLE", approvalTitle) +
		assuanLine("SETDESC", approvalDetail(ap)) +
		assuanLine("SETOK", "Run") +
		assuanLine("SETCANCEL", "Deny")
	for _, name := range fields {
		conversation += assuanLine("SETPROMPT", name) + "GETPIN\n"
	}
	conversation += "BYE\n"

	cmd, err := newCommand(ctx, program)
	if err != nil {
		return nil, "", err
	}
	cmd.Stdin = strings.NewReader(conversation)
	out := &boundedBuffer{max: len(fields)*maxPromptValueBytes + 4096}
	cmd.Stdout = out
	if err := runPrompt(ctx, program, cmd); err != nil {
		return nil, "", err
	}
	values, err := parseApprovalValues(string(out.buf), len(fields))
	if err != nil {
		return nil, "", err
	}
	return splitApprovalValues(ap, values)
}

// parseApprovalValues walks the pinentry reply stream of the approval
// session and returns one value per field. The stream is the greeting, one
// OK per SETTITLE/SETDESC/SETOK/SETCANCEL/SETPROMPT command, then per GETPIN
// its percent-decoded D lines closed by OK, and the closing OK of BYE. An
// ERR anywhere is a deny; a stream that stops answering fails closed.
func parseApprovalValues(reply string, nFields int) ([]string, error) {
	lines := assuanSessionLines(reply)
	li := 0
	next := func() string {
		if li < len(lines) {
			l := strings.TrimSuffix(lines[li], "\r")
			li++
			return l
		}
		return ""
	}
	// The greeting; an error reply before any dialog is a deny too.
	if g := next(); strings.HasPrefix(g, "ERR") {
		return nil, approvalDenied()
	}
	// SETTITLE, SETDESC, SETOK and SETCANCEL each answer one OK.
	for i := 0; i < 4; i++ {
		if l := next(); !strings.HasPrefix(l, "OK") {
			if strings.HasPrefix(l, "ERR") {
				return nil, approvalDenied()
			}
			return nil, approvalStopped()
		}
	}
	values := make([]string, 0, nFields)
	for f := 0; f < nFields; f++ {
		// SETPROMPT answers OK, then GETPIN its D lines closed by OK.
		if l := next(); !strings.HasPrefix(l, "OK") {
			if strings.HasPrefix(l, "ERR") {
				return nil, approvalDenied()
			}
			return nil, approvalStopped()
		}
		var cur strings.Builder
	getpin: // the OK that closes this GETPIN ends the field
		for {
			l := next()
			switch {
			case strings.HasPrefix(l, "ERR"):
				return nil, approvalDenied()
			case strings.HasPrefix(l, "D "):
				cur.WriteString(l[2:])
			case strings.HasPrefix(l, "OK"):
				value := assuanDecode(cur.String())
				if i := strings.IndexByte(value, '\n'); i >= 0 {
					value = value[:i]
				}
				value = strings.TrimSuffix(value, "\r")
				if len(value) > maxPromptValueBytes {
					value = value[:maxPromptValueBytes]
				}
				values = append(values, value)
				break getpin
			default:
				return nil, approvalStopped()
			}
		}
	}
	if len(values) != nFields {
		return nil, approvalStopped()
	}
	return values, nil
}

// splitApprovalValues maps the parsed field values onto the request: the
// secret names first, the sudo password last. An empty value is a failure —
// an empty approval is no approval — and the error never contains a value.
func splitApprovalValues(ap Approval, values []string) (map[string]string, string, error) {
	var secrets map[string]string
	for i, name := range ap.Secrets {
		if values[i] == "" {
			return nil, "", fmt.Errorf("approval returned an empty value for %s; nothing was approved", name)
		}
		if secrets == nil {
			secrets = map[string]string{}
		}
		secrets[name] = values[i]
	}
	if ap.Sudo {
		if values[len(ap.Secrets)] == "" {
			return nil, "", errors.New("approval returned an empty value for the sudo password; nothing was approved")
		}
		return secrets, values[len(ap.Secrets)], nil
	}
	return secrets, "", nil
}

func approvalDenied() error {
	return errors.New("approval was denied (pinentry: returned an error)")
}

// assuanSessionLines splits a pinentry reply into its protocol lines and
// drops the lines a session may legally carry that are not answers: "#"
// comments and status lines ("S name=value"; the core never sends INQUIRE,
// so a status line is informational). Everything else unexpected still fails
// closed (A2).
func assuanSessionLines(reply string) []string {
	var out []string
	for _, line := range strings.Split(strings.TrimSuffix(reply, "\n"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "#") || line == "S" || strings.HasPrefix(line, "S ") {
			continue
		}
		out = append(out, line)
	}
	return out
}

func approvalStopped() error {
	return errors.New("approval session stopped answering; nothing was approved")
}
