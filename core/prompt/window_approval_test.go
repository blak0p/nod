package prompt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nod/core/identity"
	"nod/core/repeat"
	"nod/core/window"
)

// fakeOpen replaces the window opener for one test; no test opens a real
// window.
func fakeOpen(t *testing.T, f func(ctx context.Context, p window.Page) (window.Result, error)) *int {
	t.Helper()
	old := window.Open
	calls := 0
	window.Open = func(ctx context.Context, p window.Page) (window.Result, error) {
		calls++
		return f(ctx, p)
	}
	t.Cleanup(func() { window.Open = old })
	return &calls
}

func windowApproval() Approval {
	return Approval{
		Reason:  "ship it",
		Adapter: Adapter{Name: "codex", Version: "0.2.0"},
		Command: "deploy.sh --prod",
		Cwd:     "/srv/site",
		Secrets: []string{"TOKEN", "OTHER"},
		Sudo:    true,
	}
}

func chipText(p window.Page) string {
	var out []string
	for _, c := range p.Chips {
		out = append(out, c.Verb+" "+c.Value)
	}
	return strings.Join(out, "|")
}

func TestApprovalPageChipsInOrder(t *testing.T) {
	page := approvalPage(windowApproval(), repeat.Result{})
	if got, want := chipText(page), "in /srv/site|uses TOKEN|uses OTHER|as root"; got != want {
		t.Fatalf("chips = %q, want %q", got, want)
	}
	if page.Reason != "ship it" || page.Command != "deploy.sh --prod" || page.AgentName != "codex" {
		t.Fatalf("page = %+v", page)
	}
	labels := []string{}
	for _, f := range page.Fields {
		labels = append(labels, f.Label)
	}
	if strings.Join(labels, "|") != "TOKEN|OTHER|sudo password" {
		t.Fatalf("fields = %v", labels)
	}
}

func TestApprovalPageChipsOnlyWhatApplies(t *testing.T) {
	page := approvalPage(Approval{Command: "ls", Cwd: "/tmp/x", Secrets: []string{"A"}}, repeat.Result{})
	if got := chipText(page); got != "in /tmp/x|uses A" {
		t.Fatalf("chips = %q (no root chip without sudo)", got)
	}
	page = approvalPage(Approval{Command: "ls", Cwd: "/tmp/x", Sudo: true}, repeat.Result{})
	if got := chipText(page); got != "in /tmp/x|as root" {
		t.Fatalf("chips = %q (no uses chip without secrets)", got)
	}
	if len(page.Fields) != 1 || page.Fields[0].Label != "sudo password" {
		t.Fatalf("fields = %+v", page.Fields)
	}
	page = approvalPage(Approval{Command: "ls", Cwd: "/tmp/x"}, repeat.Result{})
	if got := chipText(page); got != "in /tmp/x" {
		t.Fatalf("chips = %q", got)
	}
	page = approvalPage(Approval{Command: "ls", Secrets: []string{"A"}}, repeat.Result{})
	if got := chipText(page); got != "in (nod's working directory)|uses A" {
		t.Fatalf("chips = %q", got)
	}
}

// A cwd that differs from its cleaned form only by separators must not
// gain a repository chip: the git root is the cleaned cwd, not a
// different folder.
func TestApprovalPageNoRepositoryChipForCleanedCwd(t *testing.T) {
	page := approvalPage(Approval{Command: "ls", Cwd: "/srv/site/", Secrets: []string{"A"}}, repeat.Result{})
	if strings.Contains(chipText(page), "(repository:") {
		t.Fatalf("cleaned cwd gained a repository chip: %q", chipText(page))
	}
}

// Durable probe over a real git-shaped tree: a subfolder of a repository
// gains the repository chip, and spellings that clean to the root itself
// (trailing slash, a/..) do not.
func TestApprovalPageRepositoryChipFromRealGitRoot(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, cwd := range []string{sub, sub + string(os.PathSeparator)} {
		page := approvalPage(Approval{Command: "ls", Cwd: cwd, Secrets: []string{"A"}}, repeat.Result{})
		want := "(repository: " + root + ")"
		if !strings.Contains(chipText(page), want) {
			t.Fatalf("cwd %q: chips = %q, want %q", cwd, chipText(page), want)
		}
	}
	for _, cwd := range []string{root + string(os.PathSeparator), filepath.Join(root, "a", "..")} {
		page := approvalPage(Approval{Command: "ls", Cwd: cwd, Secrets: []string{"A"}}, repeat.Result{})
		if strings.Contains(chipText(page), "(repository:") {
			t.Fatalf("cwd %q cleaning to the root gained a repository chip: %q", cwd, chipText(page))
		}
	}
}

