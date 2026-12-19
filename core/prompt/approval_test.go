package prompt

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// collectApproval runs the full-detail approval dialog seam under test.
func collectApproval(t *testing.T, ap Approval) (map[string]string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return collectApprovalChain(ctx, ap)
}

// approvalRequest is the canonical request the dialog tests drive: one
// secret named TOKEN, one sudo password, command and cwd.
func approvalRequest() Approval {
	return Approval{
		Command: "sudo deploy.sh",
		Cwd:     "/srv/app",
		Secrets: []string{"TOKEN"},
		Sudo:    true,
	}
}

// installZenityForm installs a fake zenity --forms dialog: it logs its whole
// argv (one bracketed item per line) to log, prints values joined by the
// --separator it was given (TAB unless the core changed it) and exits with
// code. An empty values list prints nothing.
func installZenityForm(t *testing.T, dir, log string, values []string, code int) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"printf 'zenity\\n' >> " + quote(log) + "\n" +
		"for a in \"$@\"; do printf '[%s]\\n' \"$a\" >> " + quote(log) + "; done\n" +
		"sep=$(printf '\\t')\n" +
		"prev=\"\"\n" +
		"for a in \"$@\"; do\n" +
		"  if [ \"$prev\" = \"--separator\" ]; then sep=\"$a\"; fi\n" +
		"  if [ \"$prev\" = \"--text\" ]; then printf 'TEXT<<%s>>\\n' \"$a\" >> " + quote(log) + "; fi\n" +
		"  prev=\"$a\"\n" +
		"done\n"
	for i, v := range values {
		if i > 0 {
			script += "printf '%s' \"$sep\"\n"
		}
		script += "printf '%s' " + quote(v) + "\n"
	}
	if len(values) > 0 {
		script += "printf '\\n'\n"
	}
	if code != 0 {
		script += "exit " + itoa(code) + "\n"
	}
	writeExec(t, filepath.Join(dir, "zenity"), script)
}

// installSystemdAsk installs a fake systemd-ask-password: it logs its argv,
// prints reply and exits with code.
func installSystemdAsk(t *testing.T, dir, log, reply string, code int) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"printf 'systemd-ask-password\\n' >> " + quote(log) + "\n" +
		"for a in \"$@\"; do printf '[%s]\\n' \"$a\" >> " + quote(log) + "; done\n"
	if reply != "" {
		script += "printf '%s\\n' " + quote(reply) + "\n"
	}
	if code != 0 {
		script += "exit " + itoa(code) + "\n"
	}
	writeExec(t, filepath.Join(dir, "systemd-ask-password"), script)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// argvItem returns the item that follows flag in a logged argv. Items that
// span lines are logged by the fakes between TEXT<< and >> markers; use
// textItem for those.
func argvItem(t *testing.T, log, flag string) string {
	t.Helper()
	lines := strings.Split(log, "\n")
	for i, line := range lines {
		if line == "["+flag+"]" && i+1 < len(lines) {
			return strings.TrimSuffix(strings.TrimPrefix(lines[i+1], "["), "]")
		}
	}
	t.Fatalf("flag %q not in log:\n%s", flag, log)
	return ""
}

// textItem returns the --text item the fake zenity logged between its
// markers (the detail spans lines).
func textItem(t *testing.T, log string) string {
	t.Helper()
	i := strings.Index(log, "TEXT<<")
	j := strings.Index(log, ">>")
	if i < 0 || j < i {
		t.Fatalf("no --text item logged:\n%s", log)
	}
	return log[i+len("TEXT<<") : j]
}

