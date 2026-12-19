package prompt

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"nod/core/osadapter"
)

// skipOnWindows skips a test of Unix-only behaviour.
func skipOnWindows(t *testing.T, reason string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("unix-only: " + reason)
	}
}

// fakeBin creates a directory holding fake programs and makes it the whole
// PATH, so only the programs a test installs are available.
func fakeBin(t *testing.T) string {
	t.Helper()
	skipOnWindows(t, "the fake prompt programs are /bin/sh scripts")
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv(EnvProgram, "")
	pinGOOS(t, "linux")
	return dir
}

// pinGOOS pins the platform the default chain resolves for, so the tests
// pass on any host (S12: the seam lives in the OS adapter now). It uses the
// SetAdapter(AdapterFor(...)) seam, the same one production picks through.
func pinGOOS(t *testing.T, os string) {
	t.Helper()
	restore := osadapter.SetAdapter(osadapter.AdapterFor(osadapter.Platform(os)))
	t.Cleanup(restore)
}

// installArgvProgram installs a fake program that logs its name and argv (one
// item per line) to log, prints value as its first stdout line and exits with
// code.
func installArgvProgram(t *testing.T, dir, name, log, value string, code int) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"printf '%s\\n' " + quote(name) + " >> " + quote(log) + "\n" +
		"for a in \"$@\"; do printf '[%s]\\n' \"$a\" >> " + quote(log) + "; done\n"
	if value != "" {
		script += "printf '%s\\n' " + quote(value) + "\n"
	}
	if code != 0 {
		script += "exit " + strconv.Itoa(code) + "\n"
	}
	writeExec(t, filepath.Join(dir, name), script)
}

// installPinentry installs a fake Assuan pinentry: it greets, logs every
// command line it receives to log, answers OK, and answers GETPIN with
// getpinReply (raw protocol lines, e.g. "D s3cret\nOK").
func installPinentry(t *testing.T, dir, name, log, getpinReply string) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"printf '%s\\n' " + quote(name) + " >> " + quote(log) + "\n" +
		"echo 'OK Pleased to meet you'\n" +
		"while IFS= read -r line; do\n" +
		"  printf '%s\\n' \"$line\" >> " + quote(log) + "\n" +
		"  case \"$line\" in\n" +
		"    GETPIN) printf '%s\\n' " + quote(getpinReply) + " ;;\n" +
		"    BYE) echo 'OK closing connection'; exit 0 ;;\n" +
		"    *) echo OK ;;\n" +
		"  esac\n" +
		"done\n"
	writeExec(t, filepath.Join(dir, name), script)
}

func writeExec(t *testing.T, path, script string) {
	t.Helper()
	skipOnWindows(t, "the fake prompt programs are /bin/sh scripts")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func readLog(t *testing.T, log string) string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatal(err)
	}
	return string(b)
}

func graphical(t *testing.T, desktop string) {
	t.Helper()
	t.Setenv("WAYLAND_DISPLAY", "wayland-1")
	t.Setenv("DISPLAY", "")
	t.Setenv("XDG_CURRENT_DESKTOP", desktop)
}

func headless(t *testing.T) {
	t.Helper()
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")
	t.Setenv("XDG_CURRENT_DESKTOP", "")
}

func collect(t *testing.T, title, text string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return Collect(ctx, title, text)
}

// S7: with a graphical session, pinentry comes first.
func TestCollectPrefersPinentryInGraphicalSession(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "KDE")
	log := filepath.Join(t.TempDir(), "log")
	installPinentry(t, dir, "pinentry", log, "D s3cret\nOK")
	installArgvProgram(t, dir, "kdialog", log, "wrong", 0)
	installArgvProgram(t, dir, "zenity", log, "wrong", 0)
	installArgvProgram(t, dir, "systemd-ask-password", log, "wrong", 0)

	got, err := collect(t, "API_KEY", "Command:\necho hi")
	if err != nil {
		t.Fatalf("Collect error: %v", err)
	}
	if got != "s3cret" {
		t.Fatalf("value = %q, want %q", got, "s3cret")
	}
	if l := readLog(t, log); !strings.HasPrefix(l, "pinentry\n") || strings.Contains(l, "kdialog") || strings.Contains(l, "zenity") {
		t.Fatalf("only pinentry must run, log:\n%s", l)
	}
}

