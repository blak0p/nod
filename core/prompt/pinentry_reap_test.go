package prompt

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The tests below are the verifier's T6 probes (review of 713a22f), ported
// with names: every session must end with the pinentry process reaped (no
// zombie, no lingering exec watchCtx goroutine) and with its exit status
// gating the outcome — a hang times out, a non-zero exit after a complete
// session is a failure, and a denied session leaves nothing behind. The fake
// scripts use /bin/sleep and /bin/cat because fakeBin sets PATH to the fake
// directory alone.

// zombieChildren counts the zombie (Z-state) direct children of the test
// process by walking /proc; a session that never calls cmd.Wait() leaves one.
func zombieChildren(t *testing.T) int {
	t.Helper()
	ents, err := os.ReadDir("/proc")
	if err != nil {
		t.Skipf("no /proc to check zombies: %v", err)
	}
	me := itoa(os.Getpid())
	z := 0
	for _, e := range ents {
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(b)
		i := strings.LastIndex(s, ")")
		if i < 0 {
			continue
		}
		f := strings.Fields(s[i+2:])
		if len(f) > 1 && f[1] == me && f[0] == "Z" {
			z++
		}
	}
	return z
}

// reapProbe runs one full-detail approval against the fake pinentry script
// with a bounded context and reports the elapsed time, the collected values
// and the error.
func reapProbe(t *testing.T, script string, timeout time.Duration) (time.Duration, map[string]string, string, error) {
	t.Helper()
	dir := fakeBin(t)
	graphical(t, "KDE")
	writeExec(t, filepath.Join(dir, "pinentry"), script)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	t0 := time.Now()
	secrets, sudo, err := collectApprovalChain(ctx, Approval{Command: "x", Secrets: []string{"A", "B"}, Sudo: true})
	return time.Since(t0), secrets, sudo, err
}

// The fake pinentry below answers the standard session; the variants only
// change how it ends (hang, death, non-zero exit).

const reapSuccessScript = "#!/bin/sh\n" +
	"echo 'OK hi'\n" +
	"n=0\n" +
	"while read l; do\n" +
	"  case \"$l\" in\n" +
	"    GETPIN) n=$((n+1)); echo \"D v$n\"; echo OK ;;\n" +
	"    BYE) echo OK; exit 0 ;;\n" +
	"    *) echo OK ;;\n" +
	"  esac\n" +
	"done\n"

