//go:build !windows

package prompt

import (
	"fmt"
	"os"
	"testing"

	"nod/core/internal/testguard"
)

// TestMain isolates this test binary's temp state: the approval window lock
// (S3) lives under os.TempDir(), and `go test ./...` runs packages in
// parallel — without a private TMPDIR, another package's dialog could hold
// the lock and stall or fail this package's dialog waits (the lock-wait
// tests below carry short deadlines and would report the stall as their own
// outcome). The directory is a fresh system temp dir, removed at the end.
func TestMain(m *testing.M) {
	guardCleanup := testguard.Install()
	tmp, err := os.MkdirTemp("", "nod-test-tmp-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.Setenv("TMPDIR", tmp); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(tmp)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(tmp)
	guardCleanup()
	os.Exit(code)
}