// S7: without a graphical session pinentry is skipped (it would need a tty).
func TestCollectSkipsPinentryWithoutGraphicalSession(t *testing.T) {
	dir := fakeBin(t)
	headless(t)
	log := filepath.Join(t.TempDir(), "log")
	installPinentry(t, dir, "pinentry", log, "D wrong\nOK")
	installArgvProgram(t, dir, "zenity", log, "fromzenity", 0)

	got, err := collect(t, "API_KEY", "text")
	if err != nil || got != "fromzenity" {
		t.Fatalf("Collect = %q, %v; want fromzenity", got, err)
	}
	if strings.Contains(readLog(t, log), "pinentry") {
		t.Fatalf("pinentry must not run without a graphical session")
	}
}

// S7 + S9: on KDE kdialog comes before zenity, with its native invocation.
func TestCollectUsesKdialogOnKDE(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "KDE")
	log := filepath.Join(t.TempDir(), "log")
	installArgvProgram(t, dir, "kdialog", log, "fromkdialog", 0)
	installArgvProgram(t, dir, "zenity", log, "fromzenity", 0)

	got, err := collect(t, "API_KEY", "line1\nline2")
	if err != nil || got != "fromkdialog" {
		t.Fatalf("Collect = %q, %v; want fromkdialog", got, err)
	}
	want := "kdialog\n[--title]\n[API_KEY]\n[--password]\n[line1\nline2]\n"
	if l := readLog(t, log); l != want {
		t.Fatalf("log =\n%q\nwant\n%q", l, want)
	}
}

// S7: outside KDE zenity comes before kdialog; zenity's invocation is unchanged.
func TestCollectUsesZenityOutsideKDE(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installArgvProgram(t, dir, "kdialog", log, "fromkdialog", 0)
	installArgvProgram(t, dir, "zenity", log, "fromzenity", 0)

	got, err := collect(t, "API_KEY", "text")
	if err != nil || got != "fromzenity" {
		t.Fatalf("Collect = %q, %v; want fromzenity", got, err)
	}
	want := "zenity\n[--password]\n[--title]\n[API_KEY]\n[--text]\n[text]\n"
	if l := readLog(t, log); l != want {
		t.Fatalf("log =\n%q\nwant\n%q", l, want)
	}
}

// S7: kdialog is still a fallback outside KDE when zenity is missing.
func TestCollectFallsBackToKdialogOutsideKDE(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "GNOME")
	log := filepath.Join(t.TempDir(), "log")
	installArgvProgram(t, dir, "kdialog", log, "fromkdialog", 0)

	got, err := collect(t, "API_KEY", "text")
	if err != nil || got != "fromkdialog" {
		t.Fatalf("Collect = %q, %v; want fromkdialog", got, err)
	}
}

// S7: systemd-ask-password is the last fallback, invocation unchanged.
func TestCollectFallsBackToSystemdAskPassword(t *testing.T) {
	dir := fakeBin(t)
	headless(t)
	log := filepath.Join(t.TempDir(), "log")
	installArgvProgram(t, dir, "systemd-ask-password", log, "fromsystemd", 0)

	got, err := collect(t, "API_KEY", "text")
	if err != nil || got != "fromsystemd" {
		t.Fatalf("Collect = %q, %v; want fromsystemd", got, err)
	}
	if l := readLog(t, log); l != "systemd-ask-password\n[text]\n" {
		t.Fatalf("log = %q", l)
	}
}

