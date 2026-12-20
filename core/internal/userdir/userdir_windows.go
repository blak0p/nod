//go:build windows

package userdir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Not executed on a real Windows machine yet (VM check, T11).

func currentSID() (*windows.SID, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return u.User.Sid, nil
}

// Path returns <tmp>\nod-<sanitized user SID>: one component, never nested.
func Path() (string, error) {
	sid, err := currentSID()
	if err != nil {
		return "", fmt.Errorf("cannot determine the current user: %w", err)
	}
	return filepath.Join(os.TempDir(), "nod-"+SanitizeName(sid.String())), nil
}

// Prepare creates dir with a DACL for the current user and SYSTEM only
// (protected from inheritance). An existing dir is accepted only when it is
// a real directory (no reparse point) owned by the current user.
func Prepare(dir string) error {
	sid, err := currentSID()
	if err != nil {
		return fmt.Errorf("cannot determine the current user: %w", err)
	}
	sd, err := windows.SecurityDescriptorFromString(SDDL(sid.String()))
	if err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd, InheritHandle: 0}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	if err := windows.CreateDirectory(p, sa); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	bad := func(why string) error {
		return fmt.Errorf("%s is not a safe directory owned by this user (%s); remove it and retry", dir, why)
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return err
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return bad("reparse point")
	}
	if attrs&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return bad("not a directory")
	}
	osd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := osd.Owner()
	if err != nil || owner == nil {
		return bad("owner unreadable")
	}
	if owner.Equals(sid) {
		return nil
	}
	// An elevated token creates objects owned by BUILTIN\Administrators.
	if windows.GetCurrentProcessToken().IsElevated() {
		if admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid); err == nil && owner.Equals(admins) {
			return nil
		}
	}
	return bad("owned by another account")
}
