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

// altTapGate lets one approval window send the synthetic ALT tap (the
// foreground-lock release) at most once. The tap reaches whatever app is in
// front, so repeating it on every retry would keep toggling that app's menu
// mode while the user types there. Only the window's UI thread uses it.
type altTapGate struct{ used bool }

// take reports whether the tap may be sent now, and spends it.
func (g *altTapGate) take() bool {
	if g.used {
		return false
	}
	g.used = true
	return true
}