// A pinentry that hangs and never replies: the context timeout fires, the
// error is the timeout, and the process is reaped (no zombie, no lingering
// exec watchCtx goroutine).
func TestApprovalPinentryHangTimesOutAndReaps(t *testing.T) {
	goroutines := runtime.NumGoroutine()
	elapsed, secrets, sudo, err := reapProbe(t, "#!/bin/sh\necho 'OK hi'\n/bin/sleep 60\n", time.Second)
	if err == nil || err.Error() != "prompt timed out" {
		t.Fatalf("elapsed=%v err=%v; want the timeout", elapsed, err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("elapsed=%v; the timeout did not fire promptly", elapsed)
	}
	if len(secrets) != 0 || sudo != "" {
		t.Fatalf("values returned on a hang: secrets=%q sudo=%q", secrets, sudo)
	}
	time.Sleep(300 * time.Millisecond) // let the kill and the reap settle
	if z := zombieChildren(t); z != 0 {
		t.Errorf("%d zombie pinentry left after a hang", z)
	}
	if g := runtime.NumGoroutine(); g > goroutines+2 {
		t.Errorf("goroutines grew from %d to %d: the exec watchCtx goroutine lingers", goroutines, g)
	}
}

// A pinentry that reads but never answers (stdin held open by cat): the same
// timeout, reap and no-value contract as the silent hang.
func TestApprovalPinentryHangReadingNeverAnswers(t *testing.T) {
	elapsed, _, _, err := reapProbe(t, "#!/bin/sh\necho 'OK hi'\n/bin/cat >/dev/null\n", time.Second)
	if err == nil || err.Error() != "prompt timed out" || elapsed > 3*time.Second {
		t.Fatalf("elapsed=%v err=%v; want the timeout", elapsed, err)
	}
}

// A grandchild holding the write end of the stdout pipe open after the fake
// exits: the reader must not block forever — the timeout still fires.
func TestApprovalPinentryGrandchildHoldingStdoutTimesOut(t *testing.T) {
	elapsed, _, _, err := reapProbe(t, "#!/bin/sh\necho 'OK hi'\n(/bin/sleep 60) &\nwait\n", time.Second)
	if err == nil || err.Error() != "prompt timed out" || elapsed > 3*time.Second {
		t.Fatalf("elapsed=%v err=%v; want the timeout", elapsed, err)
	}
}

// A pinentry that completes the session but stays alive after BYE: the values
// are never accepted, the deadline is the outcome.
func TestApprovalPinentryAliveAfterByeTimesOut(t *testing.T) {
	s := strings.Replace(reapSuccessScript, "echo OK; exit 0 ;;", "echo OK; /bin/sleep 60 ;;", 1)
	elapsed, secrets, sudo, err := reapProbe(t, s, time.Second)
	if err == nil || err.Error() != "prompt timed out" || len(secrets) != 0 || sudo != "" || elapsed > 3*time.Second {
		t.Fatalf("elapsed=%v secrets=%q sudo=%q err=%v; want the timeout and no values", elapsed, secrets, sudo, err)
	}
}

// A pinentry killed by a signal after a complete session: a failure, no values.
func TestApprovalPinentryKilledAfterCompleteSessionFails(t *testing.T) {
	s := strings.Replace(reapSuccessScript, "echo OK; exit 0 ;;", "echo OK; kill -9 $$ ;;", 1)
	_, secrets, sudo, err := reapProbe(t, s, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "window could not be opened") || len(secrets) != 0 || sudo != "" {
		t.Fatalf("secrets=%q sudo=%q err=%v; want a failure with no values", secrets, sudo, err)
	}
}

// Every session ending (success, deny-like death, hang, non-zero exit) closes
// all the pipe descriptors it opened.
func TestApprovalPinentryLeaksNoDescriptors(t *testing.T) {
	fdCount := func() int {
		e, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Skipf("no /proc/self/fd: %v", err)
		}
		return len(e)
	}
	scripts := []string{
		reapSuccessScript,
		"#!/bin/sh\necho 'OK hi'\nread l\necho OK\nread l\nexit 1\n",
		"#!/bin/sh\necho 'OK hi'\n/bin/sleep 60\n",
		strings.Replace(reapSuccessScript, "exit 0 ;;", "exit 3 ;;", 1),
	}
	before := fdCount()
	for _, s := range scripts {
		reapProbe(t, s, time.Second)
	}
	time.Sleep(200 * time.Millisecond)
	if after := fdCount(); after != before {
		t.Fatalf("descriptors grew from %d to %d across sessions", before, after)
	}
}

// pinentry dying mid-reply (non-zero exit after answering the first command):
// a failure with no values, and the process reaped.
func TestApprovalPinentryDiesMidReply(t *testing.T) {
	elapsed, secrets, sudo, err := reapProbe(t, "#!/bin/sh\necho 'OK hi'\nread l\necho OK\nread l\nexit 1\n", 5*time.Second)
	if err == nil || len(secrets) != 0 || sudo != "" || elapsed > 3*time.Second {
		t.Fatalf("elapsed=%v secrets=%q sudo=%q err=%v; want a failure with no values", elapsed, secrets, sudo, err)
	}
	if z := zombieChildren(t); z != 0 {
		t.Errorf("%d zombie pinentry left after a mid-reply death", z)
	}
}

// pinentry exiting after a partial D line (no closing OK): the field is
// incomplete, so the session fails closed with no values.
func TestApprovalPinentryDiesAfterPartialD(t *testing.T) {
	elapsed, secrets, sudo, err := reapProbe(t, "#!/bin/sh\necho 'OK hi'\nwhile read l; do case \"$l\" in GETPIN) echo 'D abc'; exit 0;; *) echo OK;; esac; done\n", 5*time.Second)
	if err == nil || len(secrets) != 0 || sudo != "" || elapsed > 3*time.Second {
		t.Fatalf("elapsed=%v secrets=%q sudo=%q err=%v; want a failure with no values", elapsed, secrets, sudo, err)
	}
}

// The exit status gates the outcome: a pinentry that answers the complete
// session (greeting, every OK, every D) but then exits non-zero is a failure
// — its values are never accepted (the baseline runPrompt failed closed on a
// non-zero exit; the interactive session must not regress that).
func TestApprovalPinentryNonZeroExitAfterCompleteSessionFails(t *testing.T) {
	elapsed, secrets, sudo, err := reapProbe(t,
		strings.Replace(reapSuccessScript, "exit 0 ;;", "exit 3 ;;", 1), 5*time.Second)
	if err == nil || len(secrets) != 0 || sudo != "" {
		t.Fatalf("elapsed=%v secrets=%q sudo=%q err=%v; want a failure with no values", elapsed, secrets, sudo, err)
	}
	if !strings.Contains(err.Error(), "window could not be opened") {
		t.Errorf("error = %v, want the process failure named", err)
	}
}

