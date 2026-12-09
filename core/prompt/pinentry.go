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
