//go:build !((darwin || linux || windows) && (amd64 || arm64))

package window

// platformLibrary: no embedded library for this platform, so the window is
// unavailable (fail closed).
func platformLibrary() nativeLibrary { return nativeLibrary{} }