func TestApprovalPageElevatedWithoutPasswordFieldIsRoot(t *testing.T) {
	page := approvalPage(Approval{Command: "ls", Secrets: []string{"A"}, Elevated: true}, repeat.Result{})
	if last := page.Chips[len(page.Chips)-1]; last.Verb != "as" || last.Value != "root" || len(page.Fields) != 1 {
		t.Fatalf("page = %+v", page)
	}
}

func TestApprovalPageIsEnglishOnly(t *testing.T) {
	page := approvalPage(Approval{Command: "eval $X", Cwd: "", Secrets: []string{"A"}, Sudo: true}, repeat.Result{})
	all := fmt.Sprintf("%+v", page)
	for _, bad := range []string{"Programa", "Carpeta", "Secretos", "ninguno", "REPETIDO", "NUEVO", "nuevo", "sí", "directorio", "repositorio", "NEW", "REPEATED"} {
		if strings.Contains(all, bad) {
			t.Errorf("page data contains %q: %s", bad, all)
		}
	}
}

func TestCollectApprovalWindowApproved(t *testing.T) {
	var got window.Page
	fakeOpen(t, func(ctx context.Context, p window.Page) (window.Result, error) {
		got = p
		return window.Result{Approved: true, Values: []string{"v1", "v2", "pw"}}, nil
	})
	collected, sudo, err := CollectApproval(context.Background(), windowApproval())
	if err != nil {
		t.Fatal(err)
	}
	if len(collected) != 2 || collected["TOKEN"] != "v1" || collected["OTHER"] != "v2" || sudo != "pw" {
		t.Fatalf("collected = %v sudo = %q", collected, sudo)
	}
	if len(got.Fields) != 3 {
		t.Fatalf("page fields = %v", got.Fields)
	}
}

func TestCollectApprovalWindowDenied(t *testing.T) {
	fakeOpen(t, func(context.Context, window.Page) (window.Result, error) { return window.Result{}, nil })
	collected, sudo, err := CollectApproval(context.Background(), windowApproval())
	if !errors.Is(err, ErrDenied) || collected != nil || sudo != "" {
		t.Fatalf("collected=%v sudo=%q err=%v", collected, sudo, err)
	}
}

func TestCollectApprovalWindowUnavailableFailsClosedWithoutFallback(t *testing.T) {
	calls := fakeOpen(t, func(context.Context, window.Page) (window.Result, error) {
		return window.Result{}, fmt.Errorf("%w: libwebkit2gtk-4.1.so.0 missing; install webkit2gtk-4.1", window.ErrUnavailable)
	})
	// testguard's fake dialog programs would answer a password if the chain
	// were reached: no values coming back proves there is no fallback.
	collected, sudo, err := CollectApproval(context.Background(), windowApproval())
	if !errors.Is(err, ErrWindowUnavailable) || collected != nil || sudo != "" {
		t.Fatalf("collected=%v sudo=%q err=%v", collected, sudo, err)
	}
	if !strings.Contains(err.Error(), "webkit2gtk-4.1") {
		t.Fatalf("err %q must name what to install", err)
	}
	if *calls != 1 {
		t.Fatalf("opener called %d times", *calls)
	}
}

