//go:build darwin && amd64

package window

import _ "embed"

//go:embed native/darwin_amd64/libwebview.dylib
var embeddedLibrary []byte

func platformLibrary() nativeLibrary {
	return nativeLibrary{name: "libwebview.dylib", sha256: "5fae8f91b0a9ec94386753f302ba67b41322a0f4a3bf47fcb9c73f787234bb9f", data: embeddedLibrary}
}
