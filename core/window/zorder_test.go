package window

import (
	"os"
	"strings"
	"testing"
)

func TestApprovalWindowIsTopmostForItsWholeLife(t *testing.T) {
	if got := topmostExStyle(0x100); got&wsExTopmost == 0 || got&0x100 == 0 {
		t.Fatalf("topmostExStyle(0x100) = %#x, want WS_EX_TOPMOST set and the old bits kept", got)
	}
	if zOrderInsertAfter != ^uintptr(0) { // HWND_TOPMOST
		t.Fatalf("zOrderInsertAfter = %#x, want HWND_TOPMOST (-1)", zOrderInsertAfter)
	}
	if zOrderFlags&swpNoZOrder != 0 {
		t.Fatalf("zOrderFlags %#x must not carry SWP_NOZORDER or topmost is ignored", zOrderFlags)
	}
}

func TestPresentNeverDropsTopmost(t *testing.T) {
	src, err := os.ReadFile("winui_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "hwndNoTopmost") {
		t.Fatal("winui_windows.go must never use HWND_NOTOPMOST")
	}
}

// TestWindowsSourcePinsTopmost pins how winui_windows.go uses the z-order
// values (no real window can run in tests): every SetWindowPos inserts after
// HWND_TOPMOST, nothing demotes it, and WS_EX_TOPMOST is written before the
// frame is measured.
func TestWindowsSourcePinsTopmost(t *testing.T) {
	b, err := os.ReadFile("winui_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, bad := range []string{"swpNoZOrder", "^uintptr(1)", "NOTOPMOST", "hwndNoTopmost"} {
		if strings.Contains(src, bad) {
			t.Fatalf("winui_windows.go must not contain %q", bad)
		}
	}
	calls := strings.Count(src, "procSetWindowPos.Call(")
	if n := strings.Count(src, "procSetWindowPos.Call(hwnd, zOrderInsertAfter,"); n != calls || calls < 2 {
		t.Fatalf("SetWindowPos calls=%d, topmost insert-after=%d; all must use zOrderInsertAfter", calls, n)
	}
	style := strings.Index(src, "exStyle = topmostExStyle(exStyle)")
	write := strings.Index(src, "procSetWindowLongPtrW.Call(hwnd, gwlExStyle, exStyle)")
	adjust := strings.Index(src, "procAdjustWindowRectEx.Call")
	if style < 0 || write < style || adjust < write {
		t.Fatal("SetFixedSize must set WS_EX_TOPMOST, write it, then call AdjustWindowRectEx")
	}
	if !strings.Contains(src, "zOrderFlags|swpNoActivate|swpFrameChanged") {
		t.Fatal("SetFixedSize must pass zOrderFlags (no SWP_NOZORDER)")
	}
}

// The lone ALT tap reaches whatever app is in front (it can put that app's
// menu bar in menu mode), so one window sends it at most once, even though
// Present retries bringToFront for about 4 s.
func TestAltTapIsSentAtMostOncePerWindow(t *testing.T) {
	var gate altTapGate
	if !gate.take() {
		t.Fatal("first take() = false, want true")
	}
	for i := 0; i < 20; i++ {
		if gate.take() {
			t.Fatalf("take() #%d = true, want false after the first", i+2)
		}
	}
}

func TestBringToFrontSendsAltOnlyThroughTheGate(t *testing.T) {
	b, err := os.ReadFile("winui_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if strings.Count(src, "procKeybdEvent.Call(") != 2 {
		t.Fatalf("want exactly one ALT down+up pair in winui_windows.go")
	}
	i := strings.Index(src, "procKeybdEvent.Call(vkMenu")
	gate := strings.LastIndex(src[:i], "alt.take()")
	if gate < 0 || i-gate > 200 {
		t.Fatal("the ALT key press must be guarded by alt.take() right before it")
	}
}
