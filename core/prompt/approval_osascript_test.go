package prompt

import (
	"path/filepath"
	"strings"
	"testing"
)

// installOsaScript installs a fake osascript: it logs its whole argv (one
// bracketed item per line) to log, prints stdout and exits with code. The
// approval tests drive it through CollectApproval, exactly like the real
// macOS chain does.
func installOsaScript(t *testing.T, dir, log, stdout string, code int) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"printf 'osascript\\n' >> " + quote(log) + "\n" +
		"prev=\"\"\n" +
		"for a in \"$@\"; do\n" +
		"  if [ \"$prev\" = \"-e\" ]; then printf 'SCRIPT<<%s>>END\\n' \"$a\" >> " + quote(log) + "; fi\n" +
		"  if [ \"$prev\" = \"nod · approve command\" ]; then printf 'DETAIL<<%s>>END\\n' \"$a\" >> " + quote(log) + "; fi\n" +
		"  printf '[%s]\\n' \"$a\" >> " + quote(log) + "\n" +
		"  prev=\"$a\"\n" +
		"done\n"
	if stdout != "" {
		script += "printf '%s\\n' " + quote(stdout) + "\n"
	}
	if code != 0 {
		script += "exit " + itoa(code) + "\n"
	}
	writeExec(t, filepath.Join(dir, "osascript"), script)
}

// osaScriptItem returns the -e item the fake osascript logged between its
// markers (the JXA script spans lines).
func osaScriptItem(t *testing.T, log string) string {
	t.Helper()
	i := strings.Index(log, "SCRIPT<<")
	j := strings.Index(log[i:], ">>END")
	if i < 0 || j < 0 {
		t.Fatalf("no -e item logged:\n%s", log)
	}
	return log[i+len("SCRIPT<<") : i+j]
}

// S1/S6: the macOS approval is ONE osascript JXA window: the constant script
// is passed with -l JavaScript -e, and every request text (title, the full
// detail with command/cwd/names/sudo/warning, one label per field) travels as
// argv items read by run(argv) — never inside the script source. Run returns
// the values as a JSON array on stdout; the values never appear in any argv.
func TestApprovalOsaScriptShowsFullDetailOnce(t *testing.T) {
	dir := fakeBin(t)
	pinGOOS(t, "darwin")
	log := filepath.Join(t.TempDir(), "log")
	installOsaScript(t, dir, log, "[\"tok-value\",\"api-value\",\"sudo-pw\"]\n", 0)

	secrets, sudo, err := collectApproval(t, Approval{
		Command: "sudo deploy.sh --env prod",
		Cwd:     "/srv/app",
		Secrets: []string{"TOKEN", "API_KEY"},
		Sudo:    true,
	})
	if err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	// The JSON array maps onto the fields in order: the secret names
	// first, the sudo password last.
	if secrets["TOKEN"] != "tok-value" || secrets["API_KEY"] != "api-value" || sudo != "sudo-pw" {
		t.Fatalf("got secrets=%q sudo=%q", secrets, sudo)
	}
	l := readLog(t, log)
	if !strings.HasPrefix(l, "osascript\n") {
		t.Fatalf("osascript must run, log:\n%s", l)
	}
	// The fixed invocation: -l JavaScript -e <the constant script>.
	if !strings.Contains(l, "[-l]\n[JavaScript]\n[-e]\n") {
		t.Errorf("argv must carry -l JavaScript -e, log:\n%s", l)
	}
	scriptItem := osaScriptItem(t, l)
	if scriptItem != jxaApprovalScript {
		t.Errorf("the -e item must be the constant JXA script, got:\n%s", scriptItem)
	}
	// The script is Cocoa/JXA: NSAlert with an accessory view, secure
	// fields, Run first, JSON output, first-button return.
	for _, want := range []string{
		"ObjC.import('Cocoa')",
		"function run(argv)",
		"NSApplication.sharedApplication",
		"setActivationPolicy",
		"NSAlert",
		"accessoryView",
		"NSTextView",
		"NSScrollView",
		"NSSecureTextField",
		"NSAlertFirstButtonReturn",
		"initialFirstResponder",
		"JSON.stringify",
	} {
		if !strings.Contains(scriptItem, want) {
			t.Errorf("the JXA script misses %q", want)
		}
	}
	// The title, the detail and the field labels are the argv items after
	// the script, in order.
	if !strings.Contains(l, "[nod · approve command]") {
		t.Errorf("argv must carry the approval title, log:\n%s", l)
	}
	detail := osaDetailItem(t, l)
	for _, want := range []string{
		"sudo deploy.sh --env prod", "/srv/app", "TOKEN", "API_KEY",
		"sudo: yes", "runs as root",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("dialog detail misses %q:\n%s", want, detail)
		}
	}
	// The field labels travel as argv items, sudo password last.
	i := strings.Index(l, "[TOKEN]")
	j := strings.Index(l, "[API_KEY]")
	k := strings.Index(l, "[sudo password]")
	if i < 0 || j < i || k < j {
		t.Errorf("field labels must be argv items after the detail, in order, log:\n%s", l)
	}
	// Values never appear in the argv (script or texts included).
	if strings.Contains(l, "tok-value") {
		t.Errorf("a value leaked into the dialog argv:\n%s", l)
	}
}

