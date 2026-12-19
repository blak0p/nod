//go:build !windows

package prompt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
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
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "dialog.log")
	installBlockingDialog(t, dir, log, 0)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	if err := os.Symlink(t.TempDir(), filepath.Join(tmp, "nod-"+strconv.Itoa(os.Getuid()))); err != nil {
		t.Fatal(err)
	}
	_, _, err := collectApprovalChain(context.Background(), Approval{Command: "deploy.sh", Secrets: []string{"TOKEN"}})
	if !errors.Is(err, ErrWindowUnavailable) {
		t.Fatalf("err = %v, want ErrWindowUnavailable", err)
	}
	if _, statErr := os.Stat(log); !os.IsNotExist(statErr) {
		t.Fatalf("a dialog opened although the lock failed: %v", statErr)
	}
}
