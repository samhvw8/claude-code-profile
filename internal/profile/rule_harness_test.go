package profile

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func TestRuleMatchesHarness(t *testing.T) {
	tests := []struct {
		name    string
		content string
		harness string
		want    bool
	}{
		{
			name:    "no frontmatter applies to all",
			content: "# Plain rule\nDo the thing.\n",
			harness: "agy",
			want:    true,
		},
		{
			name:    "frontmatter without harness applies to all",
			content: "---\ndescription: General rule\npaths: \"**/*.go\"\n---\n# Go\n",
			harness: "omp",
			want:    true,
		},
		{
			name:    "inline list matches listed harness",
			content: "---\nharness: [agy]\n---\n# Agy only\n",
			harness: "agy",
			want:    true,
		},
		{
			name:    "inline list excludes unlisted harness",
			content: "---\nharness: [agy]\n---\n# Agy only\n",
			harness: "claude",
			want:    false,
		},
		{
			name:    "block list matches listed harnesses",
			content: "---\nharness:\n  - claude\n  - omp\n---\n# Shared\n",
			harness: "omp",
			want:    true,
		},
		{
			name:    "block list excludes unlisted harness",
			content: "---\nharness:\n  - claude\n  - omp\n---\n# Shared\n",
			harness: "agy",
			want:    false,
		},
		{
			name:    "case insensitive match",
			content: "---\nharness: [AGY, Omp]\n---\n# Case\n",
			harness: "agy",
			want:    true,
		},
		{
			name:    "single scalar harness",
			content: "---\nharness: omp\n---\n# Omp only\n",
			harness: "omp",
			want:    true,
		},
		{
			name:    "empty list matches nothing",
			content: "---\nharness: []\n---\n# Disabled\n",
			harness: "claude",
			want:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ruleMatchesHarness([]byte(tc.content), tc.harness)
			if got != tc.want {
				t.Errorf("ruleMatchesHarness(%q) = %v, want %v", tc.harness, got, tc.want)
			}
		})
	}
}

