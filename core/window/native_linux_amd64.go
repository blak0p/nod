//go:build linux && amd64

package window

import _ "embed"

//go:embed native/linux_amd64/libwebview.so
var embeddedLibrary []byte

func platformLibrary() nativeLibrary {
	return nativeLibrary{name: "libwebview.so", sha256: "0776fa4ab6939050cacf5b518244201b83fc314c85eee51852f9393e75c0ea8a", data: embeddedLibrary}
}
