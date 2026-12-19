//go:build windows && amd64

package window

import _ "embed"

//go:embed native/windows_amd64/webview.dll
var embeddedLibrary []byte

func platformLibrary() nativeLibrary {
	return nativeLibrary{name: "webview.dll", sha256: "2709ebb7a4a8b8550f246e9e61e39172545ec3aca66ff6cf01b4a4618dc7a68d", data: embeddedLibrary}
}
