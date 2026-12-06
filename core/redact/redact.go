// Package redact removes secret values from text before it reaches an agent.
package redact

import (
	"sort"
	"strings"
)

// Marker replaces every redacted value.
const Marker = "[REDACTED]"

// minLineLen is the shortest line of a multi-line secret that is redacted on
// its own; shorter fragments would redact ordinary text.
const minLineLen = 4

// Redact replaces every occurrence of each secret in s with Marker. A secret
// is matched whole, without surrounding newlines, and, for multi-line secrets
// such as keys, line by line.
func Redact(s string, secrets []string) string {
	needles := map[string]struct{}{}
	for _, secret := range secrets {
		trimmed := strings.Trim(secret, "\r\n")
		if trimmed == "" {
			continue
		}
		needles[trimmed] = struct{}{}
		if strings.Contains(trimmed, "\n") {
			for _, line := range strings.Split(trimmed, "\n") {
				line = strings.TrimRight(line, "\r")
				if len(line) >= minLineLen {
					needles[line] = struct{}{}
				}
			}
		}
	}
	ordered := make([]string, 0, len(needles))
	for n := range needles {
		ordered = append(ordered, n)
	}
	// Longest first, so a secret that contains another is replaced whole.
	sort.Slice(ordered, func(i, j int) bool { return len(ordered[i]) > len(ordered[j]) })
	for _, n := range ordered {
		s = strings.ReplaceAll(s, n, Marker)
	}
	return s
}
