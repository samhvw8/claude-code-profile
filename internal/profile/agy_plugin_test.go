package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/samhvw8/harness-ordo/internal/config"
)

// agyHookProfile links hub hooks into profile p: a PreToolUse hook, a prompt
// hook, a Stop hook the user already runs from their own hooks.json, and a
// SubagentStop hook agy has no event for.
func agyHookProfile(t *testing.T) (*config.Paths, *Manager, string) {
	t.Helper()
	paths, mgr, dir := setupAgyTest(t)
	orig := agyAdapterBinary
	agyAdapterBinary = func() string { return "/opt/my tools/hordo" }
	t.Cleanup(func() { agyAdapterBinary = orig })
	for name, hook := range map[string]string{
		"remind":  `{"hooks":{"PreToolUse":[{"matcher":"Grep|Bash","hooks":[{"type":"command","command":"bash ${CLAUDE_PLUGIN_ROOT}/scripts/remind.sh","timeout":5}]}]}}`,
		"cost":    `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"bash ${CLAUDE_PLUGIN_ROOT}/scripts/cost.sh","timeout":20}]}]}}`,
		"mine":    `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"bash ${CLAUDE_PLUGIN_ROOT}/scripts/by-hand.sh"}]}]}}`,
		"substop": `{"hooks":{"SubagentStop":[{"hooks":[{"type":"command","command":"bash ${CLAUDE_PLUGIN_ROOT}/scripts/sub.sh"}]}]}}`,
	} {
		mustWrite(t, filepath.Join(paths.HubItemPath(config.HubHooks, name), "hooks.json"), hook)
		if err := mgr.LinkHubItem("p", config.HubHooks, name); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(dir, "hooks.json"), `{"herdr":{"Stop":[{"command":"bash ~/.gemini/config/hooks/by-hand.sh"}]}}`)
	return paths, mgr, dir
}

func TestAgySync_PortsHooksThroughThePlugin(t *testing.T) {
	paths, mgr, dir := agyHookProfile(t)
	p, _ := mgr.Get("p")
	r, err := AgySync(paths, p)
	if err != nil {
		t.Fatal(err)
	}
	plugin := filepath.Join(dir, "plugins", "hordo")

	// The profile's hooks travel unchanged, in Claude Code's format.
	var ported config.HooksJSON
	data, err := os.ReadFile(filepath.Join(plugin, "claude-hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &ported); err != nil {
		t.Fatal(err)
	}
	pre := ported.Hooks[config.HookPreToolUse]
	if len(pre) != 1 || pre[0].Matcher != "Grep|Bash" || !strings.HasSuffix(pre[0].Hooks[0].Command, "/hooks/remind/scripts/remind.sh") || pre[0].Hooks[0].Timeout != 5 {
		t.Errorf("PreToolUse = %+v", pre)
	}
	if len(ported.Hooks[config.HookUserPromptSubmit]) != 1 {
		t.Errorf("UserPromptSubmit = %+v", ported.Hooks)
	}
	if len(ported.Hooks[config.HookStop]) != 0 || len(ported.Hooks[config.HookSubagentStop]) != 0 {
		t.Errorf("a hand-ported hook and an event agy lacks must stay out: %+v", ported.Hooks)
	}
	if !slices.ContainsFunc(r.Hooks, func(s string) bool { return strings.Contains(s, "by-hand.sh") && strings.Contains(s, "already runs") }) ||
		!slices.ContainsFunc(r.Hooks, func(s string) bool { return strings.Contains(s, "SubagentStop") }) {
		t.Errorf("not-ported notes = %v", r.Hooks)
	}

	// agy's hooks.json only starts the adapter, on the events the hooks need.
	var agy map[string]map[string][]map[string]any
	data, _ = os.ReadFile(filepath.Join(plugin, "hooks.json"))
	if err := json.Unmarshal(data, &agy); err != nil {
		t.Fatalf("hooks.json: %v\n%s", err, data)
	}
	def := agy["hordo"]
	if len(def) != 2 {
		t.Errorf("events = %v, want PreInvocation and PreToolUse", def)
	}
	tool := def["PreToolUse"][0]
	if tool["matcher"] != "grep_search|manage_task|run_command" {
		t.Errorf("agy matcher = %v", tool["matcher"])
	}
	handler := tool["hooks"].([]any)[0].(map[string]any)
	wantCmd := "'/opt/my tools/hordo' hook-adapt agy PreToolUse " + filepath.Join(plugin, "claude-hooks.json")
	if handler["command"] != wantCmd || handler["timeout"] != float64(10) {
		t.Errorf("handler = %v, want command %q", handler, wantCmd)
	}
	if inv := def["PreInvocation"][0]; inv["timeout"] != float64(25) || !strings.Contains(inv["command"].(string), "hook-adapt agy PreInvocation") {
		t.Errorf("PreInvocation = %v", inv)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "hooks.json")); !strings.Contains(string(data), "herdr") {
		t.Error("the user's own hooks.json was changed")
	}

	// Idempotent, and unlinking everything removes the plugin with its folders.
	if r, _ = AgySync(paths, p); len(r.Written)+len(r.Removed) != 0 {
		t.Errorf("second sync not idempotent: %+v", r)
	}
	for _, name := range []string{"remind", "cost", "mine", "substop"} {
		if err := mgr.UnlinkHubItem("p", config.HubHooks, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := mgr.UnlinkHubItem("p", config.HubCommands, "ship.md"); err != nil {
		t.Fatal(err)
	}
	p, _ = mgr.Get("p")
	if _, err := AgySync(paths, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(plugin); !os.IsNotExist(err) {
		entries, _ := os.ReadDir(plugin)
		t.Errorf("empty plugin left behind: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins")); err != nil {
		t.Error("plugins/ itself is not ccp's to remove")
	}
}

func TestAgySync_ToolHooksAloneStillRegisterPreInvocation(t *testing.T) {
	paths, mgr, dir := agyHookProfile(t)
	for _, name := range []string{"cost", "mine", "substop"} {
		if err := mgr.UnlinkHubItem("p", config.HubHooks, name); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := mgr.Get("p")
	if _, err := AgySync(paths, p); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "plugins", "hordo", "hooks.json"))
	if !strings.Contains(string(data), "hook-adapt agy PreInvocation") {
		t.Errorf("a tool hook's context needs PreInvocation to reach the model:\n%s", data)
	}
}

func TestAgySync_RefusesSymlinkedPluginsDir(t *testing.T) {
	paths, mgr, dir := agyHookProfile(t)
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(dir, "plugins")); err != nil {
		t.Fatal(err)
	}
	p, _ := mgr.Get("p")
	r, err := AgySync(paths, p)
	if err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("wrote through the plugins link: %v", entries)
	}
	if !slices.ContainsFunc(r.Notes, func(n string) bool { return strings.Contains(n, "plugins") }) {
		t.Errorf("refusal not reported: %v", r.Notes)
	}
}

