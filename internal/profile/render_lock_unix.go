//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package profile

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// lockRenderDir takes an exclusive flock on <renderRoot>.lock so concurrent
// ccp run invocations targeting the same render folder serialize safely.
func lockRenderDir(renderRoot string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(renderRoot), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(renderRoot+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return sync.OnceFunc(func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}), nil
}

func fileInode(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		return st.Ino
	}
	return 0
}
