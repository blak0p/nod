package prompt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The window lock (S3): concurrent approval dialogs — each in its own nod
// exec process, but serialised by one cross-process lock — must never be
// open at the same time. A second dialog waits until the first one closes.

// installBlockingDialog installs a fake zenity --forms dialog in the fake
// bin dir (on PATH) that records its open and close to log (one marker per
// line) and waits delay before answering, so overlapping windows are
// observable.
func installBlockingDialog(t *testing.T, dir, log string, delay time.Duration) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"printf 'open\\n' >> " + quote(log) + "\n" +
		"/bin/sleep " + formatDelay(delay) + "\n" +
		"printf 'close\\n' >> " + quote(log) + "\n" +
		"printf 'v1\\tv2\\tsudo-pw\\n'\n"
	writeExec(t, filepath.Join(dir, "zenity"), script)
}

// formatDelay renders a sleep argument for the fake dialog scripts.
func formatDelay(d time.Duration) string {
	if d.Nanoseconds()%int64(time.Second) == 0 {
		return itoa(int(d.Seconds()))
	}
	// Millisecond precision is enough for the tests.
	ms := int(d.Nanoseconds() / int64(time.Millisecond))
	return "0." + pad3(itoa(ms%1000))
}

func pad3(s string) string {
	for len(s) < 3 {
		s = "0" + s
	}
	return s
}

// openCloseOrder checks that no dialog opens before the previous one closed:
// the markers alternate open, close, open, close, ...
func openCloseOrder(t *testing.T, log string) {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("no dialog opened: %v", err)
	}
	want := "open\nclose\nopen\nclose\n"
	if string(data) != want {
		t.Fatalf("dialog log = %q, want %q (the second window opened before the first closed)", string(data), want)
	}
}

// S3: two concurrent approval dialogs, serialised by the window lock: the
// second window does not open before the first one closes.
func TestWindowLockSerializesDialogs(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland") // zenity is the chosen dialog
	log := filepath.Join(t.TempDir(), "dialog.log")
	installBlockingDialog(t, dir, log, 400*time.Millisecond)

	start := time.Now()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _, errs[i] = collectApprovalChain(ctx, Approval{
				Command: "deploy.sh",
				Secrets: []string{"TOKEN", "OTHER"},
				Sudo:    true,
			})
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("CollectApproval error: %v", err)
		}
	}
	openCloseOrder(t, log)
	// The two dialogs really waited in series: the whole run outlasts one
	// dialog's delay (the fake's sleep ran, not silently failed).
	if elapsed := time.Since(start); elapsed < 400*time.Millisecond {
		t.Fatalf("both dialogs finished in %v: the fake dialog never waited", elapsed)
	}
}

// S3: the lock wait honors the context: a caller waiting for the window
// whose context is cancelled gives up without opening a dialog, and the
// holder's dialog is unaffected.
func TestWindowLockWaitHonorsContextCancel(t *testing.T) {
	dir := fakeBin(t)
	graphical(t, "Hyprland")
	log := filepath.Join(t.TempDir(), "dialog.log")
	installBlockingDialog(t, dir, log, 2*time.Second)

	// The holder: one approval dialog, running.
	held := make(chan struct{})
	heldErr := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		close(held)
		_, _, err := collectApprovalChain(ctx, Approval{Command: "deploy.sh", Secrets: []string{"TOKEN", "OTHER"}, Sudo: true})
		heldErr <- err
	}()
	<-held
	// Give the holder time to actually open its dialog and take the lock.
	time.Sleep(200 * time.Millisecond)

	// The waiter: its context is cancelled while it waits for the lock.
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer waitCancel()
	start := time.Now()
	_, _, err := collectApprovalChain(waitCtx, Approval{Command: "deploy.sh", Secrets: []string{"TOKEN", "OTHER"}, Sudo: true})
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
	// The holder finishes normally once the window closes.
	if err := <-heldErr; err != nil {
		t.Fatalf("holder error: %v", err)
	}
	// Only the holder's dialog opened: the waiter never reached one.
	data, readErr := os.ReadFile(log)
	if readErr != nil || strings.Count(string(data), "open\n") != 1 {
		t.Fatalf("the waiter opened a dialog: log=%q err=%v", string(data), readErr)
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