func TestCollectApprovalWindowOtherOpenerErrorIsUnavailable(t *testing.T) {
	fakeOpen(t, func(context.Context, window.Page) (window.Result, error) { return window.Result{}, errors.New("boom") })
	_, _, err := CollectApproval(context.Background(), windowApproval())
	if !errors.Is(err, ErrWindowUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestCollectApprovalWindowContextErrorsPassThrough(t *testing.T) {
	for _, want := range []error{context.Canceled, context.DeadlineExceeded} {
		fakeOpen(t, func(context.Context, window.Page) (window.Result, error) { return window.Result{}, want })
		_, _, err := CollectApproval(context.Background(), windowApproval())
		if !errors.Is(err, want) || errors.Is(err, ErrWindowUnavailable) {
			t.Fatalf("err = %v, want %v", err, want)
		}
	}
}

func TestCollectApprovalWindowWrongValueCountNeverApproves(t *testing.T) {
	fakeOpen(t, func(context.Context, window.Page) (window.Result, error) {
		return window.Result{Approved: true, Values: []string{"only-one"}}, nil
	})
	collected, sudo, err := CollectApproval(context.Background(), windowApproval())
	if !errors.Is(err, ErrWindowUnavailable) || collected != nil || sudo != "" {
		t.Fatalf("collected=%v sudo=%q err=%v", collected, sudo, err)
	}
	if strings.Contains(err.Error(), "only-one") {
		t.Fatal("error leaks a value")
	}
}

func TestCollectApprovalWindowRefusesBeforeOpening(t *testing.T) {
	calls := fakeOpen(t, func(context.Context, window.Page) (window.Result, error) {
		return window.Result{Approved: true, Values: []string{"a"}}, nil
	})
	if _, _, err := CollectApproval(context.Background(), Approval{Command: "ls"}); err == nil {
		t.Fatal("a request with no values must be refused")
	}
	long := Approval{Command: strings.Repeat("x", MaxCommandBytes+1), Secrets: []string{"A"}}
	if _, _, err := CollectApproval(context.Background(), long); err == nil {
		t.Fatal("an over-limit command must be refused")
	}
	if *calls != 0 {
		t.Fatalf("opener called %d times for refused requests", *calls)
	}
}

func TestCollectApprovalDefaultOpenerIsGuardedInTests(t *testing.T) {
	// testguard installs a fake opener: the default path never reaches the
	// real webview inside a test binary.
	collected, _, err := CollectApproval(context.Background(), Approval{Command: "ls", Secrets: []string{"A"}})
	if err != nil || collected["A"] == "" {
		t.Fatalf("collected=%v err=%v", collected, err)
	}
}

func TestCollectApprovalWindowEmptyValueIsDenied(t *testing.T) {
	fakeOpen(t, func(context.Context, window.Page) (window.Result, error) {
		return window.Result{Approved: true, Values: []string{"a", "", "c"}}, nil
	})
	collected, sudo, err := CollectApproval(context.Background(), windowApproval())
	if !errors.Is(err, ErrDenied) || collected != nil || sudo != "" || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("collected=%v sudo=%q err=%v", collected, sudo, err)
	}
}

// newMarks lists the chips marked new, as "verb value".
func newMarks(p window.Page) []string {
	var out []string
	for _, c := range p.Chips {
		if c.New {
			out = append(out, c.Verb+" "+c.Value)
		}
	}
	return out
}

func TestApprovalPageLevels(t *testing.T) {
	sudoSecrets := Approval{Command: "deploy.sh", Cwd: "/srv/site", Secrets: []string{"T"}, Sudo: true}
	secretsOnly := Approval{Command: "deploy.sh", Cwd: "/srv/site", Secrets: []string{"T"}, Sudo: false}
	sudoOnly := Approval{Command: "deploy.sh", Cwd: "/srv/site", Sudo: true}
	st, err := repeat.Open(t.TempDir(), time.Now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	undetLook := st.Lookup(identity.Of("eval $X", "/srv/site", []string{"T"}, false))
	cases := []struct {
		name  string
		ap    Approval
		look  repeat.Result
		level string
		ms    int
		marks string
	}{
		{"repeated", sudoSecrets, repeat.Result{Repeated: true}, "medium", 1000, ""},
		{"new programs", secretsOnly, repeat.Result{NewFields: []string{"programs"}}, "heavy", 3000, ""},
		{"new folder", secretsOnly, repeat.Result{NewFields: []string{"folder"}}, "heavy", 3000, "in /srv/site"},
		{"new secrets with root", sudoSecrets, repeat.Result{NewFields: []string{"secrets"}}, "heavy", 3000, "uses T|as root"},
		{"new secrets sudo only", sudoOnly, repeat.Result{NewFields: []string{"secrets"}}, "heavy", 3000, "as root"},
		{"new secrets, none and no root", Approval{Command: "ls", Cwd: "/srv/site", Secrets: nil}, repeat.Result{NewFields: []string{"secrets"}}, "heavy", 3000, ""},
		{"all new", secretsOnly, repeat.Result{NewFields: []string{"secrets", "programs", "folder"}}, "heavy", 3000, "in /srv/site|uses T"},
		{"combination", sudoSecrets, repeat.Result{}, "heavy", 3000, ""},
		{"undeterminable", Approval{Command: "eval $X", Cwd: "/srv/site", Secrets: []string{"T"}},
			undetLook, "heavy", 3000, "in /srv/site|uses T"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page := approvalPage(tc.ap, tc.look)
			if page.Level != tc.level || page.CooldownMS != tc.ms || !page.RequireScroll {
				t.Fatalf("level=%q cooldown=%d scroll=%v", page.Level, page.CooldownMS, page.RequireScroll)
			}
			if got := strings.Join(newMarks(page), "|"); got != tc.marks {
				t.Fatalf("marked new = %q, want %q", got, tc.marks)
			}
		})
	}
}

// useStore points the repeat store at a fresh temp dir for one test.
func useStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := openRepeatStore
	openRepeatStore = func() (*repeat.Store, error) { return repeat.Open(dir, time.Now, time.Hour) }
	t.Cleanup(func() { openRepeatStore = old })
	return dir
}

