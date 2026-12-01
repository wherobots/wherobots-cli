//go:build unix

package spec

import (
	"fmt"
	"os"
	"syscall"
)

// checkPrivateDir rejects a cache directory that is a symlink, is not owned by
// the current user, or that other users can write to.
func checkPrivateDir(path string) error {
	dir, err := openDirNoFollow(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return checkOpenDir(path, dir)
}

// makePrivateDir tightens an existing cache directory to 0700 and then checks
// it like checkPrivateDir. The mode change goes through the opened handle, so
// a symlink planted at path cannot redirect it to another directory.
func makePrivateDir(path string) error {
	dir, err := openDirNoFollow(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	// Fails on a directory another user owns; the check below rejects that.
	_ = dir.Chmod(0o700)
	return checkOpenDir(path, dir)
}

// openDirNoFollow opens path as a directory, refusing a symlink (or anything
// else that is not a directory) at path itself.
func openDirNoFollow(path string) (*os.File, error) {
	dir, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		// The errno for a refused symlink varies by platform; Lstat tells.
		if info, lstatErr := os.Lstat(path); lstatErr == nil && !info.IsDir() {
			return nil, fmt.Errorf("%w: %s is not a directory", errUntrustedCache, path)
		}
		return nil, err
	}
	return dir, nil
}

func checkOpenDir(path string, dir *os.File) error {
	info, err := dir.Stat()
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
