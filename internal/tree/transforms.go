package tree

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"path"
	"strings"
)

// HashBytes returns the lowercase SHA-256 hex digest of data.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// MergeMarkdownDocs joins non-empty markdown documents separated by blank lines.
func MergeMarkdownDocs(parts ...string) []byte {
	var out []string
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return append(bytes.TrimRight([]byte(strings.Join(out, "\n\n")), "\n"), '\n')
}

// CollectSymlinks adds symlinks from targets (name -> dest) under prefix in t.
func CollectSymlinks(t *Tree, prefix string, targets map[string]string) {
	if t == nil || len(targets) == 0 {
		return
	}
	for _, name := range SortedKeys(targets) {
		rel := name
		if prefix != "" {
			rel = path.Join(prefix, name)
		}
		t.AddSymlink(rel, targets[name])
	}
}

// CopyFiles adds file entries from files under prefix using modeFn (default 0o644).
func CopyFiles(t *Tree, prefix string, files map[string][]byte, modeFn func(rel string) fs.FileMode) {
	if t == nil || len(files) == 0 {
		return
	}
	for _, rel := range SortedKeys(files) {
		fullRel := rel
		if prefix != "" {
			fullRel = path.Join(prefix, rel)
		}
		mode := fs.FileMode(0o644)
		if modeFn != nil {
			mode = modeFn(fullRel)
		}
		t.AddFile(fullRel, files[rel], mode)
	}
}

// OverlayTree copies all entries from src into dst, overriding matching paths.
func OverlayTree(dst, src *Tree) {
	if dst == nil || src == nil {
		return
	}
	for k, v := range src.Entries {
		if v.Kind == KindFile {
			dst.AddFile(k, v.Content, v.Mode)
		} else {
			dst.Entries[k] = v
		}
	}
}
