package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/hookadapt"
)

const (
	agyPluginDir       = "plugins/hordo"
	agyPluginHooksFile = "claude-hooks.json"
)

var agyAdapterBinary = func() string {
	exe, err := os.Executable()
	if err != nil {
		return "hordo"
	}
	if onPath, err := exec.LookPath("hordo"); err == nil {
		a, errA := filepath.EvalSymlinks(onPath)
		b, errB := filepath.EvalSymlinks(exe)
		if errA == nil && errB == nil && a == b {
			return onPath
		}
	}
	return exe
}

func agyPluginFiles(paths *config.Paths, p *Profile, dir, finalDir string, state *copyState, result *AgyResult) map[string][]byte {
	if finalDir == "" {
		finalDir = dir
	}
	files := map[string][]byte{}
	put := func(pluginDir, name string, v any) bool {
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			result.Skipped = append(result.Skipped, name+": "+err.Error())
			return false
		}
		files[pluginDir+"/"+name] = append(data, '\n')
		return true
	}
	hasHordoFiles := false
	hooksDoc := map[string]any{}
	if hooks := agyPortedHooks(paths, p, dir, result); len(hooks.Hooks) > 0 {
		if put(agyPluginDir, agyPluginHooksFile, hooks) {
			hasHordoFiles = true
		}
		hooksPath := filepath.Join(finalDir, agyPluginDir, agyPluginHooksFile)
		rendered := hookadapt.AgyCodec{}.RenderHandlers(hooks, hooksPath, agyAdapterBinary())
		if rendered["hordo"] != nil {
			hooksDoc["hordo"] = rendered["hordo"]
		}
	}
	if !p.Manifest.AgyCustomAgentsEnabled() {
		hooksDoc["hordo-no-custom-agents"] = map[string]any{
			"PreToolUse": []any{
				map[string]any{
					"matcher": "^(define_subagent|invoke_subagent)$",
					"hooks": []any{
						map[string]any{
							"type":    "command",
							"command": hookadapt.ShellQuote(agyAdapterBinary()) + " hook-adapt agy block-custom-agents",
							"timeout": 5,
						},
					},
				},
			},
		}
	}
	if len(hooksDoc) > 0 {
		if put(agyPluginDir, "hooks.json", hooksDoc) {
			hasHordoFiles = true
		}
	}
	hordoCfg, _ := config.LoadHordoConfig(paths.HordoDir)
	sourcePlugins := map[string]string{}
	foreignWarned := map[string]bool{}
	hasOutputStyleCmd := false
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
		pluginName, sourceLabel := resolveAgyCommandPlugin(paths, hordoCfg, name, commandsDir)
		if isForeignAgyPlugin(dir, pluginName, state) {
			if !foreignWarned[pluginName] {
				foreignWarned[pluginName] = true
				result.Notes = append(result.Notes, fmt.Sprintf("plugins/%s: already exists (not managed by hordo); placed its commands in plugins/hordo", pluginName))
			}
			pluginName, sourceLabel = "hordo", ""
		}
		out, err := convertAgyCommand(stem, pluginName, data, commandsDir)
		if err != nil {
			result.Commands = append(result.Commands, stem+": "+err.Error())
			continue
		}
		files["plugins/"+pluginName+"/skills/"+stem+"/SKILL.md"] = out
		if stem == "output-style" {
			hasOutputStyleCmd = true
		}
		if pluginName == "hordo" {
			hasHordoFiles = true
		} else if sourcePlugins[pluginName] == "" {
			sourcePlugins[pluginName] = sourceLabel
		}
	}
	if servers := agyPortedMCP(p, dir, result); len(servers) > 0 {
		if put(agyPluginDir, "mcp_config.json", map[string]any{"mcpServers": servers}) {
			hasHordoFiles = true
		}
	}
	if !hasOutputStyleCmd {
		if _, err := os.Lstat(filepath.Join(p.Path, string(config.HubSkills), "output-style")); err != nil {
			if styles, err := ListOutputStyles(p); err == nil && len(styles) > 0 {
				if out, err := buildAgyOutputStyleSkill(p.Name, styles); err == nil {
					files[agyPluginDir+"/skills/output-style/SKILL.md"] = out
					hasHordoFiles = true
				}
			}
		}
	}
	if hasHordoFiles {
		put(agyPluginDir, "plugin.json", map[string]string{
			"name":        "hordo",
			"version":     "1.0.0",
			"description": "Hooks, commands and MCP servers of the hordo profile " + p.Name + ". Written by 'hordo agy sync'.",
		})
	}
	for _, pluginName := range sortedKeys(sourcePlugins) {
		put("plugins/"+pluginName, "plugin.json", map[string]string{
			"name":        pluginName,
			"version":     "1.0.0",
			"description": "Commands from " + sourcePlugins[pluginName] + " in hordo profile " + p.Name + ". Written by 'hordo agy sync'.",
		})
	}
	return files
}

