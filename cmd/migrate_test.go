package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samhvw8/harness-ordo/internal/config"
)

func TestMigrate_GlobalShimsAndHint(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	hordoDir := filepath.Join(root, "hordo")
	claudeDir := filepath.Join(home, ".claude")
	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", hordoDir)
	t.Setenv("CCP_DIR", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	os.MkdirAll(filepath.Join(hordoDir, "hub"), 0o755)
	os.MkdirAll(filepath.Join(hordoDir, "profiles", "default"), 0o755)
	os.WriteFile(filepath.Join(hordoDir, "profiles", "default", "profile.toml"), []byte("version = 3\nname = \"default\"\n"), 0o644)
	os.MkdirAll(home, 0o755)
	os.Symlink(filepath.Join(hordoDir, "profiles", "default"), claudeDir)

	// Run a normal command without shims -> prints hordo migrate hint on stderr.
	var errBuf bytes.Buffer
	var outBuf bytes.Buffer
	rootCmd.SetOut(&outBuf)
	rootCmd.SetErr(&errBuf)
	rootCmd.SetArgs([]string{"status"})
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
		statusJSON = false
		migrateDryRun = false
	})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("ccp status: %v", err)
	}
	if !strings.Contains(errBuf.String(), "Run 'hordo migrate'") {
		t.Errorf("expected migrate hint on stderr, got %q", errBuf.String())
	}

	// JSON commands suppress the hint.
	errBuf.Reset()
	rootCmd.SetArgs([]string{"status", "--json"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("ccp status --json: %v", err)
	}
	statusJSON = false
	if errBuf.String() != "" {
		t.Errorf("expected silent stderr on --json, got %q", errBuf.String())
	}

	// Dry-run migrate previews global shims without writing them.
	paths, _ := config.ResolvePaths()
	dryOut, err := captureStdout(t, func() error {
		migrateDryRun = true
		return runMigrate(migrateCmd, nil)
	})
	if err != nil {
		t.Fatalf("migrate --dry-run: %v", err)
	}
	if !strings.Contains(dryOut, "global harness shims") {
		t.Errorf("dry-run missing global shims line:\n%s", dryOut)
	}
	if len(missingOrStaleGlobalShims(paths)) != len(globalShimmedHarnesses) {
		t.Errorf("dry-run wrote shims unexpectedly")
	}

	// Real migrate creates all 6 global shims and clears the hint.
	migOut, err := captureStdout(t, func() error {
		migrateDryRun = false
		return runMigrate(migrateCmd, nil)
	})
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !strings.Contains(migOut, "Updated shims") {
		t.Errorf("migrate output missing shim summary:\n%s", migOut)
	}
	if rem := missingOrStaleGlobalShims(paths); len(rem) != 0 {
		t.Errorf("missing shims after migrate: %v", rem)
	}

	errBuf.Reset()
	rootCmd.SetArgs([]string{"status"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("ccp status after migrate: %v", err)
	}
	if errBuf.String() != "" {
		t.Errorf("unexpected hint after migrate: %q", errBuf.String())
	}
}

func TestInit_AutoCreatesGlobalShims(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	hordoDir := filepath.Join(root, "hordo")
	claudeDir := filepath.Join(home, ".claude")
	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", hordoDir)
	t.Setenv("CCP_DIR", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	os.MkdirAll(claudeDir, 0o755)
	os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{}`), 0o644)

	initDryRun, initForce = false, false
	out, err := captureStdout(t, func() error { return runInit(initCmd, nil) })
	if err != nil {
		t.Fatalf("runInit: %v\n%s", err, out)
	}
	paths, _ := config.ResolvePaths()
	if rem := missingOrStaleGlobalShims(paths); len(rem) != 0 {
		t.Errorf("init did not create all global shims, missing=%v", rem)
	}
	if !strings.Contains(out, "Installed global harness shims") {
		t.Errorf("init output missing global shim message:\n%s", out)
	}
}
