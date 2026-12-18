//go:build !windows

package window

// preloadLibrary is only needed on Windows: elsewhere go-webview loads the
// verified library by absolute path through WEBVIEW_PATH.
func preloadLibrary(string) error { return nil }
