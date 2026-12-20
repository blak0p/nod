package window

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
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

// The approved command inherits nod's environment after the window closes
// (runner builds it from os.Environ), so loading the webview library must
// leave WEBVIEW_PATH and PATH exactly as they were.
func TestPrepareNativeLibraryRestoresEnvironment(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("WEBVIEW_PATH is only used on Linux and macOS")
	}
	if platformLibrary().data == nil {
		t.Skipf("no embedded webview library for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WEBVIEW_PATH", "/caller/value")
	path := os.Getenv("PATH")

	restore, err := prepareNativeLibrary()
	if err != nil {
		t.Fatalf("prepareNativeLibrary: %v", err)
	}
	dir := os.Getenv("WEBVIEW_PATH")
	if dir == "/caller/value" {
		t.Fatal("while loading, WEBVIEW_PATH must point at the verified library directory")
	}
	if _, err := os.Stat(filepath.Join(dir, platformLibrary().name)); err != nil {
		t.Fatalf("verified library missing in %s: %v", dir, err)
	}
	restore()
	if got := os.Getenv("WEBVIEW_PATH"); got != "/caller/value" {
		t.Fatalf("WEBVIEW_PATH after restore = %q, want the caller's value", got)
	}
	if got := os.Getenv("PATH"); got != path {
		t.Fatalf("PATH changed: %q", got)
	}

	os.Unsetenv("WEBVIEW_PATH")
	restore, err = prepareNativeLibrary()
	if err != nil {
		t.Fatalf("prepareNativeLibrary: %v", err)
	}
	restore()
	restore() // idempotent: a second call must not touch the environment
	if v, ok := os.LookupEnv("WEBVIEW_PATH"); ok {
		t.Fatalf("WEBVIEW_PATH left set to %q when the caller had none", v)
	}
}

// The committed libraries must be byte-identical to the ones go-webview ships
// at the pinned version: the digests alone only prove the committed bytes did
// not change. Skipped when the module is not in the local module cache.
func TestEmbeddedLibrariesMatchPinnedModule(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/abemedia/go-webview").Output()
	dir := strings.TrimSpace(string(out))
	if err != nil || dir == "" {
		t.Skip("github.com/abemedia/go-webview is not in the module cache (run go mod download)")
	}
	sums, err := os.ReadFile(filepath.Join("native", "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(sums)), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			t.Fatalf("malformed SHA256SUMS line %q", line)
		}
		ours, err := os.ReadFile(filepath.Join("native", filepath.FromSlash(f[1])))
		if err != nil {
			t.Fatal(err)
		}
		upstream, err := os.ReadFile(filepath.Join(dir, "embedded", filepath.FromSlash(f[1])))
		if err != nil {
			t.Fatalf("upstream copy of %s: %v", f[1], err)
		}
		if !bytes.Equal(ours, upstream) {
			t.Errorf("%s differs from go-webview's embedded copy", f[1])
		}
		n++
	}
	if n != 4 {
		t.Fatalf("SHA256SUMS lists %d libraries, want 4 (linux, darwin × amd64, arm64; Windows uses WebView2, no bundled library); update this test when the platform set changes", n)
	}
}
