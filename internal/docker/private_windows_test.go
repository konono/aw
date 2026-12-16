//go:build windows

package docker

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// TestWriteEnvFile_OwnerOnlyACL checks the real ACLs on Windows: the
// directory's DACL is protected and grants only the current user, and the
// env-file inside inherits nothing else.
func TestWriteEnvFile_OwnerOnlyACL(t *testing.T) {
	path, remove, err := writeEnvFile(map[string]string{"K": "v"})
	if err != nil {
		t.Fatal(err)
	}
	defer remove()

	sid, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	if err := checkOwnerOnly(filepath.Dir(path), sid); err != nil {
		t.Errorf("directory: %v", err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkDACLGrantsOnly(sd, path, sid); err != nil {
		t.Errorf("file: %v", err)
	}
}
