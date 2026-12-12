package prompt

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The gates below are the verifier's regression cases (T2 verification,
// B1/F1/A1/A2): every dialog failure mode must return NO values at all — a
// partial success is never handed to the runner, because the command would
// then run with half the secrets.

// installPinentryReplies installs a fake pinentry that answers each GETPIN
// with the next block in replies (one block per GETPIN; lines joined by \n).
// A block that does not end with its own OK gets a closing OK from the fake;
// every other command is answered OK. exitCode applies at BYE.
func installPinentryReplies(t *testing.T, dir, log string, replies []string, exitCode int) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"printf 'pinentry\\n' >> " + quote(log) + "\n" +
		"echo 'OK Pleased to meet you'\n" +
		"n=0\n" +
		"while IFS= read -r line; do\n" +
		"  printf '%s\\n' \"$line\" >> " + quote(log) + "\n" +
		"  case \"$line\" in\n" +
		"    GETPIN)\n" +
		"      n=$((n+1))\n"
	for i, block := range replies {
		cmd := ""
		if block != "" {
			cmd += "printf '%s\\n' " + quote(block) + " ; "
			if !strings.HasSuffix(block, "\nOK") {
				cmd += "echo OK ; " // a block without its own OK is closed by the fake
			}
		} else {
			cmd = "echo OK ; " // an empty block answers with no D line, closed by OK
		}
		script += "      if [ $n -eq " + itoa(i+1) + " ]; then " + cmd + "fi\n"
	}
	script += "      ;;\n" +
		"    BYE) echo 'OK closing connection'"
	if exitCode != 0 {
		script += "; exit " + itoa(exitCode)
	}
	script += " ;;\n" +
		"    *) echo OK ;;\n" +
		"  esac\n" +
		"done\n"
	writeExec(t, filepath.Join(dir, "pinentry"), script)
}

// installDenyingPinentry installs a fake pinentry that answers every SET*
// command with OK and the first denyAt-1 GETPINs with a value, but the
// denyAt-th GETPIN with an ERR (cancel) — and, like a real pinentry, keeps
// reading its stdin afterwards, so a core that queued the whole conversation
// up front would see further dialogs. It logs every command line it receives;
// BYE ends the session. The read loop exits when stdin closes, so a core that
// stops sending can never deadlock the fake.
func installDenyingPinentry(t *testing.T, dir, log string, denyAt int) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"printf 'pinentry\\n' >> " + quote(log) + "\n" +
		"echo 'OK Pleased to meet you'\n" +
		"n=0\n" +
		"while IFS= read -r line; do\n" +
		"  printf '%s\\n' \"$line\" >> " + quote(log) + "\n" +
		"  case \"$line\" in\n" +
		"    GETPIN)\n" +
		"      n=$((n+1))\n" +
		"      if [ $n -ge " + itoa(denyAt) + " ]; then\n" +
		"        echo 'ERR 83886179 Operation cancelled <Pinentry>'\n" +
		"      else\n" +
		"        printf 'D v%d\\n' $n\n" +
		"        echo OK\n" +
		"      fi\n" +
		"      ;;\n" +
		"    BYE) echo 'OK closing connection'; exit 0 ;;\n" +
		"    *) echo OK ;;\n" +
		"  esac\n" +
		"done\n"
	writeExec(t, filepath.Join(dir, "pinentry"), script)
}

