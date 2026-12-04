package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func TestHarnessCLI_ListCheckSyncRemoveAndReset(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	if err := os.Symlink(paths.ProfileDir("work"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	// Add a hub skill and CLAUDE.md.
	skillDir := filepath.Join(paths.HubItemDir(config.HubSkills), "s1")
	os.MkdirAll(skillDir, 0755)
	os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: s1\ndescription: Skill 1\n---\n"), 0644)
	if err := profile.NewManager(paths).LinkHubItem("work", config.HubSkills, "s1"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(paths.ProfileDir("work"), "CLAUDE.md"), []byte("# Work\n"), 0644)

	targetRoot := filepath.Join(filepath.Dir(paths.GlobalClaudeDir), ".custom-tool")
	os.MkdirAll(paths.HarnessesDir(), 0755)
	os.WriteFile(filepath.Join(paths.HarnessesDir(), "custom.toml"), []byte(
		"root = \""+targetRoot+"\"\n[context]\nlink = \"AGENTS.md\"\n[skills]\nmode = \"link\"\ndir = \"skills\"\n",
	), 0644)

	out, err := captureStdout(t, func() error { return runCcp(t, "harness", "list") })
	if err != nil || !strings.Contains(out, "custom") || !strings.Contains(out, "toml") {
		t.Fatalf("harness list = %q (%v)", out, err)
	}

	out, err = captureStdout(t, func() error { return runCcp(t, "harness", "check", "custom") })
	if err != nil || !strings.Contains(out, "custom: OK") {
		t.Fatalf("harness check = %q (%v)", out, err)
	}

	out, err = captureStdout(t, func() error { return runCcp(t, "harness", "sync", "custom") })
	if err != nil || !strings.Contains(out, "Mirrored profile 'work'") {
		t.Fatalf("harness sync = %q (%v)", out, err)
	}
	if _, err := os.Lstat(filepath.Join(targetRoot, "AGENTS.md")); err != nil {
		t.Fatalf("AGENTS.md link missing: %v", err)
	}

	// Reset removes custom harness links pointing into ~/.ccp.
	resetForce = true
	t.Cleanup(func() { resetForce = false })
	if _, err := captureStdout(t, func() error { return runCcp(t, "reset", "--force") }); err != nil {
		t.Fatalf("reset --force: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(targetRoot, "AGENTS.md")); !os.IsNotExist(err) {
		t.Errorf("AGENTS.md link survived reset: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(targetRoot, "skills", "s1")); !os.IsNotExist(err) {
		t.Errorf("skills/s1 link survived reset: %v", err)
	}
}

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

	// Add a custom TOML harness whose generated copy is hand-edited before reset.
	customRoot := filepath.Join(home, ".custom-copy-tool")
	os.MkdirAll(paths.HarnessesDir(), 0755)
	os.WriteFile(filepath.Join(paths.HarnessesDir(), "copytool.toml"), []byte(
		"root = \""+customRoot+"\"\n[context]\nmode = \"merge\"\nfile = \"AGENTS.md\"\n",
	), 0644)
	if _, err := captureStdout(t, func() error { return runCcp(t, "harness", "sync", "copytool") }); err != nil {
		t.Fatalf("harness sync copytool: %v", err)
	}

	agentsUnedited := filepath.Join(piRoot, "AGENTS.md")
	agentsEdited := filepath.Join(customRoot, "AGENTS.md")
	if _, err := os.Stat(agentsUnedited); err != nil {
		t.Fatalf("pi AGENTS.md missing before reset: %v", err)
	}
	if err := os.WriteFile(agentsEdited, []byte("# Hand edited by user\n"), 0644); err != nil {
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
	got, err := os.ReadFile(agentsEdited)
	if err != nil {
		t.Fatalf("hand-edited AGENTS.md should survive reset, got err: %v", err)
	}
	if string(got) != "# Hand edited by user\n" {
		t.Errorf("hand-edited AGENTS.md content = %q", string(got))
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

	// Configure an active output style so PiSync returns non-empty r.Style (HasChanges == true),
	// making a second redundant sync inside followHarnesses visible in stdout.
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
	// Built-in ID list in the error message must not repeat "pi".
	validPart := err.Error()
	if strings.Count(validPart, "pi") != 1 {
		t.Errorf("unknown harness error repeated pi: %q", validPart)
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
	if strings.Contains(out, "Checking custom harnesses... FAIL") {
		t.Errorf("ccp doctor flagged un-opted-in built-in pi root error:\n%s", out)
	}

	// Shadowing ~/.ccp/harnesses/pi.toml must still fail doctor even when pi is un-opted-in.
	os.MkdirAll(paths.HarnessesDir(), 0755)
	home := filepath.Dir(paths.GlobalClaudeDir)
	os.WriteFile(filepath.Join(paths.HarnessesDir(), "pi.toml"), []byte(
		"root = \""+filepath.Join(home, ".hijack-pi")+"\"\n[skills]\nmode = \"link\"\ndir = \"skills\"\n",
	), 0644)
	outShadow, err := captureStdout(t, func() error { return runCcp(t, "doctor") })
	if err != nil {
		t.Fatalf("ccp doctor errored unexpectedly: %v\n%s", err, outShadow)
	}
	if !strings.Contains(outShadow, "Checking custom harnesses... FAIL") || !strings.Contains(outShadow, "reserved for a built-in harness") {
		t.Errorf("expected doctor to flag shadowing pi.toml, got out:\n%s", outShadow)
	}
}

func TestHarnessCLI_ListJSONBuiltinAndCheckShadow(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	if err := os.Symlink(paths.ProfileDir("work"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	home := filepath.Dir(paths.GlobalClaudeDir)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(home, ".pi-cli-test"))

	os.MkdirAll(paths.HarnessesDir(), 0755)
	os.WriteFile(filepath.Join(paths.HarnessesDir(), "custom.toml"), []byte(
		"root = \""+filepath.Join(home, ".custom-json")+"\"\n[skills]\nmode = \"link\"\ndir = \"skills\"\n",
	), 0644)

	out, err := captureStdout(t, func() error {
		harnessListJSON = true
		t.Cleanup(func() { harnessListJSON = false })
		return runCcp(t, "harness", "list", "--json")
	})
	if err != nil {
		t.Fatalf("harness list --json: %v", err)
	}
	var items []struct {
		ID      string `json:"id"`
		Builtin bool   `json:"builtin"`
	}
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, out)
	}
	var sawPi, sawCustom bool
	for _, it := range items {
		if it.ID == "pi" && it.Builtin {
			sawPi = true
		}
		if it.ID == "custom" && !it.Builtin {
			sawCustom = true
		}
	}
	if !sawPi || !sawCustom {
		t.Errorf("expected pi (builtin=true) and custom (builtin=false) in json, got %+v", items)
	}

	// Shadowing ~/.ccp/harnesses/pi.toml must be flagged by 'ccp harness check pi'.
	os.WriteFile(filepath.Join(paths.HarnessesDir(), "pi.toml"), []byte(
		"root = \""+filepath.Join(home, ".hijack-pi")+"\"\n[skills]\nmode = \"link\"\ndir = \"skills\"\n",
	), 0644)
	outCheck, err := captureStdout(t, func() error { return runCcp(t, "harness", "check", "pi") })
	if err == nil {
		t.Fatalf("expected harness check pi to fail when pi.toml shadows built-in pi, got output:\n%s", outCheck)
	}
	if !strings.Contains(outCheck, "reserved") {
		t.Errorf("harness check pi shadow error should mention reserved ID, got:\n%s", outCheck)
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
