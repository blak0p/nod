//go:build windows

package prompt

import (
	"fmt"
	"os"
	"testing"

	"nod/core/internal/testguard"
)

// TestMain installs the fake approval window on Windows too: without it the
// default opener would reach the real webview inside a test binary (the Unix
// TestMain is !windows, and testguard's fake is what guards this platform).
// It also isolates this test binary's temp state in a private dir (set as
// TMP/TEMP, which os.TempDir reads on Windows) so the window-lock tests do
// not contend through the shared %TEMP%\nod-<SID> with other packages.
func TestMain(m *testing.M) {
	guardCleanup := testguard.Install()
	tmp, err := os.MkdirTemp("", "nod-test-tmp-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, k := range []string{"TMP", "TEMP"} {
		if err := os.Setenv(k, tmp); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.RemoveAll(tmp)
			os.Exit(1)
		}
	}
	code := m.Run()
	os.RemoveAll(tmp)
	guardCleanup()
	os.Exit(code)
}
