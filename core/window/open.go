// Package window draws nod's approval window: embedded HTML in the system
// webview, no cgo. Linux and macOS use github.com/abemedia/go-webview
// (purego, verified embedded library); Windows uses github.com/jchv/go-webview2
// (pure Go COM binding to the preinstalled WebView2 runtime). It fails
// closed: any problem opening the window is ErrUnavailable and nothing is
// approved.
package window

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"testing"
)

// ErrUnavailable means the window could not be opened (missing runtime, no
// graphical session, native library failure). The message names what to
// install; callers map it to window_unavailable.
var ErrUnavailable = errors.New("the approval window could not be opened")

// Open shows the page and returns the human's answer. It is a variable so
// tests (core/internal/testguard) replace it with a fake: no test opens a
// real window.
//
// Threading: the native window must be created and run on the process main
// thread. go-webview locks the main goroutine to it at init, so Open must be
// called from the main goroutine (nod exec does; the cancel watcher only
// calls the thread-safe Dispatch/Terminate).
var Open = realOpen

// nativeWindow is the part of the webview the window uses. Each backend
// (backend_other.go, backend_windows.go) adapts its library to it.
type nativeWindow interface {
	Run()
	Terminate()
	Dispatch(f func())
	Destroy()
	SetTitle(title string)
	// SetFixedSize sets a non-resizable client area of w x h pixels.
	SetFixedSize(w, h int)
	SetHtml(html string)
	Bind(name string, f interface{}) error
}

const windowTitle = "nod · approve command"

// realOpen is the production opener.
func realOpen(ctx context.Context, p Page) (Result, error) {
	if testing.Testing() && os.Getenv("NOD_TEST_REAL_WINDOW") != "1" {
		return Result{}, fmt.Errorf("%w: refusing to open a real window inside a test binary", ErrUnavailable)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if !displayAvailable(runtime.GOOS, os.Getenv) {
		return Result{}, fmt.Errorf("%w: no graphical session (DISPLAY and WAYLAND_DISPLAY are empty). %s", ErrUnavailable, missingRuntimeHelp(runtime.GOOS))
	}
	create, cleanup, err := prepareBackend()
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	// Also on paths where open never creates the window (cleanup is idempotent).
	defer cleanup()
	return open(ctx, p, create)
}

// usesEmbeddedLibrary says whether the platform's backend loads the embedded,
// checksum-verified native library (Linux, macOS) or the system WebView2
// runtime (Windows: no bundled DLL, no Visual C++ runtime).
func usesEmbeddedLibrary(goos string) bool { return goos != "windows" }

// displayAvailable reports whether a graphical session can exist. Only Linux
// depends on environment variables; macOS and Windows always have one.
func displayAvailable(goos string, getenv func(string) string) bool {
	if goos != "linux" {
		return true
	}
	return getenv("DISPLAY") != "" || getenv("WAYLAND_DISPLAY") != ""
}

// missingRuntimeHelp names what to install when the system webview is absent.
func missingRuntimeHelp(goos string) string {
	switch goos {
	case "linux":
		return "install WebKitGTK 4.1 (webkit2gtk-4.1: Debian/Ubuntu libwebkit2gtk-4.1-0, Fedora webkit2gtk4.1, Arch webkit2gtk-4.1) and run nod in a graphical session"
	case "windows":
		return "install the Microsoft Edge WebView2 Runtime (https://developer.microsoft.com/microsoft-edge/webview2/)"
	case "darwin":
		return "the system WebKit could not be loaded; macOS needs a logged-in graphical session"
	}
	return "this platform has no approval window"
}

// safeCreate runs create and turns go-webview's panics (library not found,
// a missing symbol, window creation failure) into ErrUnavailable.
func safeCreate(create func() nativeWindow) (w nativeWindow, err error) {
	defer func() {
		if r := recover(); r != nil {
			w = nil
			err = fmt.Errorf("%w: %v. To fix: %s", ErrUnavailable, r, missingRuntimeHelp(runtime.GOOS))
		}
	}()
	w = create()
	if w == nil {
		return nil, fmt.Errorf("%w: the webview was not created. To fix: %s", ErrUnavailable, missingRuntimeHelp(runtime.GOOS))
	}
	return w, nil
}

// endLoop stops the UI loop after the binding has returned. go-webview
// resolves the page's promise from a goroutine once the bound function
// returns; terminating inside the binding lets Run return and Destroy run
// first, and the late resolve then hits a dead view (GTK CRITICAL
// "WEBKIT_IS_WEB_VIEW" on stderr). Two hops through the UI loop queue the
// terminate behind the resolve.
func endLoop(w nativeWindow) {
	w.Dispatch(func() { w.Dispatch(w.Terminate) })
}

// open runs one window: render, create, bind, run, destroy. Shutdown order:
// the cancel watcher is stopped and joined BEFORE Destroy, so no Dispatch or
// Terminate can reach a destroyed window; Destroy runs before Open returns,
// so the caller releases the window lock only once the window is gone.
func open(ctx context.Context, p Page, create func() nativeWindow) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	html, err := Render(p)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	w, err := safeCreate(create)
	if err != nil {
		return Result{}, err
	}
	defer w.Destroy()

	d := newDecision(len(p.Fields))
	// The approval travels only through this binding (never the URL or the
	// HTML). The result returned to the page never contains a value. No bound
	// function may return error: go-webview panics converting a nil error, so
	// the page gets "" on success and the message on failure.
	if err := w.Bind("nodApprove", func(values []string) string {
		if err := d.approve(values); err != nil {
			return err.Error()
		}
		endLoop(w)
		return ""
	}); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := w.Bind("nodDeny", func() {
		d.deny()
		endLoop(w)
	}); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	w.SetTitle(windowTitle)
	w.SetFixedSize(760, 720) // fixed size: tiling WMs (Hyprland) float it like a dialog
	w.SetHtml(html)
	// Windows only: bring the window to the front and give it the keyboard
	// focus (the process starts from a background agent, so the OS would
	// otherwise leave it behind other windows).
	if pr, ok := w.(interface{ Present() }); ok {
		pr.Present()
	}

	stop := make(chan struct{})
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		select {
		case <-ctx.Done():
			// Dispatch queues the terminate on the UI thread, so it also
			// works when it fires before the loop starts.
			w.Dispatch(w.Terminate)
		case <-stop:
		}
	}()
	w.Run()
	close(stop)
	<-joined

	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	// Closing the window without answering is a denial (zero Result).
	return d.result(), nil
}
