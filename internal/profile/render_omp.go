package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/samhvw8/harness-ordo/internal/config"
)

const harnessOmp = "omp"

var (
	ompAllowlistEntries = []string{"mcp.json"}
	ompNonPromptSubcmds = stringSet("update login logout config auth help")
)

var ompValueFlags = map[string]bool{
	"model": true, "smol": true, "slow": true, "plan": true, "preset": true, "goal": true,
	"prewalk-into": true, "plan-yolo-into": true, "provider": true, "api-key": true,
	"system-prompt": true, "system-prompt-template": true, "append-system-prompt": true,
	"agent-name": true, "profile": true, "alias": true, "cwd": true, "mode": true,
	"config": true, "add-dir": true, "r": true, "resume": true, "restore": true,
	"session-dir": true, "session-id": true, "models": true, "tools": true, "thinking": true,
	"service-tier": true, "max-time": true, "warn-cost": true, "max-cost": true,
	"approval-mode": true, "hook": true, "e": true, "extension": true, "skills": true,
	"skill": true, "only-mcp": true, "export": true, "spinner-interval": true,
	"max-fps": true, "motion": true, "prepaint": true, "plugin-dir": true,
	"output-schema": true, "output-schema-mode": true,
}

func RenderOmpSession(paths *config.Paths, p *Profile, styleOverride string) (string, error) {
	return renderSessionStage(harnessOmp, paths, p, styleOverride, renderOmpSessionStage)
}

func RenderOmpSessionAt(paths *config.Paths, p *Profile, styleOverride, renderRoot string) (string, error) {
	return renderOmpSessionStage(paths, p, styleOverride, renderRoot, renderRoot)
}

func renderOmpSessionStage(paths *config.Paths, p *Profile, styleOverride, stageRoot, finalRoot string) (string, error) {
	return renderWithCache(harnessOmp, paths, p, styleOverride, stageRoot, "", []string{".ccp-state.json", "overlay.yml", "APPEND_SYSTEM.md"}, func(root string) error {
		desiredLinks := ompDesiredLinks(paths, p.Manifest)
		for _, itemType := range OmpLinkTypes {
			if err := syncRenderSymlinks(filepath.Join(root, string(itemType)), desiredLinks[itemType], paths.HordoDir); err != nil {
				return err
			}
		}
		desiredRules := map[string][]byte{}
		if claudeData, err := os.ReadFile(filepath.Join(p.Path, "CLAUDE.md")); err == nil {
			if out, err := joinFrontmatter(map[string]any{"alwaysApply": true}, "\n"+string(stripBOM(claudeData))); err == nil {
				desiredRules["rules/00-ccp-context.md"] = out
			}
		}
		for _, rule := range profileRules(paths, p) {
			if data, err := os.ReadFile(rule.Path); err == nil && ruleMatchesHarness(data, harnessOmp) {
				if out, err := ensureOmpAlwaysApply(data); err == nil {
					desiredRules["rules/"+rule.Name] = out
				}
			}
		}
		if err := syncRenderCopies(root, desiredRules); err != nil {
			return err
		}
		sel, err := ResolveOutputStyle(p, styleOverride)
		if err != nil {
			return err
		}
		appendContent := ""
		if sel.Style != nil {
			appendContent = outputStyleCarrier(p, sel.Style)
		}
		if err := writeRenderFileIfChanged(filepath.Join(root, "APPEND_SYSTEM.md"), []byte(appendContent), 0o600); err != nil {
			return err
		}
		globalDir := OmpAgentDir()
		if globalDir != "" {
			if err := syncAllowlistLinks(globalDir, root, ompAllowlistEntries); err != nil {
				return err
			}
		}
		return writeOmpOverlay(root, finalRoot, globalDir, desiredLinks[config.HubAgents])
	})
}

