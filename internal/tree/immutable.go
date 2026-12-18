package tree

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const stagePrefix = ".tmp-stage-"

// Materialize returns baseDir/name in O(1) when it already exists as a
// snapshot directory; otherwise it builds inside a private temp staging dir and
// atomically publishes via os.Rename (tolerating concurrent publishers).
func Materialize(baseDir, name string, build func(stageDir string) error) (dir string, hit bool, err error) {
	if abs, err := filepath.Abs(baseDir); err == nil {
		baseDir = abs
	}
	finalDir := filepath.Join(baseDir, name)
	if info, statErr := os.Stat(finalDir); statErr == nil && info.IsDir() {
		return finalDir, true, nil
	} else if statErr != nil && !os.IsNotExist(statErr) {
		return "", false, statErr
	}

	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return "", false, err
	}
	stageDir, err := os.MkdirTemp(baseDir, stagePrefix+"*")
	if err != nil {
		return "", false, err
	}
	_ = os.Chmod(stageDir, 0o700)
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()

	if err := build(stageDir); err != nil {
		return "", false, err
	}
	if err := os.Rename(stageDir, finalDir); err != nil {
		if errors.Is(err, os.ErrExist) || errors.Is(err, syscall.EEXIST) || errors.Is(err, syscall.ENOTEMPTY) {
			if info, statErr := os.Stat(finalDir); statErr == nil && info.IsDir() {
				return finalDir, false, nil
			}
		}
		return "", false, err
	}
	cleanup = false
	return finalDir, false, nil
}

// MaterializeTree publishes tr into baseDir/<prefix>--<hash12>.
func MaterializeTree(baseDir, prefix string, tr *Tree) (dir string, hit bool, err error) {
	h := tr.Hash()
	if len(h) > 12 {
		h = h[:12]
	}
	name := h
	if prefix != "" {
		name = prefix + "--" + h
	}
	return Materialize(baseDir, name, tr.WriteTo)
}

// PruneStale removes snapshot directories in baseDir older than maxAge that
// are not listed in keep. Recently created staging temp dirs (< 5m) are skipped.
func PruneStale(baseDir string, keep map[string]bool, maxAge time.Duration) (removed []string, err error) {
	entries, err := os.ReadDir(baseDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().Add(-maxAge)
	stageCutoff := time.Now().Add(-5 * time.Minute)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if keep[name] {
			continue
		}
		full := filepath.Join(baseDir, name)
		info, infoErr := e.Info()
		if infoErr != nil {
			continue
		}
		if strings.HasPrefix(name, stagePrefix) {
			if info.ModTime().After(stageCutoff) {
				continue
			}
		} else if maxAge > 0 && info.ModTime().After(cutoff) {
			continue
		}
		if rmErr := os.RemoveAll(full); rmErr != nil {
			return removed, rmErr
		}
		removed = append(removed, name)
	}
	return removed, nil
}
