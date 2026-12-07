package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

const harnessOmp = "omp"

var ompAllowlistEntries = []string{"mcp.json"}

var ompNonPromptSubcmds = map[string]bool{
	"update": true,
	"login":  true,
	"logout": true,
	"config": true,
	"auth":   true,
	"help":   true,
}

var ompValueFlags = map[string]bool{
	"model":                  true,
	"smol":                   true,
	"slow":                   true,
	"plan":                   true,
	"preset":                 true,
	"goal":                   true,
	"prewalk-into":           true,
	"plan-yolo-into":         true,
	"provider":               true,
	"api-key":                true,
	"system-prompt":          true,
	"system-prompt-template": true,
	"append-system-prompt":   true,
	"agent-name":             true,
	"profile":                true,
	"alias":                  true,
	"cwd":                    true,
	"mode":                   true,
	"config":                 true,
	"add-dir":                true,
	"r":                      true,
	"resume":                 true,
	"restore":                true,
	"session-dir":            true,
	"session-id":             true,
	"models":                 true,
	"tools":                  true,
	"thinking":               true,
	"service-tier":           true,
	"max-time":               true,
	"warn-cost":              true,
	"max-cost":               true,
	"approval-mode":          true,
	"hook":                   true,
	"e":                      true,
	"extension":              true,
	"skills":                 true,
	"skill":                  true,
	"only-mcp":               true,
	"export":                 true,
	"spinner-interval":       true,
	"max-fps":                true,
	"motion":                 true,
	"prepaint":               true,
	"plugin-dir":             true,
}

// RenderOmpSession renders an isolated omp overlay folder (skills, agents,
// commands, alwaysApply rules for CLAUDE.md + profile rules, APPEND_SYSTEM.md,
// allowlisted mcp.json, and overlay.yml) under ~/.ccp/state/render/omp/<key>.
func RenderOmpSession(paths *config.Paths, p *Profile, styleOverride string) (string, error) {
	key, canonicalOverride, err := resolveRenderStyleKey(p, styleOverride)
	if err != nil {
		return "", err
	}
	return RenderOmpSessionAt(paths, p, canonicalOverride, paths.RenderDir(harnessOmp, key))
}

// RenderOmpSessionAt renders an isolated omp overlay folder into renderRoot.
func RenderOmpSessionAt(paths *config.Paths, p *Profile, styleOverride, renderRoot string) (string, error) {
	if abs, err := filepath.Abs(renderRoot); err == nil {
		renderRoot = abs
	}
	unlock, err := lockRenderDir(renderRoot)
	if err != nil {
		return "", err
	}
	defer unlock()

	if err := os.MkdirAll(renderRoot, 0700); err != nil {
		return "", err
	}

	desiredLinks := ompDesiredLinks(paths, p.Manifest)
	for _, itemType := range OmpLinkTypes {
		if err := syncRenderSymlinks(filepath.Join(renderRoot, string(itemType)), desiredLinks[itemType], paths.CcpDir); err != nil {
			return "", err
		}
	}

	statePath := filepath.Join(renderRoot, ".ccp-state.json")
	state, err := loadCopyState(statePath)
	if err != nil {
		return "", err
	}
	desiredRules := map[string][]byte{}
	if claudeData, err := os.ReadFile(filepath.Join(p.Path, "CLAUDE.md")); err == nil {
		// CLAUDE.md is plain Markdown (may start with a '---' horizontal rule),
		// so wrap it directly instead of parsing it as YAML frontmatter.
		if out, err := joinFrontmatter(map[string]any{"alwaysApply": true}, "\n"+string(stripBOM(claudeData))); err == nil {
			desiredRules["rules/00-ccp-context.md"] = out
		}
	}
	for _, rule := range profileRules(paths, p) {
		data, err := os.ReadFile(rule.Path)
		if err != nil || !ruleMatchesHarness(data, harnessOmp) {
			continue
		}
		out, err := ensureOmpAlwaysApply(data)
		if err != nil {
			continue
		}
		desiredRules["rules/"+rule.Name] = out
	}

	if _, err := syncCopies(renderRoot, state, desiredRules, nil); err != nil {
		return "", err
	}
	if err := saveCopyState(statePath, state); err != nil {
		return "", err
	}

	// Always write APPEND_SYSTEM.md (empty when no style) so passing
	// --append-system-prompt=<renderRoot>/APPEND_SYSTEM.md overrides any global
	// ~/.omp/agent/APPEND_SYSTEM.md instead of leaking it.
	sel, err := ResolveOutputStyle(p, styleOverride)
	if err != nil {
		return "", err
	}
	appendContent := ""
	if sel.Style != nil {
		appendContent = outputStyleCarrier(p, sel.Style)
	}
	if err := writeRenderFileIfChanged(filepath.Join(renderRoot, "APPEND_SYSTEM.md"), []byte(appendContent), 0600); err != nil {
		return "", err
	}

	globalDir := OmpAgentDir()
	if globalDir != "" {
		if err := syncAllowlistLinks(globalDir, renderRoot, ompAllowlistEntries); err != nil {
			return "", err
		}
	}

	if err := writeOmpOverlay(renderRoot, globalDir, desiredLinks[config.HubAgents]); err != nil {
		return "", err
	}
	return renderRoot, nil
}

