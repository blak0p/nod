package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func runNodStats(t *testing.T, bin string, env ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, "stats")
	cmd.Env = append(os.Environ(), env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	code := 0
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	return out.String(), errb.String(), code
}

func TestStatsCommand(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("cache dir is pointed with XDG_CACHE_HOME")
	}
	bin := buildNod(t)
	cache := t.TempDir()
	env := []string{"XDG_CACHE_HOME=" + cache, "HOME=" + cache, "NOD_NO_UPDATE_NOTIFIER=1"}
	file := filepath.Join(cache, "nod", "approvals.jsonl")

	t.Run("no file", func(t *testing.T) {
		out, errs, code := runNodStats(t, bin, env...)
		want := "heavy: no approvals in the last 7 days\n" +
			"medium: no approvals in the last 7 days\n" +
			"This data stays on this machine and is never sent anywhere: " + file + "\n"
		if out != want || errs != "" || code != 0 {
			t.Fatalf("code=%d stderr=%q stdout=%q", code, errs, out)
		}
	})

	t.Run("mixed entries", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		e := func(age time.Duration, lvl string, ms int) string {
			return fmt.Sprintf("{\"t\":%d,\"level\":%q,\"ms\":%d}\n", now.Add(-age).Unix(), lvl, ms)
		}
		h := time.Hour
		content := e(h, "heavy", 4000) + e(2*h, "heavy", 4400) + "{broken\n" +
			e(30*24*h, "heavy", 90000) + e(h, "medium", 1600) + e(10*24*h, "medium", 70000)
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		out, errs, code := runNodStats(t, bin, env...)
		want := "heavy: 2 approvals, median 4.2s\n" +
			"medium: 1 approval, median 1.6s\n" +
			"This data stays on this machine and is never sent anywhere: " + file + "\n"
		if out != want || errs != "" || code != 0 {
			t.Fatalf("code=%d stderr=%q stdout=%q", code, errs, out)
		}
	})

	t.Run("unreadable cache dir", func(t *testing.T) {
		out, errs, code := runNodStats(t, bin, "XDG_CACHE_HOME=relative", "HOME=", "NOD_NO_UPDATE_NOTIFIER=1")
		if code != 1 || out != "" || errs == "" {
			t.Fatalf("code=%d stderr=%q stdout=%q", code, errs, out)
		}
	})
}
