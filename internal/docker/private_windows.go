//go:build windows

package docker

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// restrictToOwner replaces dir's DACL with one protected (non-inherited)
// entry granting the current user full control, inherited by files created
// inside. File mode bits do not control access on Windows, and a temp
// directory's inherited ACL may admit other users, so the ACL is set
// explicitly and read back.
func restrictToOwner(dir string) error {
	sid, err := currentUserSID()
	if err != nil {
		return err
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.GENERIC_ALL,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(sid),
		},
	}}, nil)
	if err != nil {
		return fmt.Errorf("building ACL: %w", err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil); err != nil {
		return fmt.Errorf("setting ACL: %w", err)
	}
	return checkOwnerOnly(dir, sid)
}

func currentUserSID() (*windows.SID, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("reading the current user: %w", err)
	}
	return user.User.Sid, nil
}

// checkOwnerOnly reads dir's DACL back and requires it to be protected and to
// contain only allow entries for sid.
func checkOwnerOnly(dir string, sid *windows.SID) error {
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("reading ACL: %w", err)
	}
	control, _, err := sd.Control()
	if err != nil {
		return fmt.Errorf("reading ACL: %w", err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		return fmt.Errorf("%s: ACL still inherits entries", dir)
	}
	return checkDACLGrantsOnly(sd, dir, sid)
}

// checkDACLGrantsOnly requires sd's DACL to hold at least one entry and only
// allow entries for sid.
func checkDACLGrantsOnly(sd *windows.SECURITY_DESCRIPTOR, path string, sid *windows.SID) error {
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount == 0 {
		return fmt.Errorf("%s: no ACL entries", path)
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return fmt.Errorf("reading ACL entry: %w", err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return fmt.Errorf("%s: unexpected ACL entry type %d", path, ace.Header.AceType)
		}
		aceSID := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !aceSID.Equals(sid) {
			return fmt.Errorf("%s: ACL grants access to %s", path, aceSID.String())
		}
	}
	return nil
}
