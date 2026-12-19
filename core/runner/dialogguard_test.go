package runner

import (
	"os"
	"testing"

	"nod/core/internal/testguard"
)

// No test in this package can reach a real dialog program: TestMain installs
// the fakes and exits when any dialog program resolves elsewhere; this test
// repeats the check so a PATH change by a test is caught too.
func TestNoTestCanReachARealDialogProgram(t *testing.T) {
	if err := testguard.Check(); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" {
		t.Fatal("a graphical session is visible to the tests")
	}
}
