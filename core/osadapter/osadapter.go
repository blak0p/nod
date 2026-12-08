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

// errNotSupported is the error every operation of a platform this build
// cannot serve returns (the unix builds serve it for the windows platform;
// the windows build serves it for every platform but windows).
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
	// the whole process tree, not just the direct child. It returns a
	// function reporting the most recent failed tree kill, if any, and an
	// error when the command cannot be prepared. The runner appends a
	// reported kill failure to a timeout or cancel outcome: the command may
	// still be running (an unelevated taskkill denied against an elevated
	// command, L7). Platforms whose kill failure already surfaces through
	// the command's own error report nil.
	ConfigureProcess(cmd *exec.Cmd) (func() error, error)

	// Elevate prepares a sudo request: it returns the argv the command must
	// run (wrapped with the platform's elevation tool when the platform
	// elevates by wrapping), a cleanup function (always safe to call, also
	// when the error is non-nil) and environment entries the command must
	// receive. A request without sudo never fails here and changes nothing;
	// an empty password changes nothing. On platforms that confirm the
	// elevation through the OS no password is collected at all. When the
	// elevation tool is missing the error names both sudo (the Windows 11
	// built-in) and gsudo (for Windows 10), and the command is not run.
	Elevate(ctx context.Context, sudo bool, argv []string, password string) (runArgv []string, cleanup func(), env []string, err error)

	// CollectsSudoPassword reports whether the platform collects the sudo
	// password through a prompt dialog. Windows answers false: UAC confirms
	// the elevation, so a sudo request there never opens a password dialog.
	CollectsSudoPassword() bool

	// PromptCandidates returns the default native prompt program chain, in
	// preference order, for the platform; the first one available on PATH
	// wins. env reads the environment (os.Getenv in production).
	PromptCandidates(env func(string) string) ([]string, error)

	// PromptArgv gives the platform a chance to adapt a resolved prompt
	// program: it returns the argv (argv[0] is the program) and extra
	// environment the platform's native dialog needs for the title and the
	// prompt. ok is false when the program follows the generic contract the
	// prompt package applies. The texts travel as data (environment), never
	// inside a script source. env reads the environment (os.Getenv in
	// production): WSL needs it to merge the prompt texts into WSLENV, so
	// they reach the Windows dialog process.
	PromptArgv(program, title, prompt string, getenv func(string) string) (argv []string, extraEnv []string, ok bool)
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

// SetAdapter replaces the adapter the core uses and returns a function
// restoring the previous one. Production picks the adapter once at startup;
// tests use this seam to exercise another platform's adapter (including
// AdapterFor of another platform). The seam takes no *testing.T because
// production code must not import testing.
func SetAdapter(a Adapter) func() {
	old := current
	current = a
	return func() { current = old }
}

// notSupportedAdapter stands in for a platform this build cannot serve:
// every operation fails with the clear not-supported error. The unix builds
// use it for the windows platform; the windows build uses it for every
// platform but windows.
type notSupportedAdapter struct{}

func (notSupportedAdapter) Platform() Platform { return PlatformWindows }

func (notSupportedAdapter) ShellArgv(string) ([]string, error) { return nil, errNotSupported }

func (notSupportedAdapter) ConfigureProcess(*exec.Cmd) (func() error, error) {
	return nil, errNotSupported
}

// Elevate fails only an actual sudo request: a request without sudo never
// fails in the elevation step, on any platform.
func (notSupportedAdapter) Elevate(_ context.Context, sudo bool, argv []string, _ string) ([]string, func(), []string, error) {
	if !sudo {
		return argv, func() {}, nil, nil
	}
	return argv, func() {}, nil, errNotSupported
}

func (notSupportedAdapter) CollectsSudoPassword() bool { return true }

func (notSupportedAdapter) PromptCandidates(func(string) string) ([]string, error) {
	return nil, errNotSupported
}

func (notSupportedAdapter) PromptArgv(string, string, string, func(string) string) ([]string, []string, bool) {
	return nil, nil, false
}
