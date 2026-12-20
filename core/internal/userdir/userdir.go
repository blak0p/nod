// Package userdir owns the per-user directory under the OS temp dir shared by
// the window lock (core/prompt) and the repeat state (core/repeat).
package userdir

import "strings"

// SanitizeName reduces s to one path component that cannot nest or escape:
// only ASCII letters, digits, '-' and '_' survive; every other byte becomes
// '_'. An empty result becomes "unknown".
func SanitizeName(s string) string {
	if s == "" {
		return "unknown"
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
			b.WriteByte(c)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// SDDL builds the protected (no inheritance) DACL that grants full access
// only to the user SID and to SYSTEM, inherited by files and subdirectories.
func SDDL(sid string) string {
	return "D:P(A;OICI;FA;;;" + sid + ")(A;OICI;FA;;;SY)"
}
