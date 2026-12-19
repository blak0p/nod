package window

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Visible renders control, bidi and invisible format characters visibly
// (S7), so a command cannot hide text behind a bidi override or a terminal
// escape and the user sees exactly what would run: every C0 control except
// newline and tab (ESC included), DEL, the C1 controls, the bidi/format
// characters (zero-width space and joiner, word joiner, BOM, bidi marks,
// overrides and isolates), the line/paragraph separators and the invisible
// fillers appear as "\xNN" or "<U+XXXX>". Invalid UTF-8 bytes show as "\xNN".
// The executed command is never changed: this rendering exists for the
// window text only. Pure function.
func Visible(s string) string {
	if !strings.ContainsFunc(s, visibleRune) && utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			// Invalid UTF-8: show the byte, never drop it.
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case !visibleRune(r):
			b.WriteRune(r)
		case r < 0x80:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			fmt.Fprintf(&b, "<U+%04X>", r)
		}
		i += size
	}
	return b.String()
}

// visibleRune reports whether r must be rendered visibly: a C0/C1/DEL
// control (newline and tab stay — they carry the command's own structure),
// a format/bidi character, a line or paragraph separator, or an invisible
// filler.
func visibleRune(r rune) bool {
	if r == '\n' || r == '\t' {
		return false
	}
	if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
		return true
	}
	switch r {
	case 0x115F, 0x1160, 0x2800, 0x3164, 0xFFA0: // the invisible fillers (Hangul/Braille, unicode.Lo)
		return true
	}
	return false
}

// LineVisible renders a value that sits inside one line (the reason, the
// cwd, a secret name): Visible plus a visible newline and tab, so the field
// can never create a line of its own.
func LineVisible(s string) string {
	s = Visible(s)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\t", `\t`)
	return s
}
