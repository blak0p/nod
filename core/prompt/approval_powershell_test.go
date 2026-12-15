package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nod/core/osadapter"
)

// installPowerShellDialog installs a fake powershell.exe: it logs its whole
// argv (one bracketed item per line) and the approval environment entries to
// log, prints stdout and exits with code. The approval tests drive it through
// CollectApproval with NOD_ASKPASS_PROGRAM pointing at it, exactly like the
// real Windows chain does.
func installPowerShellDialog(t *testing.T, dir, log, stdout string, code int) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"printf 'powershell.exe\\n' >> " + quote(log) + "\n" +
		"prev=\"\"\n" +
		"for a in \"$@\"; do\n" +
		"  if [ \"$prev\" = \"-Command\" ]; then printf 'CMD<<%s>>END\\n' \"$a\" >> " + quote(log) + "; fi\n" +
		"  printf '[%s]\\n' \"$a\" >> " + quote(log) + "\n" +
		"  prev=\"$a\"\n" +
		"done\n" +
		"printf 'detail=%s\\n' \"$NOD_APPROVAL_DETAIL\" >> " + quote(log) + "\n" +
		"printf 'fields=%s\\n' \"$NOD_APPROVAL_FIELDS\" >> " + quote(log) + "\n"
	if stdout != "" {
		script += "printf '%s\\n' " + quote(stdout) + "\n"
	}
	if code != 0 {
		script += "exit " + itoa(code) + "\n"
	}
	writeExec(t, filepath.Join(dir, "powershell.exe"), script)
}

// psScriptItem returns the -Command item the fake logged between its markers
// (the PowerShell script spans lines).
func psScriptItem(t *testing.T, log string) string {
	t.Helper()
	i := strings.Index(log, "CMD<<")
	j := strings.Index(log[i:], ">>END")
	if i < 0 || j < 0 {
		t.Fatalf("no -Command item logged:\n%s", log)
	}
	return log[i+len("CMD<<") : i+j]
}

// S1/S6: the Windows approval is ONE PowerShell WinForms window: the fixed
// script runs with -NoProfile -NonInteractive (-STA for Windows PowerShell)
// and the request texts (the full detail, the field labels) travel only as
// environment data. Run returns the values as a UTF-8 JSON array on stdout;
// the values never appear in the argv, the script or the environment.
func TestApprovalWindowsShowsFullDetailOnce(t *testing.T) {
	dir := fakeBin(t)
	log := filepath.Join(t.TempDir(), "log")
	installPowerShellDialog(t, dir, log, "[\"tok-value\",\"sudo-pw\"]\n", 0)
	p := filepath.Join(dir, "powershell.exe")
	t.Setenv(EnvProgram, p)

	secrets, sudo, err := collectApproval(t, Approval{
		Command: "sudo deploy.sh --env prod",
		Cwd:     "/srv/app",
		Secrets: []string{"TOKEN"},
		Sudo:    true,
	})
	if err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	if secrets["TOKEN"] != "tok-value" || sudo != "sudo-pw" {
		t.Fatalf("got secrets=%q sudo=%q", secrets, sudo)
	}
	l := readLog(t, log)
	if !strings.HasPrefix(l, "powershell.exe\n") {
		t.Fatalf("powershell.exe must run, log:\n%s", l)
	}
	// The fixed invocation: -NoProfile -NonInteractive -STA -Command <script>.
	for _, want := range []string{"[-NoProfile]", "[-NonInteractive]", "[-STA]", "[-Command]"} {
		if !strings.Contains(l, want) {
			t.Errorf("argv must carry %q, log:\n%s", want, l)
		}
	}
	// The script item is the constant: no request text inside it.
	scriptItem := psScriptItem(t, l)
	if scriptItem != windowsApprovalScriptForTest() {
		t.Errorf("the -Command item must be the fixed constant script")
	}
	for _, banned := range []string{"deploy.sh", "/srv/app", "TOKEN", "runs as root"} {
		if strings.Contains(scriptItem, banned) {
			t.Errorf("request text %q reached the script source", banned)
		}
	}
	// The detail and the fields travel as environment data.
	detail := envItem(t, l, "detail=")
	for _, want := range []string{
		"sudo deploy.sh --env prod", "/srv/app", "TOKEN",
		"sudo: yes", "runs as root",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("dialog detail misses %q:\n%s", want, detail)
		}
	}
	fields := envItem(t, l, "fields=")
	if fields != `["TOKEN","sudo password"]` {
		t.Errorf("fields env = %q, want the JSON field labels", fields)
	}
	// Values never appear in the argv, the script or the environment.
	if strings.Contains(l, "tok-value") || strings.Contains(l, "sudo-pw") {
		t.Errorf("a value leaked into the dialog argv/env:\n%s", l)
	}
}

