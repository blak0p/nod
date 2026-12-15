package prompt

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// The window lock (S3): concurrent `nod exec` processes show at most ONE
// approval window at a time; a second window waits until the first one
// closes. The lock is a cross-process file lock on a per-user directory
// under the OS temp dir (<tmp>/nod-<uid>/window.lock, directory 0700), so a
// reboot clears it and it takes no lasting space. It is held ONLY while the
// approval dialog is open — never while the command runs.

// lockPollInterval is how often a waiter retries the non-blocking lock
// attempt while the window is busy. The wait honors the request context
// (cancel/timeout) between attempts.
const lockPollInterval = 100 * time.Millisecond

// windowLockFile is the lock file inside the per-user directory.
const windowLockFile = "window.lock"

// acquireWindowLock blocks until the window lock is free, honoring ctx: when
// the context is done before the lock comes free it returns the context
// error and opens nothing. The returned unlock function releases the lock
// (safe exactly once, after a successful acquire).
func acquireWindowLock(ctx context.Context) (func(), error) {
	dir, err := windowLockDir()
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, windowLockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(ctx, f); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		unlockFile(f)
		f.Close()
	}, nil
}