// OmpSessionLaunch resolves CLI flags, environment variables, and variables to
// unset (always CLAUDE_CONFIG_DIR) for running omp on profile p.
func OmpSessionLaunch(paths *config.Paths, p *Profile, styleOverride string, userArgs, baseEnv []string) (flags []string, env []string, unsetEnv []string, usedRender string, err error) {
	unsetEnv = []string{"CLAUDE_CONFIG_DIR"}
	optedIn, _ := OmpOptedIn(paths)
	nestedRender := envValue(baseEnv, "PI_CONFIG_FILES") != "" || envValue(baseEnv, "CCP_RENDER") != ""

	if strings.TrimSpace(styleOverride) == "" &&
		optedIn &&
		p.Name == profileActiveGlobalName(paths) &&
		envValue(baseEnv, "OMP_PROFILE") == "" &&
		envValue(baseEnv, "PI_PROFILE") == "" &&
		!nestedRender &&
		ompGlobalMatchesProfile(paths, p) {
		return nil, []string{"CCP_PROFILE=" + p.Name}, unsetEnv, "", nil
	}

	renderRoot, err := RenderOmpSession(paths, p, styleOverride)
	if err != nil {
		return nil, nil, nil, "", err
	}
	if !hasCLIFlag(userArgs, "append-system-prompt") && !ompNonPromptSubcmds[firstPositionalArg(userArgs, ompValueFlags)] {
		flags = append(flags, "--append-system-prompt="+filepath.Join(renderRoot, "APPEND_SYSTEM.md"))
	}
	overlayPath := filepath.Join(renderRoot, "overlay.yml")
	piConfigFiles := appendEnvList(envValue(baseEnv, "PI_CONFIG_FILES"), overlayPath)
	env = []string{
		"PI_CONFIG_FILES=" + piConfigFiles,
		"CCP_PROFILE=" + p.Name,
		"CCP_RENDER=" + renderRoot,
	}
	return flags, env, unsetEnv, renderRoot, nil
}

func ompGlobalMatchesProfile(paths *config.Paths, p *Profile) bool {
	ctx, err := OmpContextStatus(paths, p)
	if err != nil || ctx.OutOfDate() || len(ctx.Unreadable) > 0 || len(ctx.Occupied) > 0 {
		return false
	}
	diff, err := OmpStatus(paths, p.Manifest)
	if err != nil || len(diff.Missing) > 0 || len(diff.Stale) > 0 {
		return false
	}
	return true
}

func ensureOmpAlwaysApply(data []byte) ([]byte, error) {
	fm, body, err := splitFrontmatterLenient(data)
	if err != nil {
		return nil, err
	}
	if fm == nil {
		fm = map[string]any{}
	}
	fm["alwaysApply"] = true
	return joinFrontmatter(fm, body)
}

func writeOmpOverlay(renderRoot, globalDir string, profileAgents map[string]string) error {
	cfg := map[string]any{}
	if globalDir != "" {
		cfgPath := filepath.Join(globalDir, "config.yml")
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			if !os.IsNotExist(err) {
				return fmt.Errorf("cannot read %s: %w", cfgPath, err)
			}
		} else if len(strings.TrimSpace(string(stripBOM(data)))) > 0 {
			if err := yaml.Unmarshal(stripBOM(data), &cfg); err != nil {
				return fmt.Errorf("cannot parse %s: %w", cfgPath, err)
			}
		}
	}
	if cfg == nil {
		cfg = map[string]any{}
	}

	cfg["disabledProviders"] = mergeUniqueStrings(yamlStringSlice(cfg["disabledProviders"]), "native")
	cfg["extensions"] = mergeUniqueStrings(yamlStringSlice(cfg["extensions"]), renderRoot, ".omp")

	taskMap, _ := cfg["task"].(map[string]any)
	if taskMap == nil {
		taskMap = map[string]any{}
	}
	disabledAgents := yamlStringSlice(taskMap["disabledAgents"])
	if globalDir != "" {
		profileAgentStems := make(map[string]bool, len(profileAgents))
		for name := range profileAgents {
			profileAgentStems[strings.TrimSuffix(name, ".md")] = true
		}
		if entries, err := os.ReadDir(filepath.Join(globalDir, "agents")); err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || strings.HasPrefix(e.Name(), ".") {
					continue
				}
				stem := strings.TrimSuffix(e.Name(), ".md")
				if !profileAgentStems[stem] {
					disabledAgents = mergeUniqueStrings(disabledAgents, stem)
				}
			}
		}
	}
	if len(disabledAgents) > 0 {
		taskMap["disabledAgents"] = disabledAgents
		cfg["task"] = taskMap
	}

	out, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal omp overlay.yml: %w", err)
	}
	return writeRenderFileIfChanged(filepath.Join(renderRoot, "overlay.yml"), out, 0600)
}

func yamlStringSlice(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		if ss, ok := v.([]string); ok {
			return slices.Clone(ss)
		}
		return nil
	}
	var out []string
	for _, item := range raw {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func mergeUniqueStrings(base []string, extra ...string) []string {
	out := slices.Clone(base)
	for _, item := range extra {
		if item != "" && !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	return out
}

func appendEnvList(existing, item string) string {
	if strings.TrimSpace(existing) == "" {
		return item
	}
	sep := string(os.PathListSeparator)
	parts := strings.Split(existing, sep)
	if slices.Contains(parts, item) {
		return existing
	}
	return existing + sep + item
}
