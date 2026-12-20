package update

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const asset = "nod-linux-amd64"

type fake struct {
	srv      *httptest.Server
	requests int32
	releases string
	bin      []byte
	sums     string // checksums.txt body; "" => computed from bin
	paths    []string
}

func newFake(t *testing.T, newBin string) *fake {
	f := &fake{bin: []byte(newBin)}
	f.releases = `[{"tag_name":"app-v9.9.9"},{"tag_name":"core-v2.0.0","draft":true},{"tag_name":"core-v1.9.0","prerelease":true},{"tag_name":"core-v1.5.0"},{"tag_name":"core-v1.4.0"}]`
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&f.requests, 1)
		f.paths = append(f.paths, r.URL.Path)
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/blak0p/nod/releases"):
			fmt.Fprint(w, f.releases)
		case strings.HasSuffix(r.URL.Path, "/checksums.txt"):
			if f.sums != "" {
				fmt.Fprint(w, f.sums)
				return
			}
			h := sha256.Sum256(f.bin)
			fmt.Fprintf(w, "%s  %s\n", hex.EncodeToString(h[:]), asset)
		case strings.HasSuffix(r.URL.Path, "/"+asset):
			w.Write(f.bin)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func setup(t *testing.T, f *fake, current string) (Config, string, *bytes.Buffer, *bytes.Buffer) {
	exe := filepath.Join(t.TempDir(), "nod")
	if err := os.WriteFile(exe, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	return Config{Exe: exe, GOOS: "linux", GOARCH: "amd64", Current: current,
		APIURL: f.srv.URL, BaseURL: f.srv.URL, Stdout: &out, Stderr: &errb}, exe, &out, &errb
}

func read(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCheckReportsNewerWithoutWriting(t *testing.T) {
	f := newFake(t, "NEW")
	cfg, exe, out, _ := setup(t, f, "1.4.0")
	if code := Run([]string{"--check"}, cfg); code != 0 {
		t.Fatalf("code %d", code)
	}
	if !strings.Contains(out.String(), "1.5.0") || !strings.Contains(out.String(), "available") {
		t.Fatalf("out %q", out.String())
	}
	if read(t, exe) != "OLD" {
		t.Fatal("binary written")
	}
}

func TestCheckUpToDate(t *testing.T) {
	f := newFake(t, "NEW")
	cfg, _, out, _ := setup(t, f, "1.5.0")
	if code := Run([]string{"--check"}, cfg); code != 0 || !strings.Contains(out.String(), "up to date") {
		t.Fatalf("code/out %q", out.String())
	}
}

func TestAlreadyLatestNoDownload(t *testing.T) {
	f := newFake(t, "NEW")
	cfg, exe, out, _ := setup(t, f, "1.5.0")
	// Already current: no download, but the re-pin still runs and, when
	// nothing needs changing, says so through setup's per-agent report.
	calls := 0
	cfg.SetupUpgrade = func(_ io.Reader, stdout, _ io.Writer) error {
		calls++
		fmt.Fprint(stdout, "codex: already configured\n")
		return nil
	}
	if code := Run(nil, cfg); code != 0 {
		t.Fatalf("code %d", code)
	}
	if calls != 1 {
		t.Fatalf("SetupUpgrade calls %d, want 1", calls)
	}
	if !strings.Contains(out.String(), "up to date") || !strings.Contains(out.String(), "codex: already configured") || read(t, exe) != "OLD" {
		t.Fatalf("out %q", out.String())
	}
	if n := atomic.LoadInt32(&f.requests); n != 1 {
		t.Fatalf("requests %d, want only the release list", n)
	}
}

func TestAlreadyLatestSetupFailure(t *testing.T) {
	f := newFake(t, "NEW")
	cfg, exe, out, errb := setup(t, f, "1.5.0")
	cfg.SetupUpgrade = func(io.Reader, io.Writer, io.Writer) error { return errors.New("boom") }
	if code := Run(nil, cfg); code != 1 {
		t.Fatalf("code %d, want 1", code)
	}
	if !strings.Contains(out.String(), "up to date") || read(t, exe) != "OLD" {
		t.Fatalf("out %q exe %q", out.String(), read(t, exe))
	}
	if want := "nod update: running setup --upgrade: boom\nnod update: the core is already 1.5.0 but re-pinning the agents failed; run `nod setup --upgrade` to retry\n"; errb.String() != want {
		t.Fatalf("stderr %q, want %q", errb.String(), want)
	}
	if n := atomic.LoadInt32(&f.requests); n != 1 {
		t.Fatalf("requests %d, want only the release list", n)
	}
}

func TestAlreadyLatestSetupExitCodePropagates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh script")
	}
	f := newFake(t, "NEW")
	cfg, _, _, errb := setup(t, f, "1.5.0")
	cfg.SetupUpgrade = func(io.Reader, io.Writer, io.Writer) error {
		return exec.Command("sh", "-c", "exit 7").Run()
	}
	if code := Run(nil, cfg); code != 7 {
		t.Fatalf("code %d, want setup's 7", code)
	}
	if want := "nod update: the core is already 1.5.0 but re-pinning the agents failed; run `nod setup --upgrade` to retry\n"; errb.String() != want {
		t.Fatalf("stderr %q, want %q", errb.String(), want)
	}
}