func OmpSessionLaunch(paths *config.Paths, p *Profile, styleOverride string, userArgs, baseEnv []string) (flags []string, env []string, unsetEnv []string, usedRender string, err error) {
	unsetEnv = []string{"CLAUDE_CONFIG_DIR"}
	nestedRender := envValue(baseEnv, "PI_CONFIG_FILES") != "" || envValue(baseEnv, "HORDO_RENDER") != "" || envValue(baseEnv, "CCP_RENDER") != ""
	if strings.TrimSpace(styleOverride) == "" && !nestedRender &&
		envValue(baseEnv, "OMP_PROFILE") == "" && envValue(baseEnv, "PI_PROFILE") == "" &&
		ompGlobalMatchesProfile(paths, p) {
		return nil, []string{"HORDO_PROFILE=" + p.Name}, unsetEnv, "", nil
	}
	renderRoot, err := RenderOmpSession(paths, p, styleOverride)
	if err != nil {
		return nil, nil, nil, "", err
	}
	if !hasCLIFlag(userArgs, "append-system-prompt") && !ompNonPromptSubcmds[firstPositionalArg(userArgs, ompValueFlags)] {
		flags = append(flags, "--append-system-prompt="+filepath.Join(renderRoot, "APPEND_SYSTEM.md"))
	}
	env = []string{
		"PI_CONFIG_FILES=" + appendEnvList(envValue(baseEnv, "PI_CONFIG_FILES"), filepath.Join(renderRoot, "overlay.yml")),
		"HORDO_PROFILE=" + p.Name,
		"HORDO_RENDER=" + renderRoot,
	}
	return flags, env, unsetEnv, renderRoot, nil
}

func ompGlobalMatchesProfile(paths *config.Paths, p *Profile) bool {
	agentDir := OmpAgentDir()
	if ompGlobalConfigUsesClaudeProvider(agentDir) && p.Name != profileActiveGlobalName(paths) {
		return false
	}
	if readOmpSyncStampHit(paths, p, agentDir) {
		return true
	}
	links, extra, err := ompScanDefaultAndCounts(paths)
	if err != nil {
		return false
	}
	if len(links)+extra == 0 {
		stylePath := ompAppendSystemPath()
		if stylePath == "" {
			return false
		}
		if carriers, cErr := OwnedStyleCarriers(paths, carrierGroupOmp+filepath.Dir(stylePath)); cErr != nil || len(carriers) == 0 {
			return false
		}
	}
	if ctx, err := OmpContextStatus(paths, p); err != nil || ctx.OutOfDate() || len(ctx.Unreadable) > 0 || len(ctx.Occupied) > 0 {
		return false
	}
	diff, err := ompStatusOpts(paths, p.Manifest, true, links, true)
	return err == nil && len(diff.Missing) == 0 && len(diff.Stale) == 0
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

func writeOmpOverlay(stageRoot, finalRoot, globalDir string, profileAgents map[string]string) error {
	cfg := map[string]any{}
	if globalDir != "" {
		cfgPath := filepath.Join(globalDir, "config.yml")
		data, err := os.ReadFile(cfgPath)
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("cannot read %s: %w", cfgPath, err)
		}
		if len(strings.TrimSpace(string(stripBOM(data)))) > 0 {
			if err := yaml.Unmarshal(stripBOM(data), &cfg); err != nil {
				return fmt.Errorf("cannot parse %s: %w", cfgPath, err)
			}
		}
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	cfg["disabledProviders"] = mergeUniqueStrings(yamlStringSlice(cfg["disabledProviders"]), "native")
	cfg["extensions"] = mergeUniqueStrings(yamlStringSlice(cfg["extensions"]), finalRoot, ".omp")

	taskMap, _ := cfg["task"].(map[string]any)
	if taskMap == nil {
		taskMap = map[string]any{}
	}
	disabledAgents := yamlStringSlice(taskMap["disabledAgents"])
	if globalDir != "" {
		stems := make(map[string]bool, len(profileAgents))
		for name := range profileAgents {
			stems[strings.TrimSuffix(name, ".md")] = true
		}
		if entries, err := os.ReadDir(filepath.Join(globalDir, "agents")); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") && !strings.HasPrefix(e.Name(), ".") {
					if stem := strings.TrimSuffix(e.Name(), ".md"); !stems[stem] {
						disabledAgents = mergeUniqueStrings(disabledAgents, stem)
					}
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
	return writeRenderFileIfChanged(filepath.Join(stageRoot, "overlay.yml"), out, 0o600)
}

func yamlStringSlice(v any) []string {
	switch raw := v.(type) {
	case []string:
		return slices.Clone(raw)
	case []any:
		var out []string
		for _, item := range raw {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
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
	if slices.Contains(strings.Split(existing, sep), item) {
		return existing
	}
	return existing + sep + item
}
