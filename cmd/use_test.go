package cmd

import (
	"os"
	"strings"
	"testing"
)

// ccp use must write only CLAUDE_CONFIG_DIR. Claude Code loads the profile's
// CLAUDE.md and rules from it; the old --add-dir alias and its env var made
// Claude Code 2.1.326+ ask to trust the profile folder on every start.
func TestUpdateProjectEnvWritesOnlyConfigDir(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("mise.toml", []byte("[env]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := updateProjectEnv("/p/dev", "dev"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("mise.toml")
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if !strings.Contains(got, "CLAUDE_CONFIG_DIR") || !strings.Contains(got, "/p/dev") {
		t.Errorf("mise.toml lacks CLAUDE_CONFIG_DIR=/p/dev:\n%s", got)
	}
	if strings.Contains(got, "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD") {
		t.Errorf("mise.toml still sets CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD:\n%s", got)
	}
}

// ccp use removes the CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD line that
// ccp versions before 0.53.0 wrote, and leaves every other line alone.
func TestUpdateProjectEnvRemovesStaleAddDirEnvVar(t *testing.T) {
	t.Chdir(t.TempDir())
	seed := "[env]\nCLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD = \"1\"\nCLAUDE_CONFIG_DIR = \"/p/old\"\nOTHER = \"x\"\n"
	if err := os.WriteFile("mise.toml", []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := updateProjectEnv("/p/dev", "dev"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("mise.toml")
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if strings.Contains(got, "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD") {
		t.Errorf("mise.toml still has the stale env var:\n%s", got)
	}
	if !strings.Contains(got, "OTHER") || !strings.Contains(got, "/p/dev") || strings.Contains(got, "/p/old") {
		t.Errorf("mise.toml lost or kept the wrong lines:\n%s", got)
	}
}