func TestCheckDoesNotRepinsAdapters(t *testing.T) {
	for _, current := range []string{"1.4.0", "1.5.0"} {
		f := newFake(t, "NEW")
		cfg, exe, _, _ := setup(t, f, current)
		called := false
		cfg.SetupUpgrade = func(io.Reader, io.Writer, io.Writer) error { called = true; return nil }
		if code := Run([]string{"--check"}, cfg); code != 0 || called || read(t, exe) != "OLD" {
			t.Fatalf("current %s: code %d called %v exe %q", current, code, called, read(t, exe))
		}
	}
}

func TestExplicitVersionEqualToCurrentRepins(t *testing.T) {
	f := newFake(t, "NEW")
	cfg, exe, _, _ := setup(t, f, "1.5.0")
	calls := 0
	cfg.SetupUpgrade = func(io.Reader, io.Writer, io.Writer) error { calls++; return nil }
	if code := Run([]string{"--version", "1.5.0"}, cfg); code != 0 || calls != 1 || read(t, exe) != "OLD" {
		t.Fatalf("code %d calls %d exe %q", code, calls, read(t, exe))
	}
	calls = 0
	if code := Run([]string{"--check", "--version", "1.5.0"}, cfg); code != 0 || calls != 0 {
		t.Fatalf("check: code %d calls %d", code, calls)
	}
}

func TestAlreadyLatestRepinsAdapters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh script")
	}
	logf := filepath.Join(t.TempDir(), "argv")
	f := newFake(t, "NEW")
	cfg, exe, out, _ := setup(t, f, "1.5.0") // current == latest in the fake
	// The running binary is a script that records its argv and reports a
	// per-agent re-pin, as `nod setup --upgrade` would.
	script := "#!/bin/sh\necho \"$@\" > " + logf + "\necho \"codex: already configured\"\nexit 0\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := Run(nil, cfg); code != 0 {
		t.Fatalf("code %d", code)
	}
	if !strings.Contains(out.String(), "up to date") || !strings.Contains(out.String(), "codex: already configured") {
		t.Fatalf("out %q", out.String())
	}
	if strings.TrimSpace(read(t, logf)) != "setup --upgrade" {
		t.Fatalf("argv %q, want setup --upgrade", read(t, logf))
	}
	if read(t, exe) != script {
		t.Fatal("binary was replaced on an already-latest run")
	}
	if n := atomic.LoadInt32(&f.requests); n != 1 {
		t.Fatalf("requests %d, want only the release list", n)
	}
}

func TestChecksumMismatchAndMissing(t *testing.T) {
	for name, sums := range map[string]string{
		"mismatch": strings.Repeat("0", 64) + "  " + asset + "\n",
		"missing":  strings.Repeat("0", 64) + "  other\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, "NEW")
			f.sums = sums
			cfg, exe, _, errb := setup(t, f, "1.4.0")
			if code := Run(nil, cfg); code == 0 {
				t.Fatal("want non-zero")
			}
			if read(t, exe) != "OLD" || errb.Len() == 0 {
				t.Fatalf("binary touched or no error: %q", errb.String())
			}
			ents, _ := os.ReadDir(filepath.Dir(exe))
			if len(ents) != 1 {
				t.Fatalf("temp files left: %v", ents)
			}
		})
	}
}

