package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCcpConfig_AccountRulesRoundTrip(t *testing.T) {
	dir := t.TempDir()

	// Missing ccp.toml yields empty global rules.
	cfg, err := LoadCcpConfig(dir)
	if err != nil {
		t.Fatalf("LoadCcpConfig missing: %v", err)
	}
	if got := cfg.GlobalAccountRule("agy"); got != "" {
		t.Fatalf("missing config GlobalAccountRule(agy) = %q, want empty", got)
	}

	cfg.SetGlobalAccountRule("agy", "auto")
	cfg.SetGlobalAccountRule("codex", "auto:work")
	if err := cfg.Save(dir); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := LoadCcpConfig(dir)
	if err != nil {
		t.Fatalf("LoadCcpConfig reload: %v", err)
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

	// Clearing all rules removes [account_rules] from ccp.toml.
	reloaded.SetGlobalAccountRule("agy", "")
	reloaded.SetGlobalAccountRule("codex", "")
	if err := reloaded.Save(dir); err != nil {
		t.Fatalf("Save cleared: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "ccp.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "account_rules") {
		t.Errorf("cleared ccp.toml still contains account_rules:\n%s", raw)
	}
}
