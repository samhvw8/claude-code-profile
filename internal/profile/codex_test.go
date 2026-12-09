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
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubHooks, "guard"), "hooks.json"), `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo ok"}]}],"TeammateIdle":[{"hooks":[{"type":"command","command":"echo x"}]}]}}`)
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
	hooksBytes, err := os.ReadFile(filepath.Join(dir, "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var hooksDoc config.HooksJSON
	if err := json.Unmarshal(hooksBytes, &hooksDoc); err != nil {
		t.Fatal(err)
	}
	if len(hooksDoc.Hooks[config.HookPreToolUse]) != 1 || len(hooksDoc.Hooks[config.HookType("TeammateIdle")]) != 0 {
		t.Errorf("hooks = %+v", hooksDoc.Hooks)
	}
	if !slices.ContainsFunc(res.Hooks, func(s string) bool { return strings.Contains(s, "TeammateIdle") }) {
		t.Errorf("expected TeammateIdle unsupported note in %v", res.Hooks)
	}
	if !slices.ContainsFunc(res.MCP, func(s string) bool { return strings.HasPrefix(s, "srv:") }) {
		t.Errorf("expected MCP note in %v", res.MCP)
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
	for _, gone := range []string{"AGENTS.md", "agents/helper.toml", "hooks.json", "skills/good", "prompts/ship.md"} {
		if _, err := os.Lstat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s not removed (err=%v, rm=%+v)", gone, err, rm)
		}
	}
}
