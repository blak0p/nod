// Package protocol defines the versioned JSON messages exchanged between an
// agent adapter and the nod core. The adapter writes one Request to the core's
// stdin and reads one Response from its stdout.
package protocol

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Version is the protocol version this core speaks.
const Version = 1

// Request asks the core to run one shell command.
type Request struct {
	Version int    `json:"version"`
	Command string `json:"command"`
	// Cwd is the working directory; empty means the core's own.
	Cwd string `json:"cwd,omitempty"`
	// Secrets are injected as environment variables; the command refers to
	// them as $NAME so their values never appear in the command text.
	Secrets map[string]string `json:"secrets,omitempty"`
	// SudoPassword, when set, is handed to sudo through an askpass helper.
	SudoPassword string `json:"sudo_password,omitempty"`
	// CollectSecrets lists names whose values the core collects itself
	// through the configured prompt program (a native masked dialog), the
	// same way it would use Secrets. The prompt program is configured by the
	// environment (NOD_ASKPASS_PROGRAM), never by the request.
	CollectSecrets []string `json:"collect_secrets,omitempty"`
	// CollectSudoPassword asks the core to collect the sudo password through
	// the prompt program instead of receiving it in SudoPassword.
	CollectSudoPassword bool `json:"collect_sudo_password,omitempty"`
	// TimeoutSeconds bounds the command, from Run on (the approval dialog has
	// its own limit); zero means DefaultTimeoutSeconds.
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

// DefaultTimeoutSeconds is used when a request does not set a timeout.
const DefaultTimeoutSeconds = 600

// Response reports the outcome. Output is redacted of every secret value.
type Response struct {
	Version   int    `json:"version"`
	OK        bool   `json:"ok"`
	ExitCode  int    `json:"exit_code"`
	Output    string `json:"output"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"error,omitempty"`
}

var secretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Validate checks the request before anything runs.
func (r Request) Validate() error {
	if r.Version != Version {
		return fmt.Errorf("unsupported protocol version %d (this nod speaks %d)", r.Version, Version)
	}
	if strings.TrimSpace(r.Command) == "" {
		return errors.New("command is empty")
	}
	for name, value := range r.Secrets {
		if !secretName.MatchString(name) {
			return fmt.Errorf("invalid secret name %q: use letters, digits and _ and do not start with a digit", name)
		}
		if strings.HasPrefix(name, "NOD_") {
			return fmt.Errorf("invalid secret name %q: the NOD_ prefix is reserved", name)
		}
		if value == "" {
			return fmt.Errorf("secret %q is empty", name)
		}
	}
	seen := map[string]bool{}
	for _, name := range r.CollectSecrets {
		if !secretName.MatchString(name) {
			return fmt.Errorf("invalid secret name %q: use letters, digits and _ and do not start with a digit", name)
		}
		if strings.HasPrefix(name, "NOD_") {
			return fmt.Errorf("invalid secret name %q: the NOD_ prefix is reserved", name)
		}
		if seen[name] {
			return fmt.Errorf("duplicate secret name %q", name)
		}
		seen[name] = true
		if _, provided := r.Secrets[name]; provided {
			return fmt.Errorf("secret %q is both provided and requested through the prompt", name)
		}
	}
	if r.CollectSudoPassword && r.SudoPassword != "" {
		return errors.New("sudo_password is both provided and requested through the prompt")
	}
	if r.TimeoutSeconds < 0 {
		return errors.New("timeout_seconds must not be negative")
	}
	return nil
}

// HasSecretOrSudo reports whether the request carries or collects a secret or
// a sudo password. nod exists only for those: a plain command is refused by
// the core so the caller uses its normal shell tool.
func (r Request) HasSecretOrSudo() bool {
	return len(r.Secrets) > 0 || len(r.CollectSecrets) > 0 || r.SudoPassword != "" || r.CollectSudoPassword
}

// SecretValues lists every value that must never reach the agent.
func (r Request) SecretValues() []string {
	values := make([]string, 0, len(r.Secrets)+1)
	for _, v := range r.Secrets {
		values = append(values, v)
	}
	if r.SudoPassword != "" {
		values = append(values, r.SudoPassword)
	}
	return values
}
