//go:build windows

package repeat

import "nod/core/internal/userdir"

// DefaultDir is the per-user state directory under the OS temp dir:
// <tmp>\nod-<SID>, shared with the window lock directory.
func DefaultDir() (string, error) { return userdir.Path() }

// prepareDir creates dir with a user-only DACL and refuses reparse points
// and directories owned by another account. Unexecuted on real Windows (T11).
func prepareDir(dir string) error { return userdir.Prepare(dir) }
