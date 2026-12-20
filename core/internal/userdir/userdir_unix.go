//go:build !windows

package userdir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// Path returns <tmp>/nod-<uid>.
func Path() (string, error) {
	return filepath.Join(os.TempDir(), "nod-"+strconv.Itoa(os.Getuid())), nil
}

// Prepare creates dir (0700) if missing and accepts only a real directory
// owned by this user (no symlink); it tightens the mode to 0700.
func Prepare(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	// The temp dir is shared: another user may have created this path first,
	// possibly as a symlink. Accept only a real directory owned by us.
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !ok || int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s is not a directory owned by this user; remove it and retry", dir)
	}
	return os.Chmod(dir, 0o700)
}
