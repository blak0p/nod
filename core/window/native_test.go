package window

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEmbeddedLibraryMatchesPinnedDigest(t *testing.T) {
	lib := platformLibrary()
	if lib.data == nil {
		t.Skipf("no embedded library for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	sum := sha256.Sum256(lib.data)
	if got := hex.EncodeToString(sum[:]); got != lib.sha256 {
		t.Fatalf("embedded %s digest %s, pinned %s", lib.name, got, lib.sha256)
	}
	// native/SHA256SUMS is the reviewed list; the pinned digest must be in it.
	sums, err := os.ReadFile(filepath.Join("native", "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sums), lib.sha256+"  ") {
		t.Fatalf("digest %s of %s is not listed in native/SHA256SUMS", lib.sha256, lib.name)
	}
}

func TestExtractLibraryVerifiesAndReplaces(t *testing.T) {
	data := []byte("pretend library")
	sum := sha256.Sum256(data)
	lib := nativeLibrary{name: "libx.so", sha256: hex.EncodeToString(sum[:]), data: data}
	root := t.TempDir()

	dir, err := extractLibrary(lib, root)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, lib.name)
	got, _ := os.ReadFile(file)
	if string(got) != string(data) {
		t.Fatal("extracted bytes differ")
	}
	// A tampered file is replaced.
	if err := os.WriteFile(file, []byte("evil"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := extractLibrary(lib, root); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(file)
	if string(got) != string(data) {
		t.Fatal("a tampered library was not replaced")
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(dir); info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("directory mode %v is not user-only", info.Mode().Perm())
		}
	}
}

func TestExtractLibraryRefusesBadDigestAndOpenDirectory(t *testing.T) {
	lib := nativeLibrary{name: "libx.so", sha256: strings.Repeat("0", 64), data: []byte("x")}
	if _, err := extractLibrary(lib, t.TempDir()); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v, want a checksum failure", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	data := []byte("y")
	sum := sha256.Sum256(data)
	good := nativeLibrary{name: "libx.so", sha256: hex.EncodeToString(sum[:]), data: data}
	root := t.TempDir()
	dir := filepath.Join(root, "webview-"+good.sha256[:16])
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := extractLibrary(good, root); err == nil || !strings.Contains(err.Error(), "writable by others") {
		t.Fatalf("err = %v, want refusal of a group/world-writable directory", err)
	}
}
