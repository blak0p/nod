//go:build windows

package prompt

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

// windowLockDir returns the per-user lock directory under the OS temp dir:
// <tmp>/nod-<user>, created with user-only permissions, so the lock is
// private to the user. Windows has no uid; the account name is the per-user
// key (os/user, else the USERNAME environment variable, else "currentuser").
func windowLockDir() (string, error) {
	who := "currentuser"
	if u, err := user.Current(); err == nil && u.Username != "" {
		who = u.Username
	} else if env := os.Getenv("USERNAME"); env != "" {
		who = env
	}
	dir := filepath.Join(os.TempDir(), "nod-"+who)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// MkdirAll leaves an existing directory's permissions untouched: enforce
	// them, so a directory created with wider permissions is tightened.
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// lockFile takes the exclusive LockFileEx lock on f, polling non-blocking
// attempts (LOCKFILE_FAIL_IMMEDIATELY) every lockPollInterval until the
// context is done (then the context error is returned and nothing is locked).
func lockFile(ctx context.Context, f *os.File) error {
	handle := windows.Handle(f.Fd())
	for {
		// LockFileEx needs a non-nil OVERLAPPED and a non-empty range.
		err := windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
		if err == nil {
			return nil
		}
		// Only the "somebody else holds it" error is worth waiting for;
		// anything else fails the acquire now.
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(lockPollInterval):
		}
	}
}

// unlockFile releases the LockFileEx lock on f.
func unlockFile(f *os.File) {
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, new(windows.Overlapped))
}
