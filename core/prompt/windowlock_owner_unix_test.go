//go:build !windows

package prompt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"nod/core/window"
)

// A symlink planted at the per-user lock path (the temp dir is shared) is
// refused instead of followed.
func TestWindowLockDirRefusesSymlink(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	target := t.TempDir()
	link := filepath.Join(tmp, "nod-"+strconv.Itoa(os.Getuid()))
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := windowLockDir(); err == nil {
		t.Fatal("windowLockDir followed a planted symlink")
	}
	if _, err := os.Stat(filepath.Join(target, windowLockFile)); !os.IsNotExist(err) {
		t.Fatalf("lock file created through the symlink: %v", err)
	}
}

// S7: when the window lock cannot be taken (here a planted symlink), the
// approval fails closed as "window unavailable" and no dialog opens.
func TestWindowLockFailureIsWindowUnavailable(t *testing.T) {
	calls := fakeOpen(t, func(context.Context, window.Page) (window.Result, error) {
		return window.Result{Approved: true, Values: []string{"v1", "v2", "pw"}}, nil
	})
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	if err := os.Symlink(t.TempDir(), filepath.Join(tmp, "nod-"+strconv.Itoa(os.Getuid()))); err != nil {
		t.Fatal(err)
	}
	_, _, err := CollectApproval(context.Background(), windowApproval())
	if !errors.Is(err, ErrWindowUnavailable) {
		t.Fatalf("err = %v, want ErrWindowUnavailable", err)
	}
	if *calls != 0 {
		t.Fatalf("a window opened although the lock failed (%d calls)", *calls)
	}
}
