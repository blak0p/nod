//go:build windows

package window

import (
	"fmt"
	"os"
	"reflect"
	"syscall"
	"time"
	"unsafe"

	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

var (
	user32                 = windows.NewLazySystemDLL("user32.dll")
	procDestroyWindow      = user32.NewProc("DestroyWindow")
	procShowWindow         = user32.NewProc("ShowWindow")
	procIsIconic           = user32.NewProc("IsIconic")
	procSetForegroundWin   = user32.NewProc("SetForegroundWindow")
	procGetForegroundWin   = user32.NewProc("GetForegroundWindow")
	procBringWindowToTop   = user32.NewProc("BringWindowToTop")
	procSetFocus           = user32.NewProc("SetFocus")
	procSetWindowPos       = user32.NewProc("SetWindowPos")
	procGetWindowThreadPID = user32.NewProc("GetWindowThreadProcessId")
	procAttachThreadInput  = user32.NewProc("AttachThreadInput")
	procKeybdEvent         = user32.NewProc("keybd_event")
	procFlashWindowEx      = user32.NewProc("FlashWindowEx")
	procMonitorFromWindow  = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW    = user32.NewProc("GetMonitorInfoW")
	procAdjustWindowRectEx = user32.NewProc("AdjustWindowRectEx")
	procGetWindowLongPtrW  = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW  = user32.NewProc("SetWindowLongPtrW")
)

const (
	swShow           = 5
	swRestore        = 9
	swpNoSize        = 0x0001
	swpNoMove        = 0x0002
	swpNoActivate    = 0x0010
	swpFrameChanged  = 0x0020
	monitorNearest   = 2
	gwlStyle         = ^uintptr(15) // -16
	gwlExStyle       = ^uintptr(19) // -20
	wsMaximizeBox    = 0x00010000
	wsThickFrame     = 0x00040000
	vkMenu           = 0x12
	keyeventfKeyUp   = 0x2
	flashwAll        = 0x3
	flashwTimerNoFg  = 0xC
	moveFocusProgram = 0 // COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC
)

type monitorInfo struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

type flashInfo struct {
	Size    uint32
	Hwnd    uintptr
	Flags   uint32
	Count   uint32
	Timeout uint32
}

// winWebview adapts go-webview2 to nativeWindow.
type winWebview struct{ webview.WebView }

func (w winWebview) hwnd() uintptr { return uintptr(w.Window()) }

// SetFixedSize makes the window non-resizable (no maximize box, no sizing
// frame), sizes it to the client area and clamps it to the work area of its
// monitor, centered. The page scrolls when the client area shrinks.
func (w winWebview) SetFixedSize(width, height int) {
	hwnd := w.hwnd()
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlStyle)
	exStyle, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	style &^= wsMaximizeBox | wsThickFrame
	procSetWindowLongPtrW.Call(hwnd, gwlStyle, style)
	// Topmost from creation to close: it overlaps every other window even
	// when Windows refuses SetForegroundWindow (foreground lock).
	exStyle = topmostExStyle(exStyle)
	procSetWindowLongPtrW.Call(hwnd, gwlExStyle, exStyle)

	frame := rect{0, 0, int32(width), int32(height)}
	procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&frame)), style, 0, exStyle)
	frameW := (frame.Right - frame.Left) - int32(width)
	frameH := (frame.Bottom - frame.Top) - int32(height)

	var work rect
	mon, _, _ := procMonitorFromWindow.Call(hwnd, monitorNearest)
	mi := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
		work = mi.Work
	} else {
		work = rect{0, 0, int32(width) + frameW, int32(height) + frameH} // no monitor info: keep the size
	}
	x, y, ow, oh := fitWindow(int32(width), int32(height), frameW, frameH, work)
	procSetWindowPos.Call(hwnd, zOrderInsertAfter, uintptr(x), uintptr(y), uintptr(ow), uintptr(oh), zOrderFlags|swpNoActivate|swpFrameChanged)
}

// debugWindow reports (on stderr, never stdout) which foreground step worked
// when NOD_DEBUG_WINDOW=1, to diagnose the window order on a real desktop.
func debugWindow(format string, args ...any) {
	if os.Getenv("NOD_DEBUG_WINDOW") == "" {
		return
	}
	fmt.Fprintf(os.Stderr, "nod window: "+format+"\n", args...)
}

// Present brings the window to the front and gives the webview the keyboard
// focus so Deny has the initial focus and Esc works. It must be called before
// Run: it makes one attempt now and then keeps trying from inside the message
// loop (the WebView2 controller is created asynchronously and takes the focus
// and the foreground back while it starts), until the window is in front or
// about 4 s have passed.
func (w winWebview) Present() {
	hwnd := w.hwnd()
	if hwnd == 0 {
		return
	}
	keepTopmost(hwnd)
	alt := &altTapGate{} // touched only on the UI thread (here and in Dispatch)
	w.bringToFront(hwnd, alt)
	w.focusWebview(hwnd)
	go func() {
		for i := 0; i < 20; i++ {
			time.Sleep(200 * time.Millisecond)
			done := make(chan bool, 1)
			w.Dispatch(func() {
				ok := foreground(hwnd)
				if !ok {
					w.bringToFront(hwnd, alt)
					ok = foreground(hwnd)
				}
				w.focusWebview(hwnd)
				done <- ok
			})
			select {
			case ok := <-done:
				if ok && i >= 4 { // keep checking ~1 s after the page loads
					return
				}
			case <-time.After(time.Second):
				return // the loop has ended
			}
		}
	}()
}

