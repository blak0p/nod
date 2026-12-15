package prompt

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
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

// collectPinentryValue asks pinentry for one value through its Assuan
// protocol: the whole conversation is written to its stdin, and the value is
// the percent-decoded D line of its reply. An ERR reply is a cancel (a deny);
// no D line is an empty value. The returned error never contains the value.
func collectPinentryValue(ctx context.Context, program, title, prompt string) (string, error) {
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
			return "", fmt.Errorf("%w (%s: returned an error)", ErrDenied, filepath.Base(program))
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
		return "", fmt.Errorf("%w: prompt returned an empty value", ErrDenied)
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
// dialog INTERACTIVELY: each command is written to pinentry's stdin, its
// reply read, and only then the next command is sent (review advisory
// R3/R4: a real pinentry keeps reading its stdin, so a conversation queued up
// front would open a dialog for every field even after a Deny). The session
// is SETTITLE, SETDESC carrying the percent-encoded full approval detail,
// SETOK Run, SETCANCEL Deny, then one SETPROMPT naming the field and one
// GETPIN per value (secret names first, the sudo password last), then BYE.
// The first ERR reply is a deny: BYE is sent and the session stops there —
// no further command runs and no value is returned. The D lines are
// percent-decoded back to the values, which never appear in any error.
func collectApprovalPinentry(ctx context.Context, program string, ap Approval, fields []string) (map[string]string, string, error) {
	cmd, err := newCommand(ctx, program)
	if err != nil {
		return nil, "", err
	}
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, "", err
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		// R1-002: the first pipe's fds must not leak when the second fails.
		stdinR.Close()
		stdinW.Close()
		return nil, "", err
	}
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	if err := cmd.Start(); err != nil {
		stdinR.Close()
		stdinW.Close()
		stdoutR.Close()
		stdoutW.Close()
		return nil, "", fmt.Errorf("%w (%s: %v)", ErrWindowUnavailable, filepath.Base(program), err)
	}
	// The parent keeps only the write ends: pinentry owns the read ends, and
	// once it exits the reader sees EOF.
	stdinR.Close()
	stdoutW.Close()
	s := newAssuanDriver(stdinW, stdoutR)
	defer s.close()
	values, err := s.runApprovalSession(ap, fields)
	// The session always ends with BYE and a closed stdin (runApprovalSession
	// sends it on every path); cmd.Wait then lets pinentry process the BYE
	// and exit, and REAPS it: without the Wait a zombie and the exec
	// watchCtx goroutine lingered on every path, the caller's context cancel
	// could SIGKILL pinentry while it was still reading BYE, and its exit
	// status never gated the outcome (the baseline runPrompt failed closed
	// on a non-zero exit). The Wait is bounded by the context (CommandContext
	// kills a hung pinentry) and by the command's WaitDelay.
	waitErr := cmd.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		// The context killed a pinentry that never answered (or answered too
		// late): the timeout is the outcome, whatever the kill reported.
		return nil, "", fmt.Errorf("%w", ErrPromptTimeout)
	}
	if err != nil {
		// The session already failed (deny, stopped stream, ...); the process
		// death adds nothing, but it is still reaped by the Wait above.
		return nil, "", err
	}
	if waitErr != nil {
		// A complete session whose process then exited non-zero or died is a
		// failure: its values are never accepted.
		return nil, "", fmt.Errorf("%w (%s: %v)", ErrWindowUnavailable, filepath.Base(program), waitErr)
	}
	return splitApprovalValues(ap, values)
}

// assuanDriver writes protocol lines to pinentry's stdin and reads its
// replies line by line, skipping the lines a session may legally carry that
// are not answers ("#" comments and "S name=value" status lines; the core
// never sends INQUIRE — A2). Everything else unexpected fails closed.
type assuanDriver struct {
	in   io.WriteCloser
	out  *os.File
	scan *bufio.Scanner
}

func newAssuanDriver(in io.WriteCloser, out *os.File) *assuanDriver {
	scan := bufio.NewScanner(out)
	// One D line may carry a whole value: the bound matches the value cap.
	scan.Buffer(make([]byte, 0, 64*1024), maxPromptValueBytes+4096)
	return &assuanDriver{in: in, out: out, scan: scan}
}