// R3/R4: pinentry drives its session interactively. A Deny (ERR) on a GETPIN
// ends the session at once: the core sends BYE, no further GETPIN/SETPROMPT
// is ever sent (the user must not see — or type secrets into — more dialogs
// after denying), and no value is returned.
func TestApprovalPinentryStopsAtFirstDeny(t *testing.T) {
	ap := Approval{
		Command: "deploy.sh",
		Secrets: []string{"TOKEN", "API_KEY"},
		Sudo:    true,
	}
	cases := []struct {
		name   string
		denyAt int
		want   string // the exact conversation the core must send
	}{
		{
			name:   "deny-on-first-getpin",
			denyAt: 1,
			want:   "SETTITLE,SETDESC,SETOK,SETCANCEL,SETPROMPT,GETPIN,BYE",
		},
		{
			name:   "deny-on-second-getpin",
			denyAt: 2,
			want:   "SETTITLE,SETDESC,SETOK,SETCANCEL,SETPROMPT,GETPIN,SETPROMPT,GETPIN,BYE",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := fakeBin(t)
			graphical(t, "KDE")
			log := filepath.Join(t.TempDir(), "log")
			installDenyingPinentry(t, dir, log, tc.denyAt)

			secrets, sudo, err := collectApproval(t, ap)
			if err == nil || len(secrets) != 0 || sudo != "" {
				t.Fatalf("got secrets=%q sudo=%q err=%v; want no values and a deny", secrets, sudo, err)
			}
			if !strings.Contains(err.Error(), "denied") {
				t.Fatalf("error = %v, want a deny", err)
			}
			if got := strings.Join(conversationCommands(t, log), ","); got != tc.want {
				t.Fatalf("conversation = %q, want %q (no command may run after the ERR; BYE ends the session)\nfull log:\n%s", got, tc.want, readLog(t, log))
			}
		})
	}
}

// Zenity gate: every failure mode returns no values and an error.
func TestApprovalZenityGate(t *testing.T) {
	cases := []struct {
		name    string
		replies []string // joined by TAB by the fake; nil means no output
		code    int
	}{
		{"sigsegv-exit-139", nil, 139},
		{"exit-2", nil, 2},
		{"exit-1-with-values", []string{"a", "b", "c"}, 1},
		{"fewer-values", []string{"a", "b"}, 0},
		{"more-values", []string{"a", "b", "c", "d"}, 0},
		{"value-with-tab", []string{"a\tb", "c", "d", "e"}, 0}, // 4 values for 3 fields
		{"empty-middle-value", []string{"a", "", "c"}, 0},
		{"empty-sudo-value", []string{"a", "b", ""}, 0},
		{"no-output", nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := fakeBin(t)
			graphical(t, "Hyprland")
			log := filepath.Join(t.TempDir(), "log")
			installZenityForm(t, dir, log, tc.replies, tc.code)
			ap := Approval{
				Command: "deploy.sh",
				Secrets: []string{"TOKEN", "API_KEY"},
				Sudo:    true,
			}
			secrets, sudo, err := collectApproval(t, ap)
			if err == nil {
				t.Fatalf("want an error")
			}
			if len(secrets) != 0 || sudo != "" {
				t.Fatalf("partial values returned on failure: secrets=%q sudo=%q", secrets, sudo)
			}
		})
	}
}

