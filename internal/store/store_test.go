package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWriteAtomicPreservesSymlinkTarget(t *testing.T) {
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real.txt")
	if err := os.WriteFile(realPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "link.txt")
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(linkPath, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("WriteAtomic replaced symlink instead of writing target")
	}
	got, err := os.ReadFile(realPath)
	if err != nil || string(got) != "new" {
		t.Fatalf("target content = %q (%v), want new", got, err)
	}
}

func TestWriteJSONAtomicAndSymlink(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "data.json")
	if err := WriteJSONAtomic(p, map[string]int{"x": 42}, 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil || !strings.Contains(string(raw), `"x": 42`) {
		t.Fatalf("raw = %q (%v)", raw, err)
	}
	dst := filepath.Join(dir, "cur")
	if err := AtomicSymlink("a", dst); err != nil {
		t.Fatal(err)
	}
	if err := AtomicSymlink("b", dst); err != nil {
		t.Fatal(err)
	}
	target, err := os.Readlink(dst)
	if err != nil || target != "b" {
		t.Fatalf("readlink = %q (%v), want b", target, err)
	}
}

func TestSiblingLockPathAndAcquireLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("flock not supported on windows")
	}
	dir := filepath.Join(t.TempDir(), "accounts", "c1")
	lp := SiblingLockPath(dir)
	if strings.HasPrefix(lp, dir+string(filepath.Separator)) {
		t.Fatalf("SiblingLockPath %q inside target %q", lp, dir)
	}
	rel, err := AcquireLock(lp)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		rel2, err := AcquireLock(lp)
		if err == nil {
			rel2()
		}
		close(done)
	}()
	select {
	case <-done:
		t.Fatalf("concurrent AcquireLock did not block")
	case <-time.After(120 * time.Millisecond):
	}
	rel()
	rel() // idempotent
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("concurrent AcquireLock still blocked after unlock")
	}
}
