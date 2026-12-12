package prompt

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// makeVisible renders control, bidi and invisible format characters visibly
// (S4), so a command cannot hide text behind a bidi override or a terminal
// escape and the user sees exactly what would run: every C0 control except
// newline and tab (ESC included), DEL, the C1 controls, the bidi/format
// characters, the line/paragraph separators and the invisible fillers appear
// as "\xNN" or "<U+XXXX>". The executed command is never changed: this
// rendering exists for the dialog text only.
//
// U+2028/U+2029 (Zl/Zp) are rendered visibly too (F1): GTK shows them as
// real line breaks, which would fake dialog lines and dodge the 20-line
// limit; the invisible fillers (U+115F, U+1160, U+2800, U+3164, U+FFA0) are
// blank-looking characters with the same risk.
func makeVisible(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return visibleRune(r) }) && utf8.ValidString(s) {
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

// fieldVisible renders a value that sits inside one detail line — the cwd,
// a secret name (A1): makeVisible's control/bidi/invisible rendering plus a
// visible newline and tab, so the field can never create a dialog line.
func fieldVisible(s string) string {
	s = makeVisible(s)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\t", `\t`)
	return s
}

// pangoEscape escapes the three characters Pango gives meaning in markup
// (&, <, >), so the command text is shown literally in zenity and kdialog
// (S4): --no-markup does not suppress markup parsing in zenity --forms (L7/
// L11), so the core escapes itself.
func pangoEscape(s string) string {
	if !strings.ContainsAny(s, "&<>") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
