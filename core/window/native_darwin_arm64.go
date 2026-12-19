//go:build darwin && arm64

package window

import _ "embed"

//go:embed native/darwin_arm64/libwebview.dylib
var embeddedLibrary []byte

func platformLibrary() nativeLibrary {
	return nativeLibrary{name: "libwebview.dylib", sha256: "834d3c077510f9257a6ebf75e0def996566351472e27661267fa26c4f67532e8", data: embeddedLibrary}
}
