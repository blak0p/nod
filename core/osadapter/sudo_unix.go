//go:build !windows

package osadapter

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// AskpassProgram returns the nod binary that implements `nod askpass`.
// Tests of this package replace it; the real binary is itself.
var AskpassProgram = os.Executable

// prepareSudo makes `sudo` inside the command obtain password without a
// terminal and without the password ever appearing on argv or in the
// command's environment:
//
//   - a private 0700 directory holds a unix socket that serves password once,
//     an askpass script (`nod askpass <socket>`) and a `sudo` shim that runs the
//     real sudo with -A;
//   - the shim's directory is prepended to PATH and SUDO_ASKPASS points at the
//     script, so plain `sudo …` and explicit `sudo -A …` both work.
//
// The password is served once: a wrong password makes sudo ask again, the
// askpass fails, and sudo stops after one failed attempt instead of three.
// Without a password nothing changes.
func prepareSudo(ctx context.Context, password string) (cleanup func(), env []string, err error) {
	noop := func() {}
	if password == "" {
		return noop, nil, nil
	}
	realSudo, err := exec.LookPath("sudo")
	if err != nil {
		return noop, nil, errors.New("sudo is not installed or not on PATH")
	}
	if realSudo, err = filepath.Abs(realSudo); err != nil {
		return noop, nil, err
	}
	self, err := AskpassProgram()
	if err != nil {
		return noop, nil, err
	}

	dir, err := os.MkdirTemp("", "nod-sudo-")
	if err != nil {
		return noop, nil, err
	}
	removeDir := func() { _ = os.RemoveAll(dir) }

	sock := filepath.Join(dir, "askpass.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		removeDir()
		return noop, nil, err
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		servePasswordOnce(ln, password)
	}()

	askpass := filepath.Join(dir, "askpass")
	shimDir := filepath.Join(dir, "bin")
	writeErr := errors.Join(
		os.WriteFile(askpass, []byte("#!/bin/sh\nexec "+shellQuote(self)+" askpass "+shellQuote(sock)+"\n"), 0o700),
		os.Mkdir(shimDir, 0o700),
	)
	if writeErr == nil {
		writeErr = os.WriteFile(filepath.Join(shimDir, "sudo"), []byte("#!/bin/sh\nexec "+shellQuote(realSudo)+" -A \"$@\"\n"), 0o700)
	}
	cleanup = func() {
		_ = ln.Close()
		wg.Wait()
		removeDir()
	}
	if writeErr != nil {
		cleanup()
		return noop, nil, writeErr
	}
	return cleanup, []string{
		"PATH=" + shimDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"SUDO_ASKPASS=" + askpass,
	}, nil
}

// servePasswordOnce answers the first connection with the password; later
// connections get nothing, so the askpass reports failure.
func servePasswordOnce(ln net.Listener, password string) {
	served := false
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		if !served {
			_, _ = conn.Write([]byte(password + "\n"))
			served = true
		}
		_ = conn.Close()
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
