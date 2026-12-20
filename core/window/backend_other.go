//go:build !windows

package window

import (
	webview "github.com/abemedia/go-webview"
)

// prepareBackend extracts and verifies the embedded libwebview and returns
// the creator of the window. cleanup restores the loader environment.
func prepareBackend() (create func() nativeWindow, cleanup func(), err error) {
	restore, err := prepareNativeLibrary()
	if err != nil {
		return nil, nil, err
	}
	// go-webview loads the library inside its first New; restore right after
	// (also on a panic) so the approved command never inherits the loader env.
	return func() nativeWindow {
		defer restore()
		w := webview.New(false)
		if w == nil {
			return nil
		}
		return goWebview{w}
	}, restore, nil
}

// goWebview adapts go-webview to nativeWindow.
type goWebview struct{ webview.WebView }

func (g goWebview) SetFixedSize(w, h int) { g.SetSize(w, h, webview.HintFixed) }
