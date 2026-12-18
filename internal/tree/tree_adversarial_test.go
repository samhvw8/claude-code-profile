package tree

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestAdversarial_ConcurrentMaterializeAndPrune(t *testing.T) {
	baseDir := t.TempDir()
	const key = "render-v1"

	// 1. Failed builds must leave zero visible destination directory or stale staging dirs.
	var failCalls atomic.Int32
	_, hit, err := Materialize(baseDir, key, func(stageDir string) error {
		failCalls.Add(1)
		_ = os.WriteFile(filepath.Join(stageDir, "partial.txt"), []byte("bad"), 0o644)
		return errors.New("injected build failure")
	})
	if err == nil || hit {
		t.Fatalf("expected failed Materialize, got hit=%v err=%v", hit, err)
	}
	if _, statErr := os.Stat(filepath.Join(baseDir, key)); !os.IsNotExist(statErr) {
		t.Fatalf("failed Materialize published destination: %v", statErr)
	}

	// 2. Race 16 goroutines building the exact same immutable tree while another loop prunes stale keys.
	if err := os.MkdirAll(filepath.Join(baseDir, "stale-old"), 0o755); err != nil {
		t.Fatal(err)
	}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			dir, _, err := Materialize(baseDir, key, func(stageDir string) error {
				return os.WriteFile(filepath.Join(stageDir, "settings.json"), []byte(`{"stable":true}`), 0o644)
			})
			if err != nil {
				errs <- err
				return
			}
			body, err := os.ReadFile(filepath.Join(dir, "settings.json"))
			if err != nil || string(body) != `{"stable":true}` {
				errs <- errors.New("materialized file missing or corrupt")
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	removed, err := PruneStale(baseDir, map[string]bool{key: true}, 0)
	if err != nil {
		t.Fatalf("PruneStale: %v", err)
	}
	if len(removed) != 1 || removed[0] != "stale-old" {
		t.Fatalf("PruneStale removed = %v, want [stale-old]", removed)
	}

	// Keep key intact after PruneStale.
	if _, err := os.Stat(filepath.Join(baseDir, key, "settings.json")); err != nil {
		t.Fatalf("kept materialized key vanished after PruneStale: %v", err)
	}

	entries, err := os.ReadDir(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("leftover stage dir in %s: %s", baseDir, e.Name())
		}
	}
}

func TestAdversarial_SyncFilesSymlinkAndReadOnlyResilience(t *testing.T) {
	root := t.TempDir()
	outsideSecret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("DO_NOT_TOUCH"), 0o644); err != nil {
		t.Fatal(err)
	}
	foreignPath := filepath.Join(root, "user-owned.txt")
	if err := os.WriteFile(foreignPath, []byte("user"), 0o644); err != nil {
		t.Fatal(err)
	}
	frozenPath := filepath.Join(root, "auth.json")
	if err := os.WriteFile(frozenPath, []byte("live-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	occupiedPath := filepath.Join(root, "existing.txt")
	if err := os.WriteFile(occupiedPath, []byte("occupied-by-user"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Pre-place an unowned symlink named target.txt pointing outside root.
	symlinkTargetPath := filepath.Join(root, "target.txt")
	if err := os.Symlink(outsideSecret, symlinkTargetPath); err != nil {
		t.Fatal(err)
	}

	st := &OwnedState{
		Files:   make(map[string]string),
		Pending: make(map[string]string),
		Profile: "adv",
		Root:    root,
	}
	opts := SyncOptions{
		Frozen: func(rel string) bool { return rel == "auth.json" },
		ModeFn: func(rel string) fs.FileMode { return 0o644 },
	}

	// SyncFiles wants managed.txt (fresh), auth.json (frozen -> must skip),
	// existing.txt (unowned occupied), target.txt (unowned symlink occupied).
	desired := map[string][]byte{
		"managed.txt":  []byte("v1"),
		"auth.json":    []byte("should-never-overwrite"),
		"existing.txt": []byte("managed-overwrite-should-wait"),
		"target.txt":   []byte("must-not-write-through-symlink"),
	}
	rep, changed, err := SyncFiles(root, st, desired, opts)
	if err != nil {
		t.Fatalf("SyncFiles: %v", err)
	}
	if !changed {
		t.Fatal("expected changed=true")
	}
	if len(rep.Occupied) != 2 {
		t.Fatalf("expected 2 Occupied entries (existing.txt, target.txt), got %v", rep.Occupied)
	}

	// Frozen auth.json untouched.
	if got, _ := os.ReadFile(frozenPath); string(got) != "live-token" {
		t.Fatalf("frozen file corrupted: %q", got)
	}
	// Outside secret untouched.
	if got, _ := os.ReadFile(outsideSecret); string(got) != "DO_NOT_TOUCH" {
		t.Fatalf("outside secret written via symlink: %q", got)
	}

	// User edits managed.txt; next SyncFiles reports Edited and does not silently clobber.
	if err := os.WriteFile(filepath.Join(root, "managed.txt"), []byte("user-edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep2, _, err := SyncFiles(root, st, map[string][]byte{"managed.txt": []byte("v2")}, opts)
	if err != nil {
		t.Fatalf("second SyncFiles: %v", err)
	}
	if len(rep2.Edited) != 1 || rep2.Edited[0] != "managed.txt" {
		t.Fatalf("expected Edited=[managed.txt], got %v", rep2.Edited)
	}

	// ResetFiles leaves foreign, frozen, and user-edited files intact.
	if _, err := ResetFiles(root, st); err != nil {
		t.Fatalf("ResetFiles: %v", err)
	}
	for p, want := range map[string]string{
		foreignPath:   "user",
		frozenPath:    "live-token",
		occupiedPath:  "occupied-by-user",
		outsideSecret: "DO_NOT_TOUCH",
	} {
		if got, err := os.ReadFile(p); err != nil || string(got) != want {
			t.Fatalf("%s altered after ResetFiles: %q err=%v", p, got, err)
		}
	}
}