// Pinentry gate: every failure mode returns no values (the first value is
// never returned on partial failure); legal Assuan comment/status lines are
// skipped (A2) while unknown lines still fail closed.
func TestApprovalPinentryGate(t *testing.T) {
	ap := Approval{Command: "deploy.sh", Secrets: []string{"TOKEN", "API_KEY"}}

	t.Run("err-on-second-getpin", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "KDE")
		log := filepath.Join(t.TempDir(), "log")
		installPinentryReplies(t, dir, log, []string{"D first\nOK", "ERR 83886179 Operation cancelled"}, 0)
		secrets, _, err := collectApproval(t, ap)
		if err == nil || len(secrets) != 0 {
			t.Fatalf("got %q, %v; want no values and an error", secrets, err)
		}
	})
	t.Run("empty-second-value", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "KDE")
		log := filepath.Join(t.TempDir(), "log")
		installPinentryReplies(t, dir, log, []string{"D first\nOK", ""}, 0)
		if _, _, err := collectApproval(t, ap); err == nil {
			t.Fatal("want an error for the empty second value")
		}
	})
	t.Run("stream-stops-mid-session", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "KDE")
		log := filepath.Join(t.TempDir(), "log")
		// The second GETPIN gets no D line and no OK of its own: only the
		// closing BYE line follows.
		installPinentryReplies(t, dir, log, []string{"D first\nOK"}, 0)
		if _, _, err := collectApproval(t, ap); err == nil {
			t.Fatal("want an error when the session stops answering")
		}
	})
	t.Run("exit-139-after-d-lines", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "KDE")
		log := filepath.Join(t.TempDir(), "log")
		script := "#!/bin/sh\n" +
			"printf 'pinentry\\n' >> " + quote(log) + "\n" +
			"echo 'OK Pleased to meet you'\n" +
			"while IFS= read -r line; do\n" +
			"  printf '%s\\n' \"$line\" >> " + quote(log) + "\n" +
			"  case \"$line\" in\n" +
			"    GETPIN) printf 'D first\\n'; exit 139 ;;\n" +
			"    *) echo OK ;;\n" +
			"  esac\n" +
			"done\n"
		writeExec(t, filepath.Join(dir, "pinentry"), script)
		secrets, _, err := collectApproval(t, ap)
		if err == nil || len(secrets) != 0 {
			t.Fatalf("got %q, %v; want no values and an error", secrets, err)
		}
	})
	t.Run("all-empty-values", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "KDE")
		log := filepath.Join(t.TempDir(), "log")
		installPinentryReplies(t, dir, log, []string{"", ""}, 0)
		if _, _, err := collectApproval(t, ap); err == nil {
			t.Fatal("want an error when every value is empty")
		}
	})
	t.Run("comment-and-status-lines-skipped", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "KDE")
		log := filepath.Join(t.TempDir(), "log")
		installPinentryReplies(t, dir, log, []string{
			"# comment line\nS status=working\nD f%69rst\nOK",
			"# another comment\nD second\nOK",
		}, 0)
		secrets, _, err := collectApproval(t, ap)
		if err != nil {
			t.Fatalf("A2: comment/status lines must be skipped, got error %v", err)
		}
		if secrets["TOKEN"] != "first" || secrets["API_KEY"] != "second" {
			t.Fatalf("got %q", secrets)
		}
	})
	t.Run("unknown-line-fails-closed", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "KDE")
		log := filepath.Join(t.TempDir(), "log")
		installPinentryReplies(t, dir, log, []string{"D first\nOK\nBOGUS line\nD second\nOK"}, 0)
		if _, _, err := collectApproval(t, ap); err == nil {
			t.Fatal("want fail-closed on an unknown Assuan line")
		}
	})
}

// Pinentry injection: no command or cwd text can add an Assuan command or a
// raw line break inside any protocol line.
func TestApprovalPinentryInjection(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "KDE")
	log := filepath.Join(t.TempDir(), "log")
	installPinentryReplies(t, dir, log, []string{"D v\nOK"}, 0)

	command := "a\r\nBYE\nSETDESC fake\r\n%0D%0A\x00\x1b[31m\u202eevil"
	cwd := "x\r\nBYE\r\n%0A"
	if _, _, err := collectApproval(t, Approval{
		Command: command,
		Cwd:     cwd,
		Secrets: []string{"TOKEN"},
	}); err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	l := readLog(t, log)
	var cmds []string
	for _, line := range strings.Split(strings.TrimSuffix(l, "\n"), "\n")[1:] {
		cmds = append(cmds, strings.SplitN(line, " ", 2)[0])
	}
	want := "SETTITLE SETDESC SETOK SETCANCEL SETPROMPT GETPIN BYE"
	if strings.Join(cmds, " ") != want {
		t.Fatalf("conversation = %q, want %q\nfull log:\n%s", strings.Join(cmds, " "), want, l)
	}
	for _, line := range strings.Split(l, "\n") {
		if strings.ContainsRune(line, '\r') {
			t.Fatalf("raw CR in protocol line %q", line)
		}
	}
	if !strings.Contains(l, "SETDESC ") {
		t.Fatalf("no SETDESC:\n%s", l)
	}
}

