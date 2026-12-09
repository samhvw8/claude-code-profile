//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly

package profile

import "os"

func lockRenderDir(string) (func(), error) {
	return func() {}, nil
}

func fileInode(os.FileInfo) uint64 {
	return 0
}