func TestConvertAgyCommand(t *testing.T) {
	in := "---\ndescription: Manage profiles\nargument-hint: \"[list|save] [name]\"\nallowed-tools:\n  - Read\n---\n\nFollow [the reference](../skills/diagram/references/profiles.md) and [docs](https://example.com/a). Use $ARGUMENTS.\n"
	out, err := convertAgyCommand("profile", "diagram-design", []byte(in), "/p/commands")
	if err != nil {
		t.Fatal(err)
	}
	fm, body, err := splitFrontmatter(out)
	if err != nil {
		t.Fatalf("not valid frontmatter: %v\n%s", err, out)
	}
	if fm["name"] != "profile" || fm["description"] != "Manage profiles" || len(fm) != 2 {
		t.Errorf("frontmatter = %v", fm)
	}
	for _, want := range []string{"](/p/skills/diagram/references/profiles.md)", "](https://example.com/a)", "Arguments: `[list|save] [name]`", "the text the user wrote after `/diagram-design:profile`"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}

	out, err = convertAgyCommand("bare", "", []byte("Just do it.\n"), "/p/commands")
	if err != nil {
		t.Fatal(err)
	}
	fm, body, _ = splitFrontmatter(out)
	if fm["description"] != "Run the bare command." || !strings.Contains(body, "Just do it.") || strings.Contains(body, "Arguments:") {
		t.Errorf("no frontmatter: %v %q", fm, body)
	}

	out, err = convertAgyCommand("bare", "", []byte("Use $ARGUMENTS.\n"), "/p/commands")
	if err != nil {
		t.Fatal(err)
	}
	_, body, _ = splitFrontmatter(out)
	if !strings.Contains(body, "the text the user wrote after `/bare`") {
		t.Errorf("empty pluginName slash = %q", body)
	}
}

