package tree

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/samhvw8/claude-code-profile/internal/store"
)

// OwnedState records files and symlinks managed by ccp for a target directory.
// Pending holds write-ahead hashes written before mutating files on disk so a
// crash between disk write and final state save never orphans or clobbers edits.
type OwnedState struct {
	Files   map[string]string `json:"files"`
	Pending map[string]string `json:"pending,omitempty"`
	Links   []string          `json:"links,omitempty"`
	Profile string            `json:"profile,omitempty"`
	Root    string            `json:"root,omitempty"`
}

// SyncReport summarizes what SyncFiles or ResetFiles did without touching user edits.
type SyncReport struct {
	Written, Removed, Edited, Occupied []string
}

// SyncOptions configures OwnedSyncer execution.
type SyncOptions struct {
	Frozen    func(rel string) bool
	ModeFn    func(rel string) fs.FileMode
	SyncWrite bool
	Parallel  bool
	Persist   func(*OwnedState) error
}

// LoadOwnedState reads OwnedState from path (returning an empty state if absent).
func LoadOwnedState(path string) (*OwnedState, error) {
	st := &OwnedState{Files: map[string]string{}, Pending: map[string]string{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, st); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", path, err)
	}
	if st.Files == nil {
		st.Files = map[string]string{}
	}
	if st.Pending == nil {
		st.Pending = map[string]string{}
	}
	return st, nil
}

// SaveOwnedState atomically writes st to path.
func SaveOwnedState(path string, st *OwnedState, syncWrite bool) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if syncWrite {
		return store.WriteAtomic(path, data, 0o644)
	}
	return store.WriteAtomicNoSync(path, data, 0o644)
}

// RunWorkers executes fn over [0, total) using up to limit concurrent goroutines.
func RunWorkers(total, limit int, fn func(int)) {
	if total <= 1 || limit <= 1 {
		for i := 0; i < total; i++ {
			fn(i)
		}
		return
	}
	if limit > total {
		limit = total
	}
	ch := make(chan int, total)
	for i := 0; i < total; i++ {
		ch <- i
	}
	close(ch)
	var wg sync.WaitGroup
	wg.Add(limit)
	for w := 0; w < limit; w++ {
		go func() {
			defer wg.Done()
			for idx := range ch {
				fn(idx)
			}
		}()
	}
	wg.Wait()
}