func TestUpdateReplacesAndRunsSetupUpgrade(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh script")
	}
	logf := filepath.Join(t.TempDir(), "argv")
	f := newFake(t, "#!/bin/sh\necho \"$@\" > "+logf+"\nexit 7\n")
	cfg, exe, _, errb := setup(t, f, "1.4.0")
	code := Run(nil, cfg)
	if code != 7 {
		t.Fatalf("code %d, want setup's 7", code)
	}
	// The core is already replaced: the user must be told how to finish.
	if want := "nod update: the core is now 1.5.0 but re-pinning the agents failed; run `nod setup --upgrade` to retry\n"; !strings.HasSuffix(errb.String(), want) {
		t.Fatalf("stderr %q, want suffix %q", errb.String(), want)
	}
	if read(t, exe) != string(f.bin) {
		t.Fatal("binary not replaced")
	}
	if st, _ := os.Stat(exe); st.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", st.Mode())
	}
	if strings.TrimSpace(read(t, logf)) != "setup --upgrade" {
		t.Fatalf("argv %q", read(t, logf))
	}
}

func TestVersionFlag(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh script")
	}
	f := newFake(t, "#!/bin/sh\nexit 0\n")
	cfg, exe, _, _ := setup(t, f, "1.4.0")
	if code := Run([]string{"--version", "1.3.0"}, cfg); code != 0 {
		t.Fatalf("code %d", code)
	}
	if !strings.Contains(strings.Join(f.paths, " "), "/download/core-v1.3.0/"+asset) {
		t.Fatalf("paths %v", f.paths)
	}
	if read(t, exe) != string(f.bin) {
		t.Fatal("not replaced")
	}
	for _, bad := range []string{"abc", "1.2", "1.2.3-rc1", "../x"} {
		cfg, exe, _, errb := setup(t, f, "1.4.0")
		if code := Run([]string{"--version", bad}, cfg); code != 2 || errb.Len() == 0 || read(t, exe) != "OLD" {
			t.Fatalf("%q: code %d", bad, code)
		}
	}
}

func noticeCfg(f *fake, dir string, now time.Time) (NoticeConfig, *bytes.Buffer) {
	var errb bytes.Buffer
	return NoticeConfig{Current: "1.4.0", APIURL: f.srv.URL, CacheDir: dir, Now: func() time.Time { return now }, Stderr: &errb}, &errb
}

func TestNoticeCachedFor24h(t *testing.T) {
	f := newFake(t, "NEW")
	dir := t.TempDir()
	now := time.Now()
	cfg, errb := noticeCfg(f, dir, now)
	Notice(cfg)
	if !strings.Contains(errb.String(), "1.5.0") || !strings.Contains(errb.String(), "nod update") {
		t.Fatalf("stderr %q", errb.String())
	}
	cfg2, errb2 := noticeCfg(f, dir, now.Add(23*time.Hour))
	Notice(cfg2)
	if n := atomic.LoadInt32(&f.requests); n != 1 {
		t.Fatalf("requests %d", n)
	}
	if !strings.Contains(errb2.String(), "1.5.0") {
		t.Fatalf("cached notice missing: %q", errb2.String())
	}
	cfg3, _ := noticeCfg(f, dir, now.Add(25*time.Hour))
	Notice(cfg3)
	if n := atomic.LoadInt32(&f.requests); n != 2 {
		t.Fatalf("requests %d after 25h", n)
	}
}

func TestNoticeSilentCases(t *testing.T) {
	f := newFake(t, "NEW")
	cfg, errb := noticeCfg(f, t.TempDir(), time.Now())
	cfg.Disabled = true
	Notice(cfg)
	if errb.Len() != 0 || atomic.LoadInt32(&f.requests) != 0 {
		t.Fatal("disabled notifier acted")
	}
	cfg, errb = noticeCfg(f, t.TempDir(), time.Now())
	cfg.Current = "1.5.0"
	Notice(cfg)
	if errb.Len() != 0 {
		t.Fatalf("up to date printed %q", errb.String())
	}
	f.srv.Close()
	cfg, errb = noticeCfg(f, t.TempDir(), time.Now())
	Notice(cfg)
	if errb.Len() != 0 {
		t.Fatalf("network error printed %q", errb.String())
	}
}

// Without a cache directory there is no throttle: no request is made at all.
func TestNoticeWithoutCacheDirMakesNoRequest(t *testing.T) {
	f := newFake(t, "NEW")
	cfg, errb := noticeCfg(f, "", time.Now())
	Notice(cfg)
	if errb.Len() != 0 || atomic.LoadInt32(&f.requests) != 0 {
		t.Fatalf("stderr %q requests %d", errb.String(), atomic.LoadInt32(&f.requests))
	}
}
