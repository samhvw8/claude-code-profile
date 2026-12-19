package profile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/samhvw8/harness-ordo/internal/store"
	"github.com/samhvw8/harness-ordo/internal/tree"
)

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SamePath reports whether two paths name the same location once absolute and clean.
func SamePath(a, b string) bool {
	return absClean(a) == absClean(b)
}

// SameDir reports whether two folder paths name or symlink-resolve to the same directory.
func SameDir(a, b string) bool {
	if SamePath(a, b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

func absClean(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

func IsCcpShimDir(dir string) bool {
	clean := filepath.Clean(dir)
	sep := string(os.PathSeparator)
	return strings.HasSuffix(clean, sep+".hordo"+sep+"bin") ||
		strings.HasSuffix(clean, sep+".hordo"+sep+"bin"+sep+"harnesses") ||
		strings.HasSuffix(clean, sep+".ccp"+sep+"bin") ||
		strings.HasSuffix(clean, sep+".ccp"+sep+"bin"+sep+"harnesses")
}

// ResolveRealBinary finds name on pathEnv (or PATH), skipping ccp shim dirs.
func ResolveRealBinary(name, pathEnv string) (string, error) {
	if pathEnv == "" {
		pathEnv = os.Getenv("PATH")
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" || IsCcpShimDir(dir) {
			continue
		}
		cand := filepath.Join(dir, name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return cand, nil
		}
	}
	return "", fmt.Errorf("%s not found on PATH", name)
}

func resolveDeepestPath(p string) string {
	cur := filepath.Clean(p)
	var tail []string
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Clean(filepath.Join(append([]string{real}, tail...)...))
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(p)
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
}

func isStrictlyUnderDir(path, base string) bool {
	rel, err := filepath.Rel(filepath.Clean(base), filepath.Clean(path))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func underDir(path, dir string) bool {
	dir = filepath.Clean(dir)
	return path == dir || strings.HasPrefix(path, dir+string(os.PathSeparator))
}

func agyDirProblem(path, name string) string {
	info, err := os.Lstat(path)
	switch {
	case os.IsNotExist(err):
		return ""
	case err != nil:
		return fmt.Sprintf("%s: %v — not mirrored", name, err)
	case info.Mode()&os.ModeSymlink != 0:
		return fmt.Sprintf("%s: %s is a symlink — remove the %s link first; hordo does not write through it", name, path, name)
	case !info.IsDir():
		return fmt.Sprintf("%s: %s is not a directory — remove it first", name, path)
	}
	return ""
}

func parentDirProblem(root, rel string) string {
	dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(rel)))
	if dir == "." || dir == "" {
		return ""
	}
	cur, acc := root, ""
	for _, part := range strings.Split(dir, "/") {
		cur = filepath.Join(cur, part)
		if acc == "" {
			acc = part
		} else {
			acc += "/" + part
		}
		if problem := agyDirProblem(cur, acc); problem != "" {
			return problem
		}
	}
	return ""
}

func writeFileAtomic(path, content string) error {
	return store.WriteAtomic(path, []byte(content), 0o644)
}

func writeFileAtomicMode(path string, data []byte, mode os.FileMode) error {
	return store.WriteAtomic(path, data, mode)
}

// writeFileAtomicModeSync replaces a file atomically with optional fsync.
// Ephemeral render directories pass sync=false to avoid APFS fsync latency.
func writeFileAtomicModeSync(path string, data []byte, mode os.FileMode, sync bool) error {
	if sync {
		return store.WriteAtomic(path, data, mode)
	}
	return store.WriteAtomicNoSync(path, data, mode)
}

// atomicSymlink replaces dst with a symlink pointing to target without a
// missing-link window if dst already exists as a symlink.
func atomicSymlink(target, dst string) error {
	return store.AtomicSymlink(target, dst)
}

type hashedFile struct {
	path, hash string
}

func removeHashedFiles(files []hashedFile) (removed, kept []string) {
	for _, f := range files {
		info, err := os.Lstat(f.path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			kept = append(kept, f.path)
			continue
		}
		data, err := os.ReadFile(f.path)
		switch {
		case os.IsNotExist(err):
		case err != nil || hashOf(data) != f.hash:
			kept = append(kept, f.path)
		case os.Remove(f.path) == nil:
			removed = append(removed, f.path)
		default:
			kept = append(kept, f.path)
		}
	}
	sort.Strings(removed)
	sort.Strings(kept)
	return removed, kept
}

func runIndexedWorkers(n, maxWorkers int, fn func(int)) {
	tree.RunWorkers(n, maxWorkers, fn)
}
