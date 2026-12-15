package prompt

import (
	"path/filepath"
	"strings"
	"testing"
)

// S2: the reason and the adapter identity travel in the approval detail: the
// reason sits ABOVE the command, labelled as what the agent says, and the
// requesting adapter is named. Values are never part of it.
func TestApprovalDetailShowsReasonAndAdapter(t *testing.T) {
	ap := Approval{
		Reason:  "deploy the app",
		Adapter: Adapter{Name: "codex", Version: "0.2.0"},
		Command: "sudo deploy.sh",
		Cwd:     "/srv/app",
		Secrets: []string{"TOKEN"},
	}
	detail := approvalDetail(ap)
	// The reason is above the command.
	i := strings.Index(detail, "Agent says: deploy the app")
	j := strings.Index(detail, "Command:")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("detail must show the reason above the command:\n%s", detail)
	}
	// The adapter is named.
	if !strings.Contains(detail, "codex") || !strings.Contains(detail, "0.2.0") {
		t.Fatalf("detail must name the requesting adapter:\n%s", detail)
	}
	// The existing fields stay.
	for _, want := range []string{"sudo deploy.sh", "/srv/app", "TOKEN", "sudo: no"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail misses %q:\n%s", want, detail)
		}
	}
}

// A reason carrying control characters is rendered visibly in the detail
// (defensive: the protocol refuses them, the dialog must not be fooled by
// one that slips through).
func TestApprovalDetailRendersReasonVisibly(t *testing.T) {
	detail := approvalDetail(Approval{
		Reason:  "fix\x1b[0m\nthings",
		Command: "true",
		Secrets: []string{"TOKEN"},
	})
	if !strings.Contains(detail, `\x1b`) || !strings.Contains(detail, `\n`) {
		t.Fatalf("the reason must render control characters visibly:\n%q", detail)
	}
	if strings.Contains(detail, "\x1b") {
		t.Fatalf("a raw ESC reached the detail:\n%q", detail)
	}
	// The reason stays on its own line: it cannot fake dialog lines.
	for _, line := range strings.Split(detail, "\n") {
		if strings.HasPrefix(line, "Agent says: ") && strings.Count(line, "\n") != 0 {
			t.Fatalf("reason created a dialog line: %q", line)
		}
	}
}

// The reason and adapter reach the zenity --text the same way (Pango
// escaped, backslash safe): the human reads what the agent says.
func TestApprovalZenityShowsReasonAndAdapter(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, []string{"v"}, 0)

	_, _, err := collectApproval(t, Approval{
		Reason:  "rotate <the> tokens",
		Adapter: Adapter{Name: "pi", Version: "0.2.0"},
		Command: "deploy.sh",
		Secrets: []string{"TOKEN"},
	})
	if err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	text := textItem(t, readLog(t, log))
	if !strings.Contains(text, "Agent says: rotate &lt;the&gt; tokens") {
		t.Fatalf("the reason must reach --text above the command:\n%s", text)
	}
	if !strings.Contains(text, "pi") || !strings.Contains(text, "0.2.0") {
		t.Fatalf("the adapter must reach --text:\n%s", text)
	}
	if strings.Index(text, "Agent says:") > strings.Index(text, "deploy.sh") {
		t.Fatalf("the reason must sit above the command:\n%s", text)
	}
}