// windowsApprovalScriptForTest returns the fixed Windows approval script the
// osadapter builder uses, so the prompt test pins the argv against the same
// constant the real invocation carries.
func windowsApprovalScriptForTest() string {
	argv, _, ok := osadapter.WindowsApprovalArgv("powershell.exe", "D", []string{"F"})
	if !ok || len(argv) < 6 {
		panic("WindowsApprovalArgv must accept powershell.exe")
	}
	return argv[len(argv)-1]
}

// envItem returns the value of the log entry with the given prefix. The
// detail value spans lines: it ends at the newline that starts the next
// logged entry (fields=), not at its own first line.
func envItem(t *testing.T, log, prefix string) string {
	t.Helper()
	i := strings.Index(log, prefix)
	if i < 0 {
		t.Fatalf("no %q* entry in log:\n%s", prefix, log)
	}
	rest := log[i+len(prefix):]
	if j := strings.Index(rest, "\nfields="); j >= 0 {
		return rest[:j]
	}
	if j := strings.Index(rest, "\n"); j >= 0 {
		return rest[:j]
	}
	return rest
}

// S4: no request text can inject PowerShell: a command carrying quotes,
// $(...), backticks and environment references travels only as environment
// data — the argv and the script never carry it — and no file is created.
func TestApprovalWindowsHostileTextStaysInEnv(t *testing.T) {
	dir := fakeBin(t)
	log := filepath.Join(t.TempDir(), "log")
	pwned := filepath.Join(dir, "PWNED")
	installPowerShellDialog(t, dir, log, "[\"v\"]\n", 0)
	p := filepath.Join(dir, "powershell.exe")
	t.Setenv(EnvProgram, p)

	hostile := "deploy \"--prod\" $(touch " + pwned + ") ` $env:PATH\nline2"
	if _, _, err := collectApproval(t, Approval{
		Command: hostile,
		Cwd:     hostile,
		Secrets: []string{"TOKEN"},
	}); err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	l := readLog(t, log)
	// No argv item (the script included) carries a hostile fragment.
	for _, line := range strings.Split(l, "\n") {
		if !strings.HasPrefix(line, "[") {
			continue
		}
		for _, frag := range []string{"$(touch", "`", "$env:PATH", "line2"} {
			if strings.Contains(line, frag) {
				t.Errorf("hostile fragment %q reached argv: %q", frag, line)
			}
		}
	}
	if _, err := os.Stat(pwned); err == nil {
		t.Fatal("the hostile text created a file: command substitution ran")
	}
	// The hostile text arrives in the detail environment entry, literal.
	detail := envItem(t, l, "detail=")
	if !strings.Contains(detail, hostile) {
		t.Errorf("the hostile command did not travel as environment data:\n%s", detail)
	}
}

// S1 gate: Deny (exit 1, no output), any other non-zero exit, malformed
// output, extra or missing values all return NO values; the error text is
// exact where the code defines it.
func TestApprovalWindowsGate(t *testing.T) {
	ap := Approval{Command: "deploy.sh", Secrets: []string{"TOKEN", "API_KEY"}, Sudo: true}
	cases := []struct {
		name   string
		stdout string
		code   int
		want   string
	}{
		{"deny-exit-1", "", 1, "approval was denied (Deny)"},
		{"exit-139", "", 139, "approval was denied (powershell.exe: exit status 139)"},
		{"exit-2", "", 2, "approval was denied (powershell.exe: exit status 2)"},
		{"malformed", "not json", 0, "the approval window could not be opened: approval dialog returned malformed output; nothing was approved"},
		{"empty-output", "", 0, "the approval window could not be opened: approval dialog returned malformed output; nothing was approved"},
		{"missing-value", "[\"only-one\"]", 0, "the approval window could not be opened: approval dialog returned 1 values for 3 fields; nothing was approved"},
		{"extra-value", "[\"a\",\"b\",\"c\",\"d\"]", 0, "the approval window could not be opened: approval dialog returned 4 values for 3 fields; nothing was approved"},
		{"empty-value", "[\"\",\"b\",\"c\"]", 0, "approval was denied: approval returned an empty value for TOKEN; nothing was approved"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := fakeBin(t)
			log := filepath.Join(t.TempDir(), "log")
			installPowerShellDialog(t, dir, log, tc.stdout, tc.code)
			t.Setenv(EnvProgram, filepath.Join(dir, "powershell.exe"))
			secrets, sudo, err := collectApproval(t, ap)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want exactly %q", err, tc.want)
			}
			if len(secrets) != 0 || sudo != "" {
				t.Fatalf("partial values returned on failure: secrets=%q sudo=%q", secrets, sudo)
			}
		})
	}
}