// send writes one protocol line to pinentry.
func (d *assuanDriver) send(line string) error {
	_, err := d.in.Write([]byte(line))
	return err
}

// bye ends the session politely; it is sent even after a failure so pinentry
// never waits on a dialog the user already declined.
func (d *assuanDriver) bye() {
	d.in.Write([]byte("BYE\n"))
	d.in.Close()
}

// close releases the driver's resources; safe to call more than once.
func (d *assuanDriver) close() {
	d.out.Close()
}

// next reads the next answer line, skipping comments and status lines; ok is
// false when the stream ended (pinentry exited or stopped answering) or a
// line was too long to read.
func (d *assuanDriver) next() (line string, ok bool) {
	for d.scan.Scan() {
		l := strings.TrimSuffix(d.scan.Text(), "\r")
		if strings.HasPrefix(l, "#") || l == "S" || strings.HasPrefix(l, "S ") {
			continue
		}
		return l, true
	}
	return "", false
}

// expectOK sends one command and requires its OK reply. An ERR reply is a
// deny; the session returns at once, so no further command is ever sent.
func (d *assuanDriver) expectOK(command string) error {
	if err := d.send(command); err != nil {
		return approvalStopped()
	}
	l, ok := d.next()
	if !ok {
		return approvalStopped()
	}
	switch {
	case strings.HasPrefix(l, "OK"):
		return nil
	case strings.HasPrefix(l, "ERR"):
		return approvalDenied()
	default:
		return approvalStopped()
	}
}

// runApprovalSession drives the interactive session: the four setup commands,
// then one SETPROMPT/GETPIN per field. It returns one value per field; the
// first ERR anywhere denies the whole session. BYE ends the session on every
// path — a denied session sends it too, so pinentry never keeps a dialog open
// the user already declined.
func (d *assuanDriver) runApprovalSession(ap Approval, fields []string) (values []string, err error) {
	defer func() {
		d.bye()
		if err != nil {
			values = nil
		}
	}()
	// The greeting arrives unprompted; an error reply before any dialog is a
	// deny too.
	if g, ok := d.next(); ok && strings.HasPrefix(g, "ERR") {
		return nil, approvalDenied()
	}
	for _, command := range []string{
		assuanLine("SETTITLE", approvalTitle),
		assuanLine("SETDESC", approvalDetail(ap)),
		"SETOK Run\n",
		"SETCANCEL Deny\n",
	} {
		if err := d.expectOK(command); err != nil {
			return nil, err
		}
	}
	values = make([]string, 0, len(fields))
	for _, name := range fields {
		if err := d.expectOK(assuanLine("SETPROMPT", name)); err != nil {
			return nil, err
		}
		value, err := d.getpin()
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}

// getpin sends one GETPIN and collects its D lines until the OK that closes
// them. An ERR reply denies the session; a stream that stops answering fails
// closed. The value is percent-decoded, cut at the first newline and bounded.
func (d *assuanDriver) getpin() (string, error) {
	if err := d.send("GETPIN\n"); err != nil {
		return "", approvalStopped()
	}
	var cur strings.Builder
	for {
		l, ok := d.next()
		if !ok {
			return "", approvalStopped()
		}
		switch {
		case strings.HasPrefix(l, "ERR"):
			return "", approvalDenied()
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
			return value, nil
		default:
			return "", approvalStopped()
		}
	}
}

// splitApprovalValues maps the parsed field values onto the request: the
// secret names first, the sudo password last. An empty value is a failure —
// an empty approval is no approval — and the error never contains a value.
func splitApprovalValues(ap Approval, values []string) (map[string]string, string, error) {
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
	if ap.Sudo {
		if values[len(ap.Secrets)] == "" {
			return nil, "", fmt.Errorf("%w: approval returned an empty value for the sudo password; nothing was approved", ErrDenied)
		}
		return secrets, values[len(ap.Secrets)], nil
	}
	return secrets, "", nil
}

func approvalDenied() error {
	return fmt.Errorf("%w (pinentry: returned an error)", ErrDenied)
}

func approvalStopped() error {
	return fmt.Errorf("%w: session stopped answering; nothing was approved", ErrWindowUnavailable)
}
