package cmd

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/migration"
)

type fakeMigrateCredStore struct {
	secrets map[string][]byte
}

func (f *fakeMigrateCredStore) Get(service string) ([]byte, string, bool, error) {
	b, ok := f.secrets[service]
	if !ok {
		return nil, "", false, nil
	}
	return slices.Clone(b), "samhv", true, nil
}

func (f *fakeMigrateCredStore) Set(service, _ string, data []byte) error {
	f.secrets[service] = slices.Clone(data)
	return nil
}

func (f *fakeMigrateCredStore) Delete(service, _ string) (string, error) {
	delete(f.secrets, service)
	return "", nil
}

func clearHordoAndCcpTestEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"CCP_DIR", "HORDO_DIR", "CLAUDE_CONFIG_DIR",
		"CCP_BYPASS", "HORDO_BYPASS", "CCP_PROFILE", "HORDO_PROFILE",
		"CCP_RENDER", "HORDO_RENDER", "CCP_AGY_CONFIG_DIR", "HORDO_AGY_CONFIG_DIR",
		"CCP_PI_AGENT_DIR", "HORDO_PI_AGENT_DIR",
		"CCP_CODEX_PROFILE", "HORDO_CODEX_PROFILE",
		"CCP_AGY_PROFILE", "HORDO_AGY_PROFILE",
		"CCP_OMP_PROFILE", "HORDO_OMP_PROFILE",
		"CCP_OPENCODE_PROFILE", "HORDO_OPENCODE_PROFILE",
		"CCP_PI_PROFILE", "HORDO_PI_PROFILE",
	} {
		t.Setenv(k, "")
	}
}

