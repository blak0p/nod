//go:build windows

package prompt

import (
	"context"
	"errors"
	"time"

	"os"

	"golang.org/x/sys/windows"
	"nod/core/internal/userdir"
)

// windowLockDir returns the per-user lock directory under the OS temp dir
// (<tmp>\nod-<SID>, user-only DACL, owner and reparse-point checked).
func windowLockDir() (string, error) {
	dir, err := userdir.Path()
	if err != nil {
		return "", err
	}
	if err := userdir.Prepare(dir); err != nil {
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
