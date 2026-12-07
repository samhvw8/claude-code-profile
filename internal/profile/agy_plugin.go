package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hookadapt"
)

// agy loads every folder under plugins/ as a plugin, with no install step
// (checked on agy 1.5.19). ccp owns this one. It carries what agy's own
// folders have no place for without touching the user's hooks.json: the
// profile's hooks and its commands.
const (
	agyPluginDir = "plugins/ccp"
	// agyPluginHooksFile holds the profile's hooks in Claude Code's own format.
	// agy's hooks.json only starts 'ccp hook-adapt', which reads this file.
	agyPluginHooksFile = "claude-hooks.json"
)

// agyPortableHooks are the Claude Code hook events agy has a counterpart for.
var agyPortableHooks = map[config.HookType]bool{
	config.HookSessionStart: true, config.HookUserPromptSubmit: true,
	config.HookPreToolUse: true, config.HookPostToolUse: true, config.HookStop: true,
}

// agyAdapterBinary is the ccp that agy's hooks start. A ccp on PATH that is
// this binary is named by its PATH location, which outlives an upgrade (a
// version manager's "latest" link); otherwise this binary's own path is used.
var agyAdapterBinary = func() string {
	exe, err := os.Executable()
	if err != nil {
		return "ccp"
	}
	if onPath, err := exec.LookPath("ccp"); err == nil {
		a, errA := filepath.EvalSymlinks(onPath)
		b, errB := filepath.EvalSymlinks(exe)
		if errA == nil && errB == nil && a == b {
			return onPath
		}
	}
	return exe
}

// agyPluginFiles builds ccp's agy plugin for the profile, as paths relative to
// agy's config directory. It is empty when the profile has nothing to carry.
func agyPluginFiles(paths *config.Paths, p *Profile, dir string, result *AgyResult) map[string][]byte {
	files := map[string][]byte{}
	put := func(name string, v any) {
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			result.Skipped = append(result.Skipped, name+": "+err.Error())
			return
		}
		files[agyPluginDir+"/"+name] = append(data, '\n')
	}

	if hooks := agyPortedHooks(paths, p, dir, result); len(hooks.Hooks) > 0 {
		put(agyPluginHooksFile, hooks)
		put("hooks.json", map[string]any{"ccp": agyHookHandlers(hooks, filepath.Join(dir, agyPluginDir, agyPluginHooksFile))})
	}

	commandsDir := filepath.Join(p.Path, string(config.HubCommands))
	for _, name := range agyProfileFiles(p, config.HubCommands) {
		stem := strings.TrimSuffix(name, ".md")
		if _, err := os.Lstat(filepath.Join(p.Path, string(config.HubSkills), stem)); err == nil {
			result.Commands = append(result.Commands, stem+": the profile has a skill with this name")
			continue
		}
		data, err := os.ReadFile(filepath.Join(commandsDir, name))
		if err != nil {
			result.Commands = append(result.Commands, stem+": "+err.Error())
			continue
		}
		out, err := convertAgyCommand(stem, data, commandsDir)
		if err != nil {
			result.Commands = append(result.Commands, stem+": "+err.Error())
			continue
		}
		files[agyPluginDir+"/skills/"+stem+"/SKILL.md"] = out
	}

	if servers := agyPortedMCP(p, dir, result); len(servers) > 0 {
		put("mcp_config.json", map[string]any{"mcpServers": servers})
	}

	const styleSkillRel = agyPluginDir + "/skills/output-style/SKILL.md"
	if _, hasSkill := files[styleSkillRel]; !hasSkill {
		if _, err := os.Lstat(filepath.Join(p.Path, string(config.HubSkills), "output-style")); err != nil {
			if styles, err := ListOutputStyles(p); err == nil && len(styles) > 0 {
				if out, err := buildAgyOutputStyleSkill(p.Name, styles); err == nil {
					files[styleSkillRel] = out
				}
			}
		}
	}

	if len(files) > 0 {
		put("plugin.json", map[string]string{
			"name":        "ccp",
			"version":     "1.0.0",
			"description": "Hooks, commands and MCP servers of the ccp profile " + p.Name + ". Written by 'ccp agy sync'.",
		})
	}
	return files
}