func resolveAgyCommandPlugin(paths *config.Paths, cfg *config.HordoConfig, cmdFile, commandsDir string) (pluginName, sourceLabel string) {
	item := string(config.HubCommands) + "/" + cmdFile
	var sourceID, sourceRoot string
	if cfg != nil {
		for _, id := range sortedKeys(cfg.Sources) {
			src := cfg.Sources[id]
			for _, inst := range src.Installed {
				if inst == item {
					sourceID = id
					sourceRoot = src.Path
					if sourceRoot != "" && !filepath.IsAbs(sourceRoot) {
						sourceRoot = filepath.Join(paths.HordoDir, sourceRoot)
					}
					if sourceRoot == "" {
						sourceRoot = paths.SourceDir(id)
					}
					break
				}
			}
			if sourceID != "" {
				break
			}
		}
	}
	realCmd, _ := filepath.EvalSymlinks(filepath.Join(commandsDir, cmdFile))
	if sourceID == "" && realCmd != "" {
		realSourcesDir := ompRealPath(paths.SourcesDir())
		if rel, err := filepath.Rel(realSourcesDir, realCmd); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			seg := strings.SplitN(rel, string(filepath.Separator), 2)[0]
			sourceRoot = filepath.Join(realSourcesDir, seg)
			sourceID = strings.ReplaceAll(seg, "--", "/")
		}
	}
	if sourceID == "" {
		return "hordo", ""
	}
	if realCmd != "" && sourceRoot != "" {
		realRoot := ompRealPath(sourceRoot)
		if rel, err := filepath.Rel(realRoot, realCmd); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			for d := filepath.Dir(realCmd); ; d = filepath.Dir(d) {
				if raw := readPluginManifestName(d); raw != "" {
					if name := sanitizeAgyPluginName(raw); name != "" && name != "hordo" {
						return name, sourceID
					}
				}
				if d == realRoot || d == filepath.Dir(d) {
					break
				}
			}
		}
	}
	candidate := sourceID
	if idx := strings.LastIndex(candidate, "/"); idx >= 0 {
		candidate = candidate[idx+1:]
	} else if idx := strings.LastIndex(candidate, "--"); idx >= 0 {
		candidate = candidate[idx+2:]
	}
	name := sanitizeAgyPluginName(candidate)
	if name == "" || name == "hordo" {
		return "hordo", ""
	}
	return name, sourceID
}

func readPluginManifestName(dir string) string {
	for _, rel := range []string{filepath.Join(".claude-plugin", "plugin.json"), "plugin.json"} {
		data, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			continue
		}
		var doc struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(data, &doc) == nil && strings.TrimSpace(doc.Name) != "" {
			return doc.Name
		}
	}
	return ""
}

func sanitizeAgyPluginName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
			prevDash = r == '-'
		} else if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" || out == "." || out == ".." {
		return ""
	}
	return out
}

func isForeignAgyPlugin(dir, pluginName string, state *copyState) bool {
	if pluginName == "hordo" {
		return false
	}
	if _, err := os.Lstat(filepath.Join(dir, "plugins", pluginName)); err != nil {
		return !os.IsNotExist(err)
	}
	if state != nil {
		prefix := "plugins/" + pluginName + "/"
		for rel := range state.Files {
			if strings.HasPrefix(rel, prefix) {
				return false
			}
		}
	}
	return true
}

func agyManagedPlugins(paths *config.Paths) map[string]bool {
	managed := map[string]bool{"hordo": true, "ccp": true}
	state, err := loadCopyState(agyStatePath(paths))
	if err != nil {
		return managed
	}
	for rel := range state.Files {
		if !strings.HasPrefix(rel, "plugins/") {
			continue
		}
		rest := strings.TrimPrefix(rel, "plugins/")
		if idx := strings.IndexByte(rest, '/'); idx > 0 {
			managed[rest[:idx]] = true
		}
	}
	return managed
}

