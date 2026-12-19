package migration

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/samhvw8/harness-ordo/internal/config"
)

type memCredStore struct {
	items       map[string]memCredItem
	deleteCalls []string
}

type memCredItem struct {
	acct   string
	secret []byte
}

func newMemCredStore() *memCredStore {
	return &memCredStore{items: map[string]memCredItem{}}
}

func (m *memCredStore) Get(key string) ([]byte, string, bool, error) {
	it, ok := m.items[key]
	if !ok {
		return nil, "", false, nil
	}
	return slices.Clone(it.secret), it.acct, true, nil
}

func (m *memCredStore) Set(key, acct string, secret []byte) error {
	m.items[key] = memCredItem{acct: acct, secret: slices.Clone(secret)}
	return nil
}

func (m *memCredStore) Delete(key, _ string) (string, error) {
	m.deleteCalls = append(m.deleteCalls, key)
	delete(m.items, key)
	return "", nil
}

func TestUpgradeLegacyCcp_DryRunFullAndIdempotent(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	legacyDir := filepath.Join(home, ".ccp")
	hordoDir := filepath.Join(home, ".hordo")
	geminiDir := filepath.Join(home, ".gemini")
	agyCfgDir := filepath.Join(geminiDir, "config")
	dotsDir := filepath.Join(root, "dotfiles")
	projDir := filepath.Join(root, "project")

	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", hordoDir)
	t.Setenv("CCP_DIR", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("OMP_AGENT_DIR", filepath.Join(home, ".omp", "agent"))
	t.Setenv("OPENCODE_CONFIG_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(home, ".pi", "agent"))

	for _, d := range []string{
		filepath.Join(legacyDir, "hub", "skills", "s1"),
		filepath.Join(legacyDir, "profiles", "default", "skills"),
		filepath.Join(legacyDir, "profiles", "work", "skills"),
		filepath.Join(legacyDir, "profiles", "shared"),
		filepath.Join(legacyDir, "accounts", "cl1"),
		filepath.Join(legacyDir, "accounts", "agt1"),
		filepath.Join(legacyDir, "state", "render", "codex", "default"),
		filepath.Join(legacyDir, "state", "harnesses"),
		filepath.Join(geminiDir, "antigravity-cli-ccp-agt1"),
		filepath.Join(agyCfgDir, "plugins", "ccp"),
		filepath.Join(agyCfgDir, "plugins", "user-plugin"),
		dotsDir,
		projDir,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Dotfile-symlinked ccp.toml + local ccp.lock.
	dotToml := filepath.Join(dotsDir, "ccp.toml")
	if err := os.WriteFile(dotToml, []byte("default_registry = \"skills.sh\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dotToml, filepath.Join(legacyDir, "ccp.toml")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "ccp.lock"), []byte("version = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"default", "work"} {
		if err := os.WriteFile(filepath.Join(legacyDir, "profiles", p, "profile.toml"), []byte("version = 3\nname = \""+p+"\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "accounts", "cl1", ".ccp-account.toml"), []byte("profile = \"default\"\nharness = \"claude\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "accounts", "agt1", ".ccp-account.toml"), []byte("harness = \"agy\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// ~/.claude -> .ccp/profiles/default
	claudeDir := filepath.Join(home, ".claude")
	if err := os.Symlink(".ccp/profiles/default", claudeDir); err != nil {
		t.Fatal(err)
	}

	// Keychain items for default, work, and cl1 (and stale keychain cache).
	credStore := newMemCredStore()
	for _, rel := range []string{
		filepath.Join("profiles", "default"),
		filepath.Join("profiles", "work"),
		filepath.Join("accounts", "cl1"),
	} {
		oldSvc := KeychainServiceFor(filepath.Join(legacyDir, rel), false)
		if err := credStore.Set(oldSvc, "samhv", []byte(`{"claudeAiOauth":{"accessToken":"tok-`+filepath.Base(rel)+`"}}`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state", "keychain-services-cache.json"), []byte(`{"services":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Legacy plugins/ccp (owned + unowned file) and untouched user-plugin.
	if err := os.WriteFile(filepath.Join(agyCfgDir, "plugins", "ccp", "plugin.json"), []byte(`{"name":"ccp"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyCfgDir, "plugins", "ccp", "hooks.json"), []byte(`{"hooks":{}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyCfgDir, "plugins", "ccp", "user-keep.txt"), []byte("user note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyCfgDir, "plugins", "user-plugin", "plugin.json"), []byte(`{"name":"user-plugin"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// State files with legacy dir paths + opted-in harnesses.
	agyStateJSON := `{
  "profile": "default",
  "root": "` + filepath.Join(legacyDir, "profiles", "default") + `",
  "files": {
    "plugins/ccp/plugin.json": "h1",
    "plugins/ccp/hooks.json": "h2"
  }
}`
	if err := os.WriteFile(filepath.Join(legacyDir, "state", "agy.json"), []byte(agyStateJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state", "codex.json"), []byte(`{"profile":"work","files":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state", "omp-sync-stamp.json"), []byte(`{"profile":"default"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Project mise.toml with CLAUDE_CONFIG_DIR and CCP_CODEX_PROFILE.
	misePath := filepath.Join(projDir, "mise.toml")
	miseBefore := "[env]\n_.path = [\"" + filepath.Join(legacyDir, "bin") + "\"]\nCLAUDE_CONFIG_DIR = \"" + filepath.Join(legacyDir, "profiles", "work") + "\"\nCCP_CODEX_PROFILE = \"work\"\n"
	if err := os.WriteFile(misePath, []byte(miseBefore), 0o644); err != nil {
		t.Fatal(err)
	}

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Dry-run must plan everything without mutating disk, Keychain, or calling sync.
	var drySynced []string
	dryReport, err := UpgradeLegacyCcp(LegacyMigrateOptions{
		Paths:     paths,
		GeminiDir: geminiDir,
		Cwd:       projDir,
		GOOS:      "darwin",
		DryRun:    true,
		CredStore: credStore,
		SyncHarness: func(_ *config.Paths, h, prof string) error {
			drySynced = append(drySynced, h+":"+prof)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("dry-run error: %v", err)
	}
	if dryReport.Conflict {
		t.Fatalf("unexpected conflict in dry-run: %+v", dryReport)
	}
	if len(drySynced) != 0 {
		t.Fatalf("dry-run invoked SyncHarness: %v", drySynced)
	}
	if _, err := os.Lstat(hordoDir); !os.IsNotExist(err) {
		t.Fatalf("dry-run created %s", hordoDir)
	}
	if _, err := os.Lstat(legacyDir); err != nil {
		t.Fatalf("dry-run removed %s: %v", legacyDir, err)
	}
	if gotMise, _ := os.ReadFile(misePath); string(gotMise) != miseBefore {
		t.Fatalf("dry-run modified mise.toml:\n%s", gotMise)
	}
	if len(credStore.items) != 3 {
		t.Fatalf("dry-run modified Keychain store: %d items", len(credStore.items))
	}
	joinedDry := strings.Join(dryReport.Actions, "\n")
	for _, want := range []string{
		"Move " + legacyDir + " -> " + hordoDir,
		"ccp.toml",
		"Repoint " + claudeDir,
		"Copy Keychain item",
		"antigravity-cli-ccp-agt1",
		"Rewrite legacy paths",
		"plugins/ccp",
		"state/render",
		"Re-sync opted-in harness codex",
		"Re-sync opted-in harness agy",
		"Re-sync opted-in harness omp",
		"mise.toml",
	} {
		if !strings.Contains(joinedDry, want) {
			t.Errorf("dry-run actions missing %q:\n%s", want, joinedDry)
		}
	}

	// 2. Real migration run.
	var synced []string
	report, err := UpgradeLegacyCcp(LegacyMigrateOptions{
		Paths:     paths,
		GeminiDir: geminiDir,
		Cwd:       projDir,
		GOOS:      "darwin",
		DryRun:    false,
		CredStore: credStore,
		SyncHarness: func(_ *config.Paths, h, prof string) error {
			synced = append(synced, h+":"+prof)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("UpgradeLegacyCcp error: %v", err)
	}
	if report.Conflict || len(report.Warnings) > 0 {
		t.Fatalf("unexpected conflict/warnings: %+v", report)
	}

	// Verify ~/.ccp moved -> ~/.hordo, dotfile symlink preserved for hordo.toml, hordo.lock renamed.
	if _, err := os.Lstat(legacyDir); !os.IsNotExist(err) {
		t.Errorf("legacyDir %s still exists after move", legacyDir)
	}
	hordoToml := filepath.Join(hordoDir, "hordo.toml")
	if info, err := os.Lstat(hordoToml); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected %s to remain a symlink, got err=%v", hordoToml, err)
	}
	if target, err := os.Readlink(hordoToml); err != nil || target != dotToml {
		t.Errorf("hordo.toml symlink target = %q, want %q", target, dotToml)
	}
	if _, err := os.Stat(filepath.Join(hordoDir, "hordo.lock")); err != nil {
		t.Errorf("hordo.lock missing: %v", err)
	}

	// Verify ~/.claude repointed to .hordo/profiles/default.
	if target, err := os.Readlink(claudeDir); err != nil || target != filepath.Join(".hordo", "profiles", "default") {
		t.Errorf("~/.claude symlink = %q (err=%v), want .hordo/profiles/default", target, err)
	}

	// Verify Keychain copied WITHOUT deleting legacy items, and cache deleted.
	if len(credStore.deleteCalls) != 0 {
		t.Errorf("Keychain Delete called unexpectedly: %v", credStore.deleteCalls)
	}
	for _, rel := range []string{
		filepath.Join("profiles", "default"),
		filepath.Join("profiles", "work"),
		filepath.Join("accounts", "cl1"),
	} {
		oldSvc := KeychainServiceFor(filepath.Join(legacyDir, rel), false)
		newSvc := KeychainServiceFor(filepath.Join(hordoDir, rel), false)
		if _, _, ok, _ := credStore.Get(oldSvc); !ok {
			t.Errorf("legacy Keychain item %s was deleted", oldSvc)
		}
		if sec, _, ok, _ := credStore.Get(newSvc); !ok || !strings.Contains(string(sec), filepath.Base(rel)) {
			t.Errorf("new Keychain item %s missing or wrong secret: ok=%v sec=%q", newSvc, ok, sec)
		}
	}
	if _, err := os.Stat(filepath.Join(hordoDir, "state", "keychain-services-cache.json")); !os.IsNotExist(err) {
		t.Errorf("stale keychain-services-cache.json not removed")
	}

	// Verify agy data dir renamed.
	if _, err := os.Stat(filepath.Join(geminiDir, "antigravity-cli-hordo-agt1")); err != nil {
		t.Errorf("antigravity-cli-hordo-agt1 missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(geminiDir, "antigravity-cli-ccp-agt1")); !os.IsNotExist(err) {
		t.Errorf("antigravity-cli-ccp-agt1 still exists")
	}

	// Verify state/agy.json paths rewritten, plugins/ccp owned files removed, user files untouched, state/render removed.
	agyStateAfter, err := os.ReadFile(filepath.Join(hordoDir, "state", "agy.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(agyStateAfter), legacyDir) || !strings.Contains(string(agyStateAfter), hordoDir) {
		t.Errorf("state/agy.json did not rewrite legacy path:\n%s", agyStateAfter)
	}
	if strings.Contains(string(agyStateAfter), "plugins/ccp/") {
		t.Errorf("state/agy.json still tracks plugins/ccp/: \n%s", agyStateAfter)
	}
	if _, err := os.Stat(filepath.Join(agyCfgDir, "plugins", "ccp", "hooks.json")); !os.IsNotExist(err) {
		t.Errorf("ccp-owned plugins/ccp/hooks.json still exists")
	}
	if _, err := os.Stat(filepath.Join(agyCfgDir, "plugins", "ccp", "user-keep.txt")); err != nil {
		t.Errorf("unowned user-keep.txt in plugins/ccp was deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(agyCfgDir, "plugins", "user-plugin", "plugin.json")); err != nil {
		t.Errorf("user-plugin was touched: %v", err)
	}
	if _, err := os.Stat(filepath.Join(hordoDir, "state", "render")); !os.IsNotExist(err) {
		t.Errorf("state/render cache still exists")
	}

	// Verify harnesses re-synced.
	for _, want := range []string{"codex:work", "agy:default", "omp:default"} {
		if !slices.Contains(synced, want) {
			t.Errorf("missing harness resync %q; got %v", want, synced)
		}
	}

	// Verify mise.toml rewritten.
	miseAfter, _ := os.ReadFile(misePath)
	if strings.Contains(string(miseAfter), ".ccp") || strings.Contains(string(miseAfter), "CCP_") {
		t.Errorf("mise.toml still has legacy references:\n%s", miseAfter)
	}
	for _, want := range []string{
		filepath.Join(hordoDir, "bin"),
		filepath.Join(hordoDir, "profiles", "work"),
		`HORDO_CODEX_PROFILE = "work"`,
	} {
		if !strings.Contains(string(miseAfter), want) {
			t.Errorf("mise.toml missing %q:\n%s", want, miseAfter)
		}
	}

	// 3. Idempotent second run must perform 0 actions and 0 syncs.
	var secondSynced []string
	secondReport, err := UpgradeLegacyCcp(LegacyMigrateOptions{
		Paths:     paths,
		GeminiDir: geminiDir,
		Cwd:       projDir,
		GOOS:      "darwin",
		DryRun:    false,
		CredStore: credStore,
		SyncHarness: func(_ *config.Paths, h, prof string) error {
			secondSynced = append(secondSynced, h+":"+prof)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("second run error: %v", err)
	}
	if len(secondReport.Actions) != 0 || len(secondReport.Warnings) != 0 || len(secondSynced) != 0 {
		t.Errorf("second run was not idempotent: actions=%v warnings=%v synced=%v",
			secondReport.Actions, secondReport.Warnings, secondSynced)
	}
}

func TestUpgradeLegacyCcp_SymlinkedLegacyDir(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	dotsCcp := filepath.Join(root, "dots", "ccp")
	legacyDir := filepath.Join(home, ".ccp")
	hordoDir := filepath.Join(home, ".hordo")

	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", hordoDir)
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	for _, d := range []string{
		home,
		filepath.Join(dotsCcp, "hub"),
		filepath.Join(dotsCcp, "profiles", "default"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(dotsCcp, legacyDir); err != nil {
		t.Fatal(err)
	}

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}

	report, err := UpgradeLegacyCcp(LegacyMigrateOptions{
		Paths:     paths,
		GeminiDir: filepath.Join(home, ".gemini"),
		GOOS:      "linux",
	})
	if err != nil {
		t.Fatalf("symlinked legacy migrate: %v", err)
	}
	if report.Conflict {
		t.Fatalf("unexpected conflict: %+v", report)
	}
	info, err := os.Lstat(hordoDir)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected %s to be a symlink, got err=%v", hordoDir, err)
	}
	target, err := os.Readlink(hordoDir)
	if err != nil || target != dotsCcp {
		t.Errorf("symlink target = %q, want %q", target, dotsCcp)
	}
	if _, err := os.Stat(filepath.Join(dotsCcp, "hub")); err != nil {
		t.Errorf("original symlink target was moved or damaged: %v", err)
	}

	// Second run on symlinked dir must be idempotent and NOT report dual-init conflict.
	report2, err := UpgradeLegacyCcp(LegacyMigrateOptions{
		Paths:     paths,
		GeminiDir: filepath.Join(home, ".gemini"),
		GOOS:      "linux",
	})
	if err != nil {
		t.Fatalf("second run error: %v", err)
	}
	if report2.Conflict || len(report2.Actions) != 0 {
		t.Errorf("second run on symlinked root not idempotent: %+v", report2)
	}
}

func TestUpgradeLegacyCcp_DualInitConflict(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	legacyDir := filepath.Join(home, ".ccp")
	hordoDir := filepath.Join(home, ".hordo")

	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", hordoDir)
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	for _, d := range []string{
		filepath.Join(legacyDir, "hub"),
		filepath.Join(hordoDir, "hub"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "ccp.toml"), []byte("legacy = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hordoDir, "hordo.toml"), []byte("hordo = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	report, err := UpgradeLegacyCcp(LegacyMigrateOptions{
		Paths:     paths,
		GeminiDir: filepath.Join(home, ".gemini"),
		GOOS:      "linux",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !report.Conflict {
		t.Fatalf("expected Conflict = true when both hubs exist")
	}
	if len(report.Warnings) == 0 || !strings.Contains(report.Warnings[0], "refusing to overwrite") {
		t.Errorf("expected conflict warning, got %v", report.Warnings)
	}
	if data, _ := os.ReadFile(filepath.Join(hordoDir, "hordo.toml")); string(data) != "hordo = true\n" {
		t.Errorf("hordo.toml was modified during conflict: %q", data)
	}
}

func TestUpgradeLegacyCcp_SyncWarningNonFatal(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	legacyDir := filepath.Join(home, ".ccp")
	hordoDir := filepath.Join(home, ".hordo")

	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", hordoDir)
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	for _, d := range []string{
		filepath.Join(legacyDir, "hub"),
		filepath.Join(legacyDir, "profiles", "default"),
		filepath.Join(legacyDir, "state"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state", "codex.json"), []byte(`{"profile":"default"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	report, err := UpgradeLegacyCcp(LegacyMigrateOptions{
		Paths:     paths,
		GeminiDir: filepath.Join(home, ".gemini"),
		GOOS:      "linux",
		SyncHarness: func(_ *config.Paths, h, _ string) error {
			return errors.New("boom-" + h)
		},
	})
	if err != nil {
		t.Fatalf("expected non-fatal warning, got error: %v", err)
	}
	if len(report.Warnings) == 0 || !strings.Contains(report.Warnings[0], "boom-codex") {
		t.Errorf("expected sync warning, got %v", report.Warnings)
	}
}
