# Input protection in the approval window (S12)

Read-only research, 2026-12-18. The window is a system webview with a masked
`<input type=password>` (S7). Question: what does each OS give that field
against other processes? Nothing here was tested on macOS or Windows.

## macOS: Secure Event Input and WKWebView

**Answer: the app does not have to call `EnableSecureEventInput`. WebKit calls
it when a password field has focus.** (Checked in WebKit's source, not in an
Apple doc page.)

- `WebViewImpl::updateSecureInputState()` calls `EnableSecureEventInput()` when
  the page is the key window, focused, and `editorState().isInPasswordField` is
  true; it calls `DisableSecureEventInput()` otherwise. It also restricts input
  sources to Roman ones for the field.
  Source: https://github.com/WebKit/WebKit/blob/main/Source/WebKit/UIProcess/mac/WebViewImpl.mm
  (function `updateSecureInputState`).
- Apple describes the mechanism: `EnableSecureEventInput` "provides a means for
  a process to protect sensitive data from being intercepted by other
  processes", and Cocoa text fields meant for passwords (`NSSecureTextField`)
  "work properly to secure keyboard events only when necessary". While any
  process has it enabled, keyboard events are not passed to other
  keyboard-intercept processes.
  Source: https://developer.apple.com/library/archive/technotes/tn2150/_index.html
  (TN2150, marked "no longer being updated").
- Limits: it protects keyboard events only (event taps, global key monitors).
  It does not stop screen capture, accessibility reads or synthetic events by a
  process the user has granted Accessibility/Screen Recording. It is on only
  while the password field is focused and the window is key. Whether the
  `webview` library's WKWebView behaves like WebKit's own view (focus, key
  window) is unverified: needs a macOS run.

## Windows: UIPI and integrity levels

**Answer: they protect a higher-integrity window from lower-integrity
processes. They do nothing against another process at the same integrity
level.** The nod window runs as the normal user (medium integrity), so any
other medium-integrity process of the same user is on equal terms.

- Integrity levels: low, medium, high, system. Standard users get medium,
  elevated users high; processes you start get your level. MIC lets a lower
  level be denied write access to higher objects.
  Source: https://learn.microsoft.com/en-us/windows/win32/secauthz/mandatory-integrity-control
- `SendInput`: "Applications are permitted to inject input only into
  applications that are at an equal or lesser integrity level." Equal is
  allowed, so a same-level process can type into or click the nod window. It
  fails silently when blocked by UIPI.
  Source: https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-sendinput
- Keyboard hooks (`SetWindowsHookEx`) and reading window content (`WM_GETTEXT`,
  screenshots): also UIPI-governed (lower cannot reach higher, equal can).
  This part is general Windows knowledge: I did not find a Microsoft page
  stating it in the pages read. Treat as likely, not verified.
- WebView2: the host process is the user's token at medium. Edge's renderer
  children are sandboxed, but the window and its input belong to the host, so
  UIPI gives no extra protection from other medium processes.
- Optional mitigation to evaluate later, not done: `SetWindowDisplayAffinity`
  with `WDA_EXCLUDEFROMCAPTURE` (Windows 10 2004+) hides the window from
  screen capture. It does not stop hooks or injected input.
  Source: https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-setwindowdisplayaffinity

## What it means for nod

Both OSes protect against a process with less privilege, not against another
process of the same user. That matches the declared threat model (accidental
leak by an honest agent, not a malicious one). The reading gates (cooldown,
scroll, no Enter-to-approve) are the defence that works the same on every OS.