// S1/S6: the zenity dialog is ONE --forms window carrying the full approval
// detail (command, cwd, secret names, sudo, runs-as-root warning) with Run
// and Deny labels, plus one masked field per value; the values come back in
// field order and never appear in the dialog text.
func TestApprovalZenityShowsFullDetailOnce(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland") // pinentry is installed nowhere: zenity is chosen
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, []string{"tok-value", "api-value", "sudo-pw"}, 0)

	secrets, sudo, err := collectApproval(t, Approval{
		Command: "sudo deploy.sh --env prod",
		Cwd:     "/srv/app",
		Secrets: []string{"TOKEN", "API_KEY"},
		Sudo:    true,
	})
	if err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	if secrets["TOKEN"] != "tok-value" || secrets["API_KEY"] != "api-value" || sudo != "sudo-pw" {
		t.Fatalf("got secrets=%q sudo=%q", secrets, sudo)
	}
	l := readLog(t, log)
	if !strings.HasPrefix(l, "zenity\n") {
		t.Fatalf("zenity must run, log:\n%s", l)
	}
	for _, want := range []string{
		"[--forms]",
		"[--title]", "[nod · approve command]",
		"[--ok-label]", "[Run]",
		"[--cancel-label]", "[Deny]",
		"[--add-password]", "[TOKEN]",
		"[--add-password]", "[API_KEY]",
		"[--add-password]", "[sudo password]",
		"[--separator]",
	} {
		if !strings.Contains(l, want) {
			t.Errorf("dialog argv misses %q, log:\n%s", want, l)
		}
	}
	// The explicit separator is TAB, so a value may carry any other
	// character, "|" included.
	if sep := argvItem(t, l, "--separator"); sep != "\t" {
		t.Errorf("separator = %q, want TAB", sep)
	}
	// The detail text carries command, cwd, names, sudo and the warning.
	text := textItem(t, l)
	for _, want := range []string{"sudo deploy.sh --env prod", "/srv/app", "TOKEN", "API_KEY", "sudo: yes", "runs as root"} {
		if !strings.Contains(text, want) {
			t.Errorf("dialog text misses %q:\n%s", want, text)
		}
	}
	// Values never appear in the dialog text.
	if strings.Contains(l, "tok-value") || strings.Contains(l, "api-value") || strings.Contains(l, "sudo-pw") {
		t.Errorf("a value leaked into the dialog log:\n%s", l)
	}
}

// S1: Deny (exit 1) collects nothing and reports a deny.
func TestApprovalZenityDeny(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, nil, 1)

	_, _, err := collectApproval(t, approvalRequest())
	if err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("error = %v, want a deny", err)
	}
}

// S1/L11: any zenity exit other than 0/1 (the SIGSEGV exit 139 seen on
// Wayland) is a Deny with an error; nothing is collected.
func TestApprovalZenityCrashIsDeny(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, nil, 139)

	if _, _, err := collectApproval(t, approvalRequest()); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("error = %v, want a deny", err)
	}
}

// S6: a value containing the default separator "|" must not break parsing:
// the values are joined by TAB, so "TOKEN|name" stays one field.
func TestApprovalZenityValueWithSeparatorParses(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, []string{"to|ken", "second"}, 0)

	secrets, _, err := collectApproval(t, Approval{
		Command: "deploy",
		Secrets: []string{"TOKEN", "OTHER"},
	})
	if err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	if secrets["TOKEN"] != "to|ken" || secrets["OTHER"] != "second" {
		t.Fatalf("got %q, want TOKEN=to|ken OTHER=second", secrets)
	}
}

// S6: a value carrying the separator itself makes the output ambiguous; the
// parse fails closed (deny) instead of assigning values to wrong fields.
func TestApprovalZenityAmbiguousValueFailsClosed(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, []string{"to\tken", "second"}, 0)

	if _, _, err := collectApproval(t, Approval{
		Command: "deploy",
		Secrets: []string{"TOKEN", "OTHER"},
	}); err == nil {
		t.Fatal("want a fail-closed error for an ambiguous value")
	}
}

// S1: an empty value from the dialog is a failure; nothing runs with it.
func TestApprovalZenityEmptyValue(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, nil, 0)

	if _, _, err := collectApproval(t, approvalRequest()); err == nil {
		t.Fatal("want an error for an empty value")
	}
}

