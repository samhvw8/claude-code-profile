package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/samhvw8/harness-ordo/internal/config"
)

const harnessOpencode = "opencode"

var opencodeAllowlistEntries = []string{"plugins", "tui.jsonc", "package.json"}

var opencodeNonStandaloneSubcmds = map[string]bool{
	"upgrade": true, "update": true, "uninstall": true, "acp": true, "debug": true,
	"mcp": true, "plugin": true, "pair": true, "serve": true, "service": true,
}

var opencodeValueFlags = map[string]bool{
	"server": true, "session": true, "s": true, "prompt": true,
	"p": true, "completions": true, "log-level": true,
}

func RenderOpencodeSession(paths *config.Paths, p *Profile, styleOverride string) (string, error) {
	return renderSessionStage(harnessOpencode, paths, p, styleOverride, renderOpencodeSessionStage)
}

func RenderOpencodeSessionAt(paths *config.Paths, p *Profile, styleOverride, renderRoot string) (string, error) {
	return renderOpencodeSessionStage(paths, p, styleOverride, renderRoot, renderRoot)
}

func renderOpencodeSessionStage(paths *config.Paths, p *Profile, styleOverride, stageRoot, finalRoot string) (string, error) {
	return renderWithCache(harnessOpencode, paths, p, styleOverride, stageRoot, "AGENTS.md", []string{".ccp-state.json", "opencode.json"}, func(root string) error {
		desired := opencodeDesiredCopies(p, nil)
		hasRules := false
		for _, rule := range profileRules(paths, p) {
			if data, err := os.ReadFile(rule.Path); err == nil && ruleMatchesHarness(data, harnessOpencode) {
				desired[string(config.HubRules)+"/"+rule.Name] = data
				hasRules = true
			}
		}
		if err := syncRenderCopies(root, desired); err != nil {
			return err
		}
		claudeMdTarget := ""
		if claudeMdPath := filepath.Join(p.Path, "CLAUDE.md"); fileStatExists(claudeMdPath) {
			claudeMdTarget = claudeMdPath
		}
		if err := ensureRenderSymlink(filepath.Join(root, "AGENTS.md"), claudeMdTarget, paths.HordoDir); err != nil {
			return err
		}
		skills := ompDesiredLinks(paths, p.Manifest)[config.HubSkills]
		if err := syncRenderSymlinks(filepath.Join(root, "skills"), skills, paths.HordoDir); err != nil {
			return err
		}
		stylePath := filepath.Join(root, opencodeStyleFile)
		if err := syncDirectStyleFile(stylePath, p, styleOverride); err != nil {
			return err
		}
		if globalDir := OpencodeConfigDir(); globalDir != "" {
			if err := syncAllowlistLinks(globalDir, root, opencodeAllowlistEntries); err != nil {
				return err
			}
		}
		return writeOpencodeRenderConfig(root, finalRoot, OpencodeConfigDir(), hasRules, fileStatExists(stylePath))
	})
}

func fileStatExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func OpencodeSessionLaunch(paths *config.Paths, p *Profile, styleOverride string, userArgs, baseEnv []string) (flags []string, env []string, usedRender string, err error) {
	for _, v := range cliEqFlagValues(userArgs, "standalone") {
		if strings.EqualFold(v, "false") || v == "0" {
			return nil, nil, "", fmt.Errorf("do not pass --standalone=%s; opencode isolation requires standalone mode", v)
		}
	}
	if hasCLIFlag(userArgs, "no-standalone") {
		return nil, nil, "", fmt.Errorf("do not pass --no-standalone; opencode isolation requires standalone mode")
	}

	callerCCD := envValue(baseEnv, "CLAUDE_CONFIG_DIR")
	conflictingCCD := callerCCD != "" && !SamePath(callerCCD, paths.GlobalClaudeDir) && !SamePath(callerCCD, p.Path)
	nestedRender := envValue(baseEnv, "OPENCODE_CONFIG_DIR") != "" || envValue(baseEnv, "HORDO_RENDER") != "" || envValue(baseEnv, "CCP_RENDER") != ""

	if strings.TrimSpace(styleOverride) == "" &&
		OpencodeSyncedProfile(paths) == p.Name &&
		p.Name == profileActiveGlobalName(paths) &&
		!conflictingCCD && !nestedRender &&
		globalCarrierCurrent(paths, p, carrierGroupOpencode, OpencodeConfigDir(), opencodeStyleFile) {
		return nil, []string{"HORDO_PROFILE=" + p.Name}, "", nil
	}

	renderRoot, err := RenderOpencodeSession(paths, p, styleOverride)
	if err != nil {
		return nil, nil, "", err
	}
	if !hasCLIFlag(userArgs, "standalone") && !opencodeNonStandaloneSubcmds[firstPositionalArg(userArgs, opencodeValueFlags)] {
		flags = append(flags, "--standalone")
	}
	env = []string{
		"OPENCODE_CONFIG_DIR=" + renderRoot,
		"OPENCODE_DISABLE_CLAUDE_CODE=1",
		"HORDO_PROFILE=" + p.Name,
		"HORDO_RENDER=" + renderRoot,
	}
	return flags, env, renderRoot, nil
}

