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
