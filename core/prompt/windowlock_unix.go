//go:build !windows

package prompt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// windowLockDir returns the per-user lock directory under the OS temp dir:
// <tmp>/nod-<uid>, created with user-only permissions (0700), so the lock is
// private to the user and a reboot clears it.
func windowLockDir() (string, error) {
	dir := filepath.Join(os.TempDir(), "nod-"+strconv.Itoa(os.Getuid()))
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	// The temp dir is shared: another user may have created this path first,
	// possibly as a symlink. Accept only a real directory owned by us.
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !ok || int(st.Uid) != os.Getuid() {
		return "", fmt.Errorf("%s is not a directory owned by this user; remove it and retry", dir)
	}
	// MkdirAll leaves an existing directory's permissions untouched: enforce
	// them, so a directory created with wider permissions is tightened.
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// lockFile takes the exclusive lock on f, polling non-blocking attempts every
// lockPollInterval until the context is done (then the context error is
// returned and nothing is locked).
func lockFile(ctx context.Context, f *os.File) error {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(lockPollInterval):
		}
	}
}

// unlockFile releases the exclusive lock on f.
func unlockFile(f *os.File) {
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
}
