//go:build windows && arm64

package window

import _ "embed"

//go:embed native/windows_arm64/webview.dll
var embeddedLibrary []byte

func platformLibrary() nativeLibrary {
	return nativeLibrary{name: "webview.dll", sha256: "8a0d225ee40a61166398bdd1147d6f48484f0eada7f426ced22b0a819976aebf", data: embeddedLibrary}
}
