package source

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testSHA = "0123456789abcdef0123456789abcdef01234567"

// hordo.toml holds what the user chose; the resolved commit goes to hordo.lock,
// and nothing machine-specific (no timestamp) is written to either file.
func TestRegistrySave_SplitsLock(t *testing.T) {
	hordoDir := t.TempDir()
	r := NewRegistry(hordoDir)
	if err := r.AddSource("o/r", Source{Provider: "git", URL: "https://x/o/r.git", Path: filepath.Join(hordoDir, "sources", "o--r"), Ref: "main", Commit: testSHA}); err != nil {
		t.Fatal(err)
	}
	if err := r.AddInstalled("o/r", "skills/x"); err != nil {
		t.Fatal(err)
	}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}

	cfg := readFile(t, filepath.Join(hordoDir, "hordo.toml"))
	for _, unwanted := range []string{"commit", "updated", "checksum"} {
		if strings.Contains(cfg, unwanted) {
			t.Errorf("hordo.toml contains %q:\n%s", unwanted, cfg)
		}
	}
	if !strings.Contains(cfg, "skills/x") {
		t.Errorf("hordo.toml lost installed items:\n%s", cfg)
	}
	lock := readFile(t, filepath.Join(hordoDir, "hordo.lock"))
	if !strings.Contains(lock, testSHA) || strings.Contains(lock, "updated") {
		t.Errorf("hordo.lock = \n%s", lock)
	}

	// Saving again without a change writes the same bytes: two machines agree.
	r2, err := LoadRegistry(filepath.Join(hordoDir, "registry.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if src, _ := r2.GetSource("o/r"); src.Commit != testSHA {
		t.Errorf("commit = %q after reload, want %q", src.Commit, testSHA)
	}
	if err := r2.AddInstalled("o/r", "skills/x"); err != nil {
		t.Fatal(err)
	}
	if err := r2.Save(); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(hordoDir, "hordo.toml")); got != cfg {
		t.Errorf("hordo.toml changed on a no-op save:\n%s\nvs\n%s", cfg, got)
	}
}

// A hordo.toml written before hordo.lock still carries commit: it is read, and
// the next save moves it into hordo.lock.
func TestLoadRegistry_MigratesLegacyCommit(t *testing.T) {
	hordoDir := t.TempDir()
	legacy := "[sources.'o/r']\nprovider = 'git'\nurl = 'u'\npath = 'sources/o--r'\ncommit = '" + testSHA + "'\nupdated = 2026-10-21T07:46:31+07:00\ninstalled = ['skills/x']\n"
	if err := os.WriteFile(filepath.Join(hordoDir, "hordo.toml"), []byte(legacy), 0644); err != nil {
		t.Fatal(err)
	}
	r, err := LoadRegistry(filepath.Join(hordoDir, "registry.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if src, _ := r.GetSource("o/r"); src.Commit != testSHA {
		t.Fatalf("commit = %q, want legacy %q", src.Commit, testSHA)
	}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	if cfg := readFile(t, filepath.Join(hordoDir, "hordo.toml")); strings.Contains(cfg, "commit") || strings.Contains(cfg, "updated") {
		t.Errorf("hordo.toml still has lock data:\n%s", cfg)
	}
	if !strings.Contains(readFile(t, filepath.Join(hordoDir, "hordo.lock")), testSHA) {
		t.Error("hordo.lock missing the migrated commit")
	}
}

// hordo.lock wins over a stale commit left in hordo.toml.
func TestLoadRegistry_LockWins(t *testing.T) {
	hordoDir := t.TempDir()
	other := strings.Repeat("f", 40)
	os.WriteFile(filepath.Join(hordoDir, "hordo.toml"), []byte("[sources.'o/r']\nprovider = 'git'\nurl = 'u'\npath = 'p'\ncommit = '"+other+"'\n"), 0644)
	os.WriteFile(filepath.Join(hordoDir, "hordo.lock"), []byte("version = 1\n[sources.'o/r']\ncommit = '"+testSHA+"'\n"), 0644)
	r, err := LoadRegistry(filepath.Join(hordoDir, "registry.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if src, _ := r.GetSource("o/r"); src.Commit != testSHA {
		t.Errorf("commit = %q, want the lock's %q", src.Commit, testSHA)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// hordo.toml is often a symlink into a dotfiles repo: hordo.lock goes beside the
// real file, so the pair is synced together.
func TestRegistrySave_LockBesideLinkedConfig(t *testing.T) {
	root := t.TempDir()
	hordoDir, dotfiles := filepath.Join(root, "hordo"), filepath.Join(root, "dotfiles")
	os.MkdirAll(hordoDir, 0755)
	os.MkdirAll(dotfiles, 0755)
	os.WriteFile(filepath.Join(dotfiles, "hordo.toml"), []byte("default_registry = 'skills.sh'\n"), 0644)
	if err := os.Symlink(filepath.Join(dotfiles, "hordo.toml"), filepath.Join(hordoDir, "hordo.toml")); err != nil {
		t.Fatal(err)
	}

	r := NewRegistry(hordoDir)
	r.AddSource("o/r", Source{Provider: "git", URL: "u", Path: filepath.Join(hordoDir, "sources", "o--r"), Commit: testSHA})
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(hordoDir, "hordo.lock")); !os.IsNotExist(err) {
		t.Error("hordo.lock written into ~/.hordo, outside the dotfiles repo")
	}
	if !strings.Contains(readFile(t, filepath.Join(dotfiles, "hordo.lock")), testSHA) {
		t.Error("hordo.lock not beside the real hordo.toml")
	}
	r2, err := LoadRegistry(filepath.Join(hordoDir, "registry.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if src, _ := r2.GetSource("o/r"); src.Commit != testSHA {
		t.Errorf("commit = %q after reload", src.Commit)
	}
}