// S7: nothing available is a clear error naming the programs and the variable.
func TestCollectNoProgramIsClearError(t *testing.T) {
	fakeBin(t)
	graphical(t, "KDE")
	_, err := collect(t, "API_KEY", "text")
	if err == nil {
		t.Fatal("want an error")
	}
	want := "the approval window could not be opened: no prompt program available: install pinentry, zenity, kdialog or systemd-ask-password, or set NOD_ASKPASS_PROGRAM"
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err.Error(), want)
	}
}

// S7: a cancel of the chosen program never falls through to the next one.
func TestCollectCancelDoesNotFallThrough(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installPinentry(t, dir, "pinentry", log, "ERR 83886179 Operation cancelled <Pinentry>")
	installArgvProgram(t, dir, "zenity", log, "fromzenity", 0)

	got, err := collect(t, "API_KEY", "text")
	if err == nil || got != "" {
		t.Fatalf("Collect = %q, %v; want a cancel error", got, err)
	}
	if !strings.Contains(err.Error(), "denied") {
		t.Fatalf("error = %q, want it to report the cancel as a deny", err.Error())
	}
	if strings.Contains(readLog(t, log), "zenity") {
		t.Fatal("zenity must not run after a pinentry cancel")
	}
}

// S8: the Assuan conversation, percent-encoding of the texts and decoding of
// the value.
func TestCollectPinentryAssuanProtocol(t *testing.T) {
	dir := fakeBin(t)
	t.Setenv(EnvProgram, filepath.Join(dir, "pinentry-qt"))
	log := filepath.Join(t.TempDir(), "log")
	installPinentry(t, dir, "pinentry-qt", log, "D s3%25cr%0Aet\nOK")

	got, err := collect(t, "nod · API_KEY", "nod: enter 100%\n\nCommand:\necho hi\r")
	if err != nil {
		t.Fatalf("Collect error: %v", err)
	}
	if got != "s3%cr" {
		t.Fatalf("value = %q, want the first line %q", got, "s3%cr")
	}
	want := "pinentry-qt\n" +
		"SETTITLE nod · API_KEY\n" +
		"SETDESC nod: enter 100%25%0A%0ACommand:%0Aecho hi%0D\n" +
		"SETPROMPT Value:\n" +
		"GETPIN\n" +
		"BYE\n"
	if l := readLog(t, log); l != want {
		t.Fatalf("conversation =\n%q\nwant\n%q", l, want)
	}
}

// S8: no D line means an empty value.
func TestCollectPinentryEmptyValue(t *testing.T) {
	dir := fakeBin(t)
	t.Setenv(EnvProgram, filepath.Join(dir, "pinentry"))
	installPinentry(t, dir, "pinentry", filepath.Join(t.TempDir(), "log"), "OK")

	_, err := collect(t, "API_KEY", "text")
	if err == nil || err.Error() != "approval was denied: prompt returned an empty value" {
		t.Fatalf("error = %v, want empty value", err)
	}
}

// S8: a non-zero exit before answering is a cancel/failure.
func TestCollectPinentryFailureExit(t *testing.T) {
	dir := fakeBin(t)
	t.Setenv(EnvProgram, filepath.Join(dir, "pinentry"))
	writeExec(t, filepath.Join(dir, "pinentry"), "#!/bin/sh\nexit 2\n")

	_, err := collect(t, "API_KEY", "text")
	if err == nil || err.Error() != "the approval window could not be opened (pinentry: exit status 2)" {
		t.Fatalf("error = %v, want pinentry: exit status 2", err)
	}
}

// S8: a description past the Assuan line limit is cut with a marker instead
// of being rejected by pinentry.
func TestCollectPinentryLongDescriptionIsCut(t *testing.T) {
	dir := fakeBin(t)
	t.Setenv(EnvProgram, filepath.Join(dir, "pinentry"))
	log := filepath.Join(t.TempDir(), "log")
	installPinentry(t, dir, "pinentry", log, "D v\nOK")

	long := strings.Repeat("é", 2000)
	if _, err := collect(t, "API_KEY", long); err != nil {
		t.Fatalf("Collect error: %v", err)
	}
	l := readLog(t, log)
	if !strings.Contains(l, "\nSETDESC ") {
		t.Fatalf("no SETDESC sent:\n%s", l)
	}
	for _, line := range strings.Split(l, "\n") {
		if len(line) > 1000 {
			t.Fatalf("protocol line of %d bytes exceeds the Assuan limit", len(line))
		}
		if strings.HasPrefix(line, "SETDESC ") && !strings.HasSuffix(line, "… (truncated)") {
			t.Fatalf("SETDESC not marked as truncated: %q", line[len(line)-40:])
		}
	}
}

