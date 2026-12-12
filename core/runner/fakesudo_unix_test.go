//go:build !windows

package runner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSudoDir holds the package-wide fake sudo. Every request with a sudo
// password elevates through the real sudo on PATH, so without it these tests
// would run the system sudo with a fake password: failed attempts pile up,
// the askpass recurses into the test binary (it once ate ~9 GB of RAM), and
// with cached credentials a test command really runs as root.
var fakeSudoDir string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "nod-fake-sudo-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	script := "#!/bin/sh\nif [ \"$1\" = -A ]; then shift; fi\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(script), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fakeSudoDir = dir
	os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// No test in this package can reach the system sudo.
func TestSystemSudoIsNeverReachable(t *testing.T) {
	path, err := exec.LookPath("sudo")
	if err != nil || !strings.HasPrefix(path, fakeSudoDir+string(os.PathSeparator)) {
		t.Fatalf("sudo resolves to %q (%v), want the package fake in %s", path, err, fakeSudoDir)
	}
}
