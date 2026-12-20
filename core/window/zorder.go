package window

// Z-order of the approval window. On Windows the window is topmost for its
// whole life: SetForegroundWindow is refused for a process that was started
// by another app (foreground lock), and only a topmost window still overlaps
// the app in front. The values live here, without a build tag, so the rule is
// testable on every OS.
const (
	wsExTopmost   = 0x00000008
	swpNoZOrder   = 0x0004
	hwndTopmostID = ^uintptr(0) // (HWND)-1

	// zOrderInsertAfter and zOrderFlags are the SetWindowPos arguments that
	// place and keep the window topmost (no SWP_NOZORDER, which would ignore
	// the insert-after handle).
	zOrderInsertAfter = hwndTopmostID
	zOrderFlags       = 0
)

// topmostExStyle returns the extended window style with WS_EX_TOPMOST set.
func topmostExStyle(ex uintptr) uintptr { return ex | wsExTopmost }
