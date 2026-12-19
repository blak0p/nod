package window

import (
	"context"
	"errors"
	"testing"
)

func TestDisplayAvailable(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if displayAvailable("linux", env(nil)) {
		t.Error("linux without DISPLAY or WAYLAND_DISPLAY must be unavailable")
	}
	if !displayAvailable("linux", env(map[string]string{"WAYLAND_DISPLAY": "wayland-1"})) {
		t.Error("linux with WAYLAND_DISPLAY must be available")
	}
	if !displayAvailable("linux", env(map[string]string{"DISPLAY": ":0"})) {
		t.Error("linux with DISPLAY must be available")
	}
	if !displayAvailable("windows", env(nil)) || !displayAvailable("darwin", env(nil)) {
		t.Error("windows and darwin need no display variable")
	}
}

func TestMissingRuntimeMessageNamesWhatToInstall(t *testing.T) {
	for goos, want := range map[string]string{
		"linux":   "webkit2gtk-4.1",
		"windows": "WebView2",
		"darwin":  "WebKit",
	} {
		if msg := missingRuntimeHelp(goos); !contains(msg, want) {
			t.Errorf("%s help %q lacks %q", goos, msg, want)
		}
	}
}

func TestSafeCreateTurnsPanicIntoUnavailable(t *testing.T) {
	_, err := safeCreate(func() nativeWindow {
		panic("webview: failed to load native library: libwebkit2gtk-4.1.so.0: cannot open shared object file")
	})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if !contains(err.Error(), "libwebkit2gtk-4.1.so.0") || !contains(err.Error(), "install") {
		t.Fatalf("err %q must name the failure and what to install", err)
	}
}

func TestRealOpenRefusesInsideTestBinary(t *testing.T) {
	t.Setenv("NOD_TEST_REAL_WINDOW", "")
	_, err := realOpen(context.Background(), samplePage())
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}

func TestOpenAlreadyCancelledNeverOpens(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := open(ctx, samplePage(), func() nativeWindow { t.Fatal("window created for a cancelled context"); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
