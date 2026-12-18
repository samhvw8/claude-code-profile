package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func setupCodexTest(t *testing.T) (*config.Paths, *Manager, string) {
	t.Helper()
	paths, mgr := setupBundleTest(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	return paths, mgr, CodexHomeDir()
}

func TestConvertCodexAgent(t *testing.T) {
	name, raw, err := convertCodexAgent("reviewer", []byte("---\nname: pr-rev\ndescription: Reviews PRs\nmodel: opus\neffort: high\n---\n\nCheck edge cases.\n"))
	if err != nil {
		t.Fatal(err)
	}
	if name != "pr-rev" {
		t.Fatalf("name = %q", name)
	}
	var got codexAgentTOML
	if err := toml.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "pr-rev" || got.Description != "Reviews PRs" || got.DeveloperInstructions != "Check edge cases." || got.Model != "" || got.ModelReasoningEffort != "high" {
		t.Errorf("got = %+v", got)
	}

	_, rawGPT, err := convertCodexAgent("fast", []byte("---\ndescription: Fast helper\nmodel: gpt-5.4\n---\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	var gotGPT codexAgentTOML
	if err := toml.Unmarshal(rawGPT, &gotGPT); err != nil {
		t.Fatal(err)
	}
	if gotGPT.Model != "gpt-5.4" || gotGPT.DeveloperInstructions != "Fast helper" {
		t.Errorf("gpt agent = %+v", gotGPT)
	}

	if _, _, err := convertCodexAgent("nodesc", []byte("---\nname: nodesc\n---\nbody\n")); err == nil {
		t.Error("expected error when description missing")
	}
}

func TestCodexSync_FollowAndRemove(t *testing.T) {
	paths, mgr, dir := setupCodexTest(t)
	mustWrite(t, filepath.Join(paths.ProfileDir("p"), "CLAUDE.md"), "# Codex Context\n")
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubRules, "shared.md")), "---\nharness: [claude, codex]\n---\nShared rule\n")
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubRules, "claude-only.md")), "---\nharness: claude\n---\nClaude only\n")
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubSkills, "good"), "SKILL.md"), "---\ndescription: good skill\n---\n")
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubSkills, "broken"), "README.md"), "# no SKILL.md\n")
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubCommands, "ship.md")), "---\ndescription: ship\n---\nShip it\n")
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubAgents, "helper.md")), "---\ndescription: Helps\neffort: medium\n---\nHelp body\n")
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubHooks, "guard"), "hooks.json"), `{"hooks":{"PreToolUse":[{"matcher":"Edit","hooks":[{"type":"command","command":"echo ok"}]}],"TeammateIdle":[{"hooks":[{"type":"command","command":"echo x"}]}]}}`)
	mustWrite(t, filepath.Join(paths.ProfileDir("p"), "mcp.json"), `{"mcpServers":{"srv":{"command":"/bin/srv"}}}`)

	for _, item := range []struct {
		t    config.HubItemType
		name string
	}{
		{config.HubRules, "shared.md"},
		{config.HubRules, "claude-only.md"},
		{config.HubSkills, "good"},
		{config.HubSkills, "broken"},
		{config.HubCommands, "ship.md"},
		{config.HubAgents, "helper.md"},
		{config.HubHooks, "guard"},
	} {
		if err := mgr.LinkHubItem("p", item.t, item.name); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := mgr.Get("p")

	if _, followed, err := CodexFollowProfile(paths, p); err != nil || followed {
		t.Fatalf("followed before opt-in: %v %v", followed, err)
	}

	res, err := CodexSync(paths, p)
	if err != nil {
		t.Fatal(err)
	}
	if !CodexOptedIn(paths) || CodexSyncedProfile(paths) != "p" {
		t.Fatalf("expected codex opted in on p")
	}
	agentsMD, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil || !strings.Contains(string(agentsMD), "# Codex Context") || !strings.Contains(string(agentsMD), "Shared rule") || strings.Contains(string(agentsMD), "Claude only") {
		t.Errorf("AGENTS.md = %q (%v)", agentsMD, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "good", "SKILL.md")); err != nil {
		t.Errorf("skill link missing: %v", err)
	}
	if !slices.ContainsFunc(res.Skipped, func(s string) bool { return strings.HasPrefix(s, "skills/broken:") }) {
		t.Errorf("expected skipped broken skill in %v", res.Skipped)
	}
	if _, err := os.Stat(filepath.Join(dir, "prompts", "ship.md")); err != nil {
		t.Errorf("prompt link missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "agents", "helper.toml")); err != nil {
		t.Errorf("agent toml missing: %v", err)
	}
	// hooks.json uses ccp hook-adapt codex and translates Edit -> apply_patch;
	// original Claude hooks stay in claude-hooks.json (0600).
	hooksBytes, err := os.ReadFile(filepath.Join(dir, "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var adaptedDoc struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(hooksBytes, &adaptedDoc); err != nil {
		t.Fatal(err)
	}
	pre := adaptedDoc.Hooks["PreToolUse"]
	if len(pre) != 1 || pre[0].Matcher != "apply_patch" || len(pre[0].Hooks) != 1 || !strings.Contains(pre[0].Hooks[0].Command, "hook-adapt codex PreToolUse") || !strings.Contains(pre[0].Hooks[0].Command, filepath.Join(dir, "claude-hooks.json")) {
		t.Errorf("adapted hooks.json = %s", hooksBytes)
	}
	if len(adaptedDoc.Hooks["TeammateIdle"]) != 0 {
		t.Errorf("unexpected TeammateIdle ported: %s", hooksBytes)
	}
	rawHooksBytes, err := os.ReadFile(filepath.Join(dir, "claude-hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rawHooksDoc config.HooksJSON
	if err := json.Unmarshal(rawHooksBytes, &rawHooksDoc); err != nil || len(rawHooksDoc.Hooks[config.HookPreToolUse]) != 1 {
		t.Fatalf("claude-hooks.json = %q (%v)", rawHooksBytes, err)
	}
	if !slices.ContainsFunc(res.Hooks, func(s string) bool { return strings.Contains(s, "TeammateIdle") }) {
		t.Errorf("expected TeammateIdle unsupported note in %v", res.Hooks)
	}
	if !slices.ContainsFunc(res.MCP, func(s string) bool { return strings.HasPrefix(s, "srv:") }) {
		t.Errorf("expected MCP note in %v", res.MCP)
	}

	// Immutable session render embeds permanent snapshot path in hooks.json (never a .tmp stage path).
	renderDir, err := RenderCodexSession(paths, p, "")
	if err != nil {
		t.Fatal(err)
	}
	renderHooks, err := os.ReadFile(filepath.Join(renderDir, "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(renderHooks), ".tmp") || !strings.Contains(string(renderHooks), filepath.Join(renderDir, "claude-hooks.json")) {
		t.Errorf("render hooks.json must point to final snapshot path, got %s", renderHooks)
	}

	// Idempotent second sync.
	res2, err := CodexSync(paths, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Written)+len(res2.Linked)+len(res2.Removed) != 0 {
		t.Errorf("second sync not idempotent: %+v", res2)
	}

	// Remove cleans everything ccp wrote and leaves opt-in false.
	rm, err := CodexRemove(paths)
	if err != nil {
		t.Fatal(err)
	}
	if CodexOptedIn(paths) {
		t.Error("still opted in after CodexRemove")
	}
	for _, gone := range []string{"AGENTS.md", "agents/helper.toml", "hooks.json", "claude-hooks.json", "skills/good", "prompts/ship.md"} {
		if _, err := os.Lstat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s not removed (err=%v, rm=%+v)", gone, err, rm)
		}
	}
}

func TestCodexSync_SymlinkedSkillMDUsesHopLink(t *testing.T) {
	paths, mgr, dir := setupCodexTest(t)

	extDir := filepath.Join(t.TempDir(), "dotfiles", "hub", "skills", "dot-skill")
	mustWrite(t, filepath.Join(extDir, "SKILL.md"), "---\ndescription: symlinked skill\n---\nBody\n")
	mustWrite(t, filepath.Join(extDir, "scripts", "helper.sh"), "#!/bin/sh\necho ok\n")

	hubDotDir := paths.HubItemPath(config.HubSkills, "dot-skill")
	if err := os.MkdirAll(hubDotDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(extDir, "SKILL.md"), filepath.Join(hubDotDir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubSkills, "plain-skill"), "SKILL.md"), "---\ndescription: plain skill\n---\nPlain\n")

	for _, name := range []string{"dot-skill", "plain-skill"} {
		if err := mgr.LinkHubItem("p", config.HubSkills, name); err != nil {
			t.Fatal(err)
		}
	}
	p, err := mgr.Get("p")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := CodexSync(paths, p); err != nil {
		t.Fatal(err)
	}

	hopPath := filepath.Join(codexSkillHopDir(paths), "dot-skill")
	hopTarget, err := os.Readlink(hopPath)
	if err != nil {
		t.Fatalf("expected hop symlink at %s: %v", hopPath, err)
	}
	if ompRealPath(hopTarget) != ompRealPath(extDir) {
		t.Errorf("hop target = %q, want %q", hopTarget, extDir)
	}

	codexDotSkill := filepath.Join(dir, "skills", "dot-skill")
	dotMDInfo, err := os.Lstat(filepath.Join(codexDotSkill, "SKILL.md"))
	if err != nil {
		t.Fatalf("Lstat synced dot-skill SKILL.md: %v", err)
	}
	if dotMDInfo.Mode()&os.ModeSymlink != 0 || !dotMDInfo.Mode().IsRegular() {
		t.Errorf("expected SKILL.md through hop link to be a regular file, got mode %v", dotMDInfo.Mode())
	}
	if _, err := os.Stat(filepath.Join(codexDotSkill, "scripts", "helper.sh")); err != nil {
		t.Errorf("expected sibling script through hop link: %v", err)
	}

	plainTarget, err := os.Readlink(filepath.Join(dir, "skills", "plain-skill"))
	if err != nil {
		t.Fatalf("readlink plain-skill: %v", err)
	}
	if strings.Contains(plainTarget, "codex-skills") {
		t.Errorf("plain-skill should link directly to hub, got %q", plainTarget)
	}
	if _, err := os.Lstat(filepath.Join(codexSkillHopDir(paths), "plain-skill")); !os.IsNotExist(err) {
		t.Errorf("unexpected hop link for plain-skill (err=%v)", err)
	}

	managed := CodexManagedLinks(paths)
	if !slices.Contains(managed, codexDotSkill) {
		t.Errorf("CodexManagedLinks = %v, want %q included", managed, codexDotSkill)
	}

	res2, err := CodexSync(paths, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Written)+len(res2.Linked)+len(res2.Removed) != 0 {
		t.Errorf("second sync not idempotent: %+v", res2)
	}

	// Render isolation keeps its own .ccp-skill-links hop directory and regular SKILL.md.
	renderRoot, err := RenderCodexSession(paths, p, "")
	if err != nil {
		t.Fatal(err)
	}
	renderHop := filepath.Join(renderRoot, ".ccp-skill-links", "dot-skill")
	if _, err := os.Readlink(renderHop); err != nil {
		t.Fatalf("expected render hop link at %s: %v", renderHop, err)
	}
	rMDInfo, err := os.Lstat(filepath.Join(renderRoot, "skills", "dot-skill", "SKILL.md"))
	if err != nil || rMDInfo.Mode()&os.ModeSymlink != 0 || !rMDInfo.Mode().IsRegular() {
		t.Errorf("render dot-skill SKILL.md mode=%v err=%v; want regular file", rMDInfo, err)
	}

	// Unlinking dot-skill prunes both the codex skill link and empty codex-skills dir.
	if err := mgr.UnlinkHubItem("p", config.HubSkills, "dot-skill"); err != nil {
		t.Fatal(err)
	}
	pUnlinked, err := mgr.Get("p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CodexSync(paths, pUnlinked); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(codexDotSkill); !os.IsNotExist(err) {
		t.Errorf("unlinked skill %s not removed (err=%v)", codexDotSkill, err)
	}
	if _, err := os.Lstat(hopPath); !os.IsNotExist(err) {
		t.Errorf("hop symlink %s not pruned (err=%v)", hopPath, err)
	}
	if _, err := os.Stat(codexSkillHopDir(paths)); !os.IsNotExist(err) {
		t.Errorf("empty codex-skills dir not removed (err=%v)", err)
	}

	// Re-link so a hop exists, then confirm CodexRemove cleans codex-skills too.
	if err := mgr.LinkHubItem("p", config.HubSkills, "dot-skill"); err != nil {
		t.Fatal(err)
	}
	pRelinked, _ := mgr.Get("p")
	if _, err := CodexSync(paths, pRelinked); err != nil {
		t.Fatal(err)
	}
	if _, err := CodexRemove(paths); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(codexSkillHopDir(paths)); !os.IsNotExist(err) {
		t.Errorf("CodexRemove did not remove codex-skills dir (err=%v)", err)
	}
}

func TestCodexSyncSkills_AtomicHopAndPruneAfterLink(t *testing.T) {
	paths, mgr, codexHome := setupCodexTest(t)
	skillDir := filepath.Join(paths.HubDir, "skills", "s1")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: s1\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Create("work", NewManifest("work", "")); err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Get("work")
	if err != nil {
		t.Fatal(err)
	}
	p.Manifest.Hub.Skills = []string{"s1"}
	if err := p.Manifest.Save(ManifestPath(p.Path)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(p.Path, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(skillDir, filepath.Join(p.Path, "skills", "s1")); err != nil {
		t.Fatal(err)
	}
	// Pre-populate stale hop and existing skill symlink that changes target cleanly via atomicSymlink.
	hopDir := codexSkillHopDir(paths)
	if err := os.MkdirAll(hopDir, 0o755); err != nil {
		t.Fatal(err)
	}
	staleHop := filepath.Join(hopDir, "stale")
	if err := os.Symlink(skillDir, staleHop); err != nil {
		t.Fatal(err)
	}
	if _, err := CodexSync(paths, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(staleHop); !os.IsNotExist(err) {
		t.Errorf("stale hop not pruned after sync: %v", err)
	}
	linkedSkill := filepath.Join(codexHome, "skills", "s1")
	if _, err := os.Stat(linkedSkill); err != nil {
		t.Errorf("codex synced skill %q broken: %v", linkedSkill, err)
	}
}