func buildAgyOutputStyleSkill(profileName string, styles []OutputStyle) ([]byte, error) {
	names := make([]string, len(styles))
	for i, s := range styles {
		names[i] = s.Name
	}
	q := hookadapt.ShellQuote(profileName)
	body := fmt.Sprintf("\nList or switch the active output style for profile %q (linked styles: %s).\n\n`$ARGUMENTS` below is the text the user wrote after `/hordo:output-style`.\n\n1. If `$ARGUMENTS` is empty, run `hordo profile style --profile %s` and show the available styles and which one is active.\n2. Otherwise run `hordo profile style --profile %s $ARGUMENTS` to update the profile's default style across Claude Code, agy (`GEMINI.md`), omp, opencode and pi (applied on the next session).\n3. For a single-session override without changing the profile default, tell the user to run `hordo run %s --style <name> -- agy`.\n",
		profileName, strings.Join(names, ", "), q, q, q)
	return joinFrontmatter(struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}{"output-style", "List or switch the active output style across Claude Code, agy (GEMINI.md), omp, opencode and pi"}, body)
}

var agyMCPNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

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
		case !agyMCPNameRe.MatchString(name):
			result.MCP = append(result.MCP, name+": server name has characters agy plugins reject (use A-Z, a-z, 0-9, _ or -)")
			continue
		case len("mcp_hordo_"+name+"_") >= 64:
			result.MCP = append(result.MCP, fmt.Sprintf("%s: mcp_hordo_%s_ prefix (%d chars) leaves no room in agy's 64-char tool-name limit", name, name, len("mcp_hordo_"+name+"_")))
			continue
		case taken[name] != "":
			result.MCP = append(result.MCP, name+": "+taken[name])
			continue
		case strings.Contains(string(raw), "${"):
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
		if prefixLen := len("mcp_hordo_" + name + "_"); prefixLen >= 48 {
			result.Notes = append(result.Notes, fmt.Sprintf("mcp/%s: prefix mcp_hordo_%s_ is %d chars; tool names over 64 chars total fail agy plugin validate", name, name, prefixLen))
		}
		out[name] = converted
	}
	return out
}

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

func agyPortedHooks(paths *config.Paths, p *Profile, dir string, result *AgyResult) *config.HooksJSON {
	generated, err := GenerateSettingsHooks(paths, p.Path, p.Manifest)
	if err != nil {
		result.Hooks = append(result.Hooks, err.Error())
		return config.NewHooksJSON()
	}
	own, _ := os.ReadFile(filepath.Join(dir, "hooks.json"))
	comp := hookadapt.Compile(hookadapt.FromSettingsHooks(generated), hookadapt.AgyCodec{}, hookadapt.CompileOptions{
		SkipRule: func(r hookadapt.Rule) string {
			if script := hookScriptName(r.Handler.Command); script != "" && strings.Contains(string(own), script) {
				return fmt.Sprintf("%s on %s: your own hooks.json already runs it", script, r.Event)
			}
			return ""
		},
	})
	result.Hooks = append(result.Hooks, comp.Notes...)
	return comp.Ported
}

var (
	hookScriptPattern   = regexp.MustCompile(`[^\s"'/]+\.[A-Za-z0-9]+`)
	relativeLinkPattern = regexp.MustCompile(`\]\((\.\.?/[^)\s]+)\)`)
)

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

func convertAgyCommand(stem, pluginName string, data []byte, commandsDir string) ([]byte, error) {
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
		slash := "/" + stem
		if pluginName != "" {
			slash = "/" + pluginName + ":" + stem
		}
		head = append(head, "`$ARGUMENTS` below is the text the user wrote after `"+slash+"`.")
	}
	body = relativeLinkPattern.ReplaceAllStringFunc(body, func(link string) string {
		return "](" + filepath.Join(commandsDir, relativeLinkPattern.FindStringSubmatch(link)[1]) + ")"
	})
	if len(head) > 0 {
		body = "\n" + strings.Join(head, "\n") + "\n" + body
	}
	return joinFrontmatter(struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}{stem, description}, body)
}

func agyPruneEmptyDirs(dir string, removed []string) {
	for _, rel := range removed {
		if !strings.HasPrefix(rel, "plugins/") {
			continue
		}
		for d := filepath.Dir(rel); strings.HasPrefix(d, "plugins/") && d != "plugins"; d = filepath.Dir(d) {
			if os.Remove(filepath.Join(dir, d)) != nil {
				break
			}
		}
	}
}
