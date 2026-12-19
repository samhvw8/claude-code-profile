package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolvePaths(t *testing.T) {
	t.Run("HORDO_DIR takes precedence over CCP_DIR", func(t *testing.T) {
		hordoDir := t.TempDir()
		legacyDir := t.TempDir()
		t.Setenv("HORDO_DIR", hordoDir)
		t.Setenv("CCP_DIR", legacyDir)

		paths, err := ResolvePaths()
		if err != nil {
			t.Fatalf("ResolvePaths() error: %v", err)
		}
		if paths.HordoDir != hordoDir {
			t.Errorf("HordoDir = %q, want %q", paths.HordoDir, hordoDir)
		}
		if paths.HubDir != filepath.Join(hordoDir, "hub") {
			t.Errorf("HubDir = %q, want %q", paths.HubDir, filepath.Join(hordoDir, "hub"))
		}
		if paths.ProfilesDir != filepath.Join(hordoDir, "profiles") {
			t.Errorf("ProfilesDir = %q, want %q", paths.ProfilesDir, filepath.Join(hordoDir, "profiles"))
		}
	})

	t.Run("CCP_DIR fallback when HORDO_DIR is unset", func(t *testing.T) {
		legacyDir := t.TempDir()
		t.Setenv("HORDO_DIR", "")
		t.Setenv("CCP_DIR", legacyDir)

		paths, err := ResolvePaths()
		if err != nil {
			t.Fatalf("ResolvePaths() error: %v", err)
		}
		if paths.HordoDir != legacyDir {
			t.Errorf("HordoDir = %q, want %q", paths.HordoDir, legacyDir)
		}
	})

	t.Run("defaults to ~/.hordo when both env vars are unset", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("HORDO_DIR", "")
		t.Setenv("CCP_DIR", "")

		paths, err := ResolvePaths()
		if err != nil {
			t.Fatalf("ResolvePaths() error: %v", err)
		}
		want := filepath.Join(home, ".hordo")
		if paths.HordoDir != want {
			t.Errorf("HordoDir = %q, want %q", paths.HordoDir, want)
		}
	})
}

func TestEnv(t *testing.T) {
	t.Setenv("HORDO_TEST_VAR", "primary")
	t.Setenv("CCP_TEST_VAR", "legacy")
	if got := Env("HORDO_TEST_VAR", "CCP_TEST_VAR"); got != "primary" {
		t.Errorf("Env = %q, want primary", got)
	}
	t.Setenv("HORDO_TEST_VAR", "")
	if got := Env("HORDO_TEST_VAR", "CCP_TEST_VAR"); got != "legacy" {
		t.Errorf("Env = %q, want legacy", got)
	}
	t.Setenv("CCP_TEST_VAR", "")
	if got := Env("HORDO_TEST_VAR", "CCP_TEST_VAR"); got != "" {
		t.Errorf("Env = %q, want empty", got)
	}
}

func TestPathsAccountDir(t *testing.T) {
	paths := &Paths{HordoDir: "/home/user/.hordo"}
	if got, want := paths.AccountsDir(), "/home/user/.hordo/accounts"; got != want {
		t.Errorf("AccountsDir() = %q, want %q", got, want)
	}
	if got, want := paths.AccountDir("work1"), "/home/user/.hordo/accounts/work1"; got != want {
		t.Errorf("AccountDir() = %q, want %q", got, want)
	}
}

func TestPathsProfileDir(t *testing.T) {
	paths := &Paths{
		HordoDir:    "/home/user/.hordo",
		ProfilesDir: "/home/user/.hordo/profiles",
	}

	got := paths.ProfileDir("test")
	want := "/home/user/.hordo/profiles/test"
	if got != want {
		t.Errorf("ProfileDir() = %q, want %q", got, want)
	}
}

func TestPathsHubItemPath(t *testing.T) {
	paths := &Paths{
		HubDir: "/home/user/.hordo/hub",
	}

	got := paths.HubItemPath(HubSkills, "debugging")
	want := "/home/user/.hordo/hub/skills/debugging"
	if got != want {
		t.Errorf("HubItemPath() = %q, want %q", got, want)
	}
}

