package tree

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/samhvw8/claude-code-profile/internal/store"
)

// EntryKind distinguishes immutable tree nodes.
type EntryKind uint8

const (
	KindFile EntryKind = iota + 1
	KindSymlink
	KindDir
)

// Entry describes one file, symlink, or directory inside an immutable Tree.
type Entry struct {
	Kind    EntryKind
	Mode    fs.FileMode
	Content []byte
	Target  string
}

// Tree is an in-memory desired filesystem layout keyed by clean slash relpath.
type Tree struct {
	Entries map[string]Entry
}

// New constructs an empty Tree.
func New() *Tree {
	return &Tree{Entries: make(map[string]Entry)}
}

func cleanRel(rel string) string {
	return filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
}

// AddFile puts a regular file entry into t.
func (t *Tree) AddFile(rel string, content []byte, mode fs.FileMode) {
	if mode == 0 {
		mode = 0o644
	}
	cp := make([]byte, len(content))
	copy(cp, content)
	t.Entries[cleanRel(rel)] = Entry{Kind: KindFile, Mode: mode, Content: cp}
}

// AddSymlink puts a symlink entry pointing to target into t.
func (t *Tree) AddSymlink(rel, target string) {
	t.Entries[cleanRel(rel)] = Entry{Kind: KindSymlink, Target: target}
}

// AddDir puts an explicit empty directory entry into t.
func (t *Tree) AddDir(rel string, mode fs.FileMode) {
	if mode == 0 {
		mode = 0o755
	}
	t.Entries[cleanRel(rel)] = Entry{Kind: KindDir, Mode: mode}
}

// Hash returns the deterministic SHA-256 hex digest of t's structure and bytes.
func (t *Tree) Hash() string {
	h := sha256.New()
	if t == nil {
		return hex.EncodeToString(h.Sum(nil))
	}
	keys := SortedKeys(t.Entries)
	for _, k := range keys {
		e := t.Entries[k]
		switch e.Kind {
		case KindDir:
			fmt.Fprintf(h, "D:%s:%o\n", k, e.Mode.Perm())
		case KindSymlink:
			fmt.Fprintf(h, "L:%s:%s\n", k, e.Target)
		default:
			fmt.Fprintf(h, "F:%s:%o:%d:", k, e.Mode.Perm(), len(e.Content))
			_, _ = h.Write(e.Content)
			_, _ = h.Write([]byte{'\n'})
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// WriteTo materializes every entry of t under stagingDir cleanly.
func (t *Tree) WriteTo(stagingDir string) error {
	if err := os.MkdirAll(stagingDir, 0o700); err != nil {
		return err
	}
	if t == nil {
		return nil
	}
	for _, rel := range SortedKeys(t.Entries) {
		e := t.Entries[rel]
		dst := filepath.Join(stagingDir, filepath.FromSlash(rel))
		switch e.Kind {
		case KindDir:
			mode := e.Mode
			if mode == 0 {
				mode = 0o755
			}
			if err := os.MkdirAll(dst, mode); err != nil {
				return err
			}
		case KindSymlink:
			if err := store.AtomicSymlink(e.Target, dst); err != nil {
				return err
			}
		default:
			mode := e.Mode
			if mode == 0 {
				mode = 0o644
			}
			if err := store.WriteAtomicNoSync(dst, e.Content, mode); err != nil {
				return err
			}
		}
	}
	return nil
}

// SortedKeys returns m's keys in lexicographical order.
func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
