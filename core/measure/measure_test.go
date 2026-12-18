package measure

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var t0 = time.Unix(1_800_000_000, 0)

func lines(t *testing.T, dir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "approvals.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func TestRecordFormatHasExactlyThreeKeys(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nod")
	if err := Record(dir, t0, "heavy", 4200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	l := lines(t, dir)
	if len(l) != 1 {
		t.Fatalf("lines = %v", l)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(l[0]), &m); err != nil {
		t.Fatal(err)
	}
	if len(m) != 3 || m["t"] != float64(t0.Unix()) || m["level"] != "heavy" || m["ms"] != float64(4200) {
		t.Fatalf("entry = %v", m)
	}
}

func TestRecordPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permissions")
	}
	dir := filepath.Join(t.TempDir(), "nod")
	if err := Record(dir, t0, "medium", time.Second); err != nil {
		t.Fatal(err)
	}
	di, _ := os.Stat(dir)
	fi, _ := os.Stat(filepath.Join(dir, "approvals.jsonl"))
	if di.Mode().Perm() != 0o700 || fi.Mode().Perm() != 0o600 {
		t.Fatalf("dir %v file %v", di.Mode().Perm(), fi.Mode().Perm())
	}
}

// A world-writable existing dir is tightened to 0700 before anything is
// written (it is the user's own cache directory).
func TestRecordTightensWritableDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permissions")
	}
	dir := filepath.Join(t.TempDir(), "nod")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := Record(dir, t0, "heavy", time.Second); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %v, want 0700", info.Mode().Perm())
	}
}

func TestRotationKeepsNewest1000(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nod")
	for i := 1; i <= 2001; i++ {
		if err := Record(dir, t0, "heavy", time.Duration(i)*time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	l := lines(t, dir)
	if len(l) != 1000 {
		t.Fatalf("lines = %d", len(l))
	}
	if !strings.Contains(l[0], `"ms":1002}`) || !strings.Contains(l[999], `"ms":2001}`) {
		t.Fatalf("first %s last %s", l[0], l[999])
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("leftover files: %v", entries)
	}
	if err := Record(dir, t0, "heavy", time.Second); err != nil {
		t.Fatal(err)
	}
	if got := len(lines(t, dir)); got != 1001 {
		t.Fatalf("after rotation lines = %d", got)
	}
}

func TestRotationDropsMalformedLines(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nod")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for i := 0; i < 2000; i++ {
		if i%2 == 0 {
			sb.WriteString("garbage\n")
		} else {
			fmt.Fprintf(&sb, "{\"t\":%d,\"level\":\"heavy\",\"ms\":%d}\n", t0.Unix(), i)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "approvals.jsonl"), []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Record(dir, t0, "heavy", time.Second); err != nil {
		t.Fatal(err)
	}
	l := lines(t, dir)
	if len(l) != 1000 {
		t.Fatalf("lines = %d", len(l))
	}
	for _, x := range l {
		if strings.Contains(x, "garbage") {
			t.Fatal("malformed line kept")
		}
	}
}

func TestSummaryWindowAndMedians(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nod")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	day := 24 * time.Hour
	w := func(s string) { // raw file content
		if err := os.WriteFile(filepath.Join(dir, "approvals.jsonl"), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e := func(age time.Duration, level string, ms int) string {
		return fmt.Sprintf("{\"t\":%d,\"level\":%q,\"ms\":%d}\n", t0.Add(-age).Unix(), level, ms)
	}
	w(e(day, "heavy", 3000) + e(2*day, "heavy", 1000) + e(3*day, "heavy", 9000) +
		"not json\n" + e(8*day, "heavy", 99999) +
		e(day, "medium", 1000) + e(day, "medium", 2000) + e(day, "medium", 3000) + e(day, "medium", 4000))
	got := Summary(dir, t0, 7*day)
	if got["heavy"].Count != 3 || got["heavy"].Median != 3*time.Second {
		t.Fatalf("heavy = %+v", got["heavy"])
	}
	if got["medium"].Count != 4 || got["medium"].Median != 2500*time.Millisecond {
		t.Fatalf("medium = %+v", got["medium"])
	}
}

func TestSummaryMissingFile(t *testing.T) {
	got := Summary(filepath.Join(t.TempDir(), "none"), t0, time.Hour)
	if got == nil || len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestDirIsUnderUserCacheDir(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", base)
	t.Setenv("HOME", base)
	t.Setenv("LocalAppData", base)
	got, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.UserCacheDir()
	if got != filepath.Join(want, "nod") {
		t.Fatalf("Dir = %q", got)
	}
}

func TestRecordTightensExistingDirAndRefusesSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	dir := filepath.Join(t.TempDir(), "nod")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Record(dir, time.Now(), "heavy", time.Second); err != nil {
		t.Fatalf("Record on an existing 0755 dir: %v", err)
	}
	info, _ := os.Stat(dir)
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("existing dir mode = %v, want 0700", info.Mode().Perm())
	}

	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "nod")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := Record(link, time.Now(), "heavy", time.Second); err == nil {
		t.Fatal("Record followed a symlinked directory")
	}
	if entries, _ := os.ReadDir(target); len(entries) != 0 {
		t.Fatalf("wrote through the symlink: %v", entries)
	}

	real := t.TempDir()
	os.Chmod(real, 0o700)
	other := filepath.Join(t.TempDir(), "elsewhere")
	os.WriteFile(other, nil, 0o600)
	if err := os.Symlink(other, filepath.Join(real, "approvals.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := Record(real, time.Now(), "heavy", time.Second); err == nil {
		t.Fatal("Record followed a symlinked approvals file")
	}
	if b, _ := os.ReadFile(other); len(b) != 0 {
		t.Fatalf("wrote through the file symlink: %q", b)
	}
}
