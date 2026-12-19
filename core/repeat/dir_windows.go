//go:build windows

package repeat

import (
	"os"
	"os/user"
	"path/filepath"
)

// DefaultDir is the per-user state directory under the OS temp dir:
// <tmp>/nod-<user> (same naming as the window lock directory). Windows has
// no uid; the account name is the per-user key.
func DefaultDir() (string, error) {
	who := "currentuser"
	if u, err := user.Current(); err == nil && u.Username != "" {
		who = u.Username
	} else if env := os.Getenv("USERNAME"); env != "" {
		who = env
	}
	return filepath.Join(os.TempDir(), "nod-"+who), nil
}

// prepareDir creates dir if missing. Unix modes do not exist on Windows: the
// access control comes from the ACL inherited from the user's own temp
// directory (%TEMP% under the profile), which is not readable by other
// standard users. Not verified on a real Windows machine.
func prepareDir(dir string) error {
	return os.MkdirAll(dir, 0o700)
}