// bringToFront makes hwnd the foreground window. Windows only lets the
// foreground process (or one it started and allowed) do that, so it tries, in
// order: plain SetForegroundWindow; the same attached to the input queue of
// the foreground thread (lifts the lock); SetForegroundWindow again with the
// window already topmost (it is never demoted); and finally a
// synthetic ALT key press, the well-known way to release the foreground lock
// (it reaches the foreground app as a lone Alt tap, which at most highlights
// its menu bar; it is used only when everything else failed, and at most once
// per window, gated by alt). If the window
// still cannot take the front it stays visible because it is topmost, and it
// flashes its taskbar button.
func (w winWebview) bringToFront(hwnd uintptr, alt *altTapGate) {
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else {
		procShowWindow.Call(hwnd, swShow)
	}
	if foreground(hwnd) {
		debugWindow("already foreground")
		return
	}
	if w.attachedForeground(hwnd) {
		debugWindow("foreground via AttachThreadInput")
		return
	}
	keepTopmost(hwnd)
	procSetForegroundWin.Call(hwnd)
	if foreground(hwnd) {
		debugWindow("foreground while topmost")
		return
	}
	// Lone ALT tap (down + up) to release the foreground lock, once.
	if alt.take() {
		procKeybdEvent.Call(vkMenu, 0, 0, 0)
		procKeybdEvent.Call(vkMenu, 0, keyeventfKeyUp, 0)
		if w.attachedForeground(hwnd) {
			debugWindow("foreground via ALT key + AttachThreadInput")
			return
		}
	}
	debugWindow("could not take the foreground; flashing the taskbar button (foreground is %#x)", currentForeground())
	fi := flashInfo{Hwnd: hwnd, Flags: flashwAll | flashwTimerNoFg}
	fi.Size = uint32(unsafe.Sizeof(fi))
	procFlashWindowEx.Call(uintptr(unsafe.Pointer(&fi)))
}

// keepTopmost (re)asserts HWND_TOPMOST without moving, resizing or
// activating. Nothing in this package ever demotes the window.
func keepTopmost(hwnd uintptr) {
	procSetWindowPos.Call(hwnd, zOrderInsertAfter, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

func currentForeground() uintptr {
	fg, _, _ := procGetForegroundWin.Call()
	return fg
}

// attachedForeground shares the input queue of the foreground window's
// thread while it raises, activates and focuses hwnd, then detaches.
func (w winWebview) attachedForeground(hwnd uintptr) bool {
	cur := uintptr(windows.GetCurrentThreadId())
	fgThread := uintptr(0)
	if fg := currentForeground(); fg != 0 {
		fgThread, _, _ = procGetWindowThreadPID.Call(fg, 0)
	}
	attached := false
	if fgThread != 0 && fgThread != cur {
		r, _, _ := procAttachThreadInput.Call(cur, fgThread, 1)
		attached = r != 0
	}
	procShowWindow.Call(hwnd, swShow)
	procBringWindowToTop.Call(hwnd)
	procSetForegroundWin.Call(hwnd)
	procSetFocus.Call(hwnd)
	if attached {
		procAttachThreadInput.Call(cur, fgThread, 0)
	}
	return foreground(hwnd)
}

func foreground(hwnd uintptr) bool { return currentForeground() == hwnd }

// focusWebview moves the keyboard focus into the WebView2 content (page JS
// then focuses Deny); without access to the chromium it focuses the window.
func (w winWebview) focusWebview(hwnd uintptr) {
	if ch := chromiumOf(w.WebView); ch != nil {
		ch.Focus()
		return
	}
	procSetFocus.Call(hwnd)
}

// Destroy closes the WebView2 controller (so msedgewebview2 does not outlive
// the window while the approved command runs) and destroys the window now.
// go-webview2's own Destroy only posts WM_CLOSE, which nobody handles once Run
// has returned. Called on the UI thread.
func (w winWebview) Destroy() {
	if ch := chromiumOf(w.WebView); ch != nil {
		closeController(ch)
	}
	procDestroyWindow.Call(w.hwnd())
}

// chromiumOf digs the *edge.Chromium out of go-webview2's private state. The
// module is pinned in go.mod; every step is checked and any mismatch returns
// nil so the callers degrade to plain Win32 behavior.
func chromiumOf(wv webview.WebView) (ch *edge.Chromium) {
	defer func() {
		if recover() != nil {
			ch = nil
		}
	}()
	v := reflect.ValueOf(wv)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return nil
	}
	f := v.Elem().FieldByName("browser")
	if !f.IsValid() || f.Kind() != reflect.Interface || f.IsNil() {
		return nil
	}
	e := f.Elem()
	if e.Type() != reflect.TypeOf((*edge.Chromium)(nil)) {
		return nil
	}
	return (*edge.Chromium)(e.UnsafePointer())
}

// closeController calls ICoreWebView2Controller::Close through the COM
// vtable of Chromium's private controller field (the slot is looked up by
// name in the vtable struct, not hard-coded).
func closeController(ch *edge.Chromium) {
	defer func() { _ = recover() }()
	c := reflect.ValueOf(ch).Elem().FieldByName("controller")
	if !c.IsValid() || c.Kind() != reflect.Pointer || c.IsNil() {
		return
	}
	vf := c.Elem().FieldByName("vtbl")
	if !vf.IsValid() || vf.Kind() != reflect.Pointer || vf.IsNil() {
		return
	}
	closeField, ok := vf.Type().Elem().FieldByName("Close")
	if !ok || closeField.Type.Kind() != reflect.Uintptr {
		return
	}
	proc := *(*uintptr)(unsafe.Add(vf.UnsafePointer(), closeField.Offset))
	if proc == 0 {
		return
	}
	syscall.SyscallN(proc, uintptr(c.UnsafePointer()))
}
