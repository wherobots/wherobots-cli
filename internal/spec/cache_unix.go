//go:build unix

package spec

import (
	"fmt"
	"os"
	"syscall"
)

// checkPrivateDir rejects a cache directory that is not owned by the current
// user or that other users can write to.
func checkPrivateDir(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", errUntrustedCache, path)
	}
	return checkOwnerAndMode(path, info)
}

// checkPrivateFile rejects a cache file that is not a regular file (e.g. a
// symlink), is not owned by the current user, or that other users can write.
func checkPrivateFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is not a regular file", errUntrustedCache, path)
	}
	return checkOwnerAndMode(path, info)
}

func checkOwnerAndMode(path string, info os.FileInfo) error {
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%w: %s is writable by other users", errUntrustedCache, path)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%w: cannot determine owner of %s", errUntrustedCache, path)
	}
	if int(stat.Uid) != os.Geteuid() {
		return fmt.Errorf("%w: %s is owned by another user", errUntrustedCache, path)
	}
	return nil
}