// S9: osascript gets the title and prompt as argv items, never in the script.
func TestOsascriptArgvKeepsTextOutOfScript(t *testing.T) {
	title, text := `T"; do shell script "x`, `P" & (do shell script "y`
	argv := argvFor("/usr/bin/osascript", title, text)
	n := len(argv)
	if n < 2 || argv[n-2] != title || argv[n-1] != text {
		t.Fatalf("title and prompt must be the last argv items, got %q", argv)
	}
	for _, a := range argv[:n-2] {
		if strings.Contains(a, "do shell script") {
			t.Fatalf("text leaked into the script: %q", a)
		}
	}
	if !strings.Contains(strings.Join(argv, " "), "with hidden answer") {
		t.Fatalf("osascript dialog must hide the answer: %q", argv)
	}
}

// S12: the darwin chain runs osascript with the S9 argv and returns its
// first stdout line.
func TestCollectDarwinRunsOsascript(t *testing.T) {
	dir := fakeBin(t)
	pinGOOS(t, "darwin")
	graphical(t, "KDE")
	log := filepath.Join(t.TempDir(), "log")
	installArgvProgram(t, dir, "osascript", log, "mac-secret", 0)
	installArgvProgram(t, dir, "zenity", log, "wrong", 0)

	got, err := collect(t, "API_KEY", "Command:\necho hi")
	if err != nil || got != "mac-secret" {
		t.Fatalf("Collect = %q, %v; want mac-secret", got, err)
	}
	l := readLog(t, log)
	if !strings.HasPrefix(l, "osascript\n") || strings.Contains(l, "zenity") {
		t.Fatalf("only osascript must run, log:\n%s", l)
	}
	if !strings.HasSuffix(l, "[API_KEY]\n[Command:\necho hi]\n") {
		t.Fatalf("title and prompt must be the last two argv items, log:\n%s", l)
	}
}

// S13: a pinentry that resolves to a terminal-only variant is skipped by the
// default chain; an explicit NOD_ASKPASS_PROGRAM is not filtered.
func TestCollectSkipsTerminalOnlyPinentry(t *testing.T) {
	for _, variant := range []string{"pinentry-curses", "pinentry-tty"} {
		dir := fakeBin(t)
		graphical(t, "GNOME")
		log := filepath.Join(t.TempDir(), "log")
		installPinentry(t, dir, variant, log, "D wrong\nOK")
		if err := os.Symlink(filepath.Join(dir, variant), filepath.Join(dir, "pinentry")); err != nil {
			t.Fatal(err)
		}
		installArgvProgram(t, dir, "zenity", log, "fromzenity", 0)

		got, err := collect(t, "API_KEY", "text")
		if err != nil || got != "fromzenity" {
			t.Fatalf("%s: Collect = %q, %v; want fromzenity", variant, got, err)
		}
		if l := readLog(t, log); strings.Contains(l, variant) {
			t.Fatalf("%s must never run, log:\n%s", variant, l)
		}

		t.Setenv(EnvProgram, filepath.Join(dir, "pinentry"))
		got, err = collect(t, "API_KEY", "text")
		if err != nil || got != "wrong" {
			t.Fatalf("%s explicit: Collect = %q, %v; want the explicit program to run", variant, got, err)
		}
	}
}

// invocationAdapter gives its prompt program a platform-specific invocation
// with the texts as environment data (the Windows credential-dialog shape).
type invocationAdapter struct{}

func (invocationAdapter) Platform() osadapter.Platform { return osadapter.PlatformLinux }

