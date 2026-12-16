package userdir

import (
	"strings"
	"testing"
)

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"S-1-5-21-1-2-3-1001": "S-1-5-21-1-2-3-1001",
		`DOMAIN\user`:         "DOMAIN_user",
		"../evil/x":           "___evil_x",
		"a b:c*?":             "a_b_c__",
		"":                    "unknown",
	}
	for in, want := range cases {
		got := SanitizeName(in)
		if got != want {
			t.Errorf("SanitizeName(%q) = %q, want %q", in, got, want)
		}
		if strings.ContainsAny(got, `\/:`) {
			t.Errorf("SanitizeName(%q) = %q can nest", in, got)
		}
	}
}

func TestSDDL(t *testing.T) {
	got := SDDL("S-1-5-21-1-2-3-1001")
	want := "D:P(A;OICI;FA;;;S-1-5-21-1-2-3-1001)(A;OICI;FA;;;SY)"
	if got != want {
		t.Fatalf("SDDL = %q, want %q", got, want)
	}
}
