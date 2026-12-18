package prompt

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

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
	page := approvalPage(windowApproval())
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
	page := approvalPage(Approval{Command: "ls", Cwd: "/tmp/x", Secrets: []string{"A"}})
	if len(page.Facts) != 4 {
		t.Fatalf("facts = %v, want 4 always present", page.Facts)
	}
	page = approvalPage(Approval{Command: "ls", Cwd: "/tmp/x", Sudo: true})
	if page.Facts[2] != (window.Fact{Label: "Secretos", Value: "ninguno"}) || page.Facts[3] != (window.Fact{Label: "Root", Value: "sí"}) {
		t.Fatalf("facts = %v", page.Facts)
	}
	page = approvalPage(Approval{Command: "ls", Secrets: []string{"A"}})
	if page.Facts[3] != (window.Fact{Label: "Root", Value: "no"}) {
		t.Fatalf("root fact = %v", page.Facts[3])
	}
}

func TestApprovalPageElevatedWithoutPasswordFieldIsRoot(t *testing.T) {
	page := approvalPage(Approval{Command: "ls", Secrets: []string{"A"}, Elevated: true})
	if page.Facts[3].Value != "sí" || len(page.Fields) != 1 {
		t.Fatalf("page = %+v", page)
	}
}

func TestApprovalPageProgramsAndUndeterminable(t *testing.T) {
	page := approvalPage(Approval{Command: "git pull && make", Cwd: "/tmp", Secrets: []string{"A"}})
	if got := page.Facts[0].Value; got != "git, make" {
		t.Fatalf("Programa = %q", got)
	}
	page = approvalPage(Approval{Command: "eval $X", Cwd: "/tmp", Secrets: []string{"A"}})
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