func (invocationAdapter) ShellArgv(string) ([]string, error) { return nil, nil }

func (invocationAdapter) ConfigureProcess(*exec.Cmd) (func() error, error) { return nil, nil }

func (invocationAdapter) Elevate(context.Context, bool, []string, string) ([]string, func(), []string, error) {
	return nil, func() {}, nil, nil
}

func (invocationAdapter) CollectsSudoPassword() bool { return true }

func (invocationAdapter) PromptCandidates(func(string) string) ([]string, error) {
	return []string{"pwsh"}, nil
}

func (invocationAdapter) PromptArgv(program, title, prompt string, _ func(string) string) ([]string, []string, bool) {
	return []string{program, "-NoProfile", "-Command", "dialog-script"},
		[]string{"NOD_PROMPT_TITLE=" + title, "NOD_PROMPT_TEXT=" + prompt}, true
}

// S6 wiring: when the adapter gives the prompt program a native invocation,
// its argv and environment are used instead of the generic contract, and the
// value is read like from any other program.
func TestCollectUsesAdapterPromptInvocation(t *testing.T) {
	dir := fakeBin(t)
	log := filepath.Join(t.TempDir(), "log")
	script := "#!/bin/sh\n" +
		"for a in \"$@\"; do printf '[%s]\\n' \"$a\" >> " + quote(log) + "; done\n" +
		"printf 'title=%s\\n' \"$NOD_PROMPT_TITLE\" >> " + quote(log) + "\n" +
		"printf 'text=%s\\n' \"$NOD_PROMPT_TEXT\" >> " + quote(log) + "\n" +
		"printf '%s\\n' adapter-dialog-value\n"
	writeExec(t, filepath.Join(dir, "pwsh"), script)
	t.Cleanup(osadapter.SetAdapter(invocationAdapter{}))

	got, err := collect(t, "nod · TOKEN", "Command:\necho hi")
	if err != nil || got != "adapter-dialog-value" {
		t.Fatalf("Collect = %q, %v; want adapter-dialog-value", got, err)
	}
	l := readLog(t, log)
	if !strings.Contains(l, "[-NoProfile]") || !strings.Contains(l, "[dialog-script]") {
		t.Errorf("the adapter invocation was not used, log:\n%s", l)
	}
	if !strings.Contains(l, "title=nod · TOKEN") || !strings.Contains(l, "text=Command:") {
		t.Errorf("the texts did not travel as environment data, log:\n%s", l)
	}
}

// envProbeAdapter plants a pre-set environment on the prompt command (as a
// platform preparation step would) before the adapter's extra env applies.
type envProbeAdapter struct{ invocationAdapter }

func (envProbeAdapter) ConfigureProcess(cmd *exec.Cmd) (func() error, error) {
	cmd.Env = []string{"NOD_PRESET=keepme"}
	return nil, nil
}

// R3-prompt-env-override: when the adapter supplies extra env, an Env set
// earlier survives: the adapter's entries extend it, they never replace it.
func TestCollectAdapterEnvExtendsExistingEnv(t *testing.T) {
	dir := fakeBin(t)
	log := filepath.Join(t.TempDir(), "log")
	script := "#!/bin/sh\n" +
		"printf 'preset=%s\\n' \"$NOD_PRESET\" >> " + quote(log) + "\n" +
		"printf 'title=%s\\n' \"$NOD_PROMPT_TITLE\" >> " + quote(log) + "\n" +
		"printf '%s\\n' adapter-dialog-value\n"
	writeExec(t, filepath.Join(dir, "pwsh"), script)
	t.Cleanup(osadapter.SetAdapter(envProbeAdapter{}))

	got, err := collect(t, "TOKEN", "text")
	if err != nil || got != "adapter-dialog-value" {
		t.Fatalf("Collect = %q, %v; want adapter-dialog-value", got, err)
	}
	l := readLog(t, log)
	if !strings.Contains(l, "preset=keepme") {
		t.Errorf("the Env set earlier did not survive the adapter's extra env, log:\n%s", l)
	}
	if !strings.Contains(l, "title=TOKEN") {
		t.Errorf("the adapter's extra env is missing, log:\n%s", l)
	}
}

