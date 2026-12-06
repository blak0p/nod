package redact

import "testing"

func TestRedact(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		secrets []string
		want    string
	}{
		{"no secrets", "hello", nil, "hello"},
		{"single occurrence", "token=s3cr3t!", []string{"s3cr3t!"}, "token=[REDACTED]"},
		{"repeated", "s3cr3t and s3cr3t", []string{"s3cr3t"}, "[REDACTED] and [REDACTED]"},
		{"empty secret ignored", "hello", []string{""}, "hello"},
		{"longest first", "abcdef", []string{"abc", "abcdef"}, "[REDACTED]"},
		{"multi-line secret whole", "-----A\nline-two-xyz\n-----B", []string{"-----A\nline-two-xyz\n-----B"}, "[REDACTED]"},
		{"multi-line secret partial line", "error at line-two-xyz", []string{"-----A\nline-two-xyz\n-----B"}, "error at [REDACTED]"},
		{"multi-line short line kept", "ab", []string{"ab\nlongerline"}, "ab"},
		{"trailing newline secret", "pw is hunter22", []string{"hunter22\n"}, "pw is [REDACTED]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Redact(tc.in, tc.secrets); got != tc.want {
				t.Fatalf("Redact(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
