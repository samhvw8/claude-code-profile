package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func tokenTestPaths(t *testing.T, profiles ...string) *config.Paths {
	t.Helper()
	root := t.TempDir()
	paths := &config.Paths{CcpDir: filepath.Join(root, "ccp"), ProfilesDir: filepath.Join(root, "ccp", "profiles"), ClaudeDir: filepath.Join(root, "home", ".claude"), GlobalClaudeDir: filepath.Join(root, "home", ".claude")}
	for _, p := range profiles {
		dir := paths.ProfileDir(p)
		for _, sub := range []string{"skills", "rules"} {
			if err := os.MkdirAll(filepath.Join(dir, sub), 0755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
		state := `{"oauthAccount":{"emailAddress":"p@example.com"},"theme":"` + p + `"}`
		if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(state), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}

func linksOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if target, err := os.Readlink(filepath.Join(dir, e.Name())); err == nil {
			out[e.Name()] = target
		} else {
			out[e.Name()] = "(file)"
		}
	}
	return out
}

// The token-run folder is built like an account folder, holds no binding,
// is seeded once, prunes links into another profile, and never touches the
// account folder.
func TestLinkTokenRun_Layout(t *testing.T) {
	paths := tokenTestPaths(t, "a", "b")
	acctDir, _, err := LinkAccount(paths, "c1", "a", false)
	if err != nil {
		t.Fatal(err)
	}
	before := linksOf(t, acctDir)

	dir, _, err := LinkTokenRun(paths, "c1", "b")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(paths.TokenRunsDir(), "c1", "b")
	if abs, _ := filepath.Abs(want); dir != abs {
		t.Fatalf("dir = %q, want %q", dir, abs)
	}
	profB, _ := filepath.Abs(paths.ProfileDir("b"))
	for _, name := range []string{"skills", "rules", "settings.json"} {
		if target, err := os.Readlink(filepath.Join(dir, name)); err != nil || target != filepath.Join(profB, name) {
			t.Errorf("%s -> %q (%v), want a link into profile b", name, target, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, AccountFile)); !os.IsNotExist(err) {
		t.Errorf("token-run folder has a binding: %v", err)
	}
	state, err := os.ReadFile(filepath.Join(dir, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(state), "oauthAccount") || !strings.Contains(string(state), `"theme": "b"`) {
		t.Errorf("seed = %s", state)
	}
	if info, _ := os.Lstat(filepath.Join(dir, ".claude.json")); info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0600 {
		t.Errorf(".claude.json mode %v", info.Mode())
	}

	// Seeded once, never overwritten; a stale link into profile a is pruned.
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"mine":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	profA, _ := filepath.Abs(paths.ProfileDir("a"))
	if err := os.Symlink(filepath.Join(profA, "skills"), filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LinkTokenRun(paths, "c1", "b"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, ".claude.json")); string(got) != `{"mine":true}` {
		t.Errorf("state overwritten: %s", got)
	}
	if _, err := os.Lstat(filepath.Join(dir, "old")); !os.IsNotExist(err) {
		t.Errorf("stale link kept: %v", err)
	}

	after := linksOf(t, acctDir)
	if len(before) != len(after) {
		t.Fatalf("account folder changed: %v -> %v", before, after)
	}
	for k, v := range before {
		if after[k] != v {
			t.Errorf("account entry %s: %q -> %q", k, v, after[k])
		}
	}
	if p, _ := AccountProfile(acctDir); p != "a" {
		t.Errorf("account relinked to %q", p)
	}

	// A new profile entry reaches existing token-run folders on refresh.
	if err := os.MkdirAll(filepath.Join(paths.ProfileDir("b"), "agents"), 0755); err != nil {
		t.Fatal(err)
	}
	RefreshAccounts(paths, "b")
	if _, err := os.Readlink(filepath.Join(dir, "agents")); err != nil {
		t.Errorf("refresh did not link the new entry: %v", err)
	}
}

func TestTokenRunInfo_ConfigDirProfile(t *testing.T) {
	paths := tokenTestPaths(t, "a", "b")
	dir := TokenRunDir(paths, "c1", "b")
	if a, p, ok := TokenRunInfo(paths, dir+"/"); !ok || a != "c1" || p != "b" {
		t.Errorf("TokenRunInfo = %q %q %v", a, p, ok)
	}
	if prof, acct := ConfigDirProfile(paths, dir); prof != "b" || acct != "c1" {
		t.Errorf("ConfigDirProfile = %q %q", prof, acct)
	}
	if prof, ok := CcpConfigDirProfile(paths, dir); !ok || prof != "b" {
		t.Errorf("CcpConfigDirProfile = %q %v", prof, ok)
	}
	if _, _, ok := TokenRunInfo(paths, paths.ProfileDir("b")); ok {
		t.Error("a profile folder read as a token-run folder")
	}
	if _, _, ok := TokenRunInfo(paths, filepath.Join(paths.TokenRunsDir(), "c1", "shared")); ok {
		t.Error("token-run folder for shared accepted")
	}
}

// Every binding writer carries token_created forward.
func TestBindingWritersKeepTokenCreated(t *testing.T) {
	paths := tokenTestPaths(t, "a", "b")
	dir, _, err := LinkAccount(paths, "c1", "a", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := SetAccountTokenCreated(dir, "2026-11-28"); err != nil {
		t.Fatal(err)
	}
	check := func(step string) {
		t.Helper()
		if got := ReadAccount(paths, "c1").TokenCreated; got != "2026-11-28" {
			t.Errorf("after %s: token_created = %q", step, got)
		}
	}
	if err := SetAccountPool(dir, "p"); err != nil {
		t.Fatal(err)
	}
	check("pool")
	if err := SetAccountMigratedFrom(dir, "x"); err != nil {
		t.Fatal(err)
	}
	check("migrated_from")
	if _, _, err := LinkAccount(paths, "c1", "b", true); err != nil {
		t.Fatal(err)
	}
	check("relink")
	if err := SetAccountTokenCreated(dir, ""); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, AccountFile))
	if strings.Contains(string(data), "token_created") {
		t.Errorf("cleared token_created still written: %s", data)
	}
	if b := rebound(accountBinding{Profile: "a", TokenCreated: "2026-01-01"}, "b", HarnessAgy); b.TokenCreated != "2026-01-01" {
		t.Errorf("rebound dropped token_created: %+v", b)
	}
}

func TestTokenExpiry(t *testing.T) {
	exp, err := TokenExpiry("2026-11-28")
	if err != nil || TokenDay(exp) != "2027-11-28" {
		t.Fatalf("expiry %v %v", exp, err)
	}
	if !TokenUsable("2026-11-28", exp.Add(-time.Minute)) || TokenUsable("2026-11-28", exp) {
		t.Error("usable around the expiry")
	}
	if TokenUsable("", time.Now()) || TokenUsable("28/11/2026", time.Now()) {
		t.Error("missing or invalid day usable")
	}
}