// windowsDialogAdapter gives the prompt program the real Windows
// credential-dialog invocation: the osadapter Windows prompt argv builder.
type windowsDialogAdapter struct{ invocationAdapter }

func (windowsDialogAdapter) PromptArgv(program, title, prompt string, _ func(string) string) ([]string, []string, bool) {
	return osadapter.WindowsPromptArgv(program, title, prompt)
}

// S6 hostile input, end to end: a title and prompt carrying single and
// double quotes, $(...), backticks, an env reference and a newline travel
// only as environment data. The argv carries the fixed dialog invocation and
// nothing else, the hostile text appears only in NOD_PROMPT_TITLE /
// NOD_PROMPT_TEXT, and no file is created by the hostile text.
func TestCollectWindowsDialogHostileTextStaysInEnv(t *testing.T) {
	dir := fakeBin(t)
	log := filepath.Join(t.TempDir(), "log")
	pwned := filepath.Join(dir, "PWNED")
	hostile := "Ti\"tle'$(touch " + pwned + ")` $env:PATH\nline2"
	script := "#!/bin/sh\n" +
		"printf 'argv0=%s\\n' \"$0\" >> " + quote(log) + "\n" +
		"for a in \"$@\"; do printf '[%s]\\n' \"$a\" >> " + quote(log) + "; done\n" +
		"printf 'title=%s\\n' \"$NOD_PROMPT_TITLE\" >> " + quote(log) + "\n" +
		"printf 'text=%s\\n' \"$NOD_PROMPT_TEXT\" >> " + quote(log) + "\n" +
		"printf '%s\\n' dialog-value\n"
	writeExec(t, filepath.Join(dir, "powershell.exe"), script)
	t.Setenv(EnvProgram, filepath.Join(dir, "powershell.exe"))
	t.Cleanup(osadapter.SetAdapter(windowsDialogAdapter{}))

	got, err := collect(t, hostile, hostile)
	if err != nil || got != "dialog-value" {
		t.Fatalf("Collect = %q, %v; want dialog-value", got, err)
	}
	l := readLog(t, log)
	// The program runs exactly as given, with the fixed invocation.
	if !strings.Contains(l, "argv0="+filepath.Join(dir, "powershell.exe")) {
		t.Errorf("the given program must run as-is, log:\n%s", l)
	}
	if !strings.Contains(l, "[-NoProfile]\n[-Command]\n[$ErrorActionPreference = 'Stop'") {
		t.Errorf("the fixed dialog script must be the only script, log:\n%s", l)
	}
	// The hostile texts travel only as environment data.
	if !strings.Contains(l, "title="+hostile) || !strings.Contains(l, "text="+hostile) {
		t.Errorf("the hostile texts did not travel as environment data, log:\n%s", l)
	}
	// No argv item (the script included) carries a hostile fragment.
	for _, line := range strings.Split(l, "\n") {
		if !strings.HasPrefix(line, "[") {
			continue
		}
		for _, frag := range []string{"$(touch", "`", "$env:PATH"} {
			if strings.Contains(line, frag) {
				t.Errorf("hostile fragment %q reached argv: %q", frag, line)
			}
		}
	}
	if _, err := os.Stat(pwned); err == nil {
		t.Fatal("the hostile text created a file: command substitution ran")
	}
}

