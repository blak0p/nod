// Package redact removes secret values from text before it reaches an agent.
//
// Besides the literal value, it removes the encodings a secret can take by
// accident on its way into a log: base64 (standard and URL-safe, any
// alignment, with or without padding), URL escaping (query and path, upper and
// lower hex) and JSON string escaping (the common encoder variants). Hex and
// reversed text are out of scope: they defend against a malicious agent, which
// nod's threat model does not cover.
package redact

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"
)

// Secret is one value to redact and the name its marker shows.
type Secret struct {
	Name  string
	Value string
}

// Marker is the text that replaces a redacted value of the named secret, e.g.
// [REDACTED:GITHUB_TOKEN] or [REDACTED:sudo].
func Marker(name string) string { return "[REDACTED:" + name + "]" }

// minLineLen is the shortest line of a multi-line secret that is redacted on
// its own; shorter fragments would redact ordinary text.
const minLineLen = 4

// MinEncodedLen is the shortest secret, in bytes, whose encoded variants are
// redacted; shorter values would match ordinary text. The literal value is
// always redacted.
const MinEncodedLen = 8

// Redact replaces every occurrence of each secret in s, literal or encoded,
// with its Marker. A secret is matched whole, without surrounding newlines,
// and, for multi-line secrets such as keys, line by line. A base64 match
// replaces the whole surrounding base64 run, since the bytes around the
// secret (e.g. "user:" in Basic auth) shift its encoding.
func Redact(s string, secrets []Secret) string {
	literals, cores := needles(secrets)
	ordered := make([]string, 0, len(literals))
	for n := range literals {
		ordered = append(ordered, n)
	}
	// Longest first, so a secret that contains another is replaced whole;
	// ties by text so the result never depends on map order.
	sort.Slice(ordered, func(i, j int) bool {
		if len(ordered[i]) != len(ordered[j]) {
			return len(ordered[i]) > len(ordered[j])
		}
		return ordered[i] < ordered[j]
	})
	for _, n := range ordered {
		s = strings.ReplaceAll(s, n, literals[n])
	}
	return redactBase64(s, cores)
}

// StripCutHead removes a partial secret left at the start of output whose
// head was cut: the longest tail of any secret (literal or encoded) that s
// starts with. Call it on text whose beginning was dropped, before Redact.
func StripCutHead(s string, secrets []Secret) string {
	literals, _ := needles(secrets)
	best := 0
	for n := range literals {
		for k := min(len(n)-1, len(s)); k > best; k-- {
			if strings.HasPrefix(s, n[len(n)-k:]) {
				best = k
				break
			}
		}
	}
	return s[best:]
}

// needles returns every literal form to replace, mapped to its marker, and
// the base64 cores mapped to theirs. When two secrets share a value, the
// first name in sorted order wins.
func needles(secrets []Secret) (literals, cores map[string]string) {
	sorted := append([]Secret(nil), secrets...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	literals, cores = map[string]string{}, map[string]string{}
	add := func(m map[string]string, n, marker string) {
		if _, taken := m[n]; !taken && n != "" {
			m[n] = marker
		}
	}
	for _, sec := range sorted {
		value := strings.Trim(sec.Value, "\r\n")
		if value == "" {
			continue
		}
		marker := Marker(sec.Name)
		add(literals, value, marker)
		if strings.Contains(value, "\n") {
			for _, line := range strings.Split(value, "\n") {
				if line = strings.TrimRight(line, "\r"); len(line) >= minLineLen {
					add(literals, line, marker)
				}
			}
		}
		if len(value) < MinEncodedLen {
			continue
		}
		for _, v := range urlVariants(value) {
			add(literals, v, marker)
		}
		for _, v := range jsonVariants(value) {
			add(literals, v, marker)
		}
		for _, c := range base64Cores(value) {
			add(cores, c, marker)
		}
	}
	return literals, cores
}

// urlVariants are the query and path escapings, with upper and lower hex.
func urlVariants(v string) []string {
	var out []string
	for _, e := range []string{url.QueryEscape(v), url.PathEscape(v)} {
		out = append(out, e, lowerPercentHex(e))
	}
	return out
}

func lowerPercentHex(s string) string {
	b := []byte(s)
	for i := 0; i+2 < len(b); i++ {
		if b[i] == '%' {
			b[i+1], b[i+2] = lowerHexDigit(b[i+1]), lowerHexDigit(b[i+2])
			i += 2
		}
	}
	return string(b)
}

func lowerHexDigit(c byte) byte {
	if c >= 'A' && c <= 'F' {
		return c + ('a' - 'A')
	}
	return c
}

// jsonVariants are the string bodies (without quotes) the common JSON
// encoders produce: Go with and without HTML escaping, JavaScript, and
// ASCII-only encoders such as Python's (\uXXXX, lower or upper hex), each
// also with "/" escaped as "\/" (PHP and some others).
func jsonVariants(v string) []string {
	var bases []string
	for _, html := range []bool{true, false} {
		var b strings.Builder
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(html)
		if e.Encode(v) == nil {
			s := strings.TrimSpace(b.String())
			bases = append(bases, s[1:len(s)-1])
		}
	}
	plain := bases[len(bases)-1]
	lower, upper := asciiOnly(plain, "%04x"), asciiOnly(plain, "%04X")
	bases = append(bases, lower, upper)
	var out []string
	for _, s := range bases {
		out = append(out, s, strings.ReplaceAll(s, "/", `\/`))
	}
	return out
}

// asciiOnly escapes every non-ASCII rune of a JSON string body as \uXXXX,
// with UTF-16 surrogate pairs above the Basic Multilingual Plane.
func asciiOnly(s, verb string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < utf8.RuneSelf:
			b.WriteRune(r)
		case r > 0xFFFF:
			r -= 0x10000
			fmt.Fprintf(&b, `\u`+verb+`\u`+verb, 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		default:
			fmt.Fprintf(&b, `\u`+verb, r)
		}
	}
	return b.String()
}

// base64Cores are, for each of the three byte alignments and both alphabets,
// the characters of the encoding that depend only on the secret's bytes:
// the edge characters, which mix in the surrounding bytes or padding, are
// stripped. Any base64 text holding the secret contains one of them.
func base64Cores(v string) []string {
	var out []string
	for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		for off := 0; off < 3; off++ {
			encoded := enc.EncodeToString(append(make([]byte, off), v...))
			first := (8*off + 5) / 6       // first character with no prefix bits
			last := 8 * (off + len(v)) / 6 // characters fully inside the secret
			if last > first {
				out = append(out, encoded[first:last])
			}
		}
	}
	return out
}

func isBase64Char(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
		c == '+' || c == '/' || c == '-' || c == '_' || c == '='
}

// redactBase64 replaces every base64 run that contains a core with the
// core's marker.
func redactBase64(s string, cores map[string]string) string {
	if len(cores) == 0 {
		return s
	}
	ordered := make([]string, 0, len(cores))
	for c := range cores {
		ordered = append(ordered, c)
	}
	sort.Strings(ordered)
	for _, c := range ordered {
		for {
			i := strings.Index(s, c)
			if i < 0 {
				break
			}
			start, end := i, i+len(c)
			for start > 0 && isBase64Char(s[start-1]) {
				start--
			}
			for end < len(s) && isBase64Char(s[end]) {
				end++
			}
			s = s[:start] + cores[c] + s[end:]
		}
	}
	return s
}
