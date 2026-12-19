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

// installApprovalZenity installs a fake zenity --forms dialog and points
// NOD_ASKPASS_PROGRAM at it: it logs its argv (bracketed items) and the
// --text item (between TEXT<< and >> markers) to log, prints values joined
// by TAB and exits with code.
func installApprovalZenity(t *testing.T, log string, values []string, code int) {
	t.Helper()
	skipOnWindows(t, "the fake dialog program is a /bin/sh script")
	dir := t.TempDir()
	script := "#!/bin/sh\n" +
		"printf 'zenity\\n' >> " + shellQuote(log) + "\n" +
		"for a in \"$@\"; do printf '[%s]\\n' \"$a\" >> " + shellQuote(log) + "; done\n" +
		"prev=\"\"\n" +
		"for a in \"$@\"; do\n" +
		"  if [ \"$prev\" = \"--text\" ]; then printf 'TEXT<<%s>>\\n' \"$a\" >> " + shellQuote(log) + "; fi\n" +
		"  prev=\"$a\"\n" +
		"done\n"
	for i, v := range values {
		if i > 0 {
			script += "printf '\\t'\n"
		}
		script += "printf '%s' " + shellQuote(v) + "\n"
	}
	if len(values) > 0 {
		script += "printf '\\n'\n"
	}
	if code != 0 {
		script += "exit " + fmt.Sprint(code) + "\n"
	}
	p := filepath.Join(dir, "zenity")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NOD_ASKPASS_PROGRAM", p)
}

// S1/S2/S6: a collect request opens ONE dialog carrying the reason the
// agent wrote (above the command), the requesting adapter and the full
// approval detail (command, cwd, secret names, sudo, runs-as-root warning)
// with one masked field per value; the values are injected and redacted, and
// never appear in the dialog log.
func TestRunApprovalDialogShowsDetailOnce(t *testing.T) {
	skipOnWindows(t, "the fake dialog program is a /bin/sh script")
	installFakeSudo(t)
	log := filepath.Join(t.TempDir(), "dialog.log")
	installApprovalZenity(t, log, []string{"tok-value", "sudo-pw"}, 0)

	res := run(t, protocol.Request{
		Reason:  "rotate the deploy token",
		Adapter: protocol.Adapter{Name: "codex", Version: "0.2.0"},
		Command: `test -n "$TOKEN" && echo approved`,
		Cwd:     "",
		Secrets: []string{"TOKEN"},
		Sudo:    true,
	})
	if !res.OK || res.ExitCode != 0 || res.Error != "" || res.Output != "approved\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("the dialog never opened: %v", err)
	}
	l := string(data)
	if strings.Count(l, "zenity\n") != 1 {
		t.Fatalf("exactly one dialog must open, log:\n%s", l)
	}
	for _, want := range []string{
		"[--forms]", "[Run]", "[Deny]",
		"[--add-password]", "[TOKEN]", "[--add-password]", "[sudo password]",
	} {
		if !strings.Contains(l, want) {
			t.Errorf("dialog log misses %q:\n%s", want, l)
		}
	}
	i := strings.Index(l, "TEXT<<")
	if i < 0 {
		t.Fatalf("no detail logged:\n%s", l)
	}
	detail := l[i+len("TEXT<<") : strings.Index(l[i:], ">>")+i]
	for _, want := range []string{
		"Agent says: rotate the deploy token", "codex", "0.2.0",
		`test -n "$TOKEN"`, "TOKEN", "sudo: yes", "runs as root",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail misses %q:\n%s", want, detail)
		}
	}
	// The reason sits above the command (S2).
	if rIdx, cIdx := strings.Index(detail, "Agent says:"), strings.Index(detail, "Command:"); rIdx < 0 || cIdx < 0 || rIdx > cIdx {
		t.Errorf("the reason must sit above the command:\n%s", detail)
	}
	if strings.Contains(l, "tok-value") || strings.Contains(l, "sudo-pw") {
		t.Errorf("a value leaked into the dialog log:\n%s", l)
	}
}

// R1-001: on a platform that confirms the elevation through the OS instead of
// collecting a password (CollectsSudoPassword false, Windows UAC), a request
// naming secrets with sudo still shows the elevation in
// the dialog: sudo yes and the runs-as-root warning — while no sudo password
// field is added (the platform elevates by itself).
func TestRunApprovalShowsSudoWhenOSConfirmsElevation(t *testing.T) {
	skipOnWindows(t, "the fake dialog program is a /bin/sh script")
	dir := t.TempDir()
	log := filepath.Join(dir, "dialog.log")
	installApprovalZenity(t, log, []string{"tok-value"}, 0)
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
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("the dialog never opened: %v", err)
	}
	l := string(data)
	// The detail shows the elevation: sudo yes + the runs-as-root warning.
	i := strings.Index(l, "TEXT<<")
	if i < 0 {
		t.Fatalf("no detail logged:\n%s", l)
	}
	detail := l[i+len("TEXT<<") : strings.Index(l[i:], ">>")+i]
	for _, want := range []string{"sudo: yes", "runs as root"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail misses %q:\n%s", want, detail)
		}
	}
	// The platform elevates by itself: no sudo password field is collected.
	if strings.Contains(l, "[sudo password]") {
		t.Errorf("a sudo password field was added although the OS confirms the elevation:\n%s", l)
	}
	if strings.Count(l, "[--add-password]") != 1 {
		t.Errorf("exactly one masked field (the secret) must be added:\n%s", l)
	}
	// The command still runs elevated through the platform's tool.
	if len(a.calls) != 1 || !a.calls[0].sudo {
		t.Fatalf("elevation calls = %+v, want one sudo call", a.calls)
	}
}

// S1/L13: a command over the fixed limit is refused BEFORE any dialog: an
// error naming its length and the limit and telling the agent to split the
// command; nothing runs, no dialog opens.
func TestRunApprovalOverLimitRefusedNoDialogNoRun(t *testing.T) {
	skipOnWindows(t, "the fake dialog program is a /bin/sh script")
	log := filepath.Join(t.TempDir(), "dialog.log")
	installApprovalZenity(t, log, []string{"v"}, 0)
	marker := filepath.Join(t.TempDir(), "ran")
	cmd := "touch " + marker + " && " + strings.Repeat("a", 800)

	res := run(t, protocol.Request{
		Command: cmd,
		Secrets: []string{"TOKEN"},
	})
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
	if _, err := os.Stat(log); err == nil {
		t.Fatal("a dialog opened despite the over-limit refusal")
	}
}

// S1: Deny (the dialog's exit 1) runs nothing and reports the deny.
func TestRunApprovalDeniedDoesNotRun(t *testing.T) {
	skipOnWindows(t, "the fake dialog program is a /bin/sh script")
	log := filepath.Join(t.TempDir(), "dialog.log")
	installApprovalZenity(t, log, nil, 1)
	marker := filepath.Join(t.TempDir(), "ran")

	res := run(t, protocol.Request{
		Command: "touch " + marker,
		Secrets: []string{"TOKEN"},
	})
	if res.OK || res.ExitCode != -1 {
		t.Fatalf("unexpected response: %+v", res)
	}
	if !strings.Contains(res.Error, "Deny") && !strings.Contains(res.Error, "denied") {
		t.Fatalf("error does not report the deny: %q", res.Error)
	}
	if res.ErrorCode != protocol.CodeDenied {
		t.Fatalf("error_code = %q, want %q", res.ErrorCode, protocol.CodeDenied)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("command ran despite the denial")
	}
}
