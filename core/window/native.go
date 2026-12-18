package window

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

// The native webview library (webview/webview built by go-webview) is
// embedded per platform from core/window/native (copied byte for byte from
// github.com/abemedia/go-webview's embedded/ directory at the version pinned
// in go.mod; native/SHA256SUMS lists the digests and docs/architecture.md
// says how to re-verify). It is NOT loaded through go-webview/embedded,
// whose init writes the library to a world-writable temp directory at every
// program start. Here the library is written, only when needed, to a
// user-only directory and its SHA-256 is checked against the digest compiled
// into the binary before go-webview dlopens it.

// nativeLibrary is the embedded library of this platform: set by the
// native_<os>_<arch>.go files; nil on a platform without one.
type nativeLibrary struct {
	name   string
	sha256 string // hex digest the embedded bytes must have
	data   []byte
}

// prepareNativeLibrary extracts and verifies the library, then makes sure
// go-webview loads exactly that file. Call restore once the webview has been
// created: the approved command inherits nod's environment, so nothing nod
// set for the loader may leak into it. A failure is reported as the reason
// the window is unavailable.
//
// Linux and macOS: go-webview loads $WEBVIEW_PATH/<name> by absolute path,
// so WEBVIEW_PATH is set only until restore. Windows: go-webview loads
// "webview.dll" by bare name, which the DLL search order would look up in
// the current directory (the agent's project) too; preloadLibrary loads the
// verified file by absolute path first, and Windows then reuses that module
// for the bare name without searching.
func prepareNativeLibrary() (restore func(), err error) {
	lib := platformLibrary()
	if lib.data == nil {
		return nil, fmt.Errorf("no embedded webview library for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return nil, fmt.Errorf("no user cache directory for the webview library: %v", err)
	}
	dir, err := extractLibrary(lib, filepath.Join(base, "nod"))
	if err != nil {
		return nil, err
	}
	if runtime.GOOS == "windows" {
		if err := preloadLibrary(filepath.Join(dir, lib.name)); err != nil {
			return nil, fmt.Errorf("loading the verified webview library: %v", err)
		}
		return func() {}, nil
	}
	old, had := os.LookupEnv("WEBVIEW_PATH")
	if err := os.Setenv("WEBVIEW_PATH", dir); err != nil {
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if had {
				os.Setenv("WEBVIEW_PATH", old)
			} else {
				os.Unsetenv("WEBVIEW_PATH")
			}
		})
	}, nil
}

// extractLibrary verifies lib against its digest and makes sure
// <root>/webview-<digest prefix>/<name> holds exactly those bytes, in a
// directory only the user can write. An existing file with another digest is
// replaced atomically. It returns the directory.
func extractLibrary(lib nativeLibrary, root string) (string, error) {
	sum := sha256.Sum256(lib.data)
	if got := hex.EncodeToString(sum[:]); got != lib.sha256 {
		return "", fmt.Errorf("embedded webview library %s fails its checksum (%s, want %s)", lib.name, got, lib.sha256)
	}
	dir := filepath.Join(root, "webview-"+lib.sha256[:16])
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("cannot create %s: %v", dir, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dir)
		if err != nil {
			return "", err
		}
		if info.Mode().Perm()&0o022 != 0 {
			return "", fmt.Errorf("%s is writable by others (mode %v); refusing to load a library from it", dir, info.Mode().Perm())
		}
	}
	file := filepath.Join(dir, lib.name)
	if existing, err := os.ReadFile(file); err == nil {
		have := sha256.Sum256(existing)
		if hex.EncodeToString(have[:]) == lib.sha256 {
			return dir, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(lib.data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmpName)
		return "", fmt.Errorf("cannot write the webview library: %v %v", werr, cerr)
	}
	if err := os.Chmod(tmpName, 0o700); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, file); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	return dir, nil
}
