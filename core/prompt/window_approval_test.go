package prompt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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

func TestApprovalPageFactsInFixedOrder(t *testing.T) {
	page := approvalPage(windowApproval(), repeat.Result{})
	want := []window.Fact{
		{Label: "Programa", Value: "deploy.sh"},
		{Label: "Carpeta", Value: "/srv/site"},
		{Label: "Secretos", Value: "TOKEN, OTHER"},
		{Label: "Root", Value: "sí"},
	}
	if fmt.Sprint(page.Facts) != fmt.Sprint(want) {
		t.Fatalf("facts = %v, want %v", page.Facts, want)
	}
	if page.Reason != "ship it" || page.Command != "deploy.sh --prod" || page.AdapterName != "codex" || page.AdapterVersion != "0.2.0" {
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

func TestApprovalPageEmptyFactsStillPresent(t *testing.T) {
	page := approvalPage(Approval{Command: "ls", Cwd: "/tmp/x", Secrets: []string{"A"}}, repeat.Result{})
	if len(page.Facts) != 4 {
		t.Fatalf("facts = %v, want 4 always present", page.Facts)
	}
	page = approvalPage(Approval{Command: "ls", Cwd: "/tmp/x", Sudo: true}, repeat.Result{})
	if page.Facts[2] != (window.Fact{Label: "Secretos", Value: "ninguno"}) || page.Facts[3] != (window.Fact{Label: "Root", Value: "sí"}) {
		t.Fatalf("facts = %v", page.Facts)
	}
	page = approvalPage(Approval{Command: "ls", Secrets: []string{"A"}}, repeat.Result{})
	if page.Facts[3] != (window.Fact{Label: "Root", Value: "no"}) {
		t.Fatalf("root fact = %v", page.Facts[3])
	}
}

func TestApprovalPageElevatedWithoutPasswordFieldIsRoot(t *testing.T) {
	page := approvalPage(Approval{Command: "ls", Secrets: []string{"A"}, Elevated: true}, repeat.Result{})
	if page.Facts[3].Value != "sí" || len(page.Fields) != 1 {
		t.Fatalf("page = %+v", page)
	}
}

func TestApprovalPageProgramsAndUndeterminable(t *testing.T) {
	page := approvalPage(Approval{Command: "git pull && make", Cwd: "/tmp", Secrets: []string{"A"}}, repeat.Result{})
	if got := page.Facts[0].Value; got != "git, make" {
		t.Fatalf("Programa = %q", got)
	}
	page = approvalPage(Approval{Command: "eval $X", Cwd: "/tmp", Secrets: []string{"A"}}, repeat.Result{})
	if got := page.Facts[0].Value; !strings.Contains(got, "no se puede determinar") {
		t.Fatalf("Programa = %q", got)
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

// newMarks lists the labels of the facts marked new.
func newMarks(p window.Page) []string {
	var out []string
	for _, f := range p.Facts {
		if f.New {
			out = append(out, f.Label)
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
		label string
		ms    int
		marks string
	}{
		{"repeated", sudoSecrets, repeat.Result{Repeated: true}, "medium", "REPETIDO", 1000, ""},
		{"new programs", secretsOnly, repeat.Result{NewFields: []string{"programs"}}, "heavy", "NUEVO", 3000, "Programa"},
		{"new folder", secretsOnly, repeat.Result{NewFields: []string{"folder"}}, "heavy", "NUEVO", 3000, "Carpeta"},
		{"new secrets with root", sudoSecrets, repeat.Result{NewFields: []string{"secrets"}}, "heavy", "NUEVO", 3000, "Secretos|Root"},
		{"new secrets sudo only", sudoOnly, repeat.Result{NewFields: []string{"secrets"}}, "heavy", "NUEVO", 3000, "Root"},
		{"new secrets, none and no root", Approval{Command: "ls", Cwd: "/srv/site", Secrets: nil}, repeat.Result{NewFields: []string{"secrets"}}, "heavy", "NUEVO", 3000, ""},
		{"all new", secretsOnly, repeat.Result{NewFields: []string{"secrets", "programs", "folder"}}, "heavy", "NUEVO", 3000, "Programa|Carpeta|Secretos"},
		{"combination", sudoSecrets, repeat.Result{}, "heavy", "NUEVO · combinación nueva", 3000, ""},
		{"undeterminable", Approval{Command: "eval $X", Cwd: "/srv/site", Secrets: []string{"T"}},
			undetLook, "heavy", "NUEVO", 3000, "Programa|Carpeta|Secretos"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page := approvalPage(tc.ap, tc.look)
			if page.Level != tc.level || page.LevelLabel != tc.label || page.CooldownMS != tc.ms || !page.RequireScroll {
				t.Fatalf("level=%q label=%q cooldown=%d scroll=%v", page.Level, page.LevelLabel, page.CooldownMS, page.RequireScroll)
			}
			if got := strings.Join(newMarks(page), "|"); got != tc.marks {
				t.Fatalf("marked new = %q, want %q", got, tc.marks)
			}
			if len(page.Facts) != 4 {
				t.Fatalf("facts = %v", page.Facts)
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
	if first.Level != "heavy" || first.LevelLabel != "NUEVO" || first.CooldownMS != 3000 {
		t.Fatalf("first = %q %q %d", first.Level, first.LevelLabel, first.CooldownMS)
	}
	if got := strings.Join(newMarks(first), "|"); got != "Programa|Carpeta|Secretos" {
		t.Fatalf("first marks = %q", got)
	}
	if second.Level != "medium" || second.LevelLabel != "REPETIDO" || second.CooldownMS != 1000 || len(newMarks(second)) != 0 {
		t.Fatalf("second = %q %q %d marks %v", second.Level, second.LevelLabel, second.CooldownMS, newMarks(second))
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
	if second.Level != "heavy" || second.LevelLabel != "NUEVO" || second.CooldownMS != 3000 {
		t.Fatalf("second = %q %q %d", second.Level, second.LevelLabel, second.CooldownMS)
	}
	if got := strings.Join(newMarks(second), "|"); got != "Carpeta" {
		t.Fatalf("marks = %q, want only Carpeta", got)
	}
}

func TestCollectApprovalStoreFailureStillApprovesAsHeavy(t *testing.T) {
	old := openRepeatStore
	openRepeatStore = func() (*repeat.Store, error) { return nil, errors.New("no store") }
	t.Cleanup(func() { openRepeatStore = old })
	pages := approveAll(t)
	collected, _, err := CollectApproval(context.Background(), plainApproval(t.TempDir()))
	if err != nil || collected["TOKEN"] != "v" {
		t.Fatalf("collected=%v err=%v", collected, err)
	}
	p := (*pages)[0]
	if p.Level != "heavy" || p.CooldownMS != 3000 || p.LevelLabel != "NUEVO" {
		t.Fatalf("page = %q %q %d", p.Level, p.LevelLabel, p.CooldownMS)
	}
	if got := strings.Join(newMarks(p), "|"); got != "Programa|Carpeta|Secretos" {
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
