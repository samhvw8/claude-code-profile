package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestAdversarial_WriteAtomicAndLockContention(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "counter.json")
	if err := WriteJSONAtomic(target, struct {
		Count int `json:"count"`
	}{Count: 0}, 0o644); err != nil {
		t.Fatal(err)
	}

	const workers = 12
	const iters = 15
	var wg sync.WaitGroup
	errs := make(chan error, workers*iters)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				unlock, err := AcquireLock(SiblingLockPath(target))
				if err != nil {
					errs <- err
					return
				}
				raw, err := os.ReadFile(target)
				if err != nil {
					unlock()
					errs <- err
					return
				}
				var cur struct {
					Count int `json:"count"`
				}
				if err := json.Unmarshal(raw, &cur); err != nil {
					unlock()
					errs <- err
					return
				}
				cur.Count++
				if i%2 == 0 {
					err = WriteJSONAtomic(target, cur, 0o644)
				} else {
					b, _ := json.Marshal(cur)
					err = WriteAtomicNoSync(target, b, 0o644)
				}
				unlock()
				if err != nil {
					errs <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent locked update failed: %v", err)
	}

	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	var final struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(raw, &final); err != nil {
		t.Fatalf("final JSON corrupt (%q): %v", raw, err)
	}
	if final.Count != workers*iters {
		t.Fatalf("lost locked updates: got Count=%d, want %d", final.Count, workers*iters)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file after contention: %s", e.Name())
		}
	}
}

func TestAdversarial_SymlinkClobberAndRace(t *testing.T) {
	dir := t.TempDir()
	targetA := filepath.Join(t.TempDir(), "target-a.txt")
	targetB := filepath.Join(t.TempDir(), "target-b.txt")
	if err := os.WriteFile(targetA, []byte("A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetB, []byte("B"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "live-link")
	if err := AtomicSymlink(targetA, dst); err != nil {
		t.Fatal(err)
	}

	// Concurrent AtomicSymlink swaps + readers must NEVER observe a missing-link ENOENT window.
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				tgt := targetA
				if (id+i)%2 == 1 {
					tgt = targetB
				}
				if err := AtomicSymlink(tgt, dst); err != nil {
					errs <- err
					return
				}
			}
		}(g)
	}
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 80; i++ {
				got, err := os.ReadFile(dst)
				if err != nil {
					errs <- err
					return
				}
				if string(got) != "A" && string(got) != "B" {
					errs <- os.ErrInvalid
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("AtomicSymlink race exposed broken link or error: %v", err)
	}

	// A dangling symlink replaced by WriteAtomic becomes a regular file without touching nonexistent targets.
	dangling := filepath.Join(dir, "dangling-link")
	if err := AtomicSymlink(filepath.Join(dir, "missing-target"), dangling); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(dangling, []byte("repaired"), 0o644); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(dangling); err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("dangling symlink not replaced with regular file: err=%v mode=%v", err, info.Mode())
	}
}
