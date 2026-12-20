package window

import "path/filepath"

// webview2UserDataDir is where the WebView2 runtime keeps its profile. The
// default would be a "<exe>.WebView2" folder next to nod.exe, which may be
// read-only or shared; a user-only folder under the cache directory is used.
func webview2UserDataDir(cacheDir string) string {
	return filepath.Join(cacheDir, "nod", "webview2")
}

// rect is a Win32 RECT (also the shape of a monitor work area).
type rect struct{ Left, Top, Right, Bottom int32 }

// fitWindow returns the outer size and position of a window whose client area
// should be clientW x clientH: the outer size is clamped to the work area
// (screen minus taskbar) and the window is centered inside it. Pure.
func fitWindow(clientW, clientH, frameW, frameH int32, work rect) (x, y, w, h int32) {
	w, h = clientW+frameW, clientH+frameH
	if aw := work.Right - work.Left; w > aw {
		w = aw
	}
	if ah := work.Bottom - work.Top; h > ah {
		h = ah
	}
	x = work.Left + (work.Right-work.Left-w)/2
	y = work.Top + (work.Bottom-work.Top-h)/2
	return
}