func seedAllHubTypes(t *testing.T, root string) {
	t.Helper()
	for _, ht := range config.AllHubItemTypes() {
		if err := os.MkdirAll(filepath.Join(root, "hub", string(ht)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrateCmd_LegacyCcpToHordo_AllHarnessesDoctorAndIdempotent(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	legacyDir := filepath.Join(home, ".ccp")
	hordoDir := filepath.Join(home, ".hordo")
	projDir := filepath.Join(tmp, "proj")
	codexHome := filepath.Join(home, ".codex")
	opencodeDir := filepath.Join(home, ".config", "opencode")
	ompDir := filepath.Join(home, ".omp", "agent")
	piDir := filepath.Join(home, ".pi", "agent")

	clearHordoAndCcpTestEnv(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("HORDO_DIR", hordoDir)
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("OMP_AGENT_DIR", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("PI_CONFIG_DIR", "")
	t.Setenv("PI_CONFIG_FILES", "")
	t.Setenv("OMP_PROFILE", "")
	t.Setenv("PI_PROFILE", "")

	for _, d := range []string{
		home, projDir, codexHome, opencodeDir, ompDir, piDir,
		filepath.Join(legacyDir, "hub", "skills", "legacy-skill"),
		filepath.Join(legacyDir, "hub", "agents"),
		filepath.Join(legacyDir, "hub", "hooks", "guard"),
		filepath.Join(legacyDir, "hub", "rules"),
		filepath.Join(legacyDir, "profiles", "default", "agents"),
		filepath.Join(legacyDir, "profiles", "default", "hooks"),
		filepath.Join(legacyDir, "profiles", "default", "rules"),
		filepath.Join(legacyDir, "profiles", "work"),
		filepath.Join(legacyDir, "profiles", "shared"),
		filepath.Join(legacyDir, "state", "render", "codex", "default"),
		filepath.Join(legacyDir, "state", "harnesses"),
		filepath.Join(home, ".gemini", "antigravity-cli-ccp-agt1"),
		filepath.Join(home, ".gemini", "config", "plugins", "ccp"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(projDir)
	seedAllHubTypes(t, legacyDir)

	if err := os.WriteFile(filepath.Join(legacyDir, "hub", "skills", "legacy-skill", "SKILL.md"), []byte("---\ndescription: legacy\n---\nBody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "hub", "hooks", "guard", "hooks.json"), []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo ok"}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "hub", "rules", "style.md"), []byte("---\ndescription: style rule\n---\nFollow style.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "hub", "agents", "helper.md"), []byte("---\ndescription: helper agent\n---\nHelp.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "ccp.toml"), []byte("default_registry = \"skills.sh\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "ccp.lock"), []byte("version = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "profiles", "default", "profile.toml"), []byte("version = 3\nname = \"default\"\n[hub]\nhooks = [\"guard\"]\nrules = [\"style.md\"]\nagents = [\"helper.md\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "profiles", "default", "CLAUDE.md"), []byte("# Default Ctx\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(legacyDir, "hub", "hooks", "guard"), filepath.Join(legacyDir, "profiles", "default", "hooks", "guard")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(legacyDir, "hub", "rules", "style.md"), filepath.Join(legacyDir, "profiles", "default", "rules", "style.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(legacyDir, "hub", "agents", "helper.md"), filepath.Join(legacyDir, "profiles", "default", "agents", "helper.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "profiles", "work", "profile.toml"), []byte("version = 3\nname = \"work\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "profiles", "work", "CLAUDE.md"), []byte("# Work Ctx\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".ccp/profiles/default", filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}

	// Legacy agy plugin files + unowned user file.
	if err := os.WriteFile(filepath.Join(home, ".gemini", "config", "plugins", "ccp", "plugin.json"), []byte(`{"name":"ccp"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gemini", "config", "plugins", "ccp", "hooks.json"), []byte(`{"hooks":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gemini", "config", "plugins", "ccp", "user-keep.txt"), []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Legacy opted-in harness state files + generated headers.
	if err := os.WriteFile(filepath.Join(legacyDir, "state", "agy.json"), []byte(`{"profile":"default","files":{"plugins/ccp/plugin.json":"h1","plugins/ccp/hooks.json":"h2"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state", "codex.json"), []byte(`{"profile":"work","files":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state", "omp-sync-stamp.json"), []byte(`{"profile":"default"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state", "opencode.json"), []byte(`{"profile":"default","files":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state", "harnesses", "pi.json"), []byte(`{"profile":"default","files":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ompDir, "RULES.md"), []byte("<!-- generated by ccp: do not edit -->\nold\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Project mise.toml with legacy paths and env vars.
	miseBefore := "[env]\n_.path = [\"" + filepath.Join(legacyDir, "bin") + "\"]\nCLAUDE_CONFIG_DIR = \"" + filepath.Join(legacyDir, "profiles", "work") + "\"\nCCP_CODEX_PROFILE = \"work\"\n"
	if err := os.WriteFile(filepath.Join(projDir, "mise.toml"), []byte(miseBefore), 0o644); err != nil {
		t.Fatal(err)
	}

	// Mock Keychain store so darwin Keychain migration is proven without hitting real Keychain.
	oldDefaultSvc := migration.KeychainServiceFor(filepath.Clean(filepath.Join(legacyDir, "profiles", "default")), false)
	newDefaultSvc := migration.KeychainServiceFor(filepath.Clean(filepath.Join(hordoDir, "profiles", "default")), false)
	credStore := &fakeMigrateCredStore{
		secrets: map[string][]byte{
			oldDefaultSvc: []byte(`{"claudeAiOauth":{"accessToken":"tok-default"}}`),
		},
	}
	origCredFactory := newMigrateCredentialStore
	newMigrateCredentialStore = func(string) (migration.CredentialStore, error) { return credStore, nil }
	t.Cleanup(func() { newMigrateCredentialStore = origCredFactory })

	origInspector := newDoctorKeychainInspector
	newDoctorKeychainInspector = func() migration.KeychainInspector { return fakeDoctorInspector{} }
	t.Cleanup(func() { newDoctorKeychainInspector = origInspector })

	// Uninitialized root command prints clear migration hint when ~/.ccp exists.
	rootOut, err := captureStdout(t, func() error {
		runRoot(rootCmd, nil)
		return nil
	})
	if err != nil {
		t.Fatalf("captureStdout runRoot: %v", err)
	}
	if !strings.Contains(rootOut, "hordo migrate --dry-run") || !strings.Contains(rootOut, "hordo migrate") {
		t.Errorf("runRoot missing legacy migration hint:\n%s", rootOut)
	}

	// 1. --dry-run prints plan and performs zero disk/store mutations.
	migrateDryRun = true
	migrateFrom = ""
	t.Cleanup(func() { migrateDryRun = false; migrateFrom = "" })
	dryOut, err := captureStdout(t, func() error { return runMigrate(migrateCmd, nil) })
	if err != nil {
		t.Fatalf("migrate --dry-run: %v", err)
	}
	if !strings.Contains(dryOut, "Migrations that would run:") || !strings.Contains(dryOut, "Move "+legacyDir+" -> "+hordoDir) {
		t.Errorf("unexpected dry-run output:\n%s", dryOut)
	}
	if _, err := os.Stat(legacyDir); err != nil {
		t.Fatalf("dry-run moved legacyDir: %v", err)
	}
	if _, err := os.Stat(hordoDir); !os.IsNotExist(err) {
		t.Fatalf("dry-run created hordoDir: %v", err)
	}
	if _, ok := credStore.secrets[newDefaultSvc]; ok {
		t.Fatalf("dry-run copied keychain secret")
	}
	if gotMise, _ := os.ReadFile(filepath.Join(projDir, "mise.toml")); string(gotMise) != miseBefore {
		t.Fatalf("dry-run mutated mise.toml:\n%s", gotMise)
	}

	// 2. Real migrate upgrades everything cleanly.
	migrateDryRun = false
	migOut, err := captureStdout(t, func() error {
		return runMigrate(migrateCmd, nil)
	})
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !strings.Contains(migOut, "Migrations complete!") {
		t.Errorf("migrate missing completion line:\n%s", migOut)
	}

	if _, err := os.Lstat(legacyDir); !os.IsNotExist(err) {
		t.Errorf("legacyDir still exists after migrate: %v", err)
	}
	if _, err := os.Stat(filepath.Join(hordoDir, "hordo.toml")); err != nil {
		t.Errorf("hordo.toml missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(hordoDir, "hordo.lock")); err != nil {
		t.Errorf("hordo.lock missing: %v", err)
	}
	if linkTarget, err := os.Readlink(filepath.Join(home, ".claude")); err != nil || linkTarget != ".hordo/profiles/default" {
		t.Errorf("~/.claude = %q (err=%v), want .hordo/profiles/default", linkTarget, err)
	}
	if runtime.GOOS == "darwin" {
		if got := string(credStore.secrets[newDefaultSvc]); !strings.Contains(got, "tok-default") {
			t.Errorf("new keychain secret = %q", got)
		}
		if _, ok := credStore.secrets[oldDefaultSvc]; !ok {
			t.Errorf("old keychain secret was deleted; expected non-destructive copy")
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "antigravity-cli-hordo-agt1")); err != nil {
		t.Errorf("renamed agy dir missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "config", "plugins", "ccp", "hooks.json")); !os.IsNotExist(err) {
		t.Errorf("legacy plugins/ccp/hooks.json still exists")
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "config", "plugins", "ccp", "user-keep.txt")); err != nil {
		t.Errorf("unowned user-keep.txt was deleted: %v", err)
	}

	// Opted-in harnesses re-synced to hordo.
	agyHooks, err := os.ReadFile(filepath.Join(home, ".gemini", "config", "plugins", "hordo", "hooks.json"))
	if err != nil || !strings.Contains(string(agyHooks), "hook-adapt agy") {
		t.Errorf("plugins/hordo/hooks.json = %q (err=%v)", agyHooks, err)
	}
	codexAgents, err := os.ReadFile(filepath.Join(codexHome, "AGENTS.md"))
	if err != nil || !strings.Contains(string(codexAgents), "Work Ctx") {
		t.Errorf("codex AGENTS.md = %q (err=%v)", codexAgents, err)
	}
	ompRules, err := os.ReadFile(filepath.Join(ompDir, "RULES.md"))
	if err != nil || !strings.Contains(string(ompRules), "Follow style.") || !strings.Contains(string(ompRules), "<!-- generated by hordo") {
		t.Errorf("omp RULES.md = %q (err=%v)", ompRules, err)
	}
	opencodeAgent, err := os.ReadFile(filepath.Join(opencodeDir, "agent", "helper.md"))
	if err != nil || !strings.Contains(string(opencodeAgent), "Help.") {
		t.Errorf("opencode agent/helper.md = %q (err=%v)", opencodeAgent, err)
	}
	piAgents, err := os.ReadFile(filepath.Join(piDir, "AGENTS.md"))
	if err != nil || !strings.Contains(string(piAgents), "Default Ctx") {
		t.Errorf("pi AGENTS.md = %q (err=%v)", piAgents, err)
	}

	gotMise, err := os.ReadFile(filepath.Join(projDir, "mise.toml"))
	if err != nil || !strings.Contains(string(gotMise), "HORDO_CODEX_PROFILE") || !strings.Contains(string(gotMise), filepath.Join(hordoDir, "profiles", "work")) {
		t.Errorf("rewritten mise.toml unexpected:\n%s (err=%v)", gotMise, err)
	}

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	if rem := missingOrStaleGlobalShims(paths); len(rem) != 0 {
		t.Errorf("missing global shims after migrate: %v", rem)
	}

	// 3. hordo doctor passes cleanly after migration.
	docOut, err := captureStdout(t, func() error { return runCcp(t, "doctor") })
	if err != nil {
		t.Fatalf("doctor after migrate: %v", err)
	}
	if !strings.Contains(docOut, "All checks passed!") {
		t.Errorf("doctor after migrate did not pass cleanly:\n%s", docOut)
	}

	// 4. Second migrate is 100% idempotent.
	mig2Out, err := captureStdout(t, func() error { return runMigrate(migrateCmd, nil) })
	if err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	if !strings.Contains(mig2Out, "No migrations needed - everything is up to date.") {
		t.Errorf("second migrate was not idempotent:\n%s", mig2Out)
	}
}

func TestDoctor_LegacyCcpWarnings(t *testing.T) {
	origInspector := newDoctorKeychainInspector
	newDoctorKeychainInspector = func() migration.KeychainInspector { return fakeDoctorInspector{} }
	t.Cleanup(func() { newDoctorKeychainInspector = origInspector })

	t.Run("warns when legacy CCP_* env var is set", func(t *testing.T) {
		clearHordoAndCcpTestEnv(t)
		paths := accountCmdEnv(t, "default")
		seedAllHubTypes(t, paths.HordoDir)
		os.Symlink(paths.ProfileDir("default"), paths.GlobalClaudeDir)
		if _, err := ensureAllGlobalShims(paths); err != nil {
			t.Fatal(err)
		}
		t.Setenv("CCP_CODEX_PROFILE", "default")

		out, err := captureStdout(t, func() error { return runCcp(t, "doctor") })
		if err != nil {
			t.Fatalf("doctor: %v", err)
		}
		if !strings.Contains(out, "Checking legacy ccp state... WARN") || !strings.Contains(out, "CCP_CODEX_PROFILE") || !strings.Contains(out, "HORDO_*") {
			t.Errorf("doctor missing legacy CCP_* env warning:\n%s", out)
		}
	})

	t.Run("warns when legacy .ccp exists alongside .hordo", func(t *testing.T) {
		clearHordoAndCcpTestEnv(t)
		paths := accountCmdEnv(t, "default")
		seedAllHubTypes(t, paths.HordoDir)
		os.Symlink(paths.ProfileDir("default"), paths.GlobalClaudeDir)
		if _, err := ensureAllGlobalShims(paths); err != nil {
			t.Fatal(err)
		}
		legacyHub := filepath.Join(migration.LegacyCcpDir(paths), "hub")
		if err := os.MkdirAll(legacyHub, 0o755); err != nil {
			t.Fatal(err)
		}

		out, err := captureStdout(t, func() error { return runCcp(t, "doctor") })
		if err != nil {
			t.Fatalf("doctor: %v", err)
		}
		if !strings.Contains(out, "Checking legacy ccp state... WARN") || !strings.Contains(out, "exists alongside") || !strings.Contains(out, "hordo migrate") {
			t.Errorf("doctor missing legacy .ccp warning:\n%s", out)
		}
	})

	t.Run("uninitialized hordo with legacy .ccp hints hordo migrate", func(t *testing.T) {
		clearHordoAndCcpTestEnv(t)
		tmp := t.TempDir()
		home := filepath.Join(tmp, "home")
		t.Setenv("HOME", home)
		t.Setenv("HORDO_DIR", filepath.Join(home, ".hordo"))
		if err := os.MkdirAll(filepath.Join(home, ".ccp", "hub"), 0o755); err != nil {
			t.Fatal(err)
		}

		out, err := captureStdout(t, func() error { return runCcp(t, "doctor") })
		if err != nil {
			t.Fatalf("doctor: %v", err)
		}
		if !strings.Contains(out, "hordo migrate --dry-run") || !strings.Contains(out, "hordo migrate") {
			t.Errorf("uninitialized doctor missing migrate hint:\n%s", out)
		}
	})
}
