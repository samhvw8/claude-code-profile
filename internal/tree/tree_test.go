package tree

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestTreeHashAndMaterializeRace(t *testing.T) {
	tr1 := New()
	tr1.AddFile("rules/a.md", MergeMarkdownDocs("hello", "world"), 0o644)
	tr1.AddSymlink("skills/s1", "/tmp/target-s1")

	tr2 := New()
	tr2.AddSymlink("skills/s1", "/tmp/target-s1")
	tr2.AddFile("rules/a.md", MergeMarkdownDocs("hello", "world"), 0o644)

	if tr1.Hash() != tr2.Hash() {
		t.Fatalf("hash differs on insertion order: %s vs %s", tr1.Hash(), tr2.Hash())
	}

	base := t.TempDir()
	const workers = 16
	dirs := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			d, _, err := MaterializeTree(base, "demo", tr1)
			dirs[idx] = d
			errs[idx] = err
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
		if dirs[i] != dirs[0] {
			t.Fatalf("worker %d dir = %q, want %q", i, dirs[i], dirs[0])
		}
	}
	_, hit, err := MaterializeTree(base, "demo", tr1)
	if err != nil || !hit {
		t.Fatalf("expected O(1) warm hit, got hit=%v err=%v", hit, err)
	}
	kept := map[string]bool{filepath.Base(dirs[0]): true}
	other := filepath.Join(base, "stale-old")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	removed, err := PruneStale(base, kept, 0)
	if err != nil || len(removed) != 1 || removed[0] != "stale-old" {
		t.Fatalf("PruneStale = %v (%v)", removed, err)
	}
	_ = time.Second
}

func TestOwnedSyncerCrashRecoveryAndReset(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	st := &OwnedState{
		Files:   map[string]string{"a.txt": HashBytes([]byte("v1"))},
		Pending: map[string]string{"a.txt": HashBytes([]byte("v2"))},
	}
	// Simulate crash after writing v2 to disk before Final state saved.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Simulate unrelated user file.
	if err := os.WriteFile(filepath.Join(dir, "user.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, _, err := SyncFiles(dir, st, map[string][]byte{
		"a.txt":    []byte("v3"),
		"user.txt": []byte("clobber-attempt"),
	}, SyncOptions{
		SyncWrite: true,
		Persist: func(s *OwnedState) error {
			return SaveOwnedState(statePath, s, true)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Written) != 1 || rep.Written[0] != "a.txt" {
		t.Fatalf("Written = %v, want [a.txt]", rep.Written)
	}
	if len(rep.Occupied) != 1 || rep.Occupied[0] != "user.txt" {
		t.Fatalf("Occupied = %v, want [user.txt]", rep.Occupied)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "user.txt")); string(got) != "mine" {
		t.Fatalf("user file overwritten: %q", got)
	}

	resetRep, err := ResetFiles(dir, st)
	if err != nil {
		t.Fatal(err)
	}
	if len(resetRep.Removed) != 1 || resetRep.Removed[0] != "a.txt" {
		t.Fatalf("Removed = %v, want [a.txt]", resetRep.Removed)
	}
	if _, err := os.Stat(filepath.Join(dir, "user.txt")); err != nil {
		t.Fatalf("user file was deleted by ResetFiles: %v", err)
	}
}
