package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nod/core/osadapter"
	"nod/core/protocol"
)

// S1/S2/S7: a collect request opens ONE window carrying the reason the
// agent wrote, the requesting adapter, the full command, nod's four facts
// and one masked field per value; the values are injected and redacted.
func TestRunApprovalWindowShowsDetailOnce(t *testing.T) {
	skipOnWindows(t, "the command is /bin/sh syntax")
	installFakeSudo(t)
	rec := setFakeWindow(t, fakeWindowOpts{values: []string{"tok-value", "sudo-pw"}})

	res := run(t, protocol.Request{
		Reason:  "rotate the deploy token",
		Adapter: protocol.Adapter{Name: "codex", Version: "0.2.0"},
		Command: `test -n "$TOKEN" && echo approved`,
		Secrets: []string{"TOKEN"},
		Sudo:    true,
	})
	if !res.OK || res.ExitCode != 0 || res.Error != "" || res.Output != "approved\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
	if rec.calls() != 1 {
		t.Fatalf("exactly one window must open, got %d", rec.calls())
	}
	page := rec.last(t)
	if page.Reason != "rotate the deploy token" || page.AdapterName != "codex" || page.AdapterVersion != "0.2.0" || page.Command != `test -n "$TOKEN" && echo approved` {
		t.Fatalf("page = %+v", page)
	}
	var labels []string
	for _, f := range page.Fields {
		labels = append(labels, f.Label)
	}
	if strings.Join(labels, "|") != "TOKEN|sudo password" {
		t.Fatalf("fields = %v", labels)
	}
	var facts []string
	for _, f := range page.Facts {
		facts = append(facts, f.Label+"="+f.Value)
	}
	got := strings.Join(facts, "; ")
	for _, want := range []string{"Programa=", "Secretos=TOKEN", "Root=sí"} {
		if !strings.Contains(got, want) {
			t.Errorf("facts %q miss %q", got, want)
		}
	}
	if strings.Contains(fmt.Sprintf("%+v", page), "tok-value") || strings.Contains(fmt.Sprintf("%+v", page), "sudo-pw") {
		t.Error("a value leaked into the page data")
	}
	if strings.Contains(res.Output, "tok-value") {
		t.Error("a value leaked into the output")
	}
}

// R1-001: on a platform that confirms the elevation through the OS instead of
// collecting a password (CollectsSudoPassword false, Windows UAC), a request
// naming secrets with sudo still shows the elevation in the window: Root sí —
// while no sudo password field is added (the platform elevates by itself).
func TestRunApprovalShowsSudoWhenOSConfirmsElevation(t *testing.T) {
	skipOnWindows(t, "the fake elevation tool is a /bin/sh script")
	dir := t.TempDir()
	rec := setFakeWindow(t, fakeWindowOpts{values: []string{"tok-value"}})
	tool := installElevationTool(t, dir, filepath.Join(dir, "unused.env"))
	a := &nonCollectingAdapter{tool: tool}
	t.Cleanup(osadapter.SetAdapter(a))

	res := run(t, protocol.Request{
		Command: `test -n "$TOKEN" && echo approved`,
		Secrets: []string{"TOKEN"},
		Sudo:    true,
	})
	if !res.OK || res.ExitCode != 0 || res.Error != "" || res.Output != "approved\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
	page := rec.last(t)
	if len(page.Fields) != 1 || page.Fields[0].Label != "TOKEN" {
		t.Errorf("exactly one masked field (the secret) must be shown: %+v", page.Fields)
	}
	if root := page.Facts[3]; root.Label != "Root" || root.Value != "sí" {
		t.Errorf("Root fact = %+v, want sí", root)
	}
	// The command still runs elevated through the platform's tool.
	if len(a.calls) != 1 || !a.calls[0].sudo {
		t.Fatalf("elevation calls = %+v, want one sudo call", a.calls)
	}
}

// S1/L13: a command over the fixed limit is refused BEFORE any window: an
// error naming its length and the limit and telling the agent to split the
// command; nothing runs, no window opens.
func TestRunApprovalOverLimitRefusedNoWindowNoRun(t *testing.T) {
	rec := setFakeWindow(t, fakeWindowOpts{value: "v"})
	marker := filepath.Join(t.TempDir(), "ran")
	cmd := "touch " + marker + " && " + strings.Repeat("a", 800)

	res := run(t, protocol.Request{Command: cmd, Secrets: []string{"TOKEN"}})
	if res.OK || res.ExitCode != -1 {
		t.Fatalf("unexpected response: %+v", res)
	}
	for _, want := range []string{fmt.Sprint(len(cmd)), "800", "split"} {
		if !strings.Contains(res.Error, want) {
			t.Errorf("error = %q, want it to name %q", res.Error, want)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("command ran despite the over-limit refusal")
	}
	if rec.calls() != 0 {
		t.Fatal("a window opened despite the over-limit refusal")
	}
}
