package protocol

import (
	"strings"
	"testing"
)

func TestValidateAcceptsMinimalRequest(t *testing.T) {
	req := Request{Version: Version, Command: "echo hi"}
	if err := req.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := []struct {
		name string
		req  Request
		want string
	}{
		{"missing version", Request{Command: "true"}, "unsupported protocol version 0 (this nod speaks 1)"},
		{"future version", Request{Version: 2, Command: "true"}, "unsupported protocol version 2 (this nod speaks 1)"},
		{"empty command", Request{Version: Version, Command: "  "}, "command is empty"},
		{"bad secret name", Request{Version: Version, Command: "true", Secrets: map[string]string{"1BAD": "x"}}, `invalid secret name "1BAD": use letters, digits and _ and do not start with a digit`},
		{"reserved prefix", Request{Version: Version, Command: "true", Secrets: map[string]string{"NOD_X": "x"}}, `invalid secret name "NOD_X": the NOD_ prefix is reserved`},
		{"empty secret", Request{Version: Version, Command: "true", Secrets: map[string]string{"TOKEN": ""}}, `secret "TOKEN" is empty`},
		{"negative timeout", Request{Version: Version, Command: "true", TimeoutSeconds: -1}, "timeout_seconds must not be negative"},
		{"bad collect name", Request{Version: Version, Command: "true", CollectSecrets: []string{"1BAD"}}, `invalid secret name "1BAD": use letters, digits and _ and do not start with a digit`},
		{"reserved collect prefix", Request{Version: Version, Command: "true", CollectSecrets: []string{"NOD_X"}}, `invalid secret name "NOD_X": the NOD_ prefix is reserved`},
		{"duplicate collect name", Request{Version: Version, Command: "true", CollectSecrets: []string{"TOKEN", "TOKEN"}}, `duplicate secret name "TOKEN"`},
		{"collect conflicts with provided secret", Request{Version: Version, Command: "true", Secrets: map[string]string{"TOKEN": "x"}, CollectSecrets: []string{"TOKEN"}}, `secret "TOKEN" is both provided and requested through the prompt`},
		{"collect sudo conflicts with provided password", Request{Version: Version, Command: "true", SudoPassword: "pw", CollectSudoPassword: true}, "sudo_password is both provided and requested through the prompt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.req.Validate()
			if err == nil || err.Error() != tc.want {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestValidateAcceptsCollectWithoutProviding(t *testing.T) {
	req := Request{Version: Version, Command: "sudo curl -H \"Authorization: Bearer $API_TOKEN\" https://example.com", CollectSecrets: []string{"API_TOKEN"}, CollectSudoPassword: true}
	if err := req.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSecretValuesIncludesSudoPassword(t *testing.T) {
	req := Request{Secrets: map[string]string{"A": "alpha"}, SudoPassword: "sudopw"}
	got := strings.Join(req.SecretValues(), ",")
	if !strings.Contains(got, "alpha") || !strings.Contains(got, "sudopw") {
		t.Fatalf("SecretValues() = %q", got)
	}
}
