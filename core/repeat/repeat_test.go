package repeat

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"nod/core/identity"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newStore(t *testing.T) (*Store, *clock, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	s, err := Open(dir, c.now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return s, c, dir
}

func ident(cmd, cwd string, names ...string) identity.Identity {
	return identity.Of(cmd, cwd, names, false)
}

func TestRepeatedVsNew(t *testing.T) {
	s, _, _ := newStore(t)
	cwd := t.TempDir()
	id := ident("make build", cwd, "TOKEN")
	if r := s.Lookup(id); r.Repeated || len(r.NewFields) != 3 {
		t.Fatalf("first lookup: %+v", r)
	}
	if err := s.Record(id); err != nil {
		t.Fatal(err)
	}
	if r := s.Lookup(id); !r.Repeated || len(r.NewFields) != 0 {
		t.Fatalf("after record: %+v", r)
	}
}

func TestEachFieldChangeMarksOnlyThatField(t *testing.T) {
	s, _, _ := newStore(t)
	cwd, other := t.TempDir(), t.TempDir()
	if err := s.Record(ident("make build", cwd, "TOKEN")); err != nil {
		t.Fatal(err)
	}
	cases := map[string]identity.Identity{
		"secrets":  ident("make build", cwd, "OTHER"),
		"programs": ident("go build", cwd, "TOKEN"),
		"folder":   ident("make build", other, "TOKEN"),
	}
	for field, id := range cases {
		r := s.Lookup(id)
		if r.Repeated || !reflect.DeepEqual(r.NewFields, []string{field}) {
			t.Errorf("%s: %+v", field, r)
		}
	}
}

func TestExpiry(t *testing.T) {
	s, c, dir := newStore(t)
	a, b := ident("make", t.TempDir()), ident("go build", t.TempDir())
	_ = s.Record(a)
	c.t = c.t.Add(time.Hour)
	if !s.Lookup(a).Repeated {
		t.Fatal("at exactly ttl must still be repeated")
	}
	c.t = c.t.Add(time.Second)
	if r := s.Lookup(a); r.Repeated || len(r.NewFields) != 3 {
		t.Fatalf("expired: %+v", r)
	}
	if err := s.Record(b); err != nil {
		t.Fatal(err)
	}
	s2, _ := Open(dir, c.now, time.Hour)
	if s2.Lookup(a).Repeated || !s2.Lookup(b).Repeated {
		t.Fatal("expired entry not dropped or fresh one lost")
	}
	if n := len(s2.state.Entries); n != 1 {
		t.Fatalf("entries on disk: %d", n)
	}
}

func TestRecordRefreshesLastUse(t *testing.T) {
	s, c, _ := newStore(t)
	a := ident("make", t.TempDir())
	_ = s.Record(a)
	c.t = c.t.Add(50 * time.Minute)
	_ = s.Record(a)
	c.t = c.t.Add(50 * time.Minute)
	if !s.Lookup(a).Repeated {
		t.Fatal("refresh did not extend life")
	}
}

func TestUndeterminableNeverRepeatedNorRecorded(t *testing.T) {
	s, _, dir := newStore(t)
	id := ident("$CMD run", t.TempDir())
	if id.Determinable {
		t.Fatal("test identity must be undeterminable")
	}
	if err := s.Record(id); err != nil {
		t.Fatal(err)
	}
	if r := s.Lookup(id); r.Repeated {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); err == nil {
		t.Fatal("undeterminable identity caused a write")
	}
}

func TestPermissionsUserOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes only")
	}
	s, _, dir := newStore(t)
	if err := s.Record(ident("make", t.TempDir())); err != nil {
		t.Fatal(err)
	}
	di, _ := os.Stat(dir)
	fi, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 || fi.Mode().Perm() != 0o600 {
		t.Fatalf("dir %v file %v", di.Mode().Perm(), fi.Mode().Perm())
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("leftover files: %v", ents)
	}
}

func TestOpenTightensAndRefusesSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX only")
	}
	base := t.TempDir()
	wide := filepath.Join(base, "wide")
	_ = os.Mkdir(wide, 0o755)
	if _, err := Open(wide, time.Now, time.Hour); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(wide); fi.Mode().Perm() != 0o700 {
		t.Fatalf("not tightened: %v", fi.Mode().Perm())
	}
	link := filepath.Join(base, "link")
	_ = os.Symlink(wide, link)
	if _, err := Open(link, time.Now, time.Hour); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestFileHoldsNoPlainText(t *testing.T) {
	s, _, dir := newStore(t)
	cwd := filepath.Join(t.TempDir(), "my-private-project")
	_ = os.Mkdir(cwd, 0o755)
	if err := s.Record(ident("deployctl push && kubectl apply", cwd, "GITHUB_TOKEN")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"my-private-project", cwd, "deployctl", "kubectl", "GITHUB_TOKEN", "folder", "programs"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("file contains %q", bad)
		}
	}
}

func TestKeyedPerState(t *testing.T) {
	a, _, da := newStore(t)
	b, _, db := newStore(t)
	cwd := t.TempDir()
	_ = a.Record(ident("make", cwd))
	_ = b.Record(ident("make", cwd))
	ra, _ := os.ReadFile(filepath.Join(da, FileName))
	rb, _ := os.ReadFile(filepath.Join(db, FileName))
	if string(ra) == string(rb) {
		t.Fatal("same bytes: hashes are not keyed per state")
	}
}

func TestCorruptFileIsEmptyAndReplaced(t *testing.T) {
	s, c, dir := newStore(t)
	id := ident("make", t.TempDir())
	_ = s.Record(id)
	path := filepath.Join(dir, FileName)
	for _, junk := range []string{"{not json", "", `{"version":1,"entries":[{"h":"zz"}`} {
		_ = os.WriteFile(path, []byte(junk), 0o600)
		s2, err := Open(dir, c.now, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if r := s2.Lookup(id); r.Repeated || len(r.NewFields) != 3 {
			t.Fatalf("%q: %+v", junk, r)
		}
		if err := s2.Record(id); err != nil {
			t.Fatal(err)
		}
		s3, _ := Open(dir, c.now, time.Hour)
		if !s3.Lookup(id).Repeated {
			t.Fatalf("%q: not replaced", junk)
		}
	}
}

func TestTTLFromConfig(t *testing.T) {
	cases := map[string]time.Duration{
		`{"repeat_ttl": "30m"}`: 30 * time.Minute,
		`{"repeat_ttl": "8h"}`:  8 * time.Hour,
		`{"repeat_ttl": "abc"}`: DefaultTTL,
		`{"repeat_ttl": "-5m"}`: DefaultTTL,
		`{"repeat_ttl": "0"}`:   DefaultTTL,
		`{"repeat_ttl": "10"}`:  DefaultTTL,
		`{"repeat_ttl": 30}`:    DefaultTTL,
		`{"repeat_ttl": ""}`:    DefaultTTL,
		`{}`:                    DefaultTTL,
		`{not json`:             DefaultTTL,
		``:                      DefaultTTL,
	}
	for body, want := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := TTLFromConfig(dir); got != want {
			t.Errorf("%q: %v want %v", body, got, want)
		}
	}
	if got := TTLFromConfig(t.TempDir()); got != DefaultTTL {
		t.Errorf("missing file: %v", got)
	}
	// A directory where the file should be is unreadable.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "config.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := TTLFromConfig(dir); got != DefaultTTL {
		t.Errorf("unreadable: %v", got)
	}
	if DefaultTTL != 4*time.Hour {
		t.Fatal("default must be 4h")
	}
}

func TestTTLIgnoresEnvironment(t *testing.T) {
	t.Setenv("NOD_REPEAT_TTL", "1m")
	if got := TTLFromConfig(t.TempDir()); got != DefaultTTL {
		t.Fatalf("NOD_REPEAT_TTL changed the TTL to %v", got)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"repeat_ttl":"30m"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := TTLFromConfig(dir); got != 30*time.Minute {
		t.Fatalf("config must win over the environment, got %v", got)
	}
}

func TestConfigDirIsUserConfigDirNod(t *testing.T) {
	base, err := os.UserConfigDir()
	if err != nil {
		t.Skip("no user config dir")
	}
	got, err := ConfigDir()
	if err != nil || got != filepath.Join(base, "nod") {
		t.Fatalf("ConfigDir = %q, %v; want %q", got, err, filepath.Join(base, "nod"))
	}
}

func TestDefaultDirUnderTempDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TEMP", tmp)
	d, err := DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(d) != filepath.Clean(os.TempDir()) {
		t.Fatalf("%s not directly under %s", d, os.TempDir())
	}
}