func TestAgySync_CommandClashingWithASkillIsNotPorted(t *testing.T) {
	paths, mgr, dir := setupAgyTest(t)
	mustWrite(t, paths.HubItemPath(config.HubCommands, "good.md"), "---\ndescription: clash\n---\nx\n")
	if err := mgr.LinkHubItem("p", config.HubCommands, "good.md"); err != nil {
		t.Fatal(err)
	}
	p, _ := mgr.Get("p")
	r, err := AgySync(paths, p)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(r.Commands, func(s string) bool { return strings.HasPrefix(s, "good:") }) {
		t.Errorf("clash not reported: %v", r.Commands)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "hordo", "skills", "good")); !os.IsNotExist(err) {
		t.Error("a command with a skill's name was ported")
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "hordo", "skills", "ship", "SKILL.md")); err != nil {
		t.Error("the other command should still be ported")
	}
}

func TestHookScriptName(t *testing.T) {
	for in, want := range map[string]string{
		"bash $HOME/.ccp/hooks/x/scripts/verify-stop.sh":             "verify-stop.sh",
		"bash /a/b/herdr.sh session":                                 "herdr.sh",
		`"$HOME/.ccp/hub/skills/impeccable/scripts/impeccable" hook`: "",
		"echo hi": "",
	} {
		if got := hookScriptName(in); got != want {
			t.Errorf("hookScriptName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAgySync_PortsMCPServersTheUserDoesNotHave(t *testing.T) {
	paths, mgr, dir := setupAgyTest(t)
	mustWrite(t, filepath.Join(paths.ProfileDir("p"), "mcp.json"), `{"mcpServers":{
		"remote": {"type":"http","url":"https://x.example/mcp","headers":{"Authorization":"Bearer T"}},
		"local": {"type":"stdio","command":"/bin/srv","args":["--mcp"],"env":{"K":"V"}},
		"mine": {"command":"/bin/mine"},
		"theirs": {"command":"/bin/theirs"},
		"templated": {"command":"/bin/t","env":{"K":"${HOME}/x"}},
		"empty": {"type":"http"},
		"bad.name": {"command":"/bin/bad"},
		"server-name-that-is-way-too-long-for-antigravity-prefix-limit-64ch": {"command":"/bin/long"},
		"forty_chars_server_name_warning_prefix_xyz": {"command":"/bin/warn"}
	}}`)
	mustWrite(t, filepath.Join(dir, "mcp_config.json"), `{"mcpServers":{"mine":{"command":"/bin/mine"}}}`)
	mustWrite(t, filepath.Join(dir, "plugins", "local-secrets", "mcp_config.json"), `{"mcpServers":{"theirs":{"command":"/bin/theirs"}}}`)
	p, _ := mgr.Get("p")
	r, err := AgySync(paths, p)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "plugins", "hordo", "mcp_config.json")
	var doc struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Servers) != 3 {
		t.Fatalf("servers = %v, want remote, local, and forty_chars_server_name_warning_prefix_xyz", doc.Servers)
	}
	remote := doc.Servers["remote"]
	if remote["serverUrl"] != "https://x.example/mcp" || remote["headers"].(map[string]any)["Authorization"] != "Bearer T" || remote["url"] != nil || remote["type"] != nil {
		t.Errorf("remote = %v", remote)
	}
	local := doc.Servers["local"]
	if local["command"] != "/bin/srv" || local["env"].(map[string]any)["K"] != "V" || local["type"] != nil {
		t.Errorf("local = %v", local)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600: the file can hold tokens", info.Mode().Perm())
	}
	for _, want := range []string{"mine: your own mcp_config.json", "theirs: the local-secrets plugin", "templated:", "empty:", "bad.name:", "server-name-that-is-way-too-long-for-antigravity-prefix-limit-64ch:"} {
		if !slices.ContainsFunc(r.MCP, func(s string) bool { return strings.HasPrefix(s, want) }) {
			t.Errorf("no note %q in %v", want, r.MCP)
		}
	}
	if !slices.ContainsFunc(r.Notes, func(s string) bool { return strings.Contains(s, "forty_chars_server_name_warning_prefix_xyz") }) {
		t.Errorf("expected prefix length warning in Notes, got %v", r.Notes)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "mcp_config.json")); !strings.Contains(string(data), "/bin/mine") {
		t.Error("the user's own mcp_config.json was changed")
	}

	// A second sync does not see its own file as "another plugin".
	if r, _ = AgySync(paths, p); len(r.Written)+len(r.Removed) != 0 {
		t.Errorf("second sync not idempotent: %+v", r)
	}
	// A file written before with a wider mode is narrowed.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := AgySync(paths, p); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode after re-sync = %v", info.Mode().Perm())
	}
}

