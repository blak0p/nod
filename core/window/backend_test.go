package window

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"
)

// Windows talks to the system WebView2 runtime; Linux and macOS load the
// embedded, verified libwebview. Pure selection logic, runs everywhere.
func TestBackendSelectionByPlatform(t *testing.T) {
	for goos, want := range map[string]bool{"linux": true, "darwin": true, "windows": false} {
		if got := usesEmbeddedLibrary(goos); got != want {
			t.Errorf("usesEmbeddedLibrary(%q) = %v, want %v", goos, got, want)
		}
	}
	// The platform that embeds a library must actually have one; Windows must not.
	if lib := platformLibrary(); usesEmbeddedLibrary(runtime.GOOS) && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") && lib.data == nil {
		t.Errorf("%s/%s should embed a verified library", runtime.GOOS, runtime.GOARCH)
	} else if !usesEmbeddedLibrary(runtime.GOOS) && lib.data != nil {
		t.Errorf("windows must not embed a native library")
	}
}

func TestWebView2UserDataDirIsUnderNodCache(t *testing.T) {
	got := webview2UserDataDir(filepath.Join("cache", "root"))
	if want := filepath.Join("cache", "root", "nod", "webview2"); got != want {
		t.Fatalf("webview2UserDataDir = %q, want %q", got, want)
	}
}

func TestPermCheckAppliesOnlyWhereModeBitsAreReal(t *testing.T) {
	for goos, want := range map[string]bool{"linux": true, "darwin": true, "windows": false} {
		if got := permCheckApplies(goos); got != want {
			t.Errorf("permCheckApplies(%q) = %v, want %v", goos, got, want)
		}
	}
}

// presenter windows are brought to the front and focused right before the
// loop starts, after the page is set.
func TestOpenPresentsWindowBeforeRun(t *testing.T) {
	f := newFakeNative()
	p := &presentingNative{fakeNative: f}
	f.onRun = func(f *fakeNative) { p.deny() }
	if _, err := open(context.Background(), samplePage(), func() nativeWindow { return p }); err != nil {
		t.Fatal(err)
	}
	if len(f.events) < 2 {
		t.Fatalf("events = %v", f.events)
	}
	pi, ri := -1, -1
	for i, e := range f.events {
		if e == "present" && pi < 0 {
			pi = i
		}
		if e == "run" && ri < 0 {
			ri = i
		}
	}
	if pi < 0 || ri < 0 || pi > ri || f.html == "" {
		t.Fatalf("present must come after the page is set and before run; events = %v", f.events)
	}
}

type presentingNative struct{ *fakeNative }

func (p *presentingNative) Present() { p.log("present") }

func TestFitWindowClampsToWorkAreaAndCenters(t *testing.T) {
	// 1280x800 screen with a 48 px taskbar: work area 1280x752.
	work := rect{0, 0, 1280, 752}
	x, y, w, h := fitWindow(760, 720, 16, 39, work)
	if w != 776 || h != 752 || x != 252 || y != 0 {
		t.Fatalf("clamped = %d,%d %dx%d, want 252,0 776x752", x, y, w, h)
	}
	// Plenty of room: size kept, centered in an offset work area.
	x, y, w, h = fitWindow(760, 720, 16, 39, rect{100, 50, 2100, 1250})
	if w != 776 || h != 759 || x != 712 || y != 270 {
		t.Fatalf("roomy = %d,%d %dx%d, want 712,270 776x759", x, y, w, h)
	}
	// Narrower than the window too.
	_, _, w, h = fitWindow(760, 720, 16, 39, rect{0, 0, 600, 500})
	if w != 600 || h != 500 {
		t.Fatalf("tiny = %dx%d, want 600x500", w, h)
	}
}
