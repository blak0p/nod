package prompt

import (
	"fmt"
	"strings"
)

// Fixed limits of the approval window (S1; the user's decision L13 «un
// comando nunca va a tener mas de 100 palabras»): the core never shows a
// command it cannot show fully. A command over MaxCommandBytes or
// MaxCommandLines is refused BEFORE the window opens, with an error naming
// its length and the limit and telling the agent to split the command;
// nothing runs.
const (
	MaxCommandBytes = 800
	MaxCommandLines = 20
)

// Adapter identifies the requesting agent adapter.
type Adapter struct {
	Name    string
	Version string
}

// Approval is one approval window request: the reason the agent
// wrote (shown above the command, labelled as what the agent says) and the
// requesting adapter, the exact command and cwd to show, the secret NAMES and
// the sudo password to collect as masked fields, in that order (the sudo
// password last). Values are collected, never shown in the window.
type Approval struct {
	// Reason is the one-line reason the agent wrote for this call (S2).
	Reason string
	// Adapter names the agent adapter that sent the request.
	Adapter Adapter
	Command string
	Cwd     string
	Secrets []string // secret NAMES, in request order
	Sudo    bool     // also collect the sudo password
	// Elevated reports the command runs elevated even when no sudo password
	// field is collected (the platform confirms the elevation through the OS,
	// R1-001): the detail then still shows sudo yes and the runs-as-root
	// warning, while no password field is added.
	Elevated bool
}

// fields names the masked fields in dialog order: one per secret name, then
// the sudo password when sudo is requested.
func (a Approval) fields() []string {
	out := append([]string(nil), a.Secrets...)
	if a.Sudo {
		out = append(out, "sudo password")
	}
	return out
}

// CheckCommandLimit refuses a command the approval window cannot show fully,
// before it opens (S1, L13): over MaxCommandBytes or over MaxCommandLines. The error names the length and the limit and tells the
// agent to split the command; the caller runs nothing.
func CheckCommandLimit(ap Approval) error {
	command := ap.Command
	if len(command) > MaxCommandBytes {
		return fmt.Errorf("command is %d bytes, over the %d-byte limit: split the command into shorter commands and approve each", len(command), MaxCommandBytes)
	}
	if n := strings.Count(command, "\n") + 1; n > MaxCommandLines {
		return fmt.Errorf("command is %d lines, over the %d-line limit: split the command into shorter commands and approve each", n, MaxCommandLines)
	}
	return nil
}