// S7/WSL: on wsl the resolved program is the Windows powershell.exe through
// interop; the approval texts reach that process only when WSLENV lists
// them, so the invocation carries the merged WSLENV entry (existing entries
// kept) on top of the fixed env.
func TestApprovalWindowsWSLMergesWSLENV(t *testing.T) {
	dir := fakeBin(t)
	pinGOOS(t, "wsl")
	graphical(t, "ubuntu:GNOME")
	log := filepath.Join(t.TempDir(), "log")
	script := "#!/bin/sh\n" +
		"printf 'powershell.exe\\n' >> " + quote(log) + "\n" +
		"printf 'wslenv=%s\\n' \"$WSLENV\" >> " + quote(log) + "\n" +
		"printf 'detail=%s\\n' \"$NOD_APPROVAL_DETAIL\" >> " + quote(log) + "\n" +
		"printf '[\"v\"]\\n'\n"
	writeExec(t, filepath.Join(dir, "powershell.exe"), script)
	t.Setenv("WSLENV", "FOO/u")

	secrets, _, err := collectApproval(t, Approval{
		Command: "deploy.sh",
		Secrets: []string{"TOKEN"},
	})
	if err != nil || secrets["TOKEN"] != "v" {
		t.Fatalf("got secrets=%q err=%v", secrets, err)
	}
	l := readLog(t, log)
	if !strings.Contains(l, "wslenv=FOO/u:NOD_APPROVAL_DETAIL:NOD_APPROVAL_FIELDS") {
		t.Errorf("WSLENV must carry the approval texts, keeping the existing entry, log:\n%s", l)
	}
	if !strings.Contains(l, "detail=Command:") {
		t.Errorf("the detail must travel as environment data, log:\n%s", l)
	}
}

// S1/L13: a command over the fixed limit is refused BEFORE any dialog opens.
func TestApprovalWindowsOverLimitRefusedBeforeDialog(t *testing.T) {
	dir := fakeBin(t)
	log := filepath.Join(t.TempDir(), "log")
	installPowerShellDialog(t, dir, log, "[\"v\"]\n", 0)
	t.Setenv(EnvProgram, filepath.Join(dir, "powershell.exe"))

	_, _, err := collectApproval(t, Approval{
		Command: strings.Repeat("a", 801),
		Secrets: []string{"TOKEN"},
	})
	if err == nil {
		t.Fatal("want a refusal")
	}
	for _, want := range []string{"801", "800", "split"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err.Error(), want)
		}
	}
	if l := readLog(t, log); l != "" {
		t.Fatalf("no dialog may open for a refused command, log:\n%s", l)
	}
}

// R1-001/S1: a request the platform elevates by itself (Elevated, no sudo
// password field — Windows UAC) shows sudo yes and the runs-as-root warning
// in the detail, while the field list carries no sudo password.
func TestApprovalWindowsElevatedShowsWarningWithoutPasswordField(t *testing.T) {
	dir := fakeBin(t)
	log := filepath.Join(t.TempDir(), "log")
	installPowerShellDialog(t, dir, log, "[\"tok-value\"]\n", 0)
	t.Setenv(EnvProgram, filepath.Join(dir, "powershell.exe"))

	secrets, sudo, err := collectApproval(t, Approval{
		Command:  "deploy.sh",
		Secrets:  []string{"TOKEN"},
		Elevated: true, // the OS confirms the elevation (UAC)
	})
	if err != nil || secrets["TOKEN"] != "tok-value" || sudo != "" {
		t.Fatalf("got secrets=%q sudo=%q err=%v", secrets, sudo, err)
	}
	l := readLog(t, log)
	detail := envItem(t, l, "detail=")
	if !strings.Contains(detail, "sudo: yes") || !strings.Contains(detail, "runs as root") {
		t.Errorf("detail must show the elevation:\n%s", detail)
	}
	if fields := envItem(t, l, "fields="); fields != `["TOKEN"]` {
		t.Errorf("fields env = %q, want no sudo password field", fields)
	}
}
