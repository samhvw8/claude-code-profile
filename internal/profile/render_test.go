package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/quick"

	"gopkg.in/yaml.v3"

	"github.com/samhvw8/harness-ordo/internal/config"
)

func setupRenderTestProfiles(t *testing.T) (*config.Paths, *Manager, *Profile, *Profile) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("PI_CONFIG_DIR", "")
	t.Setenv("OMP_PROFILE", "")
	t.Setenv("PI_PROFILE", "")

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{
		paths.HordoDir, paths.HubDir, paths.ProfilesDir, paths.SharedDir,
		paths.HubItemDir(config.HubSkills),
		paths.HubItemDir(config.HubAgents),
		paths.HubItemDir(config.HubHooks),
		paths.HubItemDir(config.HubRules),
		paths.HubItemDir(config.HubCommands),
		paths.HubItemDir(config.HubOutputStyles),
		paths.HubItemDir(config.HubSettingsTemplates),
		paths.BundlesDir(),
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite(t, filepath.Join(paths.HubItemDir(config.HubOutputStyles), "ste-lite.md"),
		"---\nname: STE Lite\n---\n\nShort sentences.\n")
	mustWrite(t, filepath.Join(paths.HubItemDir(config.HubOutputStyles), "concise.md"),
		"---\nname: Concise\n---\n\nBe concise.\n")
	mustWrite(t, filepath.Join(paths.HubItemDir(config.HubSkills), "alpha", "SKILL.md"),
		"---\nname: alpha\ndescription: Alpha skill\n---\nAlpha body.\n")
	mustWrite(t, filepath.Join(paths.HubItemDir(config.HubAgents), "reviewer.md"),
		"---\nname: reviewer\ndescription: Review code\ntools: Read\n---\nReview body.\n")
	mustWrite(t, filepath.Join(paths.HubItemDir(config.HubCommands), "ship.md"),
		"---\ndescription: Ship release\n---\nShip it.\n")
	mustWrite(t, filepath.Join(paths.HubItemDir(config.HubRules), "go-only.md"),
		"---\ndescription: Go rule\n---\nCheck Go.\n")

	mgr := NewManager(paths)
	if _, err := mgr.Create("p1", NewManifest("p1", "")); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Create("p2", NewManifest("p2", "")); err != nil {
		t.Fatal(err)
	}

	mustWrite(t, filepath.Join(paths.ProfileDir("p1"), "CLAUDE.md"), "# Profile P1\n")
	mustWrite(t, filepath.Join(paths.ProfileDir("p2"), "CLAUDE.md"), "# Profile P2\n")
	mustWrite(t, filepath.Join(paths.ProfileDir("p1"), "settings.json"), `{"outputStyle":"STE Lite"}`)
	mustWrite(t, filepath.Join(paths.ProfileDir("p2"), "settings.json"), `{"outputStyle":"Concise"}`)

	for _, style := range []string{"ste-lite.md", "concise.md"} {
		if err := mgr.LinkHubItem("p1", config.HubOutputStyles, style); err != nil {
			t.Fatal(err)
		}
		if err := mgr.LinkHubItem("p2", config.HubOutputStyles, style); err != nil {
			t.Fatal(err)
		}
	}
	if err := mgr.LinkHubItem("p2", config.HubSkills, "alpha"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.LinkHubItem("p2", config.HubAgents, "reviewer.md"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.LinkHubItem("p2", config.HubCommands, "ship.md"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.LinkHubItem("p2", config.HubRules, "go-only.md"); err != nil {
		t.Fatal(err)
	}

	// Point ~/.claude -> p1 so p1 is the global active profile.
	if err := os.Symlink(paths.ProfileDir("p1"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}

	p1, err := mgr.Get("p1")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := mgr.Get("p2")
	if err != nil {
		t.Fatal(err)
	}
	return paths, mgr, p1, p2
}

func TestRenderKeyAndAllowlistHelpers(t *testing.T) {
	if got, err := RenderKey("dev", ""); err != nil || got != "dev" {
		t.Fatalf("RenderKey = %q, %v", got, err)
	}
	if got, err := RenderKey("dev", "STE Lite!"); err != nil || got != "dev--style-ste-lite" {
		t.Fatalf("RenderKey styled = %q, %v", got, err)
	}
	if _, err := RenderKey("../bad", ""); err == nil {
		t.Fatal("expected traversal rejection")
	}

	src := t.TempDir()
	dst := t.TempDir()
	mustWrite(t, filepath.Join(src, "mcp.json"), `{}`)
	if err := syncAllowlistLinks(src, dst, []string{"mcp.json", "missing.json"}); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(dst, "mcp.json")); err != nil || target != filepath.Join(src, "mcp.json") {
		t.Errorf("mcp.json link = %q, %v", target, err)
	}
	// Removing from src prunes stale symlink in dst.
	os.Remove(filepath.Join(src, "mcp.json"))
	if err := syncAllowlistLinks(src, dst, []string{"mcp.json"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "mcp.json")); !os.IsNotExist(err) {
		t.Errorf("expected stale allowlist symlink removed")
	}
}

func TestRenderAgySession_AndLaunch(t *testing.T) {
	paths, _, p1, p2 := setupRenderTestProfiles(t)

	// User global agy config has its own mcp_config.json, user plugin, and is synced to p1.
	globalAgy := AgyConfigDir()
	mustWrite(t, filepath.Join(globalAgy, "mcp_config.json"), `{"mcpServers":{"userOnly":{"command":"echo"}}}`)
	mustWrite(t, filepath.Join(globalAgy, "plugins", "myplugin", "plugin.json"), `{"name":"myplugin"}`)
	mustWrite(t, filepath.Join(p2.Path, "mcp.json"), `{"mcpServers":{"userOnly":{"command":"echo"},"profMCP":{"command":"npx"}}}`)

	if _, err := AgySync(paths, p1); err != nil {
		t.Fatal(err)
	}

	// Plain fast path when p1 is synced globally and no --style override.
	flags, env, usedRender, err := AgySessionLaunch(paths, p1, "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if usedRender != "" || len(flags) != 0 || !slices.Contains(env, "HORDO_PROFILE=p1") {
		t.Fatalf("plain fast path = flags:%v env:%v render:%q", flags, env, usedRender)
	}

	// Isolated render path when launching p2 with --style ste-lite.
	flags, env, usedRender, err = AgySessionLaunch(paths, p2, "", "ste-lite", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if usedRender == "" || !slices.Contains(flags, "--gemini_dir="+usedRender) {
		t.Fatalf("expected --gemini_dir, got flags=%v render=%q", flags, usedRender)
	}
	if !slices.Contains(env, "HORDO_PROFILE=p2") || !slices.Contains(env, "HORDO_RENDER="+usedRender) {
		t.Fatalf("unexpected env = %v", env)
	}

	cfgDir := filepath.Join(usedRender, "config")
	// AGENTS.md links to p2/CLAUDE.md.
	if data, err := os.ReadFile(filepath.Join(cfgDir, "AGENTS.md")); err != nil || !strings.Contains(string(data), "Profile P2") {
		t.Errorf("AGENTS.md = %q, %v", data, err)
	}
	// GEMINI.md uses overridden STE Lite style.
	if data, err := os.ReadFile(filepath.Join(cfgDir, "GEMINI.md")); err != nil || !strings.Contains(string(data), "Short sentences.") {
		t.Errorf("GEMINI.md = %q, %v", data, err)
	}
	// plugins/hordo/skills/output-style/SKILL.md emitted and user plugin symlinked.
	if data, err := os.ReadFile(filepath.Join(cfgDir, "plugins", "hordo", "skills", "output-style", "SKILL.md")); err != nil || !strings.Contains(string(data), "hordo profile style") {
		t.Errorf("output-style SKILL.md = %q, %v", data, err)
	}
	if info, err := os.Lstat(filepath.Join(cfgDir, "plugins", "myplugin")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("expected user plugin symlinked, got err=%v", err)
	}
	// Allowlist mcp_config.json deduplicated userOnly out of plugins/hordo/mcp_config.json.
	mcpData, err := os.ReadFile(filepath.Join(cfgDir, "plugins", "hordo", "mcp_config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mcpData), "userOnly") || !strings.Contains(string(mcpData), "profMCP") {
		t.Errorf("deduped plugin mcp_config.json = %s", mcpData)
	}
	// Global state still belongs to p1.
	if got := AgySyncedProfile(paths); got != "p1" {
		t.Errorf("AgySyncedProfile = %q, want p1", got)
	}
}

func TestRenderAgySession_SkipsManagedPerSourcePlugins(t *testing.T) {
	paths, mgr, p1, p2 := setupRenderTestProfiles(t)
	srcDir := paths.SourceDir("cathrynlavery/diagram-design")
	mustWrite(t, filepath.Join(srcDir, "commands", "import-mermaid.md"), "---\ndescription: Redraw Mermaid\n---\nx\n")
	hubCmd := paths.HubItemPath(config.HubCommands, "import-mermaid.md")
	if err := os.MkdirAll(filepath.Dir(hubCmd), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(srcDir, "commands", "import-mermaid.md"), hubCmd); err != nil {
		t.Fatal(err)
	}
	if err := mgr.LinkHubItem("p1", config.HubCommands, "import-mermaid.md"); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultHordoConfig()
	cfg.Sources = map[string]config.SourceConfig{
		"cathrynlavery/diagram-design": {Installed: []string{"commands/import-mermaid.md"}},
	}
	if err := cfg.Save(paths.HordoDir); err != nil {
		t.Fatal(err)
	}

	globalAgy := AgyConfigDir()
	mustWrite(t, filepath.Join(globalAgy, "plugins", "myplugin", "plugin.json"), `{"name":"myplugin"}`)
	p1, _ = mgr.Get("p1")
	if _, err := AgySync(paths, p1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(globalAgy, "plugins", "diagram-design", "plugin.json")); err != nil {
		t.Fatalf("p1 global diagram-design missing: %v", err)
	}

	usedRender, err := RenderAgySession(paths, p2, "")
	if err != nil {
		t.Fatal(err)
	}
	pluginsDir := filepath.Join(usedRender, "config", "plugins")
	if info, err := os.Lstat(filepath.Join(pluginsDir, "myplugin")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("expected user plugin symlinked, got err=%v", err)
	}
	if _, err := os.Lstat(filepath.Join(pluginsDir, "diagram-design")); !os.IsNotExist(err) {
		t.Errorf("p1's ccp-managed source plugin leaked into p2 render: err=%v", err)
	}
}

func TestRenderOpencodeSession_AndLaunch(t *testing.T) {
	paths, _, _, p2 := setupRenderTestProfiles(t)
	globalDir := OpencodeConfigDir()
	mustWrite(t, filepath.Join(globalDir, "opencode.jsonc"), `{
  // user comment
  "instructions": [
    "{env:HOME}/.claude/rules/*.md",
    "~/.config/opencode/output-style.md",
    "~/custom-notes.md",
  ],
  "skills": { "paths": ["~/my-skills"] },
}`)
	mustWrite(t, filepath.Join(globalDir, "tui.jsonc"), `{"theme":"dark"}`)

	flags, env, usedRender, err := OpencodeSessionLaunch(paths, p2, "none", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(flags, "--standalone") ||
		!slices.Contains(env, "OPENCODE_CONFIG_DIR="+usedRender) ||
		!slices.Contains(env, "OPENCODE_DISABLE_CLAUDE_CODE=1") {
		t.Fatalf("opencode launch = flags:%v env:%v", flags, env)
	}

	// opencode subcommands (debug/mcp/acp) omit --standalone; -- --standalone still prepends --standalone; --standalone=false is rejected.
	if f2, _, _, err := OpencodeSessionLaunch(paths, p2, "none", []string{"debug", "config"}, nil); err != nil || len(f2) != 0 {
		t.Errorf("opencode debug config flags = %v, %v", f2, err)
	}
	if f3, _, _, err := OpencodeSessionLaunch(paths, p2, "none", []string{"run", "--", "--standalone"}, nil); err != nil || !slices.Contains(f3, "--standalone") {
		t.Errorf("opencode run -- --standalone flags = %v, %v", f3, err)
	}
	if _, _, _, err := OpencodeSessionLaunch(paths, p2, "none", []string{"--standalone=false"}, nil); err == nil {
		t.Errorf("expected error on --standalone=false")
	}

	if _, err := os.Stat(filepath.Join(usedRender, "output-style.md")); !os.IsNotExist(err) {
		t.Errorf("expected no output-style.md when --style none")
	}
	if data, err := os.ReadFile(filepath.Join(usedRender, "AGENTS.md")); err != nil || !strings.Contains(string(data), "Profile P2") {
		t.Errorf("AGENTS.md = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(usedRender, "rules", "go-only.md")); err != nil {
		t.Errorf("expected rule copied: %v", err)
	}

	cfgPath := filepath.Join(usedRender, "opencode.json")
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("opencode.json mode = %o, want 0600", info.Mode().Perm())
	}
	rawCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(rawCfg, &cfg); err != nil {
		t.Fatalf("opencode.json invalid JSON: %v\n%s", err, rawCfg)
	}
	instrJSON, _ := json.Marshal(cfg["instructions"])
	sInstr := string(instrJSON)
	if strings.Contains(sInstr, ".claude/rules") || !strings.Contains(sInstr, "~/custom-notes.md") ||
		!strings.Contains(sInstr, filepath.Join(usedRender, "rules", "*.md")) || !strings.Contains(sInstr, `"CLAUDE.md"`) {
		t.Errorf("opencode instructions = %s", sInstr)
	}

	// UTF-8 BOM survives, and malformed user config returns error instead of silent wipe.
	os.Remove(filepath.Join(globalDir, "opencode.jsonc"))
	mustWrite(t, filepath.Join(globalDir, "opencode.json"), "\ufeff{\"theme\":\"nord\"}\n")
	_, _, usedRender2, err := OpencodeSessionLaunch(paths, p2, "none", nil, nil)
	if err != nil {
		t.Fatalf("BOM opencode.json failed: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(usedRender2, "opencode.json")); !strings.Contains(string(data), `"nord"`) {
		t.Errorf("BOM opencode.json dropped theme: %s", data)
	}
	// pair subcommand omits --standalone, while --log-level debug still keeps --standalone.
	pairFlags, _, _, err := OpencodeSessionLaunch(paths, p2, "ste-lite", []string{"pair"}, nil)
	if err != nil || slices.Contains(pairFlags, "--standalone") {
		t.Errorf("opencode pair = flags:%v err:%v, want no --standalone", pairFlags, err)
	}
	logLevelFlags, _, _, err := OpencodeSessionLaunch(paths, p2, "ste-lite", []string{"--log-level", "debug"}, nil)
	if err != nil || !slices.Contains(logLevelFlags, "--standalone") {
		t.Errorf("opencode --log-level debug = flags:%v err:%v, want --standalone", logLevelFlags, err)
	}

	mustWrite(t, filepath.Join(globalDir, "opencode.json"), "{broken json")
	if _, _, _, err := OpencodeSessionLaunch(paths, p2, "none", nil, nil); err == nil {
		t.Errorf("expected error for malformed opencode.json")
	}
}

func TestRenderOmpSession_AndLaunch(t *testing.T) {
	paths, mgr, p1, p2 := setupRenderTestProfiles(t)
	ompDir := OmpAgentDir()
	mustWrite(t, filepath.Join(ompDir, "config.yml"), "\ufeffdisabledProviders:\n  - custom\n")
	mustWrite(t, filepath.Join(ompDir, "mcp.json"), `{"servers":{}}`)
	mustWrite(t, filepath.Join(ompDir, "agents", "foreign-agent.md"), "---\ndescription: Foreign\n---\n")
	// CLAUDE.md starting with '---' horizontal rule must stay intact in rules/00-ccp-context.md.
	mustWrite(t, filepath.Join(p2.Path, "CLAUDE.md"), "---\n# Profile P2\nAlways test.\n")

	flags, env, unset, usedRender, err := OmpSessionLaunch(paths, p2, "ste-lite", nil, []string{"PI_CONFIG_FILES=/tmp/extra.yml"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(unset, "CLAUDE_CONFIG_DIR") {
		t.Errorf("expected CLAUDE_CONFIG_DIR in unset: %v", unset)
	}
	wantAppendFlag := "--append-system-prompt=" + filepath.Join(usedRender, "APPEND_SYSTEM.md")
	if !slices.Contains(flags, wantAppendFlag) {
		t.Errorf("flags = %v, want %q", flags, wantAppendFlag)
	}
	wantConfigFiles := "PI_CONFIG_FILES=/tmp/extra.yml" + string(os.PathListSeparator) + filepath.Join(usedRender, "overlay.yml")
	if !slices.Contains(env, wantConfigFiles) {
		t.Errorf("env = %v, want %q", env, wantConfigFiles)
	}

	ctxData, err := os.ReadFile(filepath.Join(usedRender, "rules/00-ccp-context.md"))
	if err != nil || !strings.Contains(string(ctxData), "alwaysApply: true") || !strings.Contains(string(ctxData), "# Profile P2") {
		t.Errorf("00-ccp-context.md = %q, %v", ctxData, err)
	}
	ruleData, err := os.ReadFile(filepath.Join(usedRender, "rules/go-only.md"))
	if err != nil || !strings.Contains(string(ruleData), "alwaysApply: true") {
		t.Errorf("rules/go-only.md = %q, %v", ruleData, err)
	}
	if styleData, err := os.ReadFile(filepath.Join(usedRender, "APPEND_SYSTEM.md")); err != nil || !strings.Contains(string(styleData), "Short sentences.") {
		t.Errorf("APPEND_SYSTEM.md = %q, %v", styleData, err)
	}

	overlayPath := filepath.Join(usedRender, "overlay.yml")
	overlayInfo, err := os.Stat(overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	if overlayInfo.Mode().Perm() != 0600 {
		t.Errorf("overlay.yml mode = %o, want 0600", overlayInfo.Mode().Perm())
	}
	overlayRaw, _ := os.ReadFile(overlayPath)
	var overlay map[string]any
	if err := yaml.Unmarshal(overlayRaw, &overlay); err != nil {
		t.Fatal(err)
	}
	dp := yamlStringSlice(overlay["disabledProviders"])
	if !slices.Contains(dp, "native") || !slices.Contains(dp, "custom") {
		t.Errorf("disabledProviders = %v", dp)
	}
	taskMap, _ := overlay["task"].(map[string]any)
	da := yamlStringSlice(taskMap["disabledAgents"])
	if !slices.Contains(da, "foreign-agent") || slices.Contains(da, "reviewer") {
		t.Errorf("disabledAgents = %v", da)
	}

	// Fast path on p1 works cleanly even when p1 links rules (RULES.md header uses "in profile '<name>'").
	if err := mgr.LinkHubItem("p1", config.HubRules, "go-only.md"); err != nil {
		t.Fatal(err)
	}
	p1, err = mgr.Get("p1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OmpSync(paths, p1); err != nil {
		t.Fatal(err)
	}
	rulesData, err := os.ReadFile(filepath.Join(ompDir, "RULES.md"))
	if err != nil || !strings.Contains(string(rulesData), "in profile 'p1'") {
		t.Fatalf("expected global RULES.md for p1, got %q, %v", rulesData, err)
	}
	_, _, fastUnset, fastRender, err := OmpSessionLaunch(paths, p1, "", nil, nil)
	if err != nil || fastRender != "" || !slices.Contains(fastUnset, "CLAUDE_CONFIG_DIR") {
		t.Errorf("omp fast path with rules = unset:%v render:%q err:%v", fastUnset, fastRender, err)
	}

	// Syncing p2 into ~/.omp/agent and running p1 without CLAUDE.md/rules must NOT leak p2's AGENTS.md or skills on fast path.
	if _, err := OmpSync(paths, p2); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(p1.Path, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if err := mgr.UnlinkHubItem("p1", config.HubRules, "go-only.md"); err != nil {
		t.Fatal(err)
	}
	p1NoCtx, err := mgr.Get("p1")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, renderNoCtx, err := OmpSessionLaunch(paths, p1NoCtx, "", nil, nil); err != nil || renderNoCtx == "" {
		t.Errorf("expected isolated render when p1 lacks CLAUDE.md/rules while omp global holds p2, got render=%q err=%v", renderNoCtx, err)
	}

	// Value flags before positional tokens must not suppress isolation flags/subcommand routing.
	valFlags, _, _, _, err := OmpSessionLaunch(paths, p2, "ste-lite", []string{"--model", "update"}, nil)
	if err != nil || !slices.ContainsFunc(valFlags, func(s string) bool { return strings.HasPrefix(s, "--append-system-prompt=") }) {
		t.Errorf("omp --model update suppressed --append-system-prompt: flags=%v err=%v", valFlags, err)
	}
}

func TestRenderPiSession_AndLaunch(t *testing.T) {
	paths, _, _, p2 := setupRenderTestProfiles(t)
	piDir := PiAgentDir()
	mustWrite(t, filepath.Join(piDir, "auth.json"), `{"token":"ok"}`)

	flags, env, usedRender, err := PiSessionLaunch(paths, p2, "ste-lite", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantFlags := []string{"--agent-dir", usedRender, "--session-dir", filepath.Join(piDir, "sessions")}
	if !slices.Equal(flags, wantFlags) || !slices.Contains(env, "HORDO_RENDER="+usedRender) {
		t.Fatalf("pi launch = flags:%v env:%v, want %v", flags, env, wantFlags)
	}
	// Subcommand mode uses PI_CODING_AGENT_DIR env instead of prepending flags before subcommand.
	subFlags, subEnv, _, err := PiSessionLaunch(paths, p2, "ste-lite", []string{"list"}, nil)
	if err != nil || len(subFlags) != 0 || !slices.Contains(subEnv, "PI_CODING_AGENT_DIR="+usedRender) {
		t.Errorf("pi subcommand = flags:%v env:%v err:%v", subFlags, subEnv, err)
	}

	// --model list passes --agent-dir instead of treating "list" as the pi list subcommand.
	modelListFlags, _, _, err := PiSessionLaunch(paths, p2, "ste-lite", []string{"--model", "list"}, nil)
	if err != nil || !slices.Contains(modelListFlags, "--agent-dir") {
		t.Errorf("pi --model list = flags:%v err:%v, want --agent-dir", modelListFlags, err)
	}

	if data, err := os.ReadFile(filepath.Join(usedRender, "AGENTS.md")); err != nil || !strings.Contains(string(data), "Profile P2") || !strings.Contains(string(data), "Check Go.") {
		t.Errorf("pi AGENTS.md = %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(usedRender, "APPEND_SYSTEM.md")); err != nil || !strings.Contains(string(data), "Short sentences.") {
		t.Errorf("pi APPEND_SYSTEM.md = %q, %v", data, err)
	}
	if target, err := os.Readlink(filepath.Join(usedRender, "auth.json")); err != nil || target != filepath.Join(piDir, "auth.json") {
		t.Errorf("pi auth.json link = %q, %v", target, err)
	}
	if PiOptedIn(paths) {
		t.Errorf("session render must not set global PiOptedIn")
	}
}

func TestRenderConcurrentAndStaleGlobalIsolation(t *testing.T) {
	paths, _, p1, p2 := setupRenderTestProfiles(t)
	mustWrite(t, filepath.Join(OpencodeConfigDir(), "tui.jsonc"), `{"theme":"dark"}`)

	// Concurrent renders to the same render folder must serialize without EEXIST.
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := RenderOpencodeSession(paths, p2, "ste-lite"); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent RenderOpencodeSession failed: %v", err)
	}

	// Syncing p2 globally must prevent p1 from taking the plain fast path.
	if _, err := OpencodeSync(paths, p2); err != nil {
		t.Fatal(err)
	}
	if _, _, usedRender, err := OpencodeSessionLaunch(paths, p1, "", nil, nil); err != nil || usedRender == "" {
		t.Errorf("expected isolated render when opencode global holds p2, got render=%q err=%v", usedRender, err)
	}
	if _, err := PiSync(paths, p2); err != nil {
		t.Fatal(err)
	}
	if _, _, usedRender, err := PiSessionLaunch(paths, p1, "", nil, nil); err != nil || usedRender == "" {
		t.Errorf("expected isolated render when pi global holds p2, got render=%q err=%v", usedRender, err)
	}
	// Stale GEMINI.md for synced profile triggers agy isolation.
	if _, err := AgySync(paths, p2); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(AgyConfigDir(), "GEMINI.md"), "stale content")
	if _, _, usedRender, err := AgySessionLaunch(paths, p2, "", "", "", nil); err != nil || usedRender == "" {
		t.Errorf("expected isolated render when agy GEMINI.md is stale, got render=%q err=%v", usedRender, err)
	}
}

func TestRenderInvariants_Property(t *testing.T) {
	cfg := &quick.Config{MaxCount: 200}

	// 1. RenderKey: arbitrary styleOverride yields a single safe path segment and is deterministic.
	if err := quick.Check(func(rawStyle string) bool {
		k1, err1 := RenderKey("dev", rawStyle)
		k2, err2 := RenderKey("dev", rawStyle)
		if err1 != nil || err2 != nil || k1 != k2 {
			return false
		}
		return isSafeSingleSegment(k1) && strings.HasPrefix(k1, "dev")
	}, cfg); err != nil {
		t.Fatalf("RenderKey property failed: %v", err)
	}

	// 2. stripJSONC: strings containing comment-like sequences and trailing commas survive stripping.
	if err := quick.Check(func(a, b string) bool {
		valA := a + ` // /* not a comment */ ",}" ",]"`
		valB := `/* ` + b + ` */`
		orig := map[string]any{
			"url":  valA,
			"list": []any{valB, "tail"},
		}
		encodedA, _ := json.Marshal(valA)
		encodedB, _ := json.Marshal(valB)
		jsonc := "{\n  // header comment\n" +
			`  "url": ` + string(encodedA) + ",\n" +
			"  /* block\n     comment */\n" +
			`  "list": [` + string(encodedB) + `, "tail", ],` + "\n}\n"

		var got map[string]any
		if err := json.Unmarshal(stripJSONC([]byte(jsonc)), &got); err != nil {
			return false
		}
		return reflect.DeepEqual(got, orig)
	}, cfg); err != nil {
		t.Fatalf("stripJSONC property failed: %v", err)
	}

	// 3. ensureOmpAlwaysApply: arbitrary non-fence bodies preserve content and set alwaysApply: true.
	if err := quick.Check(func(rawBody string, withFM bool) bool {
		body := strings.ReplaceAll(rawBody, "\x00", "")
		body = strings.ReplaceAll(body, "\r", "")
		body = strings.ReplaceAll(body, "---", "___")
		input := body
		if withFM {
			input = "---\ndescription: prop\n---\n" + body
		}
		out, err := ensureOmpAlwaysApply([]byte(input))
		if err != nil {
			return false
		}
		fm, parsedBody, err := splitFrontmatterLenient(out)
		if err != nil {
			return false
		}
		always, _ := fm["alwaysApply"].(bool)
		return always && strings.TrimSpace(parsedBody) == strings.TrimSpace(body)
	}, cfg); err != nil {
		t.Fatalf("ensureOmpAlwaysApply property failed: %v", err)
	}
}
