//go:build windows

package window

import (
	"fmt"
	"os"
	"runtime"

	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// Windows backend: github.com/jchv/go-webview2, a pure-Go COM binding to the
// WebView2 runtime that Windows 11 ships (and Windows 10 gets with Edge). No
// cgo, no bundled DLL on disk, no Visual C++ runtime: its small
// WebView2Loader.dll is loaded from memory by go-winloader.

func init() {
	// The window and its message loop must live on one OS thread, the main
	// one: init runs on the main goroutine.
	runtime.LockOSThread()
}

// prepareBackend checks that the WebView2 runtime is installed and returns
// the creator of the window.
func prepareBackend() (create func() nativeWindow, cleanup func(), err error) {
	// go-webview2 first tries LoadLibrary("WebView2Loader"), which the default
	// search order would also look up in the current directory (the agent's
	// project) and PATH. Restrict the process default to System32 so that
	// lookup fails and the loader embedded in the binary is used instead.
	if err := windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32); err != nil {
		return nil, nil, fmt.Errorf("cannot restrict the DLL search path: %v", err)
	}
	version, err := webviewloader.GetInstalledVersion()
	if err != nil {
		return nil, nil, fmt.Errorf("cannot query the WebView2 runtime: %v. To fix: %s", err, missingRuntimeHelp("windows"))
	}
	if version == "" {
		return nil, nil, fmt.Errorf("the WebView2 runtime is not installed. To fix: %s", missingRuntimeHelp("windows"))
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return nil, nil, fmt.Errorf("no user cache directory for the WebView2 profile: %v", err)
	}
	dataDir := webview2UserDataDir(base)
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("cannot create %s: %v", dataDir, err)
	}
	// go-webview2 calls log.Fatal (process exit, no JSON answer) when the
	// runtime exists but creating the environment fails; a profile directory
	// that cannot be written is the usual cause, so refuse it up front.
	probe, err := os.CreateTemp(dataDir, ".probe-*")
	if err != nil {
		return nil, nil, fmt.Errorf("the WebView2 profile directory %s is not writable: %v", dataDir, err)
	}
	probe.Close()
	os.Remove(probe.Name())
	return func() nativeWindow {
		w := webview.NewWithOptions(webview.WebViewOptions{
			DataPath:  dataDir,
			AutoFocus: true,
			WindowOptions: webview.WindowOptions{
				Title:  windowTitle,
				Width:  760,
				Height: 720,
				Center: true, // SetFixedSize re-centers inside the work area
			},
		})
		if w == nil {
			return nil
		}
		return winWebview{w}
	}, func() {}, nil
}