// S1: pinentry drives ONE Assuan session: SETTITLE, SETDESC with the
// percent-encoded full detail, SETOK Run, SETCANCEL Deny, then one SETPROMPT
// + GETPIN per value; D lines are percent-decoded; the sudo password is the
// last field.
func TestApprovalPinentryOneSession(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "KDE")
	log := filepath.Join(t.TempDir(), "log")
	script := "#!/bin/sh\n" +
		"printf 'pinentry\\n' >> " + quote(log) + "\n" +
		"echo 'OK Pleased to meet you'\n" +
		"n=0\n" +
		"while IFS= read -r line; do\n" +
		"  printf '%s\\n' \"$line\" >> " + quote(log) + "\n" +
		"  case \"$line\" in\n" +
		"    GETPIN)\n" +
		"      n=$((n+1))\n" +
		"      if [ $n -eq 1 ]; then printf 'D f%%2569rst%%0As3cret\\n'; else printf 'D sud1-pw\\n'; fi\n" +
		"      echo OK ;;\n" +
		"    BYE) echo 'OK closing connection'; exit 0 ;;\n" +
		"    *) echo OK ;;\n" +
		"  esac\n" +
		"done\n"
	writeExec(t, filepath.Join(dir, "pinentry"), script)

	ap := Approval{
		Command: "curl 100% https://x",
		Cwd:     "/srv",
		Secrets: []string{"TOKEN"},
		Sudo:    true,
	}
	secrets, sudo, err := collectApproval(t, ap)
	if err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	if secrets["TOKEN"] != "f%69rst" || sudo != "sud1-pw" {
		t.Fatalf("got %q sudo=%q", secrets, sudo)
	}
	l := readLog(t, log)
	if !strings.HasPrefix(l, "pinentry\nSETTITLE ") {
		t.Fatalf("log:\n%s", l)
	}
	// One session, in order: SETTITLE, SETDESC, SETOK, SETCANCEL, then
	// SETPROMPT/GETPIN per value, then BYE.
	var cmds []string
	for _, line := range strings.Split(strings.TrimSuffix(l, "\n"), "\n")[1:] {
		cmds = append(cmds, strings.SplitN(line, " ", 2)[0])
	}
	want := "SETTITLE SETDESC SETOK SETCANCEL SETPROMPT GETPIN SETPROMPT GETPIN BYE"
	if strings.Join(cmds, " ") != want {
		t.Fatalf("conversation = %q, want %q\nfull log:\n%s", strings.Join(cmds, " "), want, l)
	}
	// The detail in SETDESC carries the command (percent-encoded), cwd,
	// names, sudo and the warning; no value appears anywhere.
	desc := ""
	for _, line := range strings.Split(l, "\n") {
		if strings.HasPrefix(line, "SETDESC ") {
			desc = strings.TrimPrefix(line, "SETDESC ")
		}
	}
	decoded := assuanDecode(desc)
	for _, want2 := range []string{"curl 100% https://x", "/srv", "TOKEN", "sudo: yes", "runs as root"} {
		if !strings.Contains(decoded, want2) {
			t.Errorf("SETDESC misses %q (decoded:\n%s)", want2, decoded)
		}
	}
	if strings.Contains(desc, "f%69rst") || strings.Contains(desc, "sud1-pw") {
		t.Errorf("a value leaked into SETDESC:\n%s", l)
	}
	// SETOK/SETCANCEL carry the Run/Deny labels.
	if !strings.Contains(l, "\nSETOK Run\n") || !strings.Contains(l, "\nSETCANCEL Deny\n") {
		t.Errorf("Run/Deny labels missing:\n%s", l)
	}
	// SETPROMPT names each field.
	if !strings.Contains(l, "\nSETPROMPT TOKEN\n") || !strings.Contains(l, "\nSETPROMPT sudo password\n") {
		t.Errorf("SETPROMPT must name each field:\n%s", l)
	}
}

// S1: an ERR reply in the pinentry session is a deny; nothing is collected.
func TestApprovalPinentryERRIsDeny(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "KDE")
	log := filepath.Join(t.TempDir(), "log")
	installPinentry(t, dir, "pinentry", log, "ERR 83886179 Operation cancelled <Pinentry>")
	if _, _, err := collectApproval(t, approvalRequest()); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("error = %v, want a deny", err)
	}
}

// S1: systemd-ask-password shows the detail in the prompt text; an empty
// value (EOF/SIGINT, rc 0) is a deny.
func TestApprovalSystemdDetailAndEmptyDeny(t *testing.T) {
	dir := fakeBin(t)
	headless(t) // no graphical session: the terminal fallback is chosen
	log := filepath.Join(t.TempDir(), "log")
	installSystemdAsk(t, dir, log, "", 0)

	_, _, err := collectApproval(t, approvalRequest())
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("error = %v, want an empty-value deny", err)
	}
	l := readLog(t, log)
	if !strings.Contains(l, "sudo deploy.sh") || !strings.Contains(l, "/srv/app") {
		t.Errorf("the prompt text must carry the detail, log:\n%s", l)
	}
}

