package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

// Sync must keep (and restore) the member links of a linked bundle.
func TestSyncProfile_KeepsBundleMembers(t *testing.T) {
	paths, profileDir := setupDoctorTest(t)
	bundleDir := paths.BundleDir("kit")
	os.MkdirAll(filepath.Join(bundleDir, "agents"), 0755)
	os.WriteFile(filepath.Join(bundleDir, "agents", "helper.md"), []byte("# helper"), 0644)
	bundle := &hub.Bundle{Name: "kit", Version: "1.0.0", Members: hub.ComponentList{Agents: []string{"helper.md"}}}
	if err := bundle.Save(paths.BundlesDir()); err != nil {
		t.Fatal(err)
	}
	mgr := profile.NewManager(paths)
	if err := mgr.LinkHubBundle("p", "kit"); err != nil {
		t.Fatalf("LinkHubBundle: %v", err)
	}
	member := filepath.Join(profileDir, "agents", "helper.md")

	p, _ := mgr.Get("p")
	if err := syncProfile(paths, p, false); err != nil {
		t.Fatalf("syncProfile: %v", err)
	}
	if _, err := os.Stat(member); err != nil {
		t.Errorf("sync removed bundle member link: %v", err)
	}

	os.Remove(member)
	if err := syncProfile(paths, p, false); err != nil {
		t.Fatalf("syncProfile: %v", err)
	}
	if _, err := os.Stat(member); err != nil {
		t.Errorf("sync did not restore bundle member link: %v", err)
	}
}

// 'profile sync' of the active profile must bring every opted-in harness in
// step, omp's links included: before, omp kept a skill the profile had dropped
// until 'ccp omp sync' or a profile switch.
func TestProfileSync_HarnessFlagAndOptedInHarnesses(t *testing.T) {
	paths := accountCmdEnv(t, "work", "dev")
	if err := os.Symlink(paths.ProfileDir("work"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(paths.HubItemDir(config.HubSkills), "s1")
	os.MkdirAll(skillDir, 0755)
	os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: s1\ndescription: Skill 1\n---\n"), 0644)
	mgr := profile.NewManager(paths)
	if err := mgr.LinkHubItem("work", config.HubSkills, "s1"); err != nil {
		t.Fatal(err)
	}
	targetRoot := filepath.Join(filepath.Dir(paths.GlobalClaudeDir), ".custom-tool")
	os.MkdirAll(paths.HarnessesDir(), 0755)
	os.WriteFile(filepath.Join(paths.HarnessesDir(), "custom.toml"), []byte(
		"root = \""+targetRoot+"\"\n[skills]\nmode = \"link\"\ndir = \"skills\"\n",
	), 0644)
	t.Cleanup(func() { syncHarnesses = nil; syncAll = false })
	run := func(args ...string) (string, error) {
		syncHarnesses, syncAll = nil, false
		return captureStdout(t, func() error { return runCcp(t, append([]string{"profile", "sync"}, args...)...) })
	}

	// Names are checked before anything is written.
	if _, err := run("--harness", "nope"); err == nil || !strings.Contains(err.Error(), "unknown harness \"nope\"") {
		t.Fatalf("--harness nope error = %v", err)
	}
	if _, err := run("--all", "--harness", "omp"); err == nil || !strings.Contains(err.Error(), "cannot take --all") {
		t.Fatalf("--all --harness error = %v", err)
	}

	ompSkill := filepath.Join(profile.OmpAgentDir(), "skills", "s1")
	customSkill := filepath.Join(targetRoot, "skills", "s1")
	out, err := run("--harness", "omp,custom")
	if err != nil {
		t.Fatalf("--harness omp,custom: %v\n%s", err, out)
	}
	for _, p := range []string{ompSkill, customSkill} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%s missing after --harness: %v\n%s", p, err, out)
		}
	}

	// The profile drops s1; a plain sync now reaches both opted-in harnesses.
	if err := mgr.UnlinkHubItem("work", config.HubSkills, "s1"); err != nil {
		t.Fatal(err)
	}
	out, err = run()
	if err != nil {
		t.Fatalf("plain sync: %v\n%s", err, out)
	}
	for _, p := range []string{ompSkill, customSkill} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s survived a plain sync of the active profile (%v)\n%s", p, err, out)
		}
	}

	// A profile that is not active leaves the harnesses alone and says how to switch them.
	out, err = run("dev")
	if err != nil || !strings.Contains(out, "pass --harness to switch them to 'dev'") {
		t.Fatalf("sync dev = %q (%v)", out, err)
	}
}
