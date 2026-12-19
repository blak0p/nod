//go:build linux && arm64

package window

import _ "embed"

//go:embed native/linux_arm64/libwebview.so
var embeddedLibrary []byte

func platformLibrary() nativeLibrary {
	return nativeLibrary{name: "libwebview.so", sha256: "955c28b6e218f18ad6744630ab6655c2786b34df51edc9b560b78fb45573f61d", data: embeddedLibrary}
}