func linkSourceCommandToProfile(t *testing.T, paths *config.Paths, mgr *Manager, srcDir, relCmdPath, cmdFile string) {
	t.Helper()
	hubCmd := paths.HubItemPath(config.HubCommands, cmdFile)
	if err := os.MkdirAll(filepath.Dir(hubCmd), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(srcDir, relCmdPath), hubCmd); err != nil {
		t.Fatal(err)
	}
	if err := mgr.LinkHubItem("p", config.HubCommands, cmdFile); err != nil {
		t.Fatal(err)
	}
}

func TestAgySync_PerSourceCommandPlugins(t *testing.T) {
	paths, mgr, dir := setupAgyTest(t)
	srcDir := paths.SourceDir("cathrynlavery/diagram-design")
	mustWrite(t, filepath.Join(srcDir, "commands", "import-mermaid.md"), "---\ndescription: Redraw Mermaid\n---\nUse $ARGUMENTS\n")
	mustWrite(t, filepath.Join(srcDir, "commands", "export-diagram.md"), "---\ndescription: Export diagram\n---\nExport\n")
	linkSourceCommandToProfile(t, paths, mgr, srcDir, "commands/import-mermaid.md", "import-mermaid.md")
	linkSourceCommandToProfile(t, paths, mgr, srcDir, "commands/export-diagram.md", "export-diagram.md")

	cfg := config.DefaultHordoConfig()
	cfg.Sources = map[string]config.SourceConfig{
		"cathrynlavery/diagram-design": {
			Path:      "sources/cathrynlavery--diagram-design",
			Installed: []string{"commands/import-mermaid.md", "commands/export-diagram.md"},
		},
	}
	if err := cfg.Save(paths.HordoDir); err != nil {
		t.Fatal(err)
	}

	p, _ := mgr.Get("p")
	r, err := AgySync(paths, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		filepath.Join(dir, "plugins", "diagram-design", "plugin.json"),
		filepath.Join(dir, "plugins", "diagram-design", "skills", "import-mermaid", "SKILL.md"),
		filepath.Join(dir, "plugins", "diagram-design", "skills", "export-diagram", "SKILL.md"),
		filepath.Join(dir, "plugins", "hordo", "plugin.json"),
		filepath.Join(dir, "plugins", "hordo", "skills", "ship", "SKILL.md"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Errorf("missing %s: %v", want, err)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "plugins", "diagram-design", "skills", "import-mermaid", "SKILL.md")); !strings.Contains(string(data), "/diagram-design:import-mermaid") {
		t.Errorf("expected plugin slash hint in body: %s", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "hordo", "skills", "import-mermaid")); !os.IsNotExist(err) {
		t.Error("source command should not be in plugins/hordo")
	}

	if r, err = AgySync(paths, p); err != nil || len(r.Written)+len(r.Removed) != 0 {
		t.Errorf("second sync not idempotent: %+v err=%v", r, err)
	}

	for _, cmd := range []string{"import-mermaid.md", "export-diagram.md"} {
		if err := mgr.UnlinkHubItem("p", config.HubCommands, cmd); err != nil {
			t.Fatal(err)
		}
	}
	p, _ = mgr.Get("p")
	if _, err := AgySync(paths, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "plugins", "diagram-design")); !os.IsNotExist(err) {
		t.Error("empty source plugin folder left behind")
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "hordo", "skills", "ship", "SKILL.md")); err != nil {
		t.Error("local command in plugins/hordo should remain")
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins")); err != nil {
		t.Error("plugins/ itself must not be removed")
	}
}

func TestAgySync_CommandPluginNameFromManifest(t *testing.T) {
	paths, mgr, dir := setupAgyTest(t)
	srcDir := paths.SourceDir("cursor/plugins")
	mustWrite(t, filepath.Join(srcDir, "harness", "pstack", ".claude-plugin", "plugin.json"), `{"name":"pstack"}`)
	mustWrite(t, filepath.Join(srcDir, "harness", "pstack", "commands", "check.md"), "---\ndescription: Check\n---\nx\n")
	linkSourceCommandToProfile(t, paths, mgr, srcDir, "harness/pstack/commands/check.md", "check.md")

	p, _ := mgr.Get("p")
	if _, err := AgySync(paths, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "pstack", "skills", "check", "SKILL.md")); err != nil {
		t.Errorf("manifest plugin name not used: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "plugins", "pstack", "plugin.json")); err != nil || !strings.Contains(string(data), `"name": "pstack"`) {
		t.Errorf("pstack plugin.json = %q err=%v", data, err)
	}
}

