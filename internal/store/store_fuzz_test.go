package store

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func FuzzWriteAtomicAndSymlink(f *testing.F) {
	f.Add("config.json", []byte(`{"ok":true}`), uint16(0o644), "target-a", true)
	f.Add("nested/sub/item.txt", []byte("hello world\n"), uint16(0o600), "../rel/target", false)
	f.Add("exec.sh", []byte("#!/bin/sh\necho hi\n"), uint16(0o755), "/abs/target", true)
	f.Add("empty", []byte{}, uint16(0o640), "self", false)

	f.Fuzz(func(t *testing.T, rawName string, payload []byte, modeRaw uint16, linkTarget string, useNoSync bool) {
		var safe strings.Builder
		for _, r := range rawName {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '/' || r == '-' || r == '_' || r == '.' {
				safe.WriteRune(r)
			}
		}
		parts := strings.Split(safe.String(), "/")
		var clean []string
		for _, p := range parts {
			if p == "" || p == "." || p == ".." || strings.Contains(p, ".tmp") {
				continue
			}
			if len(p) > 32 {
				p = p[:32]
			}
			clean = append(clean, p)
		}
		if len(clean) == 0 {
			clean = []string{"file.bin"}
		}
		if len(clean) > 3 {
			clean = clean[:3]
		}
		root := t.TempDir()
		dst := filepath.Join(append([]string{root}, clean...)...)
		perm := os.FileMode(modeRaw&0o177) | 0o600

		// Ensure parent dirs exist (WriteAtomic requires parent dir or MkdirAll).
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}

		// 1. Atomic write (both WriteAtomic and WriteAtomicNoSync) must match payload exactly.
		var writeErr error
		if useNoSync {
			writeErr = WriteAtomicNoSync(dst, payload, perm)
		} else {
			writeErr = WriteAtomic(dst, payload, perm)
		}
		if writeErr != nil {
			t.Fatalf("atomic write failed: %v", writeErr)
		}
		got, err := os.ReadFile(dst)
		if err != nil {
			t.Fatalf("ReadFile(%q): %v", dst, err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("payload mismatch: got len=%d want len=%d", len(got), len(payload))
		}

		// 2. SiblingLockPath and AcquireLock must succeed without error.
		lockPath := SiblingLockPath(dst)
		if lockPath == "" || !strings.HasSuffix(lockPath, ".ccp-lock") {
			t.Fatalf("invalid SiblingLockPath(%q) = %q", dst, lockPath)
		}
		unlock, err := AcquireLock(lockPath)
		if err != nil {
			t.Fatalf("AcquireLock(%q): %v", lockPath, err)
		}
		unlock()

		// 3. AtomicSymlink replaces existing file with a symlink pointing to cleanTarget.
		// Namespace symlink targets under "dangling-" (no path separators) so fuzzed inputs
		// never accidentally point to "." / ".." / "/", verifying dangling-symlink replacement
		// without touching outside directories.
		cleanTarget := strings.NewReplacer("\x00", "", "/", "-", "\\", "-").Replace(linkTarget)
		cleanTarget = strings.TrimLeft(cleanTarget, ".")
		if cleanTarget == "" {
			cleanTarget = "target"
		}
		danglingTarget := "dangling-" + cleanTarget
		if err := AtomicSymlink(danglingTarget, dst); err != nil {
			t.Fatalf("AtomicSymlink(%q, %q): %v", danglingTarget, dst, err)
		}
		gotLink, err := os.Readlink(dst)
		if err != nil {
			t.Fatalf("Readlink(%q): %v", dst, err)
		}
		if gotLink != danglingTarget {
			t.Fatalf("Readlink = %q want %q", gotLink, danglingTarget)
		}

		// Overwrite dangling symlink with regular file via WriteAtomic.
		if err := WriteAtomic(dst, payload, perm); err != nil {
			t.Fatalf("WriteAtomic over dangling symlink failed: %v", err)
		}
		info, err := os.Lstat(dst)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("WriteAtomic left dangling symlink intact: mode=%v err=%v", info.Mode(), err)
		}

		// Explicit existing-target symlink preservation check inside root.
		realTarget := filepath.Join(root, "real-target.bin")
		if err := WriteAtomicNoSync(realTarget, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		linkDst := filepath.Join(root, "live-link.bin")
		if err := AtomicSymlink(realTarget, linkDst); err != nil {
			t.Fatal(err)
		}
		if err := WriteAtomicNoSync(linkDst, payload, perm); err != nil {
			t.Fatalf("WriteAtomic through live symlink failed: %v", err)
		}
		gotThroughLink, err := os.ReadFile(realTarget)
		if err != nil || !bytes.Equal(gotThroughLink, payload) {
			t.Fatalf("live symlink target mismatch: got len=%d want len=%d err=%v", len(gotThroughLink), len(payload), err)
		}

		// Zero leftover .tmp files in parent directory.
		entries, err := os.ReadDir(filepath.Dir(dst))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.Contains(e.Name(), ".tmp") {
				t.Fatalf("leftover temp file in %s: %s", filepath.Dir(dst), e.Name())
			}
		}
	})
}