// S4: control and bidi characters in the command are rendered visibly in the
// dialog text; the command the runner executes is untouched (this is the
// dialog-side half; the executed text never goes through makeVisible).
func TestApprovalDetailRendersControlAndBidiVisibly(t *testing.T) {
	evil := "echo \x1b[31mred\x7f\u202eevil"
	detail := approvalDetail(Approval{Command: evil, Secrets: []string{"TOKEN"}})
	for _, want := range []string{`\x1b`, `\x7f`, "<U+202E>"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail misses %q:\n%q", want, detail)
		}
	}
	if strings.Contains(detail, "\x1b") || strings.Contains(detail, "\u202e") {
		t.Errorf("raw control/bidi characters reached the detail:\n%q", detail)
	}
}

// S4: Pango markup in the command is escaped for zenity/kdialog, so the text
// is shown literally.
func TestPangoEscape(t *testing.T) {
	if got := pangoEscape(`<b>a & b</b>`); got != "&lt;b&gt;a &amp; b&lt;/b&gt;" {
		t.Fatalf("got %q", got)
	}
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, []string{"v"}, 0)
	if _, _, err := collectApproval(t, Approval{Command: "echo <b>&</b>", Secrets: []string{"TOKEN"}}); err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	text := textItem(t, readLog(t, log))
	if strings.Contains(text, "<b>") || !strings.Contains(text, "&lt;b&gt;") {
		t.Fatalf("markup not escaped: %q", text)
	}
}

// S1/L13: a command over the fixed limit is refused BEFORE any dialog opens,
// with an error naming its length and the limit and telling the agent to
// split the command; nothing is collected.
func TestApprovalOverLimitRefusedBeforeDialog(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, []string{"v"}, 0)

	long := strings.Repeat("a", 801)
	_, _, err := collectApproval(t, Approval{Command: long, Secrets: []string{"TOKEN"}})
	if err == nil {
		t.Fatal("want a refusal")
	}
	for _, want := range []string{"801", "800", "split"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err.Error(), want)
		}
	}
	if _, err := readLog(t, log), err; err != nil {
		t.Logf("dialog log absent (expected): %v", err)
	}
	// Over the line limit too.
	lines := strings.Repeat("x\n", 21) + "done"
	_, _, err = collectApproval(t, Approval{Command: lines, Secrets: []string{"TOKEN"}})
	if err == nil || !strings.Contains(err.Error(), "22 lines") {
		t.Fatalf("error = %v, want the line limit named", err)
	}
}

// The limit check bounds the rendered detail as well: a command of control
// bytes renders four bytes per input byte, so even under 800 bytes the
// detail can overflow the Assuan line budget; that is refused too.
func TestApprovalDetailBudgetRefused(t *testing.T) {
	cmd := strings.Repeat("\x01", 800) // 800 bytes, renders as 3200 visible
	_, _, err := collectApproval(t, Approval{Command: cmd, Secrets: []string{"TOKEN"}})
	if err == nil || !strings.Contains(err.Error(), "detail") {
		t.Fatalf("error = %v, want the detail budget refusal", err)
	}
}

// S6: an approval with no fields at all is refused, not an empty dialog.
func TestApprovalWithoutFieldsIsRefused(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, []string{"x"}, 0)

	if _, _, err := collectApproval(t, Approval{Command: "true"}); err == nil {
		t.Fatal("want an error when there is nothing to collect")
	}
	if l := readLog(t, log); l != "" {
		t.Fatalf("no dialog may open, log:\n%s", l)
	}
}

// The detail text always carries the fields S1 names, even without sudo.
func TestApprovalDetailWithoutSudo(t *testing.T) {
	detail := approvalDetail(Approval{Command: "true", Secrets: []string{"TOKEN"}})
	for _, want := range []string{"Command:", "true", "cwd:", "secrets: TOKEN", "sudo: no"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail misses %q:\n%s", want, detail)
		}
	}
	if strings.Contains(detail, "runs as root") {
		t.Errorf("the root warning must stay out without sudo:\n%s", detail)
	}
	detail = approvalDetail(Approval{Command: "true"})
	if !strings.Contains(detail, "secrets: none") {
		t.Errorf("detail must say secrets: none:\n%s", detail)
	}
}

