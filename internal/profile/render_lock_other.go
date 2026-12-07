//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly

package profile

func lockRenderDir(string) (func(), error) {
	return func() {}, nil
}
