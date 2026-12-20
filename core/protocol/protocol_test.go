package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// validRequest is the canonical v2 request the tests build on: one secret,
// a reason, an absolute cwd and an adapter identity.
func validRequest(t *testing.T) Request {
	return Request{
		Version: Version,
		Adapter: Adapter{Name: "codex", Version: "0.2.0"},
		Reason:  "deploy the app",
		Command: "curl -H \"Authorization: Bearer $API_TOKEN\" https://example.com",
		Cwd:     filepath.Join(t.TempDir(), "app"),
		Secrets: []string{"API_TOKEN"},
	}
}

func TestValidateAcceptsMinimalRequest(t *testing.T) {
	if err := validRequest(t).Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// sudo alone is enough: no secret, but elevation requested.
	req := validRequest(t)
	req.Secrets = nil
	req.Sudo = true
	if err := req.Validate(); err != nil {
		t.Fatalf("sudo-only request refused: %v", err)
	}
	if !req.HasSecretOrSudo() {
		t.Fatal("a sudo request must count as secret-or-sudo")
	}
}

func TestValidateRejects(t *testing.T) {
	cwd := filepath.Join(t.TempDir(), "x")
	cases := []struct {
		name string
		req  Request
		want string
		code string // empty: any error other than missing_reason
	}{
		{"missing version", Request{Command: "true"}, "unsupported protocol version 0 (this nod speaks 2)", ""},
		{"future version", Request{Version: Version + 1, Command: "true"}, "unsupported protocol version 3 (this nod speaks 2)", ""},
		{"empty command", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: "r", Cwd: cwd, Command: "  ", Secrets: []string{"TOKEN"}}, "command is empty", ""},
		{"missing adapter name", Request{Version: Version, Adapter: Adapter{Version: "1"}, Reason: "r", Cwd: cwd, Command: "true", Secrets: []string{"TOKEN"}}, "adapter.name is required", ""},
		{"missing adapter version", Request{Version: Version, Adapter: Adapter{Name: "a"}, Reason: "r", Cwd: cwd, Command: "true", Secrets: []string{"TOKEN"}}, "adapter.version is required", ""},
		{"missing reason", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Cwd: cwd, Command: "true", Secrets: []string{"TOKEN"}}, "reason is required: the agent must write, in one line of at most 200 characters, why it needs this command", CodeMissingReason},
		{"empty reason", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: "", Cwd: cwd, Command: "true", Secrets: []string{"TOKEN"}}, "reason is required: the agent must write, in one line of at most 200 characters, why it needs this command", CodeMissingReason},
		{"whitespace reason", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: "   ", Cwd: cwd, Command: "true", Secrets: []string{"TOKEN"}}, "reason is required: the agent must write, in one line of at most 200 characters, why it needs this command", CodeMissingReason},
		{"multi-line reason", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: "line one\nline two", Cwd: cwd, Command: "true", Secrets: []string{"TOKEN"}}, "reason must be one line without control characters: the agent must write, in one line of at most 200 characters, why it needs this command", CodeMissingReason},
		{"control-char reason", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: "fix\x1b[0m things", Cwd: cwd, Command: "true", Secrets: []string{"TOKEN"}}, "reason must be one line without control characters: the agent must write, in one line of at most 200 characters, why it needs this command", CodeMissingReason},
		{"201-char reason", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: strings.Repeat("a", 201), Cwd: cwd, Command: "true", Secrets: []string{"TOKEN"}}, "reason is 201 characters, over the 200 limit: write it in one line of at most 200 characters", CodeMissingReason},
		{"empty cwd", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: "r", Command: "true", Secrets: []string{"TOKEN"}}, "cwd is required", ""},
		{"relative cwd", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: "r", Cwd: "relative/dir", Command: "true", Secrets: []string{"TOKEN"}}, "cwd must be absolute", ""},
		{"bad secret name", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: "r", Cwd: cwd, Command: "true", Secrets: []string{"1BAD"}}, `invalid secret name "1BAD": use letters, digits and _ and do not start with a digit`, ""},
		{"reserved prefix", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: "r", Cwd: cwd, Command: "true", Secrets: []string{"NOD_X"}}, `invalid secret name "NOD_X": the NOD_ prefix is reserved`, ""},
		{"duplicate secret name", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: "r", Cwd: cwd, Command: "true", Secrets: []string{"TOKEN", "TOKEN"}}, `duplicate secret name "TOKEN"`, ""},
		{"negative timeout", Request{Version: Version, Adapter: Adapter{Name: "a", Version: "1"}, Reason: "r", Cwd: cwd, Command: "true", Secrets: []string{"TOKEN"}, TimeoutSeconds: -1}, "timeout_seconds must not be negative", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.req.Validate()
			if err == nil || err.Error() != tc.want {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if tc.code != "" && ErrorCodeOf(err) != tc.code {
				t.Fatalf("error code = %q, want %q", ErrorCodeOf(err), tc.code)
			}
		})
	}
}

