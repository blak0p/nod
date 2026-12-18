package window

import "testing"

func TestVisibleEscapesHiddenCharacters(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain", "echo hi", "echo hi"},
		{"newline and tab stay", "a\n\tb", "a\n\tb"},
		{"esc", "a\x1b[31mb", `a\x1b[31mb`},
		{"del", "a\x7fb", `a\x7fb`},
		{"nul", "a\x00b", `a\x00b`},
		{"cr", "a\rb", `a\x0db`},
		{"c1", "a\u0085b", "a<U+0085>b"},
		{"bidi override", "a\u202eb", "a<U+202E>b"},
		{"bidi isolate", "a\u2066b", "a<U+2066>b"},
		{"zero width space", "a\u200bb", "a<U+200B>b"},
		{"zero width joiner", "a\u200db", "a<U+200D>b"},
		{"bom", "a\ufeffb", "a<U+FEFF>b"},
		{"word joiner", "a\u2060b", "a<U+2060>b"},
		{"line separator", "a\u2028b", "a<U+2028>b"},
		{"paragraph separator", "a\u2029b", "a<U+2029>b"},
		{"hangul filler", "a\u3164b", "a<U+3164>b"},
		{"braille blank", "a\u2800b", "a<U+2800>b"},
		{"invalid utf8", "a\xffb", `a\xffb`},
		{"visible unicode kept", "ñ → ü 日本", "ñ → ü 日本"},
	}
	for _, c := range cases {
		if got := Visible(c.in); got != c.want {
			t.Errorf("%s: Visible(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func TestLineVisibleKeepsOneLine(t *testing.T) {
	got := LineVisible("a\nb\tc\u202ed")
	want := `a\nb\tc<U+202E>d`
	if got != want {
		t.Fatalf("LineVisible = %q, want %q", got, want)
	}
}