func approveAll(t *testing.T) *[]window.Page {
	t.Helper()
	var pages []window.Page
	fakeOpen(t, func(_ context.Context, p window.Page) (window.Result, error) {
		pages = append(pages, p)
		vals := make([]string, len(p.Fields))
		for i := range vals {
			vals[i] = "v"
		}
		return window.Result{Approved: true, Values: vals}, nil
	})
	return &pages
}

func plainApproval(cwd string) Approval {
	return Approval{Command: "deploy.sh", Cwd: cwd, Secrets: []string{"TOKEN"}}
}

func TestCollectApprovalFirstHeavyThenRepeatedMedium(t *testing.T) {
	useStore(t)
	pages := approveAll(t)
	cwd := t.TempDir()
	for i := 0; i < 2; i++ {
		if _, _, err := CollectApproval(context.Background(), plainApproval(cwd)); err != nil {
			t.Fatal(err)
		}
	}
	first, second := (*pages)[0], (*pages)[1]
	if first.Level != "heavy" || first.CooldownMS != 3000 {
		t.Fatalf("first = %q %d", first.Level, first.CooldownMS)
	}
	if got := strings.Join(newMarks(first), "|"); got != "in "+cwd+"|uses TOKEN" {
		t.Fatalf("first marks = %q", got)
	}
	if second.Level != "medium" || second.CooldownMS != 1000 || len(newMarks(second)) != 0 {
		t.Fatalf("second = %q %d marks %v", second.Level, second.CooldownMS, newMarks(second))
	}
}

func TestCollectApprovalDeniedIsNotRecorded(t *testing.T) {
	useStore(t)
	cwd := t.TempDir()
	var pages []window.Page
	approve := false
	fakeOpen(t, func(_ context.Context, p window.Page) (window.Result, error) {
		pages = append(pages, p)
		if approve {
			return window.Result{Approved: true, Values: []string{"v"}}, nil
		}
		return window.Result{}, nil
	})
	if _, _, err := CollectApproval(context.Background(), plainApproval(cwd)); !errors.Is(err, ErrDenied) {
		t.Fatalf("err = %v", err)
	}
	approve = true
	if _, _, err := CollectApproval(context.Background(), plainApproval(cwd)); err != nil {
		t.Fatal(err)
	}
	if pages[1].Level != "heavy" {
		t.Fatalf("after a denial the next call is %q, want heavy", pages[1].Level)
	}
}

func TestCollectApprovalFailuresAreNotRecorded(t *testing.T) {
	useStore(t)
	cwd := t.TempDir()
	mode := "error"
	var pages []window.Page
	fakeOpen(t, func(_ context.Context, p window.Page) (window.Result, error) {
		pages = append(pages, p)
		switch mode {
		case "error":
			return window.Result{}, errors.New("boom")
		case "empty":
			return window.Result{Approved: true, Values: []string{""}}, nil
		}
		return window.Result{Approved: true, Values: []string{"v"}}, nil
	})
	for _, m := range []string{"error", "empty", "ok"} {
		mode = m
		CollectApproval(context.Background(), plainApproval(cwd))
	}
	if pages[2].Level != "heavy" {
		t.Fatalf("after an error and an empty value the next call is %q, want heavy", pages[2].Level)
	}
}

func TestCollectApprovalOtherFolderIsHeavyWithOnlyFolderNew(t *testing.T) {
	useStore(t)
	pages := approveAll(t)
	a, b := t.TempDir(), t.TempDir()
	// Two folders outside any git repository: the folder is the exact cwd.
	for _, d := range []string{a, b} {
		if out, err := exec.Command("git", "-C", d, "rev-parse", "--show-toplevel").CombinedOutput(); err == nil {
			t.Skipf("temp dir %s is inside a git repository: %s", d, out)
		}
	}
	for _, d := range []string{a, b} {
		if _, _, err := CollectApproval(context.Background(), plainApproval(d)); err != nil {
			t.Fatal(err)
		}
	}
	second := (*pages)[1]
	if second.Level != "heavy" || second.CooldownMS != 3000 {
		t.Fatalf("second = %q %d", second.Level, second.CooldownMS)
	}
	if got := strings.Join(newMarks(second), "|"); got != "in "+b {
		t.Fatalf("marks = %q, want only the folder", got)
	}
}

