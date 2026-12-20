//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"nod/core/internal/testguard"
)

// fakeSudoDir holds the package-wide fake sudo. Every request with a sudo
// password elevates through the real sudo on PATH, so without it these tests
// would run the system sudo with a fake password: failed attempts pile up,
// the askpass recurses into the test binary (it once ate ~9 GB of RAM), and
// with cached credentials a test command really runs as root.
var fakeSudoDir string

func TestMain(m *testing.M) {
	// Fake dialogs and a neutral display first: no test may open a real window.
	guardCleanup := testguard.Install()
	// Isolate this test binary's temp state: the approval window lock (S3)
	// lives under os.TempDir(), and `go test ./...` runs packages in
	// parallel — without a private TMPDIR, another package's dialog could
	// hold the lock and stall or fail this package's dialog waits. The fake
	// sudo dir is created inside it, so one removal cleans both. The `nod
	// exec` subprocesses inherit this TMPDIR and share the private lock.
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
	dir, err := os.MkdirTemp("", "nod-fake-sudo-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(tmp)
		os.Exit(1)
	}
	script := "#!/bin/sh\nif [ \"$1\" = -A ]; then shift; fi\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(script), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(tmp)
		os.Exit(1)
	}
	fakeSudoDir = dir
	if err := os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(tmp)
		os.Exit(1)
	}
	// Checked here, not only in a test, so a filtered `go test -run` run is
	// guarded too.
	if path, err := exec.LookPath("sudo"); err != nil || !strings.HasPrefix(path, dir+string(os.PathSeparator)) {
		fmt.Fprintf(os.Stderr, "sudo resolves to %q (%v), want the package fake in %s\n", path, err, dir)
		os.RemoveAll(tmp)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(tmp)
	guardCleanup()
	os.Exit(code)
}

// No test in this package can reach the system sudo.
func TestSystemSudoIsNeverReachable(t *testing.T) {
	path, err := exec.LookPath("sudo")
	if err != nil || !strings.HasPrefix(path, fakeSudoDir+string(os.PathSeparator)) {
		t.Fatalf("sudo resolves to %q (%v), want the package fake in %s", path, err, fakeSudoDir)
	}
}
