//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly

package store

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrNoFileLock is returned on platforms without flock support.
var ErrNoFileLock = errors.New("account locks need flock, which this system lacks")

// SiblingLockPath places the lock path alongside target.
func SiblingLockPath(target string) string {
	clean := filepath.Clean(target)
	return filepath.Join(filepath.Dir(clean), "."+filepath.Base(clean)+".ccp-lock")
}

// AcquireLock is unavailable without flock on this platform.
func AcquireLock(string) (func(), error) {
	return nil, ErrNoFileLock
}

// FileInode returns 0 on non-Unix platforms.
func FileInode(os.FileInfo) uint64 {
	return 0
}