// osaDetailItem returns the argv item that follows the title item: the full
// approval detail, logged between its markers (it spans lines).
func osaDetailItem(t *testing.T, log string) string {
	t.Helper()
	i := strings.Index(log, "DETAIL<<")
	j := strings.Index(log[i:], ">>END")
	if i < 0 || j < 0 {
		t.Fatalf("no detail item logged:\n%s", log)
	}
	return log[i+len("DETAIL<<") : i+j]
}

// S4: no request text can inject AppleScript/JavaScript: a command carrying
// quotes, $(...), backticks and JXA snippets travels only as an argv item —
// the script source never carries it — and control/bidi characters arrive
// made visible (makeVisible) and literal.
func TestApprovalOsaScriptCannotInject(t *testing.T) {
	dir := fakeBin(t)
	pinGOOS(t, "darwin")
	log := filepath.Join(t.TempDir(), "log")
	installOsaScript(t, dir, log, "[\"v\"]\n", 0)

	hostile := `a" & (do shell script "touch /tmp/pwned-osa") \` + "`" + `x $$.touch('pwned') //\nline2`
	command := hostile + "\x1b[31m\u202eevil"
	if _, _, err := collectApproval(t, Approval{
		Command: command,
		Cwd:     "/srv\n" + hostile,
		Secrets: []string{"TOKEN"},
	}); err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	l := readLog(t, log)
	scriptItem := osaScriptItem(t, l)
	// The script source is the constant: no request fragment inside it.
	for _, frag := range []string{"do shell script", "pwned", "$$", "line2", "\x1b", "\u202e"} {
		if strings.Contains(scriptItem, frag) {
			t.Errorf("request fragment %q reached the script source", frag)
		}
	}
	// The detail carries the hostile text made visible: the ESC and the RLO
	// are rendered visibly, every backslash literal, nothing raw.
	detail := osaDetailItem(t, l)
	for _, want := range []string{`\x1b`, "<U+202E>", `do shell script`, `line2`} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail misses %q:\n%s", want, detail)
		}
	}
	if strings.ContainsRune(detail, '\x1b') || strings.ContainsRune(detail, '\u202e') {
		t.Errorf("raw control/bidi characters reached the detail:\n%q", detail)
	}
	// The cwd newline is rendered visibly too (A1): the detail line count is
	// the structural one.
}

