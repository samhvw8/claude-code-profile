package tree

import (
	"crypto/rand"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sanitizeRelPath(raw string) string {
	raw = strings.ReplaceAll(raw, "\x00", "")
	raw = strings.ReplaceAll(raw, "\\", "/")
	parts := strings.Split(raw, "/")
	var clean []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || p == "." || p == ".." {
			continue
		}
		clean = append(clean, p)
	}
	if len(clean) == 0 {
		return ""
	}
	if len(clean) > 3 {
		clean = clean[:3]
	}
	return strings.Join(clean, "/")
}

func FuzzTreeHashOrderIndependence(f *testing.F) {
	f.Add("a.txt", []byte("hello"), uint8(0), "b/c.json", []byte("{}"), uint8(1), "d/link", "target", uint8(2), "e/dir", uint8(3))
	f.Add("skills/foo/SKILL.md", []byte("# s"), uint8(1), "agents/a.md", []byte("a"), uint8(0), "hooks/run.sh", "../hub/run.sh", uint8(2), "empty", uint8(5))

	f.Fuzz(func(t *testing.T, p1 string, b1 []byte, k1 uint8, p2 string, b2 []byte, k2 uint8, p3, tgt3 string, k3 uint8, p4 string, permSeed uint8) {
		type item struct {
			rel  string
			kind uint8
			data []byte
			tgt  string
			mode fs.FileMode
		}
		rawItems := []item{
			{sanitizeRelPath(p1), k1 % 3, b1, sanitizeRelPath(tgt3), 0o644},
			{sanitizeRelPath(p2), k2 % 3, b2, "t/" + sanitizeRelPath(tgt3), 0o755},
			{sanitizeRelPath(p3), k3 % 3, []byte(tgt3), sanitizeRelPath(tgt3), 0o600},
			{sanitizeRelPath(p4), 2, nil, "", 0o755},
		}

		// Deduplicate relative paths so insertion order cannot overwrite distinct values.
		seen := make(map[string]bool)
		var items []item
		for _, it := range rawItems {
			if it.rel == "" || seen[it.rel] {
				continue
			}
			seen[it.rel] = true
			if it.kind == 1 && it.tgt == "" {
				it.tgt = "fallback-target"
			}
			items = append(items, it)
		}

		addAll := func(tr *Tree, list []item) {
			for _, it := range list {
				switch it.kind {
				case 0:
					tr.AddFile(it.rel, it.data, it.mode)
				case 1:
					tr.AddSymlink(it.rel, it.tgt)
				default:
					tr.AddDir(it.rel, it.mode)
				}
			}
		}

		t1 := New()
		addAll(t1, items)
		h1 := t1.Hash()
		if len(h1) != 64 {
			t.Fatalf("Hash() len = %d (%q), want 64 hex chars", len(h1), h1)
		}

		// Reverse / rotate item order and verify identical hash.
		rev := make([]item, len(items))
		for i := range items {
			shift := int(permSeed) % len(items)
			rev[i] = items[(len(items)-1-i+shift)%len(items)]
		}
		t2 := New()
		addAll(t2, rev)
		h2 := t2.Hash()
		if h1 != h2 {
			t.Fatalf("Hash is order-dependent: %s != %s", h1, h2)
		}

		// Mutating one byte in a file entry must change the hash.
		if len(items) > 0 && items[0].kind == 0 {
			mutated := append([]item(nil), items...)
			newData := append([]byte(nil), items[0].data...)
			if len(newData) == 0 {
				newData = []byte{0x01}
			} else {
				newData[0] ^= 0xff
			}
			mutated[0].data = newData
			t3 := New()
			addAll(t3, mutated)
			if t3.Hash() == h1 {
				t.Fatalf("mutating file bytes did not change Tree.Hash()")
			}
		}
	})
}

