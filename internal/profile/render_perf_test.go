package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/hub"
	"github.com/samhvw8/harness-ordo/internal/store"
)

func TestRenderFingerprintCacheHitAndInvalidation(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	for _, d := range []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".config", "opencode"),
		filepath.Join(home, ".omp", "agent"),
		filepath.Join(home, ".pi", "agent"),
		filepath.Join(home, ".gemini", "config"),
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", filepath.Join(home, ".hordo"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("OMP_PROFILE", "")
	t.Setenv("PI_PROFILE", "")
	t.Setenv("PI_CONFIG_FILES", "")

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{
		paths.ProfilesDir,
		paths.HubItemDir(config.HubSkills),
		paths.HubItemDir(config.HubRules),
		paths.HubItemDir(config.HubOutputStyles),
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	// Seed hub skill, hub rule, and hub output style, linked into profile "p1".
	skillSrc := filepath.Join(paths.HubItemDir(config.HubSkills), "demo-skill")
	if err := os.MkdirAll(skillSrc, 0755); err != nil {
		t.Fatal(err)
	}
	skillMD := filepath.Join(skillSrc, "SKILL.md")
	if err := os.WriteFile(skillMD, []byte("---\nname: demo-skill\ndescription: v1 skill\n---\nbody\n"), 0644); err != nil {
		t.Fatal(err)
	}

	ruleSrc := filepath.Join(paths.HubItemDir(config.HubRules), "demo-rule.md")
	if err := os.WriteFile(ruleSrc, []byte("---\nname: demo-rule\n---\nv1 rule content\n"), 0644); err != nil {
		t.Fatal(err)
	}

	styleSrc := filepath.Join(paths.HubItemDir(config.HubOutputStyles), "ste.md")
	if err := os.WriteFile(styleSrc, []byte("---\nname: ste\ndescription: concise\n---\nv1 style body\n"), 0644); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(paths)
	m := NewManifest("p1", "")
	m.Hub.Skills = []string{"demo-skill"}
	m.Hub.Rules = []string{"demo-rule.md"}
	m.Hub.OutputStyles = []string{"ste.md"}
	p1, err := mgr.Create("p1", m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p1.Path, "CLAUDE.md"), []byte("# Context v1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p1.Path, "settings.json"), []byte(`{"outputStyle":"ste"}`), 0644); err != nil {
		t.Fatal(err)
	}
	p1, err = mgr.Get("p1")
	if err != nil {
		t.Fatal(err)
	}

	// Render all 4 harnesses once, capture modtimes + inodes, then re-render and verify warm cache hit skips writes.
	agyRoot, err := RenderAgySession(paths, p1, "")
	if err != nil {
		t.Fatalf("RenderAgySession: %v", err)
	}
	ocRoot, err := RenderOpencodeSession(paths, p1, "")
	if err != nil {
		t.Fatalf("RenderOpencodeSession: %v", err)
	}
	ompRoot, err := RenderOmpSession(paths, p1, "")
	if err != nil {
		t.Fatalf("RenderOmpSession: %v", err)
	}
	piRoot, err := RenderPiSession(paths, p1, "")
	if err != nil {
		t.Fatalf("RenderPiSession: %v", err)
	}

	sentinels := map[string]string{
		"agy":      filepath.Join(agyRoot, "config", "GEMINI.md"),
		"opencode": filepath.Join(ocRoot, "opencode.json"),
		"omp":      filepath.Join(ompRoot, "APPEND_SYSTEM.md"),
		"pi":       filepath.Join(piRoot, "APPEND_SYSTEM.md"),
	}
	beforeInfo := map[string]os.FileInfo{}
	for k, sp := range sentinels {
		info, err := os.Lstat(sp)
		if err != nil {
			t.Fatalf("missing %s sentinel %s: %v", k, sp, err)
		}
		beforeInfo[k] = info
	}

	// Sleep briefly so any rewrite would produce a strictly newer modtime/inode.
	time.Sleep(15 * time.Millisecond)

	if _, err := RenderAgySession(paths, p1, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderOpencodeSession(paths, p1, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderOmpSession(paths, p1, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderPiSession(paths, p1, ""); err != nil {
		t.Fatal(err)
	}

	for k, sp := range sentinels {
		after, err := os.Lstat(sp)
		if err != nil {
			t.Fatal(err)
		}
		if !after.ModTime().Equal(beforeInfo[k].ModTime()) || store.FileInode(after) != store.FileInode(beforeInfo[k]) {
			t.Errorf("%s cache miss: sentinel %s was rewritten on warm hit", k, sp)
		}
	}

	// 1. Editing hub rule invalidates omp & agy & pi caches immediately (new snapshot dir).
	if err := os.WriteFile(ruleSrc, []byte("---\nname: demo-rule\n---\nv2 UPDATED RULE\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ompRoot2, err := RenderOmpSession(paths, p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if ompRoot2 == ompRoot {
		t.Errorf("expected new immutable snapshot after rule edit, got same root %s", ompRoot2)
	}
	if got, err := os.ReadFile(filepath.Join(ompRoot2, "rules", "demo-rule.md")); err != nil || !strings.Contains(string(got), "v2 UPDATED RULE") {
		t.Errorf("omp rule cache did not invalidate on hub edit: err=%v got=%q", err, got)
	}

	// 2. Editing hub output style invalidates pi snapshot immediately.
	if err := os.WriteFile(styleSrc, []byte("---\nname: ste\ndescription: concise\n---\nv2 UPDATED STYLE\n"), 0644); err != nil {
		t.Fatal(err)
	}
	piRoot2, err := RenderPiSession(paths, p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if piRoot2 == piRoot {
		t.Errorf("expected new immutable snapshot after style edit, got same root %s", piRoot2)
	}
	if got, err := os.ReadFile(filepath.Join(piRoot2, "APPEND_SYSTEM.md")); err != nil || !strings.Contains(string(got), "v2 UPDATED STYLE") {
		t.Errorf("pi style cache did not invalidate on hub edit: err=%v got=%q", err, got)
	}

	// 3. Editing hub skill SKILL.md invalidates agy snapshot (even when no symlink changed).
	if err := os.WriteFile(skillMD, []byte("---\nname: demo-skill\ndescription: v2 updated skill\n---\nbody\n"), 0644); err != nil {
		t.Fatal(err)
	}
	agyRoot2, err := RenderAgySession(paths, p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if agyRoot2 == agyRoot {
		t.Errorf("agy snapshot did not change after hub SKILL.md edit")
	}

	// 4. Removing snapshot directory triggers full re-render on next launch.
	if err := os.RemoveAll(ocRoot); err != nil {
		t.Fatal(err)
	}
	ocRoot2, err := RenderOpencodeSession(paths, p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ocRoot2, "opencode.json")); err != nil {
		t.Errorf("removed opencode snapshot was not recreated on re-render: %v", err)
	}
}

func TestOmpSyncStampHitAndInvalidation(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	for _, d := range []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".omp", "agent"),
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", filepath.Join(home, ".hordo"))
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("OMP_PROFILE", "")
	t.Setenv("PI_PROFILE", "")
	t.Setenv("PI_CONFIG_FILES", "")

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{paths.ProfilesDir, paths.HubItemDir(config.HubRules)} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	ruleSrc := filepath.Join(paths.HubItemDir(config.HubRules), "r1.md")
	if err := os.WriteFile(ruleSrc, []byte("---\nname: r1\n---\nrule v1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(paths)
	m := NewManifest("p1", "")
	m.Hub.Rules = []string{"r1.md"}
	p1, err := mgr.Create("p1", m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p1.Path, "CLAUDE.md"), []byte("# Ctx\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if _, err := OmpSync(paths, p1); err != nil {
		t.Fatalf("OmpSync: %v", err)
	}
	agentDir := OmpAgentDir()
	if !readOmpSyncStampHit(paths, p1, agentDir) {
		t.Fatalf("expected omp sync stamp hit right after OmpSync")
	}

	// Mutating ccp-owned ~/.omp/agent/RULES.md invalidates the stamp immediately.
	if err := os.WriteFile(filepath.Join(agentDir, "RULES.md"), []byte(generatedMarker+"tampered\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if readOmpSyncStampHit(paths, p1, agentDir) {
		t.Errorf("expected omp sync stamp miss after global RULES.md edit")
	}
	if _, _, _, usedRender, err := OmpSessionLaunch(paths, p1, "", nil, nil); err != nil || usedRender == "" {
		t.Errorf("expected isolated render after global RULES.md tamper, got render=%q err=%v", usedRender, err)
	}

	// Re-syncing restores stamp hit, then editing hub rule invalidates it.
	if _, err := OmpSync(paths, p1); err != nil {
		t.Fatal(err)
	}
	if !readOmpSyncStampHit(paths, p1, agentDir) {
		t.Fatalf("expected omp sync stamp hit after second OmpSync")
	}
	if err := os.WriteFile(ruleSrc, []byte("---\nname: r1\n---\nrule v2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if readOmpSyncStampHit(paths, p1, agentDir) {
		t.Errorf("expected omp sync stamp miss after hub rule edit")
	}
}

func TestRenderCacheAndOmpStamp_HarnessScopedRuleEditInvalidates(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	for _, d := range []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".omp", "agent"),
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", filepath.Join(home, ".hordo"))
	t.Setenv("PI_CODING_AGENT_DIR", "")

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{paths.ProfilesDir, paths.HubItemDir(config.HubRules)} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	ruleSrc := filepath.Join(paths.HubItemDir(config.HubRules), "omp-only.md")
	if err := os.WriteFile(ruleSrc, []byte("---\nharness: [omp]\n---\nRULE_V1_TEXT\n"), 0644); err != nil {
		t.Fatal(err)
	}
	m := NewManifest("p1", "")
	m.Hub.Rules = []string{"omp-only.md"}
	p1, err := NewManager(paths).Create("p1", m)
	if err != nil {
		t.Fatal(err)
	}

	ompRoot, err := RenderOmpSession(paths, p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ruleSrc, []byte("---\nharness: [omp]\n---\nRULE_V2_TEXT\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ompRoot2, err := RenderOmpSession(paths, p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if ompRoot2 == ompRoot {
		t.Errorf("expected new omp snapshot after rule edit")
	}
	if got, err := os.ReadFile(filepath.Join(ompRoot2, "rules", "omp-only.md")); err != nil || !strings.Contains(string(got), "RULE_V2_TEXT") {
		t.Errorf("omp render cache served stale harness-scoped rule: err=%v got=%q", err, got)
	}

	if _, err := OmpSync(paths, p1); err != nil {
		t.Fatal(err)
	}
	agentDir := OmpAgentDir()
	if !readOmpSyncStampHit(paths, p1, agentDir) {
		t.Fatalf("expected omp sync stamp hit after OmpSync")
	}
	if err := os.WriteFile(ruleSrc, []byte("---\nharness: [omp]\n---\nRULE_V3_TEXT\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if readOmpSyncStampHit(paths, p1, agentDir) {
		t.Errorf("expected omp sync stamp miss after harness-scoped hub rule edit")
	}
}

func TestRenderCacheAgy_HookAndGlobalPluginMCPInvalidates(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	pluginDir := filepath.Join(home, ".gemini", "config", "plugins", "myplug")
	for _, d := range []string{filepath.Join(home, ".claude"), pluginDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", filepath.Join(home, ".hordo"))

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	hookDir := filepath.Join(paths.HubItemDir(config.HubHooks), "h1")
	for _, d := range []string{paths.ProfilesDir, hookDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	hookJSON := filepath.Join(hookDir, "hooks.json")
	if err := os.WriteFile(hookJSON, []byte(`{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"echo HOOK_V1"}]}]}}`), 0644); err != nil {
		t.Fatal(err)
	}
	m := NewManifest("p1", "")
	m.Hub.Hooks = []string{"h1"}
	p1, err := NewManager(paths).Create("p1", m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p1.Path, "mcp.json"), []byte(`{"mcpServers":{"srv":{"command":"echo"}}}`), 0644); err != nil {
		t.Fatal(err)
	}
	globalMCP := filepath.Join(pluginDir, "mcp_config.json")
	if err := os.WriteFile(globalMCP, []byte(`{"mcpServers":{}}`), 0644); err != nil {
		t.Fatal(err)
	}

	agyRoot, err := RenderAgySession(paths, p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hookJSON, []byte(`{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"echo HOOK_V2"}]}]}}`), 0644); err != nil {
		t.Fatal(err)
	}
	agyRoot2, err := RenderAgySession(paths, p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if agyRoot2 == agyRoot {
		t.Errorf("expected new agy snapshot after hook edit")
	}
	if got, err := os.ReadFile(filepath.Join(agyRoot2, "config", "plugins", "hordo", "claude-hooks.json")); err != nil || !strings.Contains(string(got), "HOOK_V2") {
		t.Errorf("agy render cache served stale hooks.json: err=%v got=%q", err, got)
	}

	if err := os.WriteFile(globalMCP, []byte(`{"mcpServers":{"srv":{"command":"echo"}}}`), 0644); err != nil {
		t.Fatal(err)
	}
	agyRoot3, err := RenderAgySession(paths, p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(agyRoot3, "config", "plugins", "hordo", "mcp_config.json")); !os.IsNotExist(err) {
		t.Errorf("agy render cache failed to drop conflicting mcp_config.json after global plugin change (err=%v)", err)
	}
}

func TestRenderCacheAndOmpStamp_BundleManifestEditInvalidates(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	for _, d := range []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".omp", "agent"),
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", filepath.Join(home, ".hordo"))
	t.Setenv("PI_CODING_AGENT_DIR", "")

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	bDir := paths.BundleDir("b1")
	if err := os.MkdirAll(filepath.Join(bDir, "rules"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.ProfilesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bDir, "rules", "r1.md"), []byte("---\nname: r1\n---\nRULE_ONE\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bDir, "rules", "r2.md"), []byte("---\nname: r2\n---\nRULE_TWO\n"), 0644); err != nil {
		t.Fatal(err)
	}
	bundleYAML := filepath.Join(bDir, hub.BundleManifestFile)
	if err := os.WriteFile(bundleYAML, []byte("name: b1\nmembers:\n  rules:\n    - r1.md\n"), 0644); err != nil {
		t.Fatal(err)
	}
	m := NewManifest("p1", "")
	m.Hub.Bundles = []string{"b1"}
	p1, err := NewManager(paths).Create("p1", m)
	if err != nil {
		t.Fatal(err)
	}

	ompRoot, err := RenderOmpSession(paths, p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ompRoot, "rules", "r1.md")); err != nil {
		t.Fatalf("expected r1.md in initial render: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ompRoot, "rules", "r2.md")); !os.IsNotExist(err) {
		t.Fatalf("did not expect r2.md before bundle edit (err=%v)", err)
	}

	if err := os.WriteFile(bundleYAML, []byte("name: b1\nmembers:\n  rules:\n    - r1.md\n    - r2.md\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ompRoot3, err := RenderOmpSession(paths, p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ompRoot3, "rules", "r2.md")); err != nil {
		t.Errorf("omp render cache served stale bundle members after bundle.yaml edit: %v", err)
	}

	if _, err := OmpSync(paths, p1); err != nil {
		t.Fatal(err)
	}
	agentDir := OmpAgentDir()
	if !readOmpSyncStampHit(paths, p1, agentDir) {
		t.Fatalf("expected omp sync stamp hit right after OmpSync")
	}
	if err := os.WriteFile(bundleYAML, []byte("name: b1\nmembers:\n  rules:\n    - r1.md\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if readOmpSyncStampHit(paths, p1, agentDir) {
		t.Errorf("expected omp sync stamp miss after bundle.yaml edit")
	}
}
