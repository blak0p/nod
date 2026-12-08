// Package osadapter is the seam between the OS-agnostic core and each
// operating system: the core detects the platform once and delegates every
// OS-specific operation (the shell, the process-tree kill on cancel, the
// sudo elevation and the native prompt chain) to exactly one adapter.
// Adding an OS means adding one adapter file set and one detection case;
// nothing outside this package may branch on the OS itself.
package osadapter

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// Platform names an OS the core runs on.
type Platform string

// The platforms the core distinguishes. WSL is a Linux whose kernel release
// carries "microsoft"; it behaves like Linux until its adapter grows a
// Windows-side secret dialog.
const (
	PlatformLinux   Platform = "linux"
	PlatformDarwin  Platform = "darwin"
	PlatformWindows Platform = "windows"
	PlatformWSL     Platform = "wsl"
)

// errNotSupported is the error every operation of the not-yet-implemented
// Windows adapter returns (T2 replaces the stub).
var errNotSupported = errors.New("nod: Windows is not supported yet")

// Adapter is every OS-specific operation the core needs. The core itself
// never touches the OS except through this interface.
type Adapter interface {
	// Platform reports which platform this adapter serves.
	Platform() Platform

	// ShellArgv returns the program and arguments that run command through
	// the platform's shell (argv[0] is the program, the rest are its
	// arguments).
	ShellArgv(command string) ([]string, error)

	// ConfigureProcess prepares cmd so that cancelling its context kills
	// the whole process tree, not just the direct child.
	ConfigureProcess(cmd *exec.Cmd) error

	// PrepareSudo makes sudo inside the command obtain password without a
	// terminal and without the password ever appearing on argv or in the
	// command's environment. It returns a cleanup function (always safe to
	// call, also when the error is non-nil) and environment entries the
	// command must receive. An empty password changes nothing.
	PrepareSudo(ctx context.Context, password string) (cleanup func(), env []string, err error)

	// PromptCandidates returns the default native prompt program chain, in
	// preference order, for the platform; the first one available on PATH
	// wins. env reads the environment (os.Getenv in production).
	PromptCandidates(env func(string) string) ([]string, error)
}

// osReleasePath is the kernel release used to tell WSL from plain Linux.
const osReleasePath = "/proc/sys/kernel/osrelease"

// ReadOSRelease reads the kernel release; tests inject their own reader.
func ReadOSRelease() (string, error) {
	b, err := os.ReadFile(osReleasePath)
	return string(b), err
}

// Detect maps a GOOS value and the kernel release to one platform. WSL is a
// Linux whose osrelease contains "microsoft", case-insensitively; an
// unreadable release stays Linux. goos is a parameter (runtime.GOOS in
// production) so the mapping is testable on any host.
func Detect(goos string, readOSRelease func() (string, error)) Platform {
	switch goos {
	case "darwin":
		return PlatformDarwin
	case "windows":
		return PlatformWindows
	default:
		if s, err := readOSRelease(); err == nil && strings.Contains(strings.ToLower(s), "microsoft") {
			return PlatformWSL
		}
		return PlatformLinux
	}
}

// current is the one adapter the core uses, chosen once at startup.
var current = AdapterFor(Detect(runtime.GOOS, ReadOSRelease))

// Current returns the adapter serving the running platform.
func Current() Adapter { return current }

// PinForTest pins the platform Current() serves for, so tests pass on any
// host; the previous adapter is restored when t finishes.
func PinForTest(t testing.TB, p Platform) {
	t.Helper()
	old := current
	current = AdapterFor(p)
	t.Cleanup(func() { current = old })
}

// notSupportedAdapter stands in for a platform this build cannot serve:
// every operation fails with the clear not-supported error. The unix builds
// use it for the windows platform; the windows build uses it as the T1 stub
// of the real Windows adapter.
type notSupportedAdapter struct{}

func (notSupportedAdapter) Platform() Platform { return PlatformWindows }

func (notSupportedAdapter) ShellArgv(string) ([]string, error) { return nil, errNotSupported }

func (notSupportedAdapter) ConfigureProcess(*exec.Cmd) error { return errNotSupported }

func (notSupportedAdapter) PrepareSudo(context.Context, string) (func(), []string, error) {
	return func() {}, nil, errNotSupported
}

func (notSupportedAdapter) PromptCandidates(func(string) string) ([]string, error) {
	return nil, errNotSupported
}