func TestStripHarnessFrontmatter(t *testing.T) {
	t.Run("no harness key returns bytes unchanged", func(t *testing.T) {
		in := "---\ndescription: Keep me\n---\n\n# Rule\nBody.\n"
		got := string(stripHarnessFrontmatter([]byte(in)))
		if got != in {
			t.Errorf("got %q, want unchanged %q", got, in)
		}
	})

	t.Run("harness only removes entire frontmatter block", func(t *testing.T) {
		in := "---\nharness: [omp]\n---\n\n# Omp Rule\nBody.\n"
		got := string(stripHarnessFrontmatter([]byte(in)))
		want := "# Omp Rule\nBody.\n"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("harness alongside other keys keeps other keys", func(t *testing.T) {
		in := "---\nharness: [agy, omp]\ndescription: Scoped rule\npaths: \"**/*.go\"\n---\n# Rule\n"
		got := string(stripHarnessFrontmatter([]byte(in)))
		if strings.Contains(got, "harness") {
			t.Errorf("harness key leaked into output:\n%s", got)
		}
		if !strings.Contains(got, "description: Scoped rule") || !strings.Contains(got, "paths:") || !strings.Contains(got, "# Rule") {
			t.Errorf("lost other frontmatter or body:\n%s", got)
		}
	})
}

func setupHarnessRuleTestEnv(t *testing.T) (paths *config.Paths, mgr *Manager, agyDir, ompDir, opencodeDir string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("OMP_PROFILE", "")

	ccpDir := filepath.Join(home, ".ccp")
	paths = &config.Paths{
		CcpDir:          ccpDir,
		ClaudeDir:       filepath.Join(home, ".claude"),
		GlobalClaudeDir: filepath.Join(home, ".claude"),
		HubDir:          filepath.Join(ccpDir, "hub"),
		ProfilesDir:     filepath.Join(ccpDir, "profiles"),
		SharedDir:       filepath.Join(ccpDir, "profiles", "shared"),
		StoreDir:        filepath.Join(ccpDir, "store"),
	}
	for _, sub := range []string{"rules", "agents", "skills", "commands", "hooks", "output-styles", "settings-templates"} {
		if err := os.MkdirAll(filepath.Join(paths.HubDir, sub), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(paths.ProfilesDir, 0755); err != nil {
		t.Fatal(err)
	}
	mgr = NewManager(paths)
	if _, err := mgr.Create("dev", NewManifest("dev", "test")); err != nil {
		t.Fatal(err)
	}
	return paths, mgr, AgyConfigDir(), OmpAgentDir(), OpencodeConfigDir()
}

func TestHarnessRuleFiltering_AcrossAllHarnesses(t *testing.T) {
	paths, mgr, agyDir, ompDir, opencodeDir := setupHarnessRuleTestEnv(t)

	// 1. Rule with no harness: applies to all harnesses.
	mustWrite(t, paths.HubItemPath(config.HubRules, "common.md"), "# Common\nApplies everywhere.\n")
	// 2. Rule with harness: [agy] -> agy only.
	mustWrite(t, paths.HubItemPath(config.HubRules, "agy-only.md"), "---\nharness: [agy]\n---\n# Agy Only\nAgy discipline.\n")
	// 3. Rule with harness: [omp] -> omp RULES.md only.
	mustWrite(t, paths.HubItemPath(config.HubRules, "omp-only.md"), "---\nharness: [omp]\n---\n# Omp Only\nOmp discipline.\n")
	// 4. Rule with harness: [claude, omp] -> claude and omp, not agy.
	mustWrite(t, paths.HubItemPath(config.HubRules, "claude-omp.md"), "---\nharness:\n  - claude\n  - omp\n---\n# Claude+Omp\nShared rule.\n")

	for _, name := range []string{"common.md", "agy-only.md", "omp-only.md", "claude-omp.md"} {
		if err := mgr.LinkHubItem("dev", config.HubRules, name); err != nil {
			t.Fatalf("LinkHubItem(%s): %v", name, err)
		}
	}

	p, err := mgr.Get("dev")
	if err != nil {
		t.Fatal(err)
	}
	if err := SyncLinks(paths, p, nil); err != nil {
		t.Fatalf("SyncLinks: %v", err)
	}

	// Claude Code (and opencode via ~/.claude/rules/*.md): only common.md and claude-omp.md.
	for _, want := range []string{"common.md", "claude-omp.md"} {
		if _, err := os.Lstat(filepath.Join(p.Path, "rules", want)); err != nil {
			t.Errorf("claude rules missing %s: %v", want, err)
		}
	}
	for _, excluded := range []string{"agy-only.md", "omp-only.md"} {
		if _, err := os.Lstat(filepath.Join(p.Path, "rules", excluded)); !os.IsNotExist(err) {
			t.Errorf("claude rules should exclude %s, got err=%v", excluded, err)
		}
	}

	// Drift detection must treat harness-excluded rules cleanly (no DriftMissing).
	report, err := NewDetector(paths).Detect(p)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if report.HasDrift() {
		t.Errorf("expected no drift for harness-filtered rules, got: %+v", report.Issues)
	}

	// agy: common.md and agy-only.md only, with trigger: always_on and no harness: key.
	agyRes, err := AgySync(paths, p)
	if err != nil {
		t.Fatalf("AgySync: %v", err)
	}
	if !slices.Contains(agyRes.Written, "rules/common.md") || !slices.Contains(agyRes.Written, "rules/agy-only.md") {
		t.Errorf("agy Written = %v, want common.md and agy-only.md", agyRes.Written)
	}
	for _, excluded := range []string{"omp-only.md", "claude-omp.md"} {
		if _, err := os.Stat(filepath.Join(agyDir, "rules", excluded)); !os.IsNotExist(err) {
			t.Errorf("agy rules should exclude %s", excluded)
		}
	}
	agyOnlyBytes, err := os.ReadFile(filepath.Join(agyDir, "rules", "agy-only.md"))
	if err != nil {
		t.Fatalf("read agy-only.md: %v", err)
	}
	agyOnlyText := string(agyOnlyBytes)
	if !strings.Contains(agyOnlyText, "trigger: always_on") {
		t.Errorf("agy-only.md missing trigger: always_on:\n%s", agyOnlyText)
	}
	if strings.Contains(agyOnlyText, "harness:") {
		t.Errorf("agy-only.md leaked harness: frontmatter:\n%s", agyOnlyText)
	}
	if !strings.Contains(agyOnlyText, "Agy discipline.") {
		t.Errorf("agy-only.md missing body:\n%s", agyOnlyText)
	}

	// omp: RULES.md has common.md, omp-only.md, claude-omp.md; excludes agy-only.md; strips harness:.
	if _, err := OmpSync(paths, p); err != nil {
		t.Fatalf("OmpSync: %v", err)
	}
	ompRulesBytes, err := os.ReadFile(filepath.Join(ompDir, "RULES.md"))
	if err != nil {
		t.Fatalf("read omp RULES.md: %v", err)
	}
	ompRules := string(ompRulesBytes)
	for _, want := range []string{"Applies everywhere.", "Omp discipline.", "Shared rule."} {
		if !strings.Contains(ompRules, want) {
			t.Errorf("omp RULES.md missing %q:\n%s", want, ompRules)
		}
	}
	if strings.Contains(ompRules, "Agy discipline.") {
		t.Errorf("omp RULES.md should exclude agy-only.md:\n%s", ompRules)
	}
	if strings.Contains(ompRules, "harness:") {
		t.Errorf("omp RULES.md leaked harness: frontmatter:\n%s", ompRules)
	}

	// opencode: OpencodeSync does not copy rules; opencode reads ~/.claude/rules/*.md
	// which already excludes agy-only.md and omp-only.md.
	if _, err := OpencodeSync(paths, p); err != nil {
		t.Fatalf("OpencodeSync: %v", err)
	}
	if _, err := os.Stat(filepath.Join(opencodeDir, "rules")); !os.IsNotExist(err) {
		t.Errorf("opencode should not create a separate rules/ dir")
	}
}

func TestHarnessRuleFiltering_OrphanRemoval(t *testing.T) {
	paths, mgr, agyDir, ompDir, _ := setupHarnessRuleTestEnv(t)

	// Start with an unfiltered rule synced to claude, agy, and omp.
	rulePath := paths.HubItemPath(config.HubRules, "dynamic.md")
	mustWrite(t, rulePath, "# Dynamic\nInitially everywhere.\n")
	if err := mgr.LinkHubItem("dev", config.HubRules, "dynamic.md"); err != nil {
		t.Fatalf("LinkHubItem: %v", err)
	}

	p, err := mgr.Get("dev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AgySync(paths, p); err != nil {
		t.Fatalf("initial AgySync: %v", err)
	}
	if _, err := OmpSync(paths, p); err != nil {
		t.Fatalf("initial OmpSync: %v", err)
	}

	// Verify it is present in all three.
	if _, err := os.Lstat(filepath.Join(p.Path, "rules", "dynamic.md")); err != nil {
		t.Fatalf("expected claude rule link: %v", err)
	}
	if _, err := os.Stat(filepath.Join(agyDir, "rules", "dynamic.md")); err != nil {
		t.Fatalf("expected agy rule file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ompDir, "RULES.md")); err != nil {
		t.Fatalf("expected omp RULES.md: %v", err)
	}

	// 1. Narrow the rule to harness: [agy] -> claude and omp orphans must be removed.
	mustWrite(t, rulePath, "---\nharness: [agy]\n---\n# Dynamic\nNow agy only.\n")

	if err := SyncLinks(paths, p, nil); err != nil {
		t.Fatalf("SyncLinks after narrowing: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(p.Path, "rules", "dynamic.md")); !os.IsNotExist(err) {
		t.Errorf("claude stale symlink not removed after narrowing to agy")
	}

	if _, err := OmpSync(paths, p); err != nil {
		t.Fatalf("OmpSync after narrowing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ompDir, "RULES.md")); !os.IsNotExist(err) {
		t.Errorf("omp RULES.md should be removed when all rules are filtered out")
	}

	agyRes, err := AgySync(paths, p)
	if err != nil {
		t.Fatalf("AgySync after narrowing: %v", err)
	}
	if !slices.Contains(agyRes.Written, "rules/dynamic.md") {
		t.Errorf("agy should update dynamic.md, Written=%v", agyRes.Written)
	}

	// 2. Now narrow to harness: [omp] -> agy orphan must be removed, omp RULES.md recreated.
	mustWrite(t, rulePath, "---\nharness: [omp]\n---\n# Dynamic\nNow omp only.\n")

	agyRes, err = AgySync(paths, p)
	if err != nil {
		t.Fatalf("AgySync after excluding agy: %v", err)
	}
	if !slices.Contains(agyRes.Removed, "rules/dynamic.md") {
		t.Errorf("agy Removed = %v, want rules/dynamic.md", agyRes.Removed)
	}
	if _, err := os.Stat(filepath.Join(agyDir, "rules", "dynamic.md")); !os.IsNotExist(err) {
		t.Errorf("agy stale rule file not removed")
	}

	if _, err := OmpSync(paths, p); err != nil {
		t.Fatalf("OmpSync after targeting omp: %v", err)
	}
	ompData, err := os.ReadFile(filepath.Join(ompDir, "RULES.md"))
	if err != nil || !strings.Contains(string(ompData), "Now omp only.") || strings.Contains(string(ompData), "harness:") {
		t.Errorf("omp RULES.md = %q (err=%v), want stripped omp-only content", ompData, err)
	}

	// 3. Remove the rule from profile.toml -> omp RULES.md removed cleanly.
	if err := mgr.UnlinkHubItem("dev", config.HubRules, "dynamic.md"); err != nil {
		t.Fatalf("UnlinkHubItem: %v", err)
	}
	p, err = mgr.Get("dev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OmpSync(paths, p); err != nil {
		t.Fatalf("OmpSync after unlink: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ompDir, "RULES.md")); !os.IsNotExist(err) {
		t.Errorf("omp RULES.md should be removed after unlinking rule")
	}
}

func TestHarnessRuleFiltering_ManualManifestRemovalPrunesAgy(t *testing.T) {
	paths, mgr, agyDir, _, _ := setupHarnessRuleTestEnv(t)

	mustWrite(t, paths.HubItemPath(config.HubRules, "kept.md"), "# Kept\n")
	mustWrite(t, paths.HubItemPath(config.HubRules, "dropped.md"), "# Dropped\n")
	if err := mgr.LinkHubItem("dev", config.HubRules, "kept.md"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.LinkHubItem("dev", config.HubRules, "dropped.md"); err != nil {
		t.Fatal(err)
	}

	p, err := mgr.Get("dev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AgySync(paths, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(agyDir, "rules", "dropped.md")); err != nil {
		t.Fatalf("expected agy dropped.md: %v", err)
	}

	// Simulate hand-editing profile.toml to remove dropped.md without running profile sync first.
	p.Manifest.RemoveHubItem(config.HubRules, "dropped.md")
	if err := p.Manifest.Save(ManifestPath(p.Path)); err != nil {
		t.Fatal(err)
	}

	res, err := AgySync(paths, p)
	if err != nil {
		t.Fatalf("AgySync: %v", err)
	}
	if !slices.Contains(res.Removed, "rules/dropped.md") {
		t.Errorf("agy Removed = %v, want rules/dropped.md", res.Removed)
	}
	if _, err := os.Stat(filepath.Join(agyDir, "rules", "dropped.md")); !os.IsNotExist(err) {
		t.Errorf("agy dropped.md should be removed after removal from profile.toml")
	}
}

func TestHarnessRuleFiltering_CustomTOMLPlugin(t *testing.T) {
	paths, mgr, _, _, _ := setupHarnessRuleTestEnv(t)

	mustWrite(t, paths.HubItemPath(config.HubRules, "all.md"), "# All\nEverywhere.\n")
	mustWrite(t, paths.HubItemPath(config.HubRules, "custom-only.md"), "---\nharness: [custom]\n---\n# Custom Only\nCustom rule.\n")
	mustWrite(t, paths.HubItemPath(config.HubRules, "agy-only.md"), "---\nharness: [agy]\n---\n# Agy Only\nAgy rule.\n")
	for _, name := range []string{"all.md", "custom-only.md", "agy-only.md"} {
		if err := mgr.LinkHubItem("dev", config.HubRules, name); err != nil {
			t.Fatal(err)
		}
	}

	customRoot := filepath.Join(t.TempDir(), "custom-config")
	mustWrite(t, filepath.Join(paths.HarnessesDir(), "custom.toml"), `
id = "custom"
name = "Custom"
root = "`+customRoot+`"

[rules]
mode = "copy"
dir = "rules"
`)

	p, err := mgr.Get("dev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := HarnessSync(paths, "custom", p); err != nil {
		t.Fatalf("HarnessSync(custom): %v", err)
	}

	customOnly, err := os.ReadFile(filepath.Join(customRoot, "rules", "custom-only.md"))
	if err != nil {
		t.Fatalf("missing custom-only.md: %v", err)
	}
	if strings.Contains(string(customOnly), "harness:") || !strings.Contains(string(customOnly), "Custom rule.") {
		t.Errorf("custom-only.md = %q, want stripped body", customOnly)
	}
	if _, err := os.Stat(filepath.Join(customRoot, "rules", "all.md")); err != nil {
		t.Errorf("missing all.md: %v", err)
	}
	if _, err := os.Stat(filepath.Join(customRoot, "rules", "agy-only.md")); !os.IsNotExist(err) {
		t.Errorf("agy-only.md should be excluded from custom")
	}
}
