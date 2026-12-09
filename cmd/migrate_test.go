package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/migration"
)

// noLogins is a credential store with nothing in it.
type noLogins struct{}

func (noLogins) Get(string) ([]byte, string, bool, error) { return nil, "", false, nil }
func (noLogins) Set(string, string, []byte) error         { return nil }
func (noLogins) Delete(string, string) (string, error)    { return "", nil }

type noProcs struct{}

func (noProcs) ClaudeProcesses() ([]migration.ClaudeProcess, error) { return nil, nil }
func (noProcs) AgyProcesses() ([]migration.AgyProcess, error)       { return nil, nil }

func TestMigrate_AccountsOnlyWithFlag(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("CCP_DIR", filepath.Join(root, "ccp"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	os.MkdirAll(filepath.Join(root, "ccp", "hub"), 0755)

	called := 0
	orig := newAccountMigrator
	newAccountMigrator = func(paths *config.Paths) (*migration.AccountMigrator, error) {
		called++
		return migration.NewAccountMigratorWith(paths, "darwin", noLogins{}, noProcs{}), nil
	}
	t.Cleanup(func() { newAccountMigrator = orig; migrateAccounts = false; migrateDryRun = false })

	migrateAccounts, migrateDryRun = false, false
	if err := runMigrate(migrateCmd, nil); err != nil {
		t.Fatal(err)
	}
	migrateDryRun = true
	if err := runMigrate(migrateCmd, nil); err != nil {
		t.Fatal(err)
	}
	if called != 0 {
		t.Fatalf("plain ccp migrate reached the login migration %d time(s)", called)
	}

	if migrateCmd.SilenceUsage {
		t.Error("plain ccp migrate silenced usage")
	}

	migrateAccounts = true
	if err := runMigrate(migrateCmd, nil); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Errorf("ccp migrate --accounts called the login migration %d time(s), want 1", called)
	}
}

func TestMigrateAccounts_ErrorPrintsNoUsage(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("CCP_DIR", filepath.Join(root, "ccp"))
	os.MkdirAll(filepath.Join(root, "ccp", "hub"), 0755)
	orig := newAccountMigrator
	newAccountMigrator = func(*config.Paths) (*migration.AccountMigrator, error) {
		return nil, errors.New("refused")
	}
	t.Cleanup(func() { newAccountMigrator = orig; migrateAccounts = false; migrateCmd.SilenceUsage = false })

	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs([]string{"migrate", "--accounts"})
	t.Cleanup(func() { rootCmd.SetOut(nil); rootCmd.SetErr(nil); rootCmd.SetArgs(nil) })
	if err := rootCmd.Execute(); err == nil {
		t.Fatal("no error")
	}
	if strings.Contains(out.String(), "Usage:") {
		t.Errorf("usage printed after a login error:\n%s", out.String())
	}
}

func TestReportAccountMigration(t *testing.T) {
	var buf bytes.Buffer
	err := reportAccountMigration(&buf, []migration.AccountMigrationResult{
		{Profile: "default", Status: migration.AccountMoved, Reason: "a -> b", Global: true},
		{Profile: "work", Status: migration.AccountSkipped, Reason: "no login"},
		{Profile: "busy", Status: migration.AccountRefused, Reason: "Claude Code is running on this login (PID 7)"},
	}, false)
	out := buf.String()
	for _, want := range []string{
		"default: moved a -> b",
		"ccp run default --account default -- claude",
		"ccp env default --account default",
		"work: skipped (no login)",
		"busy: refused (Claude Code is running on this login (PID 7))",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if err == nil {
		t.Error("a refused profile did not fail the command")
	}
}

func TestMigrate_GlobalShimsAndHint(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	ccpDir := filepath.Join(root, "ccp")
	claudeDir := filepath.Join(home, ".claude")
	t.Setenv("HOME", home)
	t.Setenv("CCP_DIR", ccpDir)
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	os.MkdirAll(filepath.Join(ccpDir, "hub"), 0o755)
	os.MkdirAll(filepath.Join(ccpDir, "profiles", "default"), 0o755)
	os.WriteFile(filepath.Join(ccpDir, "profiles", "default", "profile.toml"), []byte("version = 3\nname = \"default\"\n"), 0o644)
	os.MkdirAll(home, 0o755)
	os.Symlink(filepath.Join(ccpDir, "profiles", "default"), claudeDir)

	// Run a normal command without shims -> prints ccp migrate hint on stderr.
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
		migrateAccounts = false
	})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("ccp status: %v", err)
	}
	if !strings.Contains(errBuf.String(), "Run 'ccp migrate'") {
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
		migrateAccounts, migrateDryRun = false, true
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
		migrateAccounts, migrateDryRun = false, false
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
	ccpDir := filepath.Join(root, "ccp")
	claudeDir := filepath.Join(home, ".claude")
	t.Setenv("HOME", home)
	t.Setenv("CCP_DIR", ccpDir)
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
