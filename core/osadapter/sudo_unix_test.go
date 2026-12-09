//go:build !windows

package osadapter

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testSudoPassword is the password the regression tests below serve.
const testSudoPassword = "s3cr3t-pw"

// fakeSudoBin installs an executable `sudo` and makes it the whole PATH, so
// exec.LookPath("sudo") finds exactly it.
func fakeSudoBin(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return dir
}

// pinAskpassProgram makes the generated askpass script name a known program.
func pinAskpassProgram(t *testing.T, program string) {
	t.Helper()
	old := AskpassProgram
	AskpassProgram = func() (string, error) { return program, nil }
	t.Cleanup(func() { AskpassProgram = old })
}

// askpassSocket extracts the socket path the askpass script dials.
func askpassSocket(t *testing.T, script string) string {
	t.Helper()
	_, after, found := strings.Cut(script, " askpass ")
	if !found {
		t.Fatalf("askpass script does not wire a socket:\n%s", script)
	}
	_, rest, found := strings.Cut(after, "'")
	if !found {
		t.Fatalf("askpass script does not quote the socket path:\n%s", script)
	}
	sock, _, _ := strings.Cut(rest, "'")
	return sock
}

// Durable regression test for the moved unix sudo path (T1 review): the
// private directory, the shim dir, the askpass script and the shim are 0700;
// the password is absent from the env and from both scripts; the socket
// serves the password once; cleanup removes the directory and is safe twice.
func TestPrepareSudoRegression(t *testing.T) {
	fakeSudoBin(t)
	pinAskpassProgram(t, "/usr/bin/true")

	cleanup, env, err := prepareSudo(context.Background(), testSudoPassword)
	if err != nil {
		t.Fatal(err)
	}

	var askpass, shimDir string
	for _, e := range env {
		name, value, ok := strings.Cut(e, "=")
		if !ok {
			t.Fatalf("env entry is not NAME=value: %q", e)
		}
		switch name {
		case "SUDO_ASKPASS":
			askpass = value
		case "PATH":
			shimDir, _, _ = strings.Cut(value, string(os.PathListSeparator))
		}
	}
	if askpass == "" || shimDir == "" {
		t.Fatalf("env must carry SUDO_ASKPASS and a PATH headed by the shim dir, got %q", env)
	}
	if len(env) != 2 {
		t.Errorf("env = %q, want exactly PATH and SUDO_ASKPASS", env)
	}
	for _, e := range env {
		if strings.Contains(e, testSudoPassword) {
			t.Errorf("password in env entry %q", e)
		}
	}

	base := filepath.Dir(askpass)
	for _, p := range []string{base, shimDir, askpass, filepath.Join(shimDir, "sudo")} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o700 {
			t.Errorf("%s: mode = %o, want 0700", p, perm)
		}
	}

	askpassScript, err := os.ReadFile(askpass)
	if err != nil {
		t.Fatal(err)
	}
	shimScript, err := os.ReadFile(filepath.Join(shimDir, "sudo"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{string(askpassScript), string(shimScript)} {
		if strings.Contains(s, testSudoPassword) {
			t.Errorf("password in a script:\n%s", s)
		}
	}
	if !strings.Contains(string(shimScript), "-A") {
		t.Errorf("the shim must run the real sudo with -A: %s", shimScript)
	}
	sock := askpassSocket(t, string(askpassScript))

	// The socket serves the password once: the first client reads pw\n, the
	// second reads nothing.
	readAll := func() string {
		conn, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		b, _ := io.ReadAll(conn)
		return string(b)
	}
	if got := readAll(); got != testSudoPassword+"\n" {
		t.Errorf("first client read %q, want %q", got, testSudoPassword+"\n")
	}
	if got := readAll(); got != "" {
		t.Errorf("second client read %q, want empty (served once)", got)
	}

	cleanup()
	cleanup()
	if _, err := os.Stat(base); !os.IsNotExist(err) {
		t.Errorf("cleanup left %s behind: %v", base, err)
	}
}

// An empty password is a no-op: no environment, no error, safe cleanup.
func TestPrepareSudoEmptyPasswordIsNoop(t *testing.T) {
	fakeSudoBin(t)
	cleanup, env, err := prepareSudo(context.Background(), "")
	if err != nil || env != nil {
		t.Fatalf("prepareSudo(ctx, \"\") = env %q, err %v; want nil, nil", env, err)
	}
	cleanup()
	cleanup()

	// The same holds through the adapter: a sudo request without a password
	// on a unix platform changes nothing.
	argv := []string{"/bin/sh", "-c", "true"}
	runArgv, cleanup2, env2, err := AdapterFor(PlatformLinux).Elevate(context.Background(), true, argv, "")
	if err != nil || env2 != nil || len(runArgv) != len(argv) {
		t.Fatalf("Elevate without a password = %q, %q, %v; want a no-op", runArgv, env2, err)
	}
	cleanup2()
}

// Without sudo on PATH the error is exact and nothing else is set up.
func TestPrepareSudoMissingSudoExactError(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // nothing installed
	_, _, err := prepareSudo(context.Background(), "pw")
	if err == nil || err.Error() != "sudo is not installed or not on PATH" {
		t.Fatalf("err = %v, want exactly \"sudo is not installed or not on PATH\"", err)
	}
}