func writeOpencodeRenderConfig(stageRoot, finalRoot, globalDir string, hasRules, hasStyle bool) error {
	cfg, err := loadOpencodeUserConfig(globalDir)
	if err != nil {
		return err
	}
	var instructions []string
	if raw, ok := cfg["instructions"].([]any); ok {
		for _, v := range raw {
			if s, ok := v.(string); ok && !isOpencodeManagedInstruction(s, finalRoot) {
				instructions = append(instructions, s)
			}
		}
	}
	if hasRules {
		instructions = append(instructions, filepath.Join(finalRoot, "rules", "*.md"))
	}
	if hasStyle {
		instructions = append(instructions, filepath.Join(finalRoot, opencodeStyleFile))
	}
	cfg["instructions"] = append(instructions, "CLAUDE.md")

	skillsMap, _ := cfg["skills"].(map[string]any)
	if skillsMap == nil {
		skillsMap = map[string]any{}
	}
	var skillPaths []string
	if raw, ok := skillsMap["paths"].([]any); ok {
		for _, v := range raw {
			if s, ok := v.(string); ok {
				skillPaths = append(skillPaths, s)
			}
		}
	}
	if !slices.Contains(skillPaths, ".claude/skills") {
		skillPaths = append(skillPaths, ".claude/skills")
	}
	skillsMap["paths"] = skillPaths
	cfg["skills"] = skillsMap

	data, err := marshalJSON(cfg)
	if err != nil {
		return err
	}
	return writeRenderFileIfChanged(filepath.Join(stageRoot, "opencode.json"), data, 0o600)
}

func isOpencodeManagedInstruction(s, renderRoot string) bool {
	return s == "CLAUDE.md" || s == opencodeStyleFile ||
		strings.Contains(s, ".claude/rules/") || strings.HasSuffix(s, "/"+opencodeStyleFile) ||
		strings.HasPrefix(s, renderRoot+string(os.PathSeparator))
}

func loadOpencodeUserConfig(globalDir string) (map[string]any, error) {
	if globalDir == "" {
		return map[string]any{}, nil
	}
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		path := filepath.Join(globalDir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("cannot read %s: %w", path, err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(stripJSONC(stripBOM(data)), &cfg); err != nil {
			return nil, fmt.Errorf("cannot parse %s: %w", path, err)
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
		return cfg, nil
	}
	return map[string]any{}, nil
}

func stripJSONC(src []byte) []byte {
	var noComments []byte
	inStr, esc := false, false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inStr {
			noComments = append(noComments, c)
			esc, inStr = !esc && c == '\\', !(!esc && c == '"')
			continue
		}
		if c == '"' {
			inStr = true
			noComments = append(noComments, c)
			continue
		}
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				for i += 2; i < len(src) && src[i] != '\n'; i++ {
				}
				if i < len(src) {
					noComments = append(noComments, '\n')
				}
				continue
			}
			if src[i+1] == '*' {
				for i += 2; i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/'); i++ {
				}
				i++
				continue
			}
		}
		noComments = append(noComments, c)
	}
	out := make([]byte, 0, len(noComments))
	inStr, esc = false, false
	for i := 0; i < len(noComments); i++ {
		c := noComments[i]
		if inStr {
			out = append(out, c)
			esc, inStr = !esc && c == '\\', !(!esc && c == '"')
			continue
		}
		if c == '"' {
			inStr = true
			out = append(out, c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(noComments) && (noComments[j] == ' ' || noComments[j] == '\t' || noComments[j] == '\n' || noComments[j] == '\r') {
				j++
			}
			if j < len(noComments) && (noComments[j] == '}' || noComments[j] == ']') {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}
