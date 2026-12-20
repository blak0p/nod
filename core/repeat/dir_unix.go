//go:build !windows

package repeat

import "nod/core/internal/userdir"

// DefaultDir is the per-user state directory under the OS temp dir:
// <tmp>/nod-<uid>, shared with the window lock directory.
func DefaultDir() (string, error) { return userdir.Path() }

// prepareDir creates dir (0700) if missing and accepts only a real
// directory owned by this user (no symlink); it tightens the mode to 0700.
func prepareDir(dir string) error { return userdir.Prepare(dir) }