func TestAgySync_ForeignPluginNotOverwritten(t *testing.T) {
	paths, mgr, dir := setupAgyTest(t)
	srcDir := paths.SourceDir("cathrynlavery/diagram-design")
	mustWrite(t, filepath.Join(srcDir, "commands", "import-mermaid.md"), "---\ndescription: Redraw Mermaid\n---\nx\n")
	linkSourceCommandToProfile(t, paths, mgr, srcDir, "commands/import-mermaid.md", "import-mermaid.md")
	cfg := config.DefaultHordoConfig()
	cfg.Sources = map[string]config.SourceConfig{
		"cathrynlavery/diagram-design": {Installed: []string{"commands/import-mermaid.md"}},
	}
	if err := cfg.Save(paths.HordoDir); err != nil {
		t.Fatal(err)
	}

	foreignManifest := filepath.Join(dir, "plugins", "diagram-design", "plugin.json")
	mustWrite(t, foreignManifest, `{"name":"diagram-design","custom":true}`)

	p, _ := mgr.Get("p")
	r, err := AgySync(paths, p)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(foreignManifest); !strings.Contains(string(data), `"custom":true`) {
		t.Errorf("foreign plugin modified: %s", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "hordo", "skills", "import-mermaid", "SKILL.md")); err != nil {
		t.Errorf("fallback command not placed in plugins/hordo: %v", err)
	}
	if !slices.ContainsFunc(r.Notes, func(s string) bool {
		return strings.Contains(s, "plugins/diagram-design") && strings.Contains(s, "plugins/hordo")
	}) {
		t.Errorf("foreign plugin note missing: %v", r.Notes)
	}
}

func TestAgySync_MigratesSourceCommandsOutOfCcpPlugin(t *testing.T) {
	paths, mgr, dir := setupAgyTest(t)
	if err := mgr.UnlinkHubItem("p", config.HubCommands, "ship.md"); err != nil {
		t.Fatal(err)
	}
	srcDir := paths.SourceDir("cathrynlavery/diagram-design")
	mustWrite(t, filepath.Join(srcDir, "commands", "import-mermaid.md"), "---\ndescription: Redraw Mermaid\n---\nx\n")
	linkSourceCommandToProfile(t, paths, mgr, srcDir, "commands/import-mermaid.md", "import-mermaid.md")
	cfg := config.DefaultHordoConfig()
	cfg.Sources = map[string]config.SourceConfig{
		"cathrynlavery/diagram-design": {Installed: []string{"commands/import-mermaid.md"}},
	}
	if err := cfg.Save(paths.HordoDir); err != nil {
		t.Fatal(err)
	}

	oldSkill := filepath.Join(dir, "plugins", "hordo", "skills", "import-mermaid", "SKILL.md")
	oldContent := []byte("old-skill")
	mustWrite(t, oldSkill, string(oldContent))
	oldManifest := filepath.Join(dir, "plugins", "hordo", "plugin.json")
	oldManifestBytes := []byte(`{"name":"hordo"}`)
	mustWrite(t, oldManifest, string(oldManifestBytes))
	if err := saveCopyState(agyStatePath(paths), &copyState{
		Profile: "p",
		Files: map[string]string{
			"plugins/hordo/skills/import-mermaid/SKILL.md": hashOf(oldContent),
			"plugins/hordo/plugin.json":                    hashOf(oldManifestBytes),
		},
	}); err != nil {
		t.Fatal(err)
	}

	p, _ := mgr.Get("p")
	if _, err := AgySync(paths, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "diagram-design", "skills", "import-mermaid", "SKILL.md")); err != nil {
		t.Errorf("migrated command missing: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "plugins", "hordo")); !os.IsNotExist(err) {
		t.Errorf("empty plugins/hordo should be pruned after migration")
	}
}

