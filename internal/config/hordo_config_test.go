package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHordoConfig_AccountRulesRoundTrip(t *testing.T) {
	dir := t.TempDir()

	// Missing hordo.toml yields empty global rules.
	cfg, err := LoadHordoConfig(dir)
	if err != nil {
		t.Fatalf("LoadHordoConfig missing: %v", err)
	}
	if got := cfg.GlobalAccountRule("agy"); got != "" {
		t.Fatalf("missing config GlobalAccountRule(agy) = %q, want empty", got)
	}

	cfg.SetGlobalAccountRule("agy", "auto")
	cfg.SetGlobalAccountRule("codex", "auto:work")
	if err := cfg.Save(dir); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := LoadHordoConfig(dir)
	if err != nil {
		t.Fatalf("LoadHordoConfig reload: %v", err)
	}
	if got := reloaded.GlobalAccountRule("agy"); got != "auto" {
		t.Errorf("GlobalAccountRule(agy) = %q, want auto", got)
	}
	if got := reloaded.GlobalAccountRule("codex"); got != "auto:work" {
		t.Errorf("GlobalAccountRule(codex) = %q, want auto:work", got)
	}
	if got := reloaded.GlobalAccountRule("claude"); got != "" {
		t.Errorf("GlobalAccountRule(claude) = %q, want empty", got)
	}

	// Clearing all rules removes [account_rules] from hordo.toml.
	reloaded.SetGlobalAccountRule("agy", "")
	reloaded.SetGlobalAccountRule("codex", "")
	if err := reloaded.Save(dir); err != nil {
		t.Fatalf("Save cleared: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "hordo.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "account_rules") {
		t.Errorf("cleared hordo.toml still contains account_rules:\n%s", raw)
	}
}

func TestHordoConfigAndLock_LegacyFallbackAndSave(t *testing.T) {
	dir := t.TempDir()
	legacyCfg := "default_registry = \"github\"\n[account_rules]\nclaude = \"work1\"\n"
	if err := os.WriteFile(filepath.Join(dir, "ccp.toml"), []byte(legacyCfg), 0644); err != nil {
		t.Fatal(err)
	}
	legacyLock := "version = 1\n[sources.\"o/r\"]\ncommit = \"abc123\"\n"
	if err := os.WriteFile(filepath.Join(dir, "ccp.lock"), []byte(legacyLock), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadHordoConfig(dir)
	if err != nil {
		t.Fatalf("LoadHordoConfig legacy: %v", err)
	}
	if cfg.DefaultRegistry != "github" || cfg.GlobalAccountRule("claude") != "work1" {
		t.Fatalf("unexpected legacy config: %+v", cfg)
	}
	lock, err := LoadHordoLock(dir)
	if err != nil {
		t.Fatalf("LoadHordoLock legacy: %v", err)
	}
	if lock.Sources["o/r"].Commit != "abc123" {
		t.Fatalf("unexpected legacy lock: %+v", lock)
	}

	// Save always writes hordo.toml / hordo.lock without altering legacy files.
	if err := cfg.Save(dir); err != nil {
		t.Fatalf("Save config: %v", err)
	}
	if err := lock.Save(dir); err != nil {
		t.Fatalf("Save lock: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "hordo.toml")); err != nil {
		t.Errorf("hordo.toml missing: %v", err)
	}
	lockBytes, err := os.ReadFile(filepath.Join(dir, "hordo.lock"))
	if err != nil {
		t.Errorf("hordo.lock missing: %v", err)
	} else if !strings.Contains(string(lockBytes), "# Written by hordo:") {
		t.Errorf("hordo.lock header missing:\n%s", lockBytes)
	}
}