// The reason bound counts runes, not bytes: 200 multi-byte characters are
// accepted, 201 refused.
func TestValidateReasonCountsRunes(t *testing.T) {
	req := validRequest(t)
	req.Reason = strings.Repeat("é", 200)
	if err := req.Validate(); err != nil {
		t.Fatalf("200 multi-byte runes must be accepted: %v", err)
	}
	req.Reason = strings.Repeat("é", 201)
	err := req.Validate()
	if err == nil || ErrorCodeOf(err) != CodeMissingReason {
		t.Fatalf("201 runes: got %v, want a missing_reason refusal", err)
	}
}

// A valid request with no secret and no sudo carries neither: the core
// refuses it as a plain command (the refusal itself lives in the caller).
func TestValidatePlainRequestHasNoSecretOrSudo(t *testing.T) {
	req := validRequest(t)
	req.Secrets = nil
	if req.HasSecretOrSudo() {
		t.Fatal("a request without secrets or sudo must not count")
	}
}

// Unknown JSON fields are refused: the strict decode rejects them, so a
// request carrying a field this version does not define never runs.
func TestStrictDecodeRejectsUnknownFields(t *testing.T) {
	cases := []struct {
		name string
		req  string
	}{
		{"unknown top-level field", `{"version":2,"adapter":{"name":"a","version":"1"},"reason":"r","command":"true","cwd":"/tmp","secrets":["T"],"sudo_password":"pw"}`},
		{"v1 collect field", `{"version":2,"adapter":{"name":"a","version":"1"},"reason":"r","command":"true","cwd":"/tmp","collect_secrets":["T"]}`},
		{"unknown adapter field", `{"version":2,"adapter":{"name":"a","version":"1","extra":1},"reason":"r","command":"true","cwd":"/tmp","secrets":["T"]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var req Request
			dec := json.NewDecoder(strings.NewReader(tc.req))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err == nil {
				t.Fatal("want an unknown-field error")
			}
		})
	}
}

// A v2 request decodes with the names-only secrets and the sudo flag.
func TestDecodeV2Request(t *testing.T) {
	cwd := filepath.Join(t.TempDir(), "srv")
	var req Request
	err := json.Unmarshal([]byte(fmt.Sprintf(`{"version":2,"adapter":{"name":"codex","version":"0.2.0"},"reason":"deploy","command":"curl $TOKEN","cwd":%q,"secrets":["TOKEN"],"sudo":true,"timeout_seconds":30}`, cwd)), &req)
	if err != nil {
		t.Fatal(err)
	}
	if req.Version != 2 || req.Adapter.Name != "codex" || req.Adapter.Version != "0.2.0" || req.Reason != "deploy" || req.Cwd != cwd || !req.Sudo || req.TimeoutSeconds != 30 {
		t.Fatalf("decoded %+v", req)
	}
	if len(req.Secrets) != 1 || req.Secrets[0] != "TOKEN" {
		t.Fatalf("secrets = %v", req.Secrets)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("valid request refused: %v", err)
	}
}

// The value-carrying v1 fields are gone: a request that carries them is not
// a v2 request (the version-first decode answers version_mismatch before
// the strict decode ever sees them).
func TestV1ValueFieldsAreNotPartOfV2(t *testing.T) {
	// The v1 request shape, with its version bumped to 2 so only the strict
	// decode can judge it: the value fields must be refused as unknown.
	v1shaped := `{"version":2,"adapter":{"name":"a","version":"1"},"reason":"r","command":"true","cwd":"/tmp","secrets":{"TOKEN":"value"},"sudo_password":"pw"}`
	var req Request
	dec := json.NewDecoder(strings.NewReader(v1shaped))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err == nil {
		t.Fatal("the v1 secrets map must be refused by the strict decode")
	}
}

// ErrorCodeOf maps the typed errors onto the response error_code.
func TestErrorCodeOf(t *testing.T) {
	err := Request{Version: Version}.Validate()
	if got := ErrorCodeOf(err); got != CodeInvalidRequest {
		t.Fatalf("version error code = %q, want invalid_request", got)
	}
	if got := ErrorCodeOf(errors.New("other")); got != CodeInvalidRequest {
		t.Fatalf("plain error code = %q, want invalid_request", got)
	}
}
