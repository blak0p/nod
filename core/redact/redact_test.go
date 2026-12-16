package redact

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func sec(name, value string) []Secret { return []Secret{{Name: name, Value: value}} }

func TestRedact(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		secrets []Secret
		want    string
	}{
		{"no secrets", "hello", nil, "hello"},
		{"single occurrence", "token=s3cr3t!", sec("TOKEN", "s3cr3t!"), "token=[REDACTED:TOKEN]"},
		{"repeated", "s3cr3t and s3cr3t", sec("TOKEN", "s3cr3t"), "[REDACTED:TOKEN] and [REDACTED:TOKEN]"},
		{"empty secret ignored", "hello", sec("TOKEN", ""), "hello"},
		{"longest first", "abcdef", []Secret{{"A", "abc"}, {"B", "abcdef"}}, "[REDACTED:B]"},
		{"multi-line secret whole", "-----A\nline-two-xyz\n-----B", sec("KEY", "-----A\nline-two-xyz\n-----B"), "[REDACTED:KEY]"},
		{"multi-line secret partial line", "error at line-two-xyz", sec("KEY", "-----A\nline-two-xyz\n-----B"), "error at [REDACTED:KEY]"},
		{"multi-line short line kept", "ab", sec("KEY", "ab\nlongerline"), "ab"},
		{"trailing newline secret", "pw is hunter22", sec("TOKEN", "hunter22\n"), "pw is [REDACTED:TOKEN]"},
		{"sudo marker", "Sorry, try again. got hunter22", sec("sudo", "hunter22"), "Sorry, try again. got [REDACTED:sudo]"},
		{"same value two names picks the first name", "x=v4lu3-shared", []Secret{{"ZED", "v4lu3-shared"}, {"ALPHA", "v4lu3-shared"}}, "x=[REDACTED:ALPHA]"},
		// Encoded variants only for secrets of 8 bytes or more.
		{"short secret: no encoded variants", "x=" + base64.StdEncoding.EncodeToString([]byte("abc1234")), sec("T", "abc1234"), "x=" + base64.StdEncoding.EncodeToString([]byte("abc1234"))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Redact(tc.in, tc.secrets); got != tc.want {
				t.Fatalf("Redact(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

const token = "ghp_Zq8/x+Y2w~é_0aBcDeF<&>\"rest"

// S4: base64 at the three alignment offsets, standard and URL-safe alphabets,
// with and without padding; a match redacts the whole surrounding run.
func TestRedactBase64(t *testing.T) {
	encs := map[string]*base64.Encoding{
		"std": base64.StdEncoding, "raw-std": base64.RawStdEncoding,
		"url": base64.URLEncoding, "raw-url": base64.RawURLEncoding,
	}
	for encName, enc := range encs {
		for _, prefix := range []string{"", "u", "us", "user:", "a-longer-user:"} {
			payload := enc.EncodeToString([]byte(prefix + token + "\n"))
			in := "Authorization: Basic " + payload + " done"
			got := Redact(in, sec("GITHUB_TOKEN", token))
			want := "Authorization: Basic [REDACTED:GITHUB_TOKEN] done"
			if got != want {
				t.Errorf("%s prefix %q: Redact = %q, want %q", encName, prefix, got, want)
			}
		}
	}
}

// S4: URL escaping, query and path forms, upper and lower hex.
func TestRedactURL(t *testing.T) {
	for _, enc := range []string{url.QueryEscape(token), url.PathEscape(token)} {
		for _, form := range []string{enc, lowerHex(enc)} {
			in := "GET /api?t=" + form + "&x=1"
			want := "GET /api?t=[REDACTED:GITHUB_TOKEN]&x=1"
			if got := Redact(in, sec("GITHUB_TOKEN", token)); got != want {
				t.Errorf("form %q: Redact = %q, want %q", form, got, want)
			}
		}
	}
}

// S4: common JSON encoder variants: with and without HTML escaping, with and
// without \/, and \uXXXX for non-ASCII (lower and upper hex).
func TestRedactJSON(t *testing.T) {
	var forms []string
	for _, html := range []bool{true, false} {
		var b strings.Builder
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(html)
		if err := e.Encode(token); err != nil {
			t.Fatal(err)
		}
		s := strings.TrimSuffix(strings.TrimSpace(b.String()), `"`)[1:]
		forms = append(forms, s, strings.ReplaceAll(s, "/", `\/`))
	}
	// Python's json.dumps (ensure_ascii) and its upper-hex twin.
	lowerU, upperU := "\\u"+"00e9", "\\u"+"00E9"
	ascii := strings.ReplaceAll(strings.ReplaceAll(token, `"`, `\"`), "é", lowerU)
	forms = append(forms, ascii, strings.ReplaceAll(ascii, lowerU, upperU), strings.ReplaceAll(ascii, "/", `\/`))
	for _, form := range forms {
		in := `{"token":"` + form + `"}`
		want := `{"token":"[REDACTED:GITHUB_TOKEN]"}`
		if got := Redact(in, sec("GITHUB_TOKEN", token)); got != want {
			t.Errorf("form %q: Redact = %q, want %q", form, got, want)
		}
	}
}

// Ordinary base64 text that does not hold the secret is left alone.
func TestRedactBase64LeavesOtherRuns(t *testing.T) {
	in := "sha=" + base64.StdEncoding.EncodeToString([]byte("not the secret at all, really"))
	if got := Redact(in, sec("GITHUB_TOKEN", token)); got != in {
		t.Fatalf("Redact = %q, want unchanged", got)
	}
}

// S4: when the head of the output was cut, a partial secret left at the cut
// (the secret's tail) is removed; otherwise the head is kept.
func TestStripCutHead(t *testing.T) {
	secrets := sec("GITHUB_TOKEN", "abcdefgh12345678")
	cases := []struct{ in, want string }{
		{"12345678 tail\nnext", " tail\nnext"},
		{"8 tail", " tail"},
		{"no partial here", "no partial here"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := StripCutHead(tc.in, secrets); got != tc.want {
			t.Errorf("StripCutHead(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func lowerHex(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			b.WriteString("%" + strings.ToLower(s[i+1:i+3]))
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
