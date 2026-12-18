//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package store

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// ErrNoFileLock is returned on platforms without flock support.
var ErrNoFileLock = errors.New("account locks need flock, which this system lacks")

// SiblingLockPath places the flock file alongside target rather than inside it,
// so removing target never unlinks the locked inode.
func SiblingLockPath(target string) string {
	clean := filepath.Clean(target)
	return filepath.Join(filepath.Dir(clean), "."+filepath.Base(clean)+".ccp-lock")
}

// AcquireLock takes an exclusive close-on-exec flock on lockPath and returns an
// idempotent unlock func.
func AcquireLock(lockPath string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return sync.OnceFunc(func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}), nil
}

// FileInode returns the underlying inode on Unix systems, or 0 otherwise.
func FileInode(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		return st.Ino
	}
	return 0
}