// Limit boundary: the fixed limits admit exactly the boundary and refuse one
// over, with no dialog opened (the fake dialog log stays absent) and an
// error naming the length, the limit and the split instruction.
func TestApprovalLimitBoundary(t *testing.T) {
	t.Run("exactly-800-bytes-accepted", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "Hyprland")
		log := filepath.Join(t.TempDir(), "log")
		installZenityForm(t, dir, log, []string{"v"}, 0)
		if _, _, err := collectApproval(t, Approval{
			Command: strings.Repeat("a", 800),
			Secrets: []string{"TOKEN"},
		}); err != nil {
			t.Fatalf("an 800-byte command must be accepted: %v", err)
		}
	})
	t.Run("exactly-20-lines-accepted", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "Hyprland")
		log := filepath.Join(t.TempDir(), "log")
		installZenityForm(t, dir, log, []string{"v"}, 0)
		cmd := strings.TrimSuffix(strings.Repeat("x\n", 20), "\n") // 20 lines, 39 bytes
		if _, _, err := collectApproval(t, Approval{Command: cmd, Secrets: []string{"TOKEN"}}); err != nil {
			t.Fatalf("a 20-line command must be accepted: %v", err)
		}
	})
	refusals := []struct {
		name    string
		command string
		want    []string // fragments the error must name
	}{
		{"801-bytes", strings.Repeat("a", 801), []string{"801", "800", "split"}},
		{"21-lines", strings.Repeat("x\n", 20) + "y", []string{"21", "20", "split"}},
		{"detail-over-budget", strings.Repeat("\x01", 300), []string{"detail", "900", "split"}},
		{"401-acute-accents", strings.Repeat("é", 401), []string{"802", "800", "split"}},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			dir := fakeBin(t)
			graphical(t, "Hyprland")
			log := filepath.Join(t.TempDir(), "log")
			installZenityForm(t, dir, log, []string{"v"}, 0)
			_, _, err := collectApproval(t, Approval{Command: tc.command, Secrets: []string{"TOKEN"}})
			if err == nil {
				t.Fatal("want a refusal")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to name %q", err.Error(), want)
				}
			}
			if l := readLog(t, log); l != "" {
				t.Fatalf("no dialog may open for a refused command, log:\n%s", l)
			}
		})
	}
	t.Run("refused-without-any-prompt-program", func(t *testing.T) {
		fakeBin(t)
		graphical(t, "Hyprland") // nothing installed on PATH
		_, _, err := collectApproval(t, Approval{
			Command: strings.Repeat("a", 801),
			Secrets: []string{"TOKEN"},
		})
		if err == nil {
			t.Fatal("want a refusal")
		}
		for _, want := range []string{"801", "800", "split"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want the limit error naming %q", err.Error(), want)
			}
		}
		if strings.Contains(err.Error(), "no prompt program available") {
			t.Errorf("the limit error must win over the missing program, got %q", err.Error())
		}
	})
}

// kdialog sudo-only: the password comes back; any non-zero exit denies; more
// than one value is refused before any dialog.
func TestApprovalKdialogSudoOnly(t *testing.T) {
	t.Run("returns-the-password", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "KDE")
		log := filepath.Join(t.TempDir(), "log")
		installKdialog(t, dir, log, "the-pw", 0)
		_, sudo, err := collectApproval(t, Approval{Command: "sudo deploy.sh", Sudo: true})
		if err != nil || sudo != "the-pw" {
			t.Fatalf("got sudo=%q err=%v", sudo, err)
		}
	})
	t.Run("exit-255-denies", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "KDE")
		log := filepath.Join(t.TempDir(), "log")
		installKdialog(t, dir, log, "the-pw", 255)
		_, sudo, err := collectApproval(t, Approval{Command: "sudo deploy.sh", Sudo: true})
		if err == nil || sudo != "" {
			t.Fatalf("got sudo=%q err=%v; want a deny", sudo, err)
		}
	})
	t.Run("multi-value-refused-before-dialog", func(t *testing.T) {
		dir := fakeBin(t)
		graphical(t, "KDE")
		log := filepath.Join(t.TempDir(), "log")
		installKdialog(t, dir, log, "x", 0)
		_, _, err := collectApproval(t, Approval{
			Command: "deploy",
			Secrets: []string{"TOKEN", "API_KEY"},
			Sudo:    true,
		})
		if err == nil || !strings.Contains(err.Error(), "kdialog") {
			t.Fatalf("error = %v, want the kdialog refusal", err)
		}
		if l := readLog(t, log); l != "" {
			t.Fatalf("no dialog may open, log:\n%s", l)
		}
	})
}