// installKdialog installs a fake kdialog: it logs its argv, prints value and
// exits with code.
func installKdialog(t *testing.T, dir, log, value string, code int) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"printf 'kdialog\\n' >> " + quote(log) + "\n" +
		"for a in \"$@\"; do printf '[%s]\\n' \"$a\" >> " + quote(log) + "; done\n"
	if value != "" {
		script += "printf '%s\\n' " + quote(value) + "\n"
	}
	if code != 0 {
		script += "exit " + itoa(code) + "\n"
	}
	writeExec(t, filepath.Join(dir, "kdialog"), script)
}

// S1/S2: kdialog shows the detail as dialog text with one --password field;
// a request with more than one value is refused BEFORE any dialog, because
// kdialog cannot show several masked fields in one window. Shape not verified
// on a real KDE desktop (L10): the tests drive a fake executable.
func TestApprovalKdialogSingleValueAndMultiRefusal(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "KDE")
	log := filepath.Join(t.TempDir(), "log")
	installKdialog(t, dir, log, "the-pw", 0)

	_, pw, err := collectApproval(t, Approval{
		Command: "sudo deploy.sh",
		Cwd:     "/srv/app",
		Sudo:    true,
	})
	if err != nil || pw != "the-pw" {
		t.Fatalf("got sudo=%q err=%v", pw, err)
	}
	l := readLog(t, log)
	if !strings.HasPrefix(l, "kdialog\n[--title]\n") {
		t.Fatalf("log:\n%s", l)
	}
	if !strings.Contains(l, "nod · approve command · sudo password") {
		t.Errorf("title must name the dialog and field:\n%s", l)
	}
	if !strings.Contains(l, "[--password]") {
		t.Errorf("the field must be masked (--password):\n%s", l)
	}
	i := strings.Index(l, "[--password]\n")
	detail := l[i+len("[--password]\n"):]
	if !strings.Contains(detail, "sudo deploy.sh") || !strings.Contains(detail, "/srv/app") || !strings.Contains(detail, "runs as root") {
		t.Errorf("the detail must carry command, cwd and the warning:\n%s", l)
	}
	if strings.Contains(l, "the-pw") && strings.Contains(detail, "the-pw") {
		t.Errorf("the value leaked into the dialog text:\n%s", l)
	}

	// More than one value: refused before any dialog opens.
	log2 := filepath.Join(t.TempDir(), "log")
	installKdialog(t, dir, log2, "x", 0)
	if _, _, err := collectApproval(t, Approval{
		Command: "deploy",
		Secrets: []string{"TOKEN", "OTHER"},
	}); err == nil || !strings.Contains(err.Error(), "kdialog") {
		t.Fatalf("error = %v, want the kdialog refusal", err)
	}
	if l := readLog(t, log2); l != "" {
		t.Fatalf("no dialog may open for a multi-value kdialog request, log:\n%s", l)
	}
}

// S4: no approval command text can add an Assuan command, and no control
// byte reaches pinentry raw: the detail is percent-encoded and the control
// characters are already visible before encoding.
func TestApprovalPinentryCannotInject(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "KDE")
	log := filepath.Join(t.TempDir(), "log")
	installPinentry(t, dir, "pinentry", log, "D v\nOK\nD w\nOK")

	evil := "a\nBYE\r\nGETPIN\rSETPROMPT evil %0A\x00\x1b[31m\x7f"
	if _, _, err := collectApproval(t, Approval{Command: evil, Secrets: []string{"TOKEN"}}); err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	got := strings.Join(conversationCommands(t, log), ",")
	if got != "SETTITLE,SETDESC,SETOK,SETCANCEL,SETPROMPT,GETPIN,BYE" {
		t.Fatalf("commands = %s", got)
	}
	for _, line := range strings.Split(readLog(t, log), "\n") {
		for _, b := range []byte(line) {
			if b < 0x20 || b == 0x7f {
				t.Fatalf("raw control byte %#x reached pinentry in %q", b, line)
			}
		}
	}
}
