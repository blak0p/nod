package prompt

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"nod/core/internal/testguard"
	"nod/core/window"
)

// S7/S9: a window that cannot open refuses with ErrWindowUnavailable and no
// system dialog program (zenity, kdialog, pinentry, osascript, PowerShell,
// systemd-ask-password) is ever run as a fallback. The tripwire programs on
// PATH record any execution.
func TestUnavailableWindowRunsNoDialogProgram(t *testing.T) {
	fakeOpen(t, func(context.Context, window.Page) (window.Result, error) {
		return window.Result{}, fmt.Errorf("%w: no graphical session", window.ErrUnavailable)
	})
	collected, sudo, err := CollectApproval(context.Background(), windowApproval())
	if !errors.Is(err, ErrWindowUnavailable) || collected != nil || sudo != "" {
		t.Fatalf("collected=%v sudo=%q err=%v", collected, sudo, err)
	}
	if called := testguard.Called(); len(called) != 0 {
		t.Fatalf("system dialog programs ran as a fallback: %v", called)
	}
}

// S9: the command limits still refuse before the window opens, naming the
// length and the limit.
func TestCheckCommandLimitBoundaries(t *testing.T) {
	ap := windowApproval()
	ap.Command = strings.Repeat("a", MaxCommandBytes)
	if err := CheckCommandLimit(ap); err != nil {
		t.Fatalf("exactly %d bytes must pass: %v", MaxCommandBytes, err)
	}
	ap.Command = strings.Repeat("a", MaxCommandBytes+1)
	err := CheckCommandLimit(ap)
	if err == nil || !strings.Contains(err.Error(), "801 bytes") || !strings.Contains(err.Error(), "800-byte limit") {
		t.Fatalf("over the byte limit: %v", err)
	}
	ap.Command = strings.Repeat("x\n", MaxCommandLines-1) + "x"
	if err := CheckCommandLimit(ap); err != nil {
		t.Fatalf("exactly %d lines must pass: %v", MaxCommandLines, err)
	}
	ap.Command += "\nx"
	err = CheckCommandLimit(ap)
	if err == nil || !strings.Contains(err.Error(), "21 lines") || !strings.Contains(err.Error(), "20-line limit") {
		t.Fatalf("over the line limit: %v", err)
	}
}

// S9: a request with no field to collect is refused before the window.
func TestCollectApprovalWithoutFieldsIsRefusedBeforeTheWindow(t *testing.T) {
	calls := fakeOpen(t, func(context.Context, window.Page) (window.Result, error) {
		return window.Result{Approved: true}, nil
	})
	ap := windowApproval()
	ap.Secrets, ap.Sudo = nil, false
	if _, _, err := CollectApproval(context.Background(), ap); err == nil {
		t.Fatal("a request with no values to collect must be refused")
	}
	if *calls != 0 {
		t.Fatalf("the window opened %d times", *calls)
	}
}
