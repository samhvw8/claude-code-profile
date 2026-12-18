package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func TestReset_RemovesPiCopiesAndKeepsHandEdited(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	if err := os.Symlink(paths.ProfileDir("work"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	home := filepath.Dir(paths.GlobalClaudeDir)
	piRoot := filepath.Join(home, ".pi-reset-test")
	t.Setenv("PI_CODING_AGENT_DIR", piRoot)

	os.WriteFile(filepath.Join(paths.ProfileDir("work"), "CLAUDE.md"), []byte("# Work CLAUDE\n"), 0644)
	if _, err := captureStdout(t, func() error { return runCcp(t, "pi", "sync") }); err != nil {
		t.Fatalf("pi sync: %v", err)
	}

	agentsUnedited := filepath.Join(piRoot, "AGENTS.md")
	if _, err := os.Stat(agentsUnedited); err != nil {
		t.Fatalf("pi AGENTS.md missing before reset: %v", err)
	}
	userFile := filepath.Join(piRoot, "user-note.md")
	if err := os.WriteFile(userFile, []byte("# Hand edited by user\n"), 0644); err != nil {
		t.Fatal(err)
	}

	resetForce = true
	t.Cleanup(func() { resetForce = false })
	if _, err := captureStdout(t, func() error { return runCcp(t, "reset", "--force") }); err != nil {
		t.Fatalf("reset --force: %v", err)
	}

	if _, err := os.Lstat(agentsUnedited); !os.IsNotExist(err) {
		t.Errorf("unedited pi AGENTS.md survived reset: %v", err)
	}
	got, err := os.ReadFile(userFile)
	if err != nil || string(got) != "# Hand edited by user\n" {
		t.Fatalf("user file did not survive reset: %q (%v)", got, err)
	}
}

func TestProfileSync_HarnessPiNoDoubleSyncAndUniqueError(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	if err := os.Symlink(paths.ProfileDir("work"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	home := filepath.Dir(paths.GlobalClaudeDir)
	piRoot := filepath.Join(home, ".pi-sync-dedupe")
	t.Setenv("PI_CODING_AGENT_DIR", piRoot)
	os.WriteFile(filepath.Join(paths.ProfileDir("work"), "CLAUDE.md"), []byte("# Work\n"), 0644)

	styleDir := filepath.Join(paths.HubItemDir(config.HubOutputStyles), "concise")
	os.MkdirAll(styleDir, 0755)
	os.WriteFile(filepath.Join(styleDir, "concise.md"), []byte("---\nname: Concise\n---\nBe short.\n"), 0644)
	if err := profile.NewManager(paths).LinkHubItem("work", config.HubOutputStyles, "concise"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(paths.ProfileDir("work"), "settings.json"), []byte(`{"outputStyle":"Concise"}`), 0644)

	out, err := captureStdout(t, func() error {
		syncHarnesses = []string{"pi"}
		t.Cleanup(func() { syncHarnesses = nil })
		return runCcp(t, "profile", "sync")
	})
	if err != nil {
		t.Fatalf("profile sync --harness pi: %v", err)
	}
	if count := strings.Count(out, "pi:\n"); count != 1 {
		t.Errorf("expected exactly 1 'pi:' sync block, got %d in:\n%s", count, out)
	}

	_, err = captureStdout(t, func() error {
		syncHarnesses = []string{"bogus"}
		t.Cleanup(func() { syncHarnesses = nil })
		return runCcp(t, "profile", "sync")
	})
	if err == nil {
		t.Fatalf("expected error for unknown harness bogus")
	}
	if strings.Count(err.Error(), "pi") != 1 {
		t.Errorf("unknown harness error repeated pi: %q", err.Error())
	}
}

func TestDoctor_UnoptedPiRelativeEnvIgnored(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	if err := os.Symlink(paths.ProfileDir("work"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", "relative/pi/dir")

	out, err := captureStdout(t, func() error { return runCcp(t, "doctor") })
	if err != nil {
		t.Fatalf("ccp doctor with un-opted-in relative PI_CODING_AGENT_DIR failed: %v\n%s", err, out)
	}
}

func TestPiCLI_Remove(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	if err := os.Symlink(paths.ProfileDir("work"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	home := filepath.Dir(paths.GlobalClaudeDir)
	piRoot := filepath.Join(home, ".pi-cli-remove")
	t.Setenv("PI_CODING_AGENT_DIR", piRoot)
	os.WriteFile(filepath.Join(paths.ProfileDir("work"), "CLAUDE.md"), []byte("# Work\n"), 0644)

	if _, err := captureStdout(t, func() error { return runCcp(t, "pi", "sync") }); err != nil {
		t.Fatalf("pi sync: %v", err)
	}
	if _, err := os.Stat(filepath.Join(piRoot, "AGENTS.md")); err != nil {
		t.Fatalf("AGENTS.md missing after pi sync: %v", err)
	}

	out, err := captureStdout(t, func() error { return runCcp(t, "pi", "remove") })
	if err != nil {
		t.Fatalf("pi remove: %v", err)
	}
	if !strings.Contains(out, "Opted out of pi") {
		t.Errorf("pi remove output = %q", out)
	}
	if _, err := os.Lstat(filepath.Join(piRoot, "AGENTS.md")); !os.IsNotExist(err) {
		t.Errorf("AGENTS.md survived pi remove: %v", err)
	}
	if profile.PiOptedIn(paths) {
		t.Errorf("PiOptedIn = true after ccp pi remove")
	}
}
