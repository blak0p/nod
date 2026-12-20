package prompt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"nod/core/window"
)

// The window lock (S3): concurrent approval windows — each in its own nod
// exec process, but serialised by one cross-process lock — must never be
// open at the same time. A second window waits until the first one closes.

func itoa(n int) string { return strconv.Itoa(n) }

// blockingWindow installs a fake opener that records "open" and "close" to
// a shared event list and waits delay before approving, so overlapping
// windows are observable. It returns the events accessor.
func blockingWindow(t *testing.T, delay time.Duration) func() []string {
	t.Helper()
	var mu sync.Mutex
	var events []string
	fakeOpen(t, func(ctx context.Context, p window.Page) (window.Result, error) {
		mu.Lock()
		events = append(events, "open")
		mu.Unlock()
		time.Sleep(delay)
		mu.Lock()
		events = append(events, "close")
		mu.Unlock()
		return window.Result{Approved: true, Values: []string{"v1", "v2", "pw"}}, nil
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), events...)
	}
}

// S3: two concurrent approval windows, serialised by the window lock: the
// second window does not open before the first one closes.
func TestWindowLockSerializesWindows(t *testing.T) {
	events := blockingWindow(t, 400*time.Millisecond)
	start := time.Now()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _, errs[i] = CollectApproval(ctx, windowApproval())
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("CollectApproval error: %v", err)
		}
	}
	if got := strings.Join(events(), ","); got != "open,close,open,close" {
		t.Fatalf("events = %s, want open,close,open,close (the second window opened before the first closed)", got)
	}
	if elapsed := time.Since(start); elapsed < 800*time.Millisecond {
		t.Fatalf("both windows finished in %v: they did not wait in series", elapsed)
	}
}

// S3: the lock wait honors the context: a caller waiting for the window
// whose context is cancelled gives up without opening a window, and the
// holder's window is unaffected.
func TestWindowLockWaitHonorsContextCancel(t *testing.T) {
	events := blockingWindow(t, 2*time.Second)
	heldErr := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _, err := CollectApproval(ctx, windowApproval())
		heldErr <- err
	}()
	time.Sleep(300 * time.Millisecond)

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer waitCancel()
	start := time.Now()
	_, _, err := CollectApproval(waitCtx, windowApproval())
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("the waiter must not succeed while the lock is held")
	}
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter error = %v, want a context error", err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("waiter took %v: the lock wait did not honor the context", elapsed)
	}
	if err := <-heldErr; err != nil {
		t.Fatalf("holder error: %v", err)
	}
	if got := strings.Join(events(), ","); got != "open,close" {
		t.Fatalf("events = %s: the waiter opened a window", got)
	}
}

// The lock lives in a per-user directory under the OS temp dir, created with
// user-only permissions: <tmp>/nod-<uid>/window.lock. Every process of the
// user resolves the same path.
func TestWindowLockPathIsPerUserUnderTempDir(t *testing.T) {
	dir, err := windowLockDir()
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Clean(os.TempDir())
	if !strings.HasPrefix(dir, tmp+string(os.PathSeparator)) {
		t.Fatalf("lock dir %q is not under %q", dir, tmp)
	}
	if runtime.GOOS == "windows" {
		// Windows names the dir after the user SID (nod-S-...), not the uid.
		if base := filepath.Base(dir); !strings.HasPrefix(base, "nod-S-") {
			t.Fatalf("lock dir %q, want its base to start with nod-S- (SID)", dir)
		}
		// Windows user-only protection is a DACL, not a mode: userdir.Prepare
		// checks it, so the 0700 assertion below is Unix-only.
	} else {
		if want := "nod-" + itoa(os.Getuid()); filepath.Base(dir) != want {
			t.Fatalf("lock dir %q, want its base to be %q", dir, want)
		}
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o700 {
			t.Fatalf("lock dir permissions = %o, want 0700", perm)
		}
	}
	// Taking and releasing the lock materialises window.lock inside it.
	unlock, err := acquireWindowLock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	if _, err := os.Stat(filepath.Join(dir, "window.lock")); err != nil {
		t.Fatalf("window.lock missing after acquiring it: %v", err)
	}
}