// B1: real zenity runs --text through g_strcompress, which eats everything
// after a C-style escape (a literal \000 truncated the rest of the dialog
// detail). Every backslash in the shown text must be doubled, so the text
// renders literally: \000, a\nb, a\\b and \x1b all survive.
func TestApprovalZenityTextIsBackslashSafe(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, []string{"v"}, 0)

	command := `echo AAA\000BBB-HIDDEN a\nb a\\b \x1b[31m`
	if _, _, err := collectApproval(t, Approval{Command: command, Secrets: []string{"TOKEN"}}); err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	text := textItem(t, readLog(t, log))
	// Every backslash run in the shown text is doubled: no odd-length run
	// may remain, or g_strcompress would eat the text from there on.
	for _, run := range regexp.MustCompile(`\\+`).FindAllString(text, -1) {
		if len(run)%2 != 0 {
			t.Errorf("odd-length backslash run %q — not every backslash is doubled:\n%s", run, text)
		}
	}
	for _, want := range []string{`AAA\\000BBB-HIDDEN`, `a\\nb`, `a\\\\b`, `\\x1b[31m`} {
		if !strings.Contains(text, want) {
			t.Errorf("text misses %q:\n%s", want, text)
		}
	}
	// The executed command is unchanged: the refusal/limit path and the
	// runner never see the doubled text (the dialog text is display-only).
}

// F1: U+2028/U+2029 (line/paragraph separators) and the invisible fillers
// must be rendered visibly: GTK would otherwise show them as real line
// breaks, faking dialog lines and dodging the 20-line limit.
func TestApprovalZenityLineSeparatorsVisible(t *testing.T) {
	command := "a\u2028b\u2029c\u3164\u115f\u1160\u2800\uffa0"
	detail := approvalDetail(Approval{Command: command, Secrets: []string{"TOKEN"}})
	for _, want := range []string{"<U+2028>", "<U+2029>", "<U+3164>", "<U+115F>", "<U+1160>", "<U+2800>", "<U+FFA0>"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail misses %q:\n%q", want, detail)
		}
	}
	for _, raw := range []rune{'\u2028', '\u2029', '\u3164', '\u115F', '\u1160', '\u2800', '\uFFA0'} {
		if strings.ContainsRune(detail, raw) {
			t.Errorf("raw %U reached the detail:\n%q", raw, detail)
		}
	}
	// And it reaches the zenity --text the same way.
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "log")
	installZenityForm(t, dir, log, []string{"v"}, 0)
	if _, _, err := collectApproval(t, Approval{Command: command, Secrets: []string{"TOKEN"}}); err != nil {
		t.Fatalf("CollectApproval error: %v", err)
	}
	text := textItem(t, readLog(t, log))
	// The markers reach --text Pango-escaped (& < > escaped), never raw.
	if !strings.Contains(text, "&lt;U+2028&gt;") || strings.ContainsRune(text, '\u2028') {
		t.Errorf("--text must show <U+2028> visibly:\n%s", text)
	}
}

// A1: a newline inside the cwd (and defensively inside a secret name) must
// not create a new dialog line: it is rendered visibly in the field.
func TestApprovalDetailNewlineInCwdAndNamesVisible(t *testing.T) {
	detail := approvalDetail(Approval{
		Command: "true",
		Cwd:     "/a\n/b",
		Secrets: []string{"TO\nKEN"},
	})
	// The cwd and name fields stay on their own lines: the only newlines in
	// the detail are the structural ones around Command/cwd/secrets/sudo.
	cwdLine := ""
	for _, line := range strings.Split(detail, "\n") {
		if strings.HasPrefix(line, "cwd: ") {
			cwdLine = line
		}
	}
	if cwdLine != "cwd: /a\\n/b" {
		t.Errorf("cwd line = %q, want the newline rendered visibly", cwdLine)
	}
	if !strings.Contains(detail, "secrets: TO\\nKEN") {
		t.Errorf("the secret name must render its newline visibly:\n%s", detail)
	}
}
