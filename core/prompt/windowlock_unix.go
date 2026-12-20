//go:build !windows

package prompt

import (
	"context"
	"errors"
	"time"

	"os"

	"golang.org/x/sys/unix"
	"nod/core/internal/userdir"
)

// windowLockDir returns the per-user lock directory under the OS temp dir
// (<tmp>/nod-<uid>, mode 0700), shared with the repeat state.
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