// S7: on wsl the secret dialog opens on the Windows desktop through
// powershell.exe interop: the fixed S6 invocation runs, the texts travel as
// environment data, WSLENV carries the names to the Windows process (merged
// into any existing value, never dropped) and the CRLF value Windows
// prints is trimmed. The Linux chain stays as a fallback only.
func TestCollectWSLUsesWindowsDialogViaPowershellInterop(t *testing.T) {
	dir := fakeBin(t)
	pinGOOS(t, "wsl")
	graphical(t, "ubuntu:GNOME") // the Linux chain would be available too
	log := filepath.Join(t.TempDir(), "log")
	script := "#!/bin/sh\n" +
		"for a in \"$@\"; do printf '[%s]\\n' \"$a\" >> " + quote(log) + "; done\n" +
		"printf 'title=%s\\n' \"$NOD_PROMPT_TITLE\" >> " + quote(log) + "\n" +
		"printf 'text=%s\\n' \"$NOD_PROMPT_TEXT\" >> " + quote(log) + "\n" +
		"printf 'wslenv=%s\\n' \"$WSLENV\" >> " + quote(log) + "\n" +
		"printf 'wsl-secret\\r\\n'\n"
	writeExec(t, filepath.Join(dir, "powershell.exe"), script)
	// A Linux-chain program that must stay unused, and an existing WSLENV
	// value that must survive the merge.
	installArgvProgram(t, dir, "zenity", log, "fromzenity", 0)
	t.Setenv("WSLENV", "FOO/u")

	got, err := collect(t, "API_KEY", "Command:\necho hi")
	if err != nil || got != "wsl-secret" {
		t.Fatalf("Collect = %q, %v; want the CRLF value trimmed to %q", got, err, "wsl-secret")
	}
	l := readLog(t, log)
	if strings.Contains(l, "fromzenity") {
		t.Fatalf("the Windows dialog must win over the Linux chain, log:\n%s", l)
	}
	if !strings.Contains(l, "[-NoProfile]\n[-Command]\n[$ErrorActionPreference = 'Stop'") {
		t.Errorf("the fixed S6 dialog script must run, log:\n%s", l)
	}
	if !strings.Contains(l, "title=API_KEY") || !strings.Contains(l, "text=Command:\necho hi") {
		t.Errorf("the texts must travel as environment data, log:\n%s", l)
	}
	if !strings.Contains(l, "wslenv=FOO/u:NOD_PROMPT_TITLE:NOD_PROMPT_TEXT") {
		t.Errorf("WSLENV must carry the prompt texts, keeping the existing entry, log:\n%s", l)
	}
}

// S7: an explicit NOD_ASKPASS_PROGRAM still overrides the wsl chain, and it
// keeps the generic contract (no Windows interop treatment).
func TestCollectWSLExplicitProgramOverrides(t *testing.T) {
	dir := fakeBin(t)
	pinGOOS(t, "wsl")
	graphical(t, "ubuntu:GNOME")
	log := filepath.Join(t.TempDir(), "log")
	installArgvProgram(t, dir, "powershell.exe", log, "frompowershell", 0)
	custom := filepath.Join(dir, "custom-askpass")
	writeExec(t, custom, "#!/bin/sh\n"+
		"printf 'custom\\n' >> "+quote(log)+"\n"+
		"for a in \"$@\"; do printf '[%s]\\n' \"$a\" >> "+quote(log)+"; done\n"+
		"printf 'custom-secret\\n'\n")
	t.Setenv(EnvProgram, custom)

	got, err := collect(t, "API_KEY", "text")
	if err != nil || got != "custom-secret" {
		t.Fatalf("Collect = %q, %v; want the explicit program's value", got, err)
	}
	l := readLog(t, log)
	if strings.Contains(l, "frompowershell") {
		t.Fatalf("the explicit program must override the wsl chain, log:\n%s", l)
	}
	if !strings.HasSuffix(l, "[API_KEY]\n[text]\n") {
		t.Errorf("the explicit program keeps the generic argv contract, log:\n%s", l)
	}
}

// S13: a failed prompt names the program, never the value.
func TestCollectErrorNamesProgram(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "GNOME")
	log := filepath.Join(t.TempDir(), "log")
	installArgvProgram(t, dir, "zenity", log, "topsecret", 1)
	_, err := collect(t, "API_KEY", "text")
	if err == nil || err.Error() != "the approval window could not be opened (zenity: exit status 1)" {
		t.Fatalf("error = %v", err)
	}
}
