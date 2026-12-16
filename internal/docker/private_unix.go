//go:build !windows

package docker

import (
	"fmt"
	"os"
	"syscall"
)

// restrictToOwner makes dir accessible to its owner only and checks the
// result: mode 0700, a real directory (not a symlink) owned by this user.
func restrictToOwner(dir string) error {
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		return fmt.Errorf("%s: unexpected mode %v", dir, fi.Mode())
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return fmt.Errorf("%s: not owned by the current user", dir)
	}
	return nil
}