func buildAgyOutputStyleSkill(profileName string, styles []OutputStyle) ([]byte, error) {
	names := make([]string, len(styles))
	for i, s := range styles {
		names[i] = s.Name
	}
	body := fmt.Sprintf(`
List or switch the active output style for profile %q (linked styles: %s).

`+"`$ARGUMENTS`"+` below is the text the user wrote after `+"/output-style"+`.

1. If `+"`$ARGUMENTS`"+` is empty, run `+"`ccp profile style --profile %s`"+` and show the available styles and which one is active.
2. Otherwise run `+"`ccp profile style --profile %s $ARGUMENTS`"+` to update the profile's default style across Claude Code, agy (`+"`GEMINI.md`"+`), omp, opencode and pi (applied on the next session).
3. For a single-session override without changing the profile default, tell the user to run `+"`ccp run %s --style <name> -- agy`"+`.
`, profileName, strings.Join(names, ", "), shellQuote(profileName), shellQuote(profileName), shellQuote(profileName))

	meta := struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}{
		Name:        "output-style",
		Description: "List or switch the active output style across Claude Code, agy (GEMINI.md), omp, opencode and pi",
	}
	return joinFrontmatter(meta, body)
}

// agyPortedMCP is the servers of the profile's mcp.json in agy's format, less
// the ones agy already has: a server in the user's own mcp_config.json or in
// another plugin would otherwise run twice. agy names a plugin's server
// ccp_<name>.
func agyPortedMCP(p *Profile, dir string, result *AgyResult) map[string]any {
	servers := mcpServersOf(filepath.Join(p.Path, "mcp.json"))
	if len(servers) == 0 {
		return nil
	}
	taken := map[string]string{}
	for name := range mcpServersOf(filepath.Join(dir, "mcp_config.json")) {
		taken[name] = "your own mcp_config.json has it"
	}
	others, _ := filepath.Glob(filepath.Join(dir, "plugins", "*", "mcp_config.json"))
	for _, path := range others {
		plugin := filepath.Base(filepath.Dir(path))
		if plugin == filepath.Base(agyPluginDir) {
			continue
		}
		for name := range mcpServersOf(path) {
			if taken[name] == "" {
				taken[name] = "the " + plugin + " plugin has it"
			}
		}
	}
	out := map[string]any{}
	for _, name := range sortedKeys(servers) {
		server, _ := servers[name].(map[string]any)
		raw, _ := json.Marshal(server)
		converted := map[string]any{}
		switch {
		case taken[name] != "":
			result.MCP = append(result.MCP, name+": "+taken[name])
			continue
		case strings.Contains(string(raw), "${"):
			// Claude Code fills ${VAR} from the environment; in an agy plugin the
			// same text asks the user for a value.
			result.MCP = append(result.MCP, name+": it uses ${VAR}, which means another thing in an agy plugin")
			continue
		case stringField(server, "url") != "":
			converted["serverUrl"] = server["url"]
			if h, ok := server["headers"]; ok {
				converted["headers"] = h
			}
		case stringField(server, "command") != "":
			for _, key := range []string{"command", "args", "env"} {
				if v, ok := server[key]; ok {
					converted[key] = v
				}
			}
		default:
			result.MCP = append(result.MCP, name+": it has no command and no url")
			continue
		}
		out[name] = converted
	}
	return out
}

