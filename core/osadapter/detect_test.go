package osadapter

import (
	"errors"
	"runtime"
	"testing"
)

// osRelease returns a reader that answers with s.
func osRelease(s string) func() (string, error) {
	return func() (string, error) { return s, nil }
}

// unreadableOSRelease returns a reader that fails, as when /proc is not
// available.
func unreadableOSRelease() func() (string, error) {
	return func() (string, error) { return "", errors.New("/proc not readable") }
}

// S1: the platform is detected once; WSL is a Linux whose kernel release
// contains "microsoft", case-insensitively, and an unreadable release stays
// linux.
func TestDetect(t *testing.T) {
	cases := []struct {
		name string
		goos string
		read func(*testing.T) func() (string, error)
		want Platform
	}{
		{"linux", "linux", func(*testing.T) func() (string, error) { return osRelease("6.12.9-arch1-1") }, PlatformLinux},
		{"wsl lowercase", "linux", func(*testing.T) func() (string, error) { return osRelease("5.15.167.4-microsoft-standard-wsl2") }, PlatformWSL},
		{"wsl mixed case", "linux", func(*testing.T) func() (string, error) { return osRelease("6.6.0-Microsoft-standard") }, PlatformWSL},
		{"wsl uppercase", "linux", func(*testing.T) func() (string, error) { return osRelease("5.10.16.3-MICROSOFT-Windows-NT") }, PlatformWSL},
		{"unreadable osrelease stays linux", "linux", func(*testing.T) func() (string, error) { return unreadableOSRelease() }, PlatformLinux},
		{"darwin", "darwin", func(t *testing.T) func() (string, error) {
			t.Helper()
			return func() (string, error) { t.Fatal("osrelease must not be read off darwin"); return "", nil }
		}, PlatformDarwin},
		{"windows", "windows", func(t *testing.T) func() (string, error) {
			t.Helper()
			return func() (string, error) { t.Fatal("osrelease must not be read off windows"); return "", nil }
		}, PlatformWindows},
	}
	for _, c := range cases {
		if got := Detect(c.goos, c.read(t)); got != c.want {
			t.Errorf("%s: Detect = %q, want %q", c.name, got, c.want)
		}
	}
}

// S1: the detected platform selects exactly one adapter.
func TestCurrentMatchesDetectedPlatform(t *testing.T) {
	if got, want := Current().Platform(), Detect(runtime.GOOS, ReadOSRelease); got != want {
		t.Errorf("Current() serves %q, detection says %q", got, want)
	}
}
