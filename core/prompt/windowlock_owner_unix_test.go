//go:build !windows

package prompt

import (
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