// mcpServersOf reads the mcpServers map of an MCP config file; a missing or
// unreadable file has none.
func mcpServersOf(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Servers map[string]any `json:"mcpServers"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return nil
	}
	return doc.Servers
}

// agyPortedHooks is the profile's hooks, in Claude Code's format, less what agy
// cannot run and what the user's own hooks.json already runs.
func agyPortedHooks(paths *config.Paths, p *Profile, dir string, result *AgyResult) *config.HooksJSON {
	ported := config.NewHooksJSON()
	generated, err := GenerateSettingsHooks(paths, p.Path, p.Manifest)
	if err != nil {
		result.Hooks = append(result.Hooks, err.Error())
		return ported
	}
	own, _ := os.ReadFile(filepath.Join(dir, "hooks.json"))
	types := make([]string, 0, len(generated))
	for t := range generated {
		types = append(types, string(t))
	}
	sort.Strings(types)
	for _, t := range types {
		hookType := config.HookType(t)
		entries := generated[hookType]
		if !agyPortableHooks[hookType] {
			result.Hooks = append(result.Hooks, fmt.Sprintf("%d on %s: agy has no such event", len(entries), t))
			continue
		}
		for _, entry := range entries {
			for _, c := range entry.Hooks {
				switch script := hookScriptName(c.Command); {
				case c.Type != "" && c.Type != "command":
					result.Hooks = append(result.Hooks, fmt.Sprintf("a %s hook of type %s: only command hooks run in agy", t, c.Type))
				case script != "" && strings.Contains(string(own), script):
					result.Hooks = append(result.Hooks, fmt.Sprintf("%s on %s: your own hooks.json already runs it", script, t))
				default:
					ported.AddHook(hookType, entry.Matcher, c.Command, c.Timeout)
				}
			}
		}
	}
	return ported
}

var hookScriptPattern = regexp.MustCompile(`[^\s"'/]+\.[A-Za-z0-9]+`)

// hookScriptName is the file name of the script a hook command runs, or "" when
// the command names none: the test for "the user already ported this by hand".
func hookScriptName(command string) string {
	for _, field := range strings.Fields(command) {
		if !strings.Contains(field, "/") {
			continue
		}
		base := field[strings.LastIndex(field, "/")+1:]
		if m := hookScriptPattern.FindString(base); m != "" {
			return m
		}
	}
	return ""
}

// agyHookHandlers is the agy hook definition that starts the adapter on each
// event the ported hooks need.
func agyHookHandlers(hooks *config.HooksJSON, hooksFile string) map[string]any {
	limit := func(types ...config.HookType) int {
		longest := 5
		for _, t := range types {
			for _, e := range hooks.Hooks[t] {
				for _, c := range e.Hooks {
					longest = max(longest, c.Timeout)
				}
			}
		}
		return longest + 5 // the adapter's own start and answer
	}
	handler := func(event string, types ...config.HookType) map[string]any {
		return map[string]any{
			"type":    "command",
			"command": shellQuote(agyAdapterBinary()) + " hook-adapt agy " + event + " " + shellQuote(hooksFile),
			"timeout": limit(types...),
		}
	}
	has := func(t config.HookType) bool { return len(hooks.Hooks[t]) > 0 }
	def := map[string]any{}
	if has(config.HookSessionStart) {
		def["SessionStart"] = []any{handler("SessionStart", config.HookSessionStart)}
	}
	// PreInvocation also hands over the context that tool hooks left.
	if has(config.HookUserPromptSubmit) || has(config.HookPreToolUse) || has(config.HookPostToolUse) {
		def["PreInvocation"] = []any{handler("PreInvocation", config.HookUserPromptSubmit)}
	}
	for _, t := range []config.HookType{config.HookPreToolUse, config.HookPostToolUse} {
		if !has(t) {
			continue
		}
		var matchers []string
		for _, e := range hooks.Hooks[t] {
			matchers = append(matchers, e.Matcher)
		}
		def[string(t)] = []any{map[string]any{
			"matcher": hookadapt.AgyMatcher(matchers),
			"hooks":   []any{handler(string(t), t)},
		}}
	}
	if has(config.HookStop) {
		def["Stop"] = []any{handler("Stop", config.HookStop)}
	}
	return def
}

var plainShellWord = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

func shellQuote(s string) string {
	if plainShellWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

var relativeLinkPattern = regexp.MustCompile(`\]\((\.\.?/[^)\s]+)\)`)

// convertAgyCommand turns a Claude Code command into an agy skill: agy has no
// commands, and runs a skill when the user types /<name>. Links relative to the
// command file are made absolute, because the skill lives elsewhere.
func convertAgyCommand(stem string, data []byte, commandsDir string) ([]byte, error) {
	fm, body, err := splitFrontmatterLenient(data)
	if err != nil {
		return nil, err
	}
	description := stringField(fm, "description")
	if description == "" {
		description = "Run the " + stem + " command."
	}
	var head []string
	if hint := stringField(fm, "argument-hint"); hint != "" {
		head = append(head, "Arguments: `"+hint+"`")
	}
	if strings.Contains(body, "$ARGUMENTS") {
		head = append(head, "`$ARGUMENTS` below is the text the user wrote after `/"+stem+"`.")
	}
	body = relativeLinkPattern.ReplaceAllStringFunc(body, func(link string) string {
		target := relativeLinkPattern.FindStringSubmatch(link)[1]
		return "](" + filepath.Join(commandsDir, target) + ")"
	})
	if len(head) > 0 {
		body = "\n" + strings.Join(head, "\n") + "\n" + body
	}
	out := struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}{stem, description}
	return joinFrontmatter(out, body)
}

// agyPruneEmptyDirs removes the directories a removed plugin file leaves empty,
// up to and including the plugin directory. A directory with anything in it
// stays.
func agyPruneEmptyDirs(dir string, removed []string) {
	for _, rel := range removed {
		if !strings.HasPrefix(rel, agyPluginDir+"/") {
			continue
		}
		for d := filepath.Dir(rel); strings.HasPrefix(d, agyPluginDir); d = filepath.Dir(d) {
			if os.Remove(filepath.Join(dir, d)) != nil {
				break
			}
		}
	}
}
