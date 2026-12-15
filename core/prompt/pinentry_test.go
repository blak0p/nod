package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// conversationCommands returns the command word of every line pinentry got.
func conversationCommands(t *testing.T, log string) []string {
	t.Helper()
	var cmds []string
	for _, line := range strings.Split(strings.TrimSuffix(readLog(t, log), "\n"), "\n")[1:] {
		cmds = append(cmds, strings.SplitN(line, " ", 2)[0])
	}
	return cmds
}

// S8: no prompt text can add an Assuan command, and every control byte is
// percent-encoded (none reaches pinentry raw).
func TestPinentryTextCannotInjectCommands(t *testing.T) {
	dir := fakeBin(t)
	t.Setenv(EnvProgram, filepath.Join(dir, "pinentry"))
	log := filepath.Join(t.TempDir(), "log")
	installPinentry(t, dir, "pinentry", log, "D v\nOK")

	evil := "a\nBYE\r\nGETPIN\rSETPROMPT evil %0A\x00\x1b[31m\x7f"
	if _, err := collect(t, evil, evil); err != nil {
		t.Fatalf("Collect error: %v", err)
	}
	got := strings.Join(conversationCommands(t, log), ",")
	if got != "SETTITLE,SETDESC,SETPROMPT,GETPIN,BYE" {
		t.Fatalf("commands = %s", got)
	}
	for _, line := range strings.Split(readLog(t, log), "\n") {
		for _, b := range []byte(line) {
			if b < 0x20 || b == 0x7f {
				t.Fatalf("raw control byte %#x reached pinentry in %q", b, line)
			}
		}
	}
	if !strings.Contains(readLog(t, log), "SETTITLE a%0ABYE%0D%0AGETPIN%0DSETPROMPT evil %250A%00%1B[31m%7F\n") {
		t.Fatalf("title not encoded as expected:\n%s", readLog(t, log))
	}
}

// S8: every line stays under the Assuan limit on a UTF-8 boundary for any
// length; short texts are sent whole.
func TestPinentryLinesStayBoundedForAnyLength(t *testing.T) {
	for n := 0; n <= 1200; n += 37 {
		text := strings.Repeat("aé%\n😀\r", n)
		for _, cmd := range []string{"SETTITLE", "SETDESC"} {
			line := assuanLine(cmd, text)
			if len(line) > 1000 || !utf8.ValidString(line) || strings.Count(line, "\n") != 1 {
				t.Fatalf("%s n=%d: bad line (%d bytes)", cmd, n, len(line))
			}
			if whole := cmd + " " + assuanEncode(text) + "\n"; len(whole) <= 991 && line != whole {
				t.Fatalf("%s n=%d: short text was altered", cmd, n)
			}
		}
	}
}

// S8: multiple D lines concatenate; ERR wins even after D.
func TestPinentryReplies(t *testing.T) {
	cases := []struct{ reply, want, err string }{
		{"D ab\nD cd\nOK", "abcd", ""},
		{"D secret\nERR 83886179 Operation cancelled", "", "approval was denied (pinentry: returned an error)"},
		{"D %0Alater\nOK", "", "approval was denied: prompt returned an empty value"},
	}
	for _, c := range cases {
		dir := fakeBin(t)
		t.Setenv(EnvProgram, filepath.Join(dir, "pinentry"))
		installPinentry(t, dir, "pinentry", filepath.Join(t.TempDir(), "log"), c.reply)
		got, err := collect(t, "T", "P")
		if got != c.want || (c.err == "") != (err == nil) || (err != nil && err.Error() != c.err) {
			t.Fatalf("reply %q: got %q, %v; want %q, %q", c.reply, got, err, c.want, c.err)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Fatalf("error leaks the value: %v", err)
		}
	}
}

// S8: a failing exit after sending the value never leaks it.
func TestPinentryFailExitDoesNotLeakValue(t *testing.T) {
	dir := fakeBin(t)
	t.Setenv(EnvProgram, filepath.Join(dir, "pinentry"))
	if err := os.WriteFile(filepath.Join(dir, "pinentry"), []byte("#!/bin/sh\necho 'D topsecret'\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := collect(t, "T", "P")
	if got != "" || err == nil || strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("got %q, %v", got, err)
	}
}

// S7: NOD_ASKPASS_PROGRAM wins over the chain, and a missing one never falls
// back.
func TestEnvProgramWinsAndNeverFallsBack(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "KDE")
	log := filepath.Join(t.TempDir(), "log")
	installPinentry(t, dir, "pinentry", log, "D wrong\nOK")
	installArgvProgram(t, dir, "custom", log, "fromcustom", 0)

	t.Setenv(EnvProgram, filepath.Join(dir, "custom"))
	if got, err := collect(t, "T", "P"); err != nil || got != "fromcustom" {
		t.Fatalf("Collect = %q, %v; want fromcustom", got, err)
	}
	t.Setenv(EnvProgram, filepath.Join(dir, "missing"))
	if _, err := collect(t, "T", "P"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("error = %v, want not found", err)
	}
	if strings.Contains(readLog(t, log), "pinentry") {
		t.Fatal("pinentry must never run when NOD_ASKPASS_PROGRAM is set")
	}
}