func FuzzOwnedSyncerStateMachine(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6}, "settings.json", "CLAUDE.md", []byte(`{"a":1}`))
	f.Add([]byte{1, 3, 0, 5, 2, 4, 6}, "nested/file.txt", "auth.json", []byte("body"))

	f.Fuzz(func(t *testing.T, ops []byte, relA, frozenRel string, payload []byte) {
		relA = sanitizeRelPath(relA)
		if relA == "" {
			relA = "item.txt"
		}
		relA = "owned/" + relA
		frozenRel = sanitizeRelPath(frozenRel)
		if frozenRel == "" {
			frozenRel = "protected.json"
		}
		frozenRel = "frozen/" + frozenRel
		foreignRel := "foreign-user-note.txt"

		root := t.TempDir()
		statePath := filepath.Join(t.TempDir(), "state.json")
		outsideFile := filepath.Join(t.TempDir(), "secret.txt")
		if err := os.WriteFile(outsideFile, []byte("DO_NOT_OVERWRITE"), 0o644); err != nil {
			t.Fatal(err)
		}

		st := &OwnedState{
			Files:   make(map[string]string),
			Pending: make(map[string]string),
			Profile: "fuzz",
			Root:    root,
		}
		// Seed a foreign file on disk that must NEVER be removed.
		if err := os.WriteFile(filepath.Join(root, foreignRel), []byte("user"), 0o644); err != nil {
			t.Fatal(err)
		}
		// Seed an unrelated symlink on disk pointing outside root; SyncFiles overwriting relA
		// through an unowned symlink must never write to outsideFile.
		escapedRel := "escape.txt"
		if escapedRel == relA {
			escapedRel = "escape2.txt"
		}
		_ = os.Symlink(outsideFile, filepath.Join(root, escapedRel))

		desired := make(map[string][]byte)
		opts := SyncOptions{
			Frozen: func(rel string) bool { return rel == frozenRel },
			ModeFn: func(rel string) fs.FileMode {
				if strings.HasSuffix(rel, ".sh") {
					return 0o755
				}
				return 0o644
			},
			Persist: func(s *OwnedState) error { return SaveOwnedState(statePath, s, false) },
		}

		for i, op := range ops {
			switch op % 6 {
			case 0: // Sync with desired relA
				desired[relA] = payload
				_, _, _ = SyncFiles(root, st, desired, opts)
			case 1: // Drop relA from desired (prune owned)
				delete(desired, relA)
				_, _, _ = SyncFiles(root, st, desired, opts)
			case 2: // Attempt to sync frozen file
				desired[frozenRel] = payload
				_, _, _ = SyncFiles(root, st, desired, opts)
			case 3: // Mutate relA externally on disk
				p := filepath.Join(root, relA)
				if info, err := os.Lstat(p); err == nil && !info.IsDir() {
					var buf [4]byte
					_, _ = rand.Read(buf[:])
					_ = os.WriteFile(p, append([]byte("ext-"), buf[:]...), 0o644)
				}
			case 4: // Reset all owned files
				_, err := ResetFiles(root, st)
				if err != nil {
					t.Fatalf("step %d ResetFiles error: %v", i, err)
				}
				if len(st.Files) != 0 {
					t.Fatalf("step %d ResetFiles left st.Files=%v", i, st.Files)
				}
			case 5: // Reload state from disk and verify consistency
				if err := SaveOwnedState(statePath, st, false); err != nil {
					t.Fatalf("SaveOwnedState: %v", err)
				}
				loaded, err := LoadOwnedState(statePath)
				if err != nil {
					t.Fatalf("LoadOwnedState: %v", err)
				}
				if loaded == nil {
					t.Fatalf("LoadOwnedState returned nil after save")
				}
				st = loaded
			}

			// Invariants after every step:
			// 1. Foreign file must still exist untouched.
			gotForeign, err := os.ReadFile(filepath.Join(root, foreignRel))
			if err != nil || string(gotForeign) != "user" {
				t.Fatalf("step %d foreign file damaged: data=%q err=%v", i, gotForeign, err)
			}
			// 2. Outside symlink target must never be overwritten.
			gotOutside, err := os.ReadFile(outsideFile)
			if err != nil || string(gotOutside) != "DO_NOT_OVERWRITE" {
				t.Fatalf("step %d outside symlink target modified: %q err=%v", i, gotOutside, err)
			}
		}
	})
}
