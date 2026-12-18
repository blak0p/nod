package prompt

import (
	"strings"

	"nod/core/window"
)

// makeVisible renders control, bidi and invisible format characters visibly
// (S7) for the dialog text: the shared implementation lives in core/window,
// which the approval window uses too, so every backend shows the same thing.
// The executed command is never changed.
func makeVisible(s string) string { return window.Visible(s) }

// fieldVisible renders a value that sits inside one detail line — the cwd,
// a secret name (A1): makeVisible plus a visible newline and tab, so the
// field can never create a dialog line.
func fieldVisible(s string) string { return window.LineVisible(s) }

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