// SyncFiles applies desired files into dir using write-ahead Pending state and
// hash-verified ownership so user-created or user-edited files are never touched.
func SyncFiles(dir string, st *OwnedState, desired map[string][]byte, opts SyncOptions) (SyncReport, bool, error) {
	var r SyncReport
	if st.Files == nil {
		st.Files = map[string]string{}
	}
	if st.Pending == nil {
		st.Pending = map[string]string{}
	}
	changed := false
	isFrozen := func(rel string) bool { return opts.Frozen != nil && opts.Frozen(rel) }
	modeFor := func(rel string) fs.FileMode {
		if opts.ModeFn != nil {
			return opts.ModeFn(rel)
		}
		return 0o644
	}

	rels := SortedKeys(desired)
	type writeTask struct {
		rel, prevHash, pendHash string
		content                 []byte
		frozen                  bool
	}
	type writeOutcome struct {
		written, occupied, edited, stateEdit bool
		newHash                              string
		err                                  error
	}
	tasks := make([]writeTask, len(rels))
	for i, rel := range rels {
		tasks[i] = writeTask{rel: rel, prevHash: st.Files[rel], pendHash: st.Pending[rel], content: desired[rel], frozen: isFrozen(rel)}
	}

	if opts.Persist != nil {
		pendDirty := false
		for _, t := range tasks {
			if t.frozen {
				continue
			}
			wantHash := HashBytes(t.content)
			if t.pendHash == wantHash {
				continue
			}
			path := filepath.Join(dir, t.rel)
			info, err := os.Lstat(path)
			switch {
			case os.IsNotExist(err):
				st.Pending[t.rel] = wantHash
				pendDirty = true
			case err == nil && info.Mode().IsRegular():
				if onDisk, rerr := os.ReadFile(path); rerr == nil && string(onDisk) != string(t.content) {
					dh := HashBytes(onDisk)
					if dh == t.prevHash || dh == t.pendHash {
						if t.pendHash != "" && dh == t.pendHash {
							st.Files[t.rel] = dh
						}
						st.Pending[t.rel] = wantHash
						pendDirty = true
					}
				}
			}
		}
		if pendDirty {
			if err := opts.Persist(st); err != nil {
				return r, false, err
			}
			for i := range tasks {
				tasks[i].prevHash = st.Files[tasks[i].rel]
				tasks[i].pendHash = st.Pending[tasks[i].rel]
			}
		}
	}

	if opts.Parallel && len(tasks) > 1 {
		seenDirs := map[string]bool{}
		for _, t := range tasks {
			if t.frozen {
				continue
			}
			if d := filepath.Dir(filepath.Join(dir, t.rel)); !seenDirs[d] {
				seenDirs[d] = true
				_ = os.MkdirAll(d, 0o755)
			}
		}
	}

	outcomes := make([]writeOutcome, len(tasks))
	processTask := func(idx int) {
		t := tasks[idx]
		if t.frozen {
			return
		}
		path := filepath.Join(dir, t.rel)
		mode := modeFor(t.rel)
		if info, err := os.Lstat(path); err == nil {
			if !info.Mode().IsRegular() {
				outcomes[idx].occupied = true
				return
			}
			onDisk, readErr := os.ReadFile(path)
			switch {
			case os.IsNotExist(readErr):
			case readErr != nil:
				outcomes[idx].err = readErr
				return
			case string(onDisk) == string(t.content):
				h := HashBytes(t.content)
				outcomes[idx].newHash = h
				outcomes[idx].stateEdit = t.prevHash != h || t.pendHash != ""
				if info.Mode().Perm() != mode.Perm() {
					outcomes[idx].err = os.Chmod(path, mode)
				}
				return
			case t.prevHash == "" && t.pendHash == "":
				outcomes[idx].occupied = true
				return
			default:
				dh := HashBytes(onDisk)
				if dh != t.prevHash && dh != t.pendHash {
					outcomes[idx].edited = true
					return
				}
			}
		} else if !os.IsNotExist(err) {
			outcomes[idx].err = err
			return
		}
		var writeErr error
		if opts.SyncWrite {
			writeErr = store.WriteAtomic(path, t.content, mode)
		} else {
			writeErr = store.WriteAtomicNoSync(path, t.content, mode)
		}
		if writeErr != nil {
			outcomes[idx].err = writeErr
			return
		}
		outcomes[idx] = writeOutcome{written: true, newHash: HashBytes(t.content), stateEdit: true}
	}

	if opts.Parallel {
		RunWorkers(len(tasks), 8, processTask)
	} else {
		for i := range tasks {
			processTask(i)
		}
	}

	var firstErr error
	for i, o := range outcomes {
		rel := tasks[i].rel
		if o.newHash != "" {
			if o.stateEdit {
				st.Files[rel] = o.newHash
				delete(st.Pending, rel)
				changed = true
			}
			if o.written {
				r.Written = append(r.Written, rel)
			}
		}
		if o.err != nil {
			if firstErr == nil {
				firstErr = o.err
			}
			continue
		}
		if o.occupied {
			r.Occupied = append(r.Occupied, rel)
			continue
		}
		if o.edited {
			r.Edited = append(r.Edited, rel)
			continue
		}
	}
	if firstErr != nil {
		return r, changed, firstErr
	}

	for _, rel := range SortedKeys(st.Files) {
		if _, ok := desired[rel]; ok || isFrozen(rel) {
			continue
		}
		path := filepath.Join(dir, rel)
		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) {
				delete(st.Files, rel)
				delete(st.Pending, rel)
				changed = true
				continue
			}
			return r, changed, err
		}
		if !info.Mode().IsRegular() {
			r.Edited = append(r.Edited, rel)
			delete(st.Files, rel)
			delete(st.Pending, rel)
			changed = true
			continue
		}
		onDisk, err := os.ReadFile(path)
		switch {
		case os.IsNotExist(err):
		case err != nil:
			return r, changed, err
		case HashBytes(onDisk) != st.Files[rel] && HashBytes(onDisk) != st.Pending[rel]:
			r.Edited = append(r.Edited, rel)
		default:
			if err := os.Remove(path); err != nil {
				return r, changed, err
			}
			r.Removed = append(r.Removed, rel)
		}
		delete(st.Files, rel)
		delete(st.Pending, rel)
		changed = true
	}
	return r, changed, nil
}

// ResetFiles removes only ccp-owned unmodified files tracked by st.Files/Pending.
func ResetFiles(dir string, st *OwnedState) (SyncReport, error) {
	r, _, err := SyncFiles(dir, st, nil, SyncOptions{SyncWrite: true})
	return r, err
}