func TestAllHubItemTypes(t *testing.T) {
	types := AllHubItemTypes()
	if len(types) != 7 {
		t.Errorf("AllHubItemTypes() returned %d types, want 7", len(types))
	}

	expected := []HubItemType{HubSkills, HubAgents, HubHooks, HubRules, HubCommands, HubOutputStyles, HubSettingsTemplates}
	for i, typ := range types {
		if typ != expected[i] {
			t.Errorf("types[%d] = %q, want %q", i, typ, expected[i])
		}
	}
}

func TestDefaultDataConfig(t *testing.T) {
	config := DefaultDataConfig()

	if config[DataTasks] != ShareModeShared {
		t.Errorf("DataTasks should be shared")
	}

	if config[DataHistory] != ShareModeIsolated {
		t.Errorf("DataHistory should be isolated")
	}
}

func TestPathsIsInitialized(t *testing.T) {
	testDir := t.TempDir()

	paths := &Paths{
		HordoDir: testDir,
		HubDir:   filepath.Join(testDir, "hub"),
	}

	// Not initialized yet
	if paths.IsInitialized() {
		t.Error("IsInitialized() = true, want false")
	}

	// Create hub directory
	if err := os.MkdirAll(paths.HubDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Now initialized
	if !paths.IsInitialized() {
		t.Error("IsInitialized() = false, want true")
	}
}

func TestResolvePaths_GlobalClaudeDir_AlwaysHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("cannot get home dir")
	}

	// Set CLAUDE_CONFIG_DIR to a project-specific path (simulating mise.toml)
	projectProfile := "/some/project/.hordo/profiles/dev"
	os.Setenv("CLAUDE_CONFIG_DIR", projectProfile)
	defer os.Unsetenv("CLAUDE_CONFIG_DIR")

	paths, err := ResolvePaths()
	if err != nil {
		t.Fatalf("ResolvePaths() error: %v", err)
	}

	// ClaudeDir should respect the env var
	if paths.ClaudeDir != projectProfile {
		t.Errorf("ClaudeDir = %q, want %q", paths.ClaudeDir, projectProfile)
	}

	// GlobalClaudeDir should always be ~/.claude regardless of CLAUDE_CONFIG_DIR
	want := filepath.Join(home, ".claude")
	if paths.GlobalClaudeDir != want {
		t.Errorf("GlobalClaudeDir = %q, want %q", paths.GlobalClaudeDir, want)
	}
}

func TestResolvePaths_GlobalClaudeDir_MatchesDefault(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("cannot get home dir")
	}

	// Unset CLAUDE_CONFIG_DIR — ClaudeDir and GlobalClaudeDir should match
	os.Unsetenv("CLAUDE_CONFIG_DIR")

	paths, err := ResolvePaths()
	if err != nil {
		t.Fatalf("ResolvePaths() error: %v", err)
	}

	want := filepath.Join(home, ".claude")
	if paths.ClaudeDir != want {
		t.Errorf("ClaudeDir = %q, want %q", paths.ClaudeDir, want)
	}
	if paths.GlobalClaudeDir != want {
		t.Errorf("GlobalClaudeDir = %q, want %q", paths.GlobalClaudeDir, want)
	}
	if paths.ClaudeDir != paths.GlobalClaudeDir {
		t.Error("ClaudeDir and GlobalClaudeDir should match when CLAUDE_CONFIG_DIR is unset")
	}
}

func TestToPortablePath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("cannot get home dir")
	}

	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "path under home",
			path: filepath.Join(home, ".hordo", "hooks", "test"),
			want: "$HOME/.hordo/hooks/test",
		},
		{
			name: "path not under home",
			path: "/usr/local/bin/script.sh",
			want: "/usr/local/bin/script.sh",
		},
		{
			name: "empty path",
			path: "",
			want: "",
		},
		{
			name: "home path exactly",
			path: home,
			want: "$HOME",
		},
		{
			name: "sibling dir sharing home prefix",
			path: home + "2/.hordo/profiles/default/hooks/myhook",
			want: home + "2/.hordo/profiles/default/hooks/myhook",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ToPortablePath(tt.path)
			if got != tt.want {
				t.Errorf("ToPortablePath(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}