func TestCollectApprovalStoreFailureStillApprovesAsHeavy(t *testing.T) {
	old := openRepeatStore
	openRepeatStore = func() (*repeat.Store, error) { return nil, errors.New("no store") }
	t.Cleanup(func() { openRepeatStore = old })
	pages := approveAll(t)
	cwd := t.TempDir()
	collected, _, err := CollectApproval(context.Background(), plainApproval(cwd))
	if err != nil || collected["TOKEN"] != "v" {
		t.Fatalf("collected=%v err=%v", collected, err)
	}
	p := (*pages)[0]
	if p.Level != "heavy" || p.CooldownMS != 3000 {
		t.Fatalf("page = %q %d", p.Level, p.CooldownMS)
	}
	if got := strings.Join(newMarks(p), "|"); got != "in "+cwd+"|uses TOKEN" {
		t.Fatalf("marks = %q", got)
	}
}

func TestCollectApprovalUndeterminableIsAlwaysHeavy(t *testing.T) {
	useStore(t)
	pages := approveAll(t)
	ap := Approval{Command: "eval $X", Cwd: t.TempDir(), Secrets: []string{"TOKEN"}}
	for i := 0; i < 2; i++ {
		if _, _, err := CollectApproval(context.Background(), ap); err != nil {
			t.Fatal(err)
		}
	}
	if (*pages)[1].Level != "heavy" {
		t.Fatalf("second = %q, want heavy", (*pages)[1].Level)
	}
}

type recorded struct {
	level string
	d     time.Duration
}

func captureRecord(t *testing.T) *[]recorded {
	t.Helper()
	var got []recorded
	old := recordApprovalTime
	recordApprovalTime = func(level string, d time.Duration) { got = append(got, recorded{level, d}) }
	t.Cleanup(func() { recordApprovalTime = old })
	return &got
}

func TestApprovalTimeRecordedOnceForHeavyThenMedium(t *testing.T) {
	dir := t.TempDir()
	old := openRepeatStore
	openRepeatStore = func() (*repeat.Store, error) { return repeat.Open(dir, time.Now, time.Hour) }
	t.Cleanup(func() { openRepeatStore = old })
	got := captureRecord(t)
	fakeOpen(t, func(ctx context.Context, p window.Page) (window.Result, error) {
		time.Sleep(20 * time.Millisecond)
		return window.Result{Approved: true, Values: []string{"v1", "v2", "pw"}}, nil
	})
	for _, want := range []string{"heavy", "medium"} {
		if _, _, err := CollectApproval(context.Background(), windowApproval()); err != nil {
			t.Fatal(err)
		}
		if len(*got) == 0 || (*got)[len(*got)-1].level != want {
			t.Fatalf("want last level %s, got %v", want, *got)
		}
	}
	if len(*got) != 2 {
		t.Fatalf("records = %v", *got)
	}
	for _, r := range *got {
		if r.d < 20*time.Millisecond || r.d > 5*time.Second {
			t.Fatalf("duration = %v", r.d)
		}
	}
}

func TestApprovalTimeNotRecordedWhenNotApproved(t *testing.T) {
	cases := map[string]func(context.Context, window.Page) (window.Result, error){
		"denied":  func(context.Context, window.Page) (window.Result, error) { return window.Result{}, nil },
		"failure": func(context.Context, window.Page) (window.Result, error) { return window.Result{}, errors.New("boom") },
		"wrong count": func(context.Context, window.Page) (window.Result, error) {
			return window.Result{Approved: true, Values: []string{"x"}}, nil
		},
		"empty value": func(context.Context, window.Page) (window.Result, error) {
			return window.Result{Approved: true, Values: []string{"a", "", "c"}}, nil
		},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			got := captureRecord(t)
			fakeOpen(t, f)
			if _, _, err := CollectApproval(context.Background(), windowApproval()); err == nil {
				t.Fatal("expected an error")
			}
			if len(*got) != 0 {
				t.Fatalf("recorded %v", *got)
			}
		})
	}
}

// Tests approve through fake windows all the time: the default recorder must
// never write those fake approvals into the developer's real approvals file.
func TestDefaultApprovalRecorderWritesNothingInsideTests(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LocalAppData", cache)
	recordApprovalTime("heavy", 20*time.Millisecond)
	entries, err := os.ReadDir(cache)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("the default recorder wrote %v inside a test binary", entries)
	}
}
