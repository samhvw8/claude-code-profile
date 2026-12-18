package migration

import (
	"os"
	"path/filepath"
	"slices"
)

// Rollback tracks changes for rollback on failure
type Rollback struct {
	dirs  []string                    // directories created
	moves []struct{ src, dst string } // files/dirs moved (src is new location)
}

// NewRollback creates a new rollback tracker
func NewRollback() *Rollback {
	return &Rollback{}
}

// AddDir records a directory that was created
func (r *Rollback) AddDir(path string) {
	r.dirs = append(r.dirs, path)
}

// AddMove records a move operation
func (r *Rollback) AddMove(newPath, originalPath string) {
	r.moves = append(r.moves, struct{ src, dst string }{newPath, originalPath})
}

// Execute performs rollback, undoing changes in reverse order
func (r *Rollback) Execute() error {
	var firstErr error

	// Undo moves first (in reverse order)
	moveFailed := false
	for _, move := range slices.Backward(r.moves) {
		_ = os.MkdirAll(filepath.Dir(move.dst), 0o755)
		if err := moveItem(move.src, move.dst); err != nil {
			moveFailed = true
			if firstErr == nil {
				firstErr = err
			}
		}
	}

	// Remove created directories only if every moved item restored safely
	if !moveFailed {
		for _, v := range slices.Backward(r.dirs) {
			if err := os.RemoveAll(v); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}

	return firstErr
}

// Clear resets the rollback tracker
func (r *Rollback) Clear() {
	r.dirs = nil
	r.moves = nil
}