// S1 gate: Deny (exit 1, no output), any other non-zero exit, malformed
// output, extra or missing values all return NO values; an empty value is a
// failure. The error text is exact where the code defines it.
func TestApprovalOsaScriptGate(t *testing.T) {
	ap := Approval{Command: "deploy.sh", Secrets: []string{"TOKEN", "API_KEY"}, Sudo: true}
	cases := []struct {
		name   string
		stdout string
		code   int
		want   string // exact error text
	}{
		{"deny-exit-1", "", 1, "approval was denied (Deny)"},
		{"exit-139", "", 139, "approval was denied (osascript: exit status 139)"},
		{"exit-2", "", 2, "approval was denied (osascript: exit status 2)"},
		{"malformed", "not json", 0, "the approval window could not be opened: approval dialog returned malformed output; nothing was approved"},
		{"empty-output", "", 0, "the approval window could not be opened: approval dialog returned malformed output; nothing was approved"},
		{"not-an-array", "{\"a\":1}", 0, "the approval window could not be opened: approval dialog returned malformed output; nothing was approved"},
		{"missing-value", "[\"only-one\"]", 0, "the approval window could not be opened: approval dialog returned 1 values for 3 fields; nothing was approved"},
		{"extra-value", "[\"a\",\"b\",\"c\",\"d\"]", 0, "the approval window could not be opened: approval dialog returned 4 values for 3 fields; nothing was approved"},
		{"empty-value", "[\"\",\"b\",\"c\"]", 0, "approval was denied: approval returned an empty value for TOKEN; nothing was approved"},
		{"non-string-value", "[1,2,3]", 0, "the approval window could not be opened: approval dialog returned malformed output; nothing was approved"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := fakeBin(t)
			pinGOOS(t, "darwin")
			log := filepath.Join(t.TempDir(), "log")
			installOsaScript(t, dir, log, tc.stdout, tc.code)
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

// S6: values with quotes, backslashes and newlines round-trip through the
// JSON framing exactly (the dialog output is JSON.stringify, the parse is
// strict but lossless).
func TestApprovalOsaScriptValuesRoundTrip(t *testing.T) {
	dir := fakeBin(t)
	pinGOOS(t, "darwin")
	log := filepath.Join(t.TempDir(), "log")
	// The JSON array a value list of `a"b`, `c\d` and `e\nf` stringifies to.
	installOsaScript(t, dir, log, "[\"a\\\"b\",\"c\\\\d\",\"e\\nf\"]\n", 0)

	secrets, _, err := collectApproval(t, Approval{
		Command: "deploy",
		Secrets: []string{"TOKEN", "OTHER"},
		Sudo:    true,
	})
	if err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	if secrets["TOKEN"] != `a"b` || secrets["OTHER"] != `c\d` {
		t.Fatalf("got %q, want TOKEN=%q OTHER=%q", secrets, `a"b`, `c\d`)
	}
}

// S1/L13: a command over the fixed limit is refused BEFORE any osascript run.
func TestApprovalOsaScriptOverLimitRefusedBeforeDialog(t *testing.T) {
	dir := fakeBin(t)
	pinGOOS(t, "darwin")
	log := filepath.Join(t.TempDir(), "log")
	installOsaScript(t, dir, log, "[\"v\"]\n", 0)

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

// S1: the sudo-only request (no secrets) collects just the sudo password
// through the same ONE window.
func TestApprovalOsaScriptSudoOnly(t *testing.T) {
	dir := fakeBin(t)
	pinGOOS(t, "darwin")
	log := filepath.Join(t.TempDir(), "log")
	installOsaScript(t, dir, log, "[\"the-pw\"]\n", 0)

	_, sudo, err := collectApproval(t, Approval{Command: "sudo deploy.sh", Sudo: true})
	if err != nil || sudo != "the-pw" {
		t.Fatalf("got sudo=%q err=%v", sudo, err)
	}
	l := readLog(t, log)
	if strings.Count(l, "osascript\n") != 1 {
		t.Fatalf("exactly one dialog must open, log:\n%s", l)
	}
	if !strings.Contains(l, "[sudo password]") {
		t.Errorf("the field label must be an argv item, log:\n%s", l)
	}
	if strings.Contains(l, "the-pw") {
		t.Errorf("the value must not appear in the argv, log:\n%s", l)
	}
}

// R3-001/R4-001: under `osascript -l JavaScript`, console.log writes to
// stderr and only the value returned by run() reaches stdout — the stream the
// collector parses. The script must return the JSON array of values and never
// print them with console.log (that would make every approved macOS request
// fail as malformed output, and could leak values to stderr).
func TestApprovalOsaScriptReturnsValuesFromRun(t *testing.T) {
	if strings.Contains(jxaApprovalScript, "console.log") {
		t.Errorf("the JXA script must not print with console.log (stderr under osascript)")
	}
	if !strings.Contains(jxaApprovalScript, "return JSON.stringify(values);") {
		t.Errorf("run() must return JSON.stringify(values) so osascript prints it on stdout")
	}
}

// R3-002: NSScrollView has no initWithContentView: initializer — JXA would
// throw before the window opens and every request would end as a Deny. The
// documented setup is initWithFrame plus a document view.
func TestApprovalOsaScriptScrollViewSetup(t *testing.T) {
	if strings.Contains(jxaApprovalScript, "initWithContentView") {
		t.Errorf("NSScrollView has no initWithContentView: initializer")
	}
	for _, want := range []string{"$.NSScrollView.alloc.initWithFrame(", "scroll.setDocumentView(textView);"} {
		if !strings.Contains(jxaApprovalScript, want) {
			t.Errorf("the JXA script must contain %q", want)
		}
	}
}