// A successful session reaps pinentry: no zombie and no lingering exec
// watchCtx goroutine once the process has exited.
func TestApprovalPinentrySuccessReaps(t *testing.T) {
	goroutines := runtime.NumGoroutine()
	elapsed, secrets, sudo, err := reapProbe(t, reapSuccessScript, 5*time.Second)
	if err != nil || len(secrets) != 2 || sudo == "" {
		t.Fatalf("elapsed=%v secrets=%q sudo=%q err=%v; want the three values", elapsed, secrets, sudo, err)
	}
	time.Sleep(300 * time.Millisecond)
	if z := zombieChildren(t); z != 0 {
		t.Errorf("%d zombie pinentry left after success", z)
	}
	if g := runtime.NumGoroutine(); g > goroutines+2 {
		t.Errorf("goroutines grew from %d to %d: the exec watchCtx goroutine lingers", goroutines, g)
	}
}

// A denied session reaps pinentry too: BYE is sent and processed, the
// process exits, and nothing is left behind.
func TestApprovalPinentryDenyReaps(t *testing.T) {
	goroutines := runtime.NumGoroutine()
	_, secrets, sudo, err := reapProbe(t, "#!/bin/sh\n"+
		"echo 'OK hi'\n"+
		"while read l; do\n"+
		"  case \"$l\" in\n"+
		"    GETPIN) echo 'ERR 83886179 cancelled' ;;\n"+
		"    BYE) echo OK; exit 0 ;;\n"+
		"    *) echo OK ;;\n"+
		"  esac\n"+
		"done\n", 5*time.Second)
	if err == nil || len(secrets) != 0 || sudo != "" {
		t.Fatalf("secrets=%q sudo=%q err=%v; want a deny with no values", secrets, sudo, err)
	}
	time.Sleep(300 * time.Millisecond)
	if z := zombieChildren(t); z != 0 {
		t.Errorf("%d zombie pinentry left after deny", z)
	}
	if g := runtime.NumGoroutine(); g > goroutines+2 {
		t.Errorf("goroutines grew from %d to %d: the exec watchCtx goroutine lingers", goroutines, g)
	}
}

// A2 kept while reaping: legal "#" comment and "S name=value" status lines
// interleaved everywhere are skipped, and the session still succeeds.
func TestApprovalPinentryCommentsAndStatusSkipped(t *testing.T) {
	_, secrets, sudo, err := reapProbe(t, "#!/bin/sh\n"+
		"echo '# c'\n"+
		"echo 'OK hi'\n"+
		"n=0\n"+
		"while read l; do\n"+
		"  echo '# x'; echo 'S foo=bar'\n"+
		"  case \"$l\" in\n"+
		"    GETPIN) n=$((n+1)); echo '# y'; echo \"D v$n\"; echo OK ;;\n"+
		"    BYE) echo OK; exit 0 ;;\n"+
		"    *) echo OK ;;\n"+
		"  esac\n"+
		"done\n", 5*time.Second)
	if err != nil || len(secrets) != 2 || sudo == "" {
		t.Fatalf("secrets=%q sudo=%q err=%v; want A2 to skip comments/status lines", secrets, sudo, err)
	}
}

// A2 kept while reaping: an unknown reply line (an INQUIRE answer the core
// never asked for) still fails closed, with no values.
func TestApprovalPinentryUnknownLineFailsClosed(t *testing.T) {
	_, secrets, sudo, err := reapProbe(t, "#!/bin/sh\n"+
		"echo 'OK hi'\n"+
		"while read l; do\n"+
		"  case \"$l\" in\n"+
		"    SETOK*) echo 'INQUIRE foo' ;;\n"+
		"    BYE) exit 0 ;;\n"+
		"    *) echo OK ;;\n"+
		"  esac\n"+
		"done\n", 5*time.Second)
	if err == nil || len(secrets) != 0 || sudo != "" {
		t.Fatalf("secrets=%q sudo=%q err=%v; want fail-closed on the unknown line", secrets, sudo, err)
	}
}