func TestAgySync_SourceOutputStyleCommandSuppressesGenerated(t *testing.T) {
	paths, mgr, dir := setupAgyTest(t)
	mustWrite(t, paths.HubItemPath(config.HubOutputStyles, "concise.md"), "# Concise\n\nBe brief.\n")
	if err := mgr.LinkHubItem("p", config.HubOutputStyles, "concise.md"); err != nil {
		t.Fatal(err)
	}
	srcDir := paths.SourceDir("acme/style-pack")
	mustWrite(t, filepath.Join(srcDir, "commands", "output-style.md"), "---\ndescription: Custom style cmd\n---\nx\n")
	linkSourceCommandToProfile(t, paths, mgr, srcDir, "commands/output-style.md", "output-style.md")
	cfg := config.DefaultHordoConfig()
	cfg.Sources = map[string]config.SourceConfig{
		"acme/style-pack": {Installed: []string{"commands/output-style.md"}},
	}
	if err := cfg.Save(paths.HordoDir); err != nil {
		t.Fatal(err)
	}

	p, _ := mgr.Get("p")
	if _, err := AgySync(paths, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "style-pack", "skills", "output-style", "SKILL.md")); err != nil {
		t.Errorf("source output-style command missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "hordo", "skills", "output-style")); !os.IsNotExist(err) {
		t.Errorf("generated output-style should be suppressed when source command exists")
	}
}

func TestAgySync_CustomAgentsDisabledEmitsPreToolUseHook(t *testing.T) {
	for _, withClaudeHook := range []bool{false, true} {
		name := "no-claude-hooks"
		if withClaudeHook {
			name = "with-claude-hooks"
		}
		t.Run(name, func(t *testing.T) {
			paths, mgr, dir := setupAgyTest(t)
			orig := agyAdapterBinary
			agyAdapterBinary = func() string { return "/opt/hordo" }
			t.Cleanup(func() { agyAdapterBinary = orig })

			if withClaudeHook {
				mustWrite(t, filepath.Join(paths.HubItemPath(config.HubHooks, "remind"), "hooks.json"),
					`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"bash ${CLAUDE_PLUGIN_ROOT}/scripts/remind.sh","timeout":5}]}]}}`)
				if err := mgr.LinkHubItem("p", config.HubHooks, "remind"); err != nil {
					t.Fatal(err)
				}
			}
			mustWrite(t, paths.HubItemPath(config.HubAgents, "reviewer.md"), "---\ndescription: Reviews code\n---\nYou review code.\n")
			if err := mgr.LinkHubItem("p", config.HubAgents, "reviewer.md"); err != nil {
				t.Fatal(err)
			}

			p, _ := mgr.Get("p")
			disabled := false
			p.Manifest.Agy = &AgyConfig{CustomAgents: &disabled}
			if err := p.Manifest.SaveTOML(p.Path); err != nil {
				t.Fatal(err)
			}
			p, _ = mgr.Get("p")

			if _, err := AgySync(paths, p); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, "plugins", "hordo", "plugin.json")); err != nil {
				t.Fatalf("plugins/hordo/plugin.json missing: %v", err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "plugins", "hordo", "hooks.json"))
			if err != nil {
				t.Fatalf("plugins/hordo/hooks.json missing: %v", err)
			}
			var doc map[string]map[string][]map[string]any
			if err := json.Unmarshal(data, &doc); err != nil {
				t.Fatalf("parse hooks.json: %v\n%s", err, data)
			}
			if withClaudeHook && len(doc["hordo"]) == 0 {
				t.Errorf("expected ported hordo hooks alongside hordo-no-custom-agents: %v", doc)
			}
			gate := doc["hordo-no-custom-agents"]["PreToolUse"]
			if len(gate) != 1 || gate[0]["matcher"] != "^(define_subagent|invoke_subagent)$" {
				t.Fatalf("unexpected hordo-no-custom-agents gate: %+v", gate)
			}
			handler := gate[0]["hooks"].([]any)[0].(map[string]any)
			if handler["command"] != "/opt/hordo hook-adapt agy block-custom-agents" {
				t.Errorf("command = %v, want /opt/hordo hook-adapt agy block-custom-agents", handler["command"])
			}

			// Isolated render also omits agents/*.md and includes the hook.
			renderRoot := filepath.Join(t.TempDir(), "render")
			if _, err := RenderAgySessionAt(paths, p, "", renderRoot); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(renderRoot, "config", "agents", "reviewer.md")); !os.IsNotExist(err) {
				t.Errorf("isolated render should not contain custom agent")
			}
			rdata, err := os.ReadFile(filepath.Join(renderRoot, "config", "plugins", "hordo", "hooks.json"))
			if err != nil || !strings.Contains(string(rdata), "hordo-no-custom-agents") {
				t.Errorf("isolated render missing hordo-no-custom-agents hook: err=%v\n%s", err, rdata)
			}
		})
	}
}
