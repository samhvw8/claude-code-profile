package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

const harnessOpencode = "opencode"

var opencodeAllowlistEntries = []string{"plugins", "tui.jsonc", "package.json"}

var opencodeNonStandaloneSubcmds = map[string]bool{
	"upgrade":   true,
	"update":    true,
	"uninstall": true,
	"acp":       true,
	"api":       true,
	"debug":     true,
	"auth":      true,
	"mcp":       true,
	"plugin":    true,
	"models":    true,
	"stats":     true,
	"mini":      true,
	"pair":      true,
	"serve":     true,
	"service":   true,
}

var opencodeValueFlags = map[string]bool{
	"server":      true,
	"session":     true,
	"s":           true,
	"prompt":      true,
	"p":           true,
	"completions": true,
	"log-level":   true,
}

// RenderOpencodeSession renders an isolated OPENCODE_CONFIG_DIR for profile p
// under ~/.ccp/state/render/opencode/<key>.
func RenderOpencodeSession(paths *config.Paths, p *Profile, styleOverride string) (string, error) {
	key, canonicalOverride, err := resolveRenderStyleKey(p, styleOverride)
	if err != nil {
		return "", err
	}
	return RenderOpencodeSessionAt(paths, p, canonicalOverride, paths.RenderDir(harnessOpencode, key))
}

// RenderOpencodeSessionAt renders an isolated OPENCODE_CONFIG_DIR into renderRoot.
func RenderOpencodeSessionAt(paths *config.Paths, p *Profile, styleOverride, renderRoot string) (string, error) {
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

	statePath := filepath.Join(renderRoot, ".ccp-state.json")
	state, err := loadCopyState(statePath)
	if err != nil {
		return "", err
	}

	desired := opencodeDesiredCopies(p, nil)
	hasRules := false
	for _, rule := range profileRules(paths, p) {
		data, err := os.ReadFile(rule.Path)
		if err != nil || !ruleMatchesHarness(data, harnessOpencode) {
			continue
		}
		rel := string(config.HubRules) + "/" + rule.Name
		desired[rel] = data
		hasRules = true
	}

	if _, err := syncCopies(renderRoot, state, desired, nil); err != nil {
		return "", err
	}
	if err := saveCopyState(statePath, state); err != nil {
		return "", err
	}

	claudeMdTarget := ""
	claudeMdPath := filepath.Join(p.Path, "CLAUDE.md")
	if _, err := os.Stat(claudeMdPath); err == nil {
		claudeMdTarget = claudeMdPath
	}
	if err := ensureRenderSymlink(filepath.Join(renderRoot, "AGENTS.md"), claudeMdTarget, paths.CcpDir); err != nil {
		return "", err
	}

	skills := ompDesiredLinks(paths, p.Manifest)[config.HubSkills]
	if err := syncRenderSymlinks(filepath.Join(renderRoot, "skills"), skills, paths.CcpDir); err != nil {
		return "", err
	}

	stylePath := filepath.Join(renderRoot, opencodeStyleFile)
	if err := syncDirectStyleFile(stylePath, p, styleOverride); err != nil {
		return "", err
	}
	_, styleErr := os.Stat(stylePath)
	hasStyle := styleErr == nil

	if globalDir := OpencodeConfigDir(); globalDir != "" {
		if err := syncAllowlistLinks(globalDir, renderRoot, opencodeAllowlistEntries); err != nil {
			return "", err
		}
	}

	if err := writeOpencodeRenderConfig(renderRoot, OpencodeConfigDir(), hasRules, hasStyle); err != nil {
		return "", err
	}
	return renderRoot, nil
}

// OpencodeSessionLaunch resolves CLI flags and environment variables for
// running opencode on profile p, isolating via --standalone + OPENCODE_CONFIG_DIR
// whenever a non-global profile, stale global sync, conflicting env, or style
// override is present.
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
	nestedRender := envValue(baseEnv, "OPENCODE_CONFIG_DIR") != "" || envValue(baseEnv, "CCP_RENDER") != ""

	if strings.TrimSpace(styleOverride) == "" &&
		OpencodeSyncedProfile(paths) == p.Name &&
		p.Name == profileActiveGlobalName(paths) &&
		!conflictingCCD &&
		!nestedRender &&
		opencodeGlobalStyleCurrent(paths, p) {
		return nil, []string{"CCP_PROFILE=" + p.Name}, "", nil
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
		"CCP_PROFILE=" + p.Name,
		"CCP_RENDER=" + renderRoot,
	}
	return flags, env, renderRoot, nil
}

func opencodeGlobalStyleCurrent(paths *config.Paths, p *Profile) bool {
	globalDir := OpencodeConfigDir()
	if globalDir == "" {
		return false
	}
	return globalStyleCarrierCurrent(paths, p, carrierGroupOpencode, filepath.Join(globalDir, opencodeStyleFile))
}

func writeOpencodeRenderConfig(renderRoot, globalDir string, hasRules, hasStyle bool) error {
	cfg, err := loadOpencodeUserConfig(globalDir)
	if err != nil {
		return err
	}

	var instructions []string
	if raw, ok := cfg["instructions"].([]any); ok {
		for _, v := range raw {
			s, ok := v.(string)
			if !ok || isOpencodeManagedInstruction(s, renderRoot) {
				continue
			}
			instructions = append(instructions, s)
		}
	}
	if hasRules {
		instructions = append(instructions, filepath.Join(renderRoot, "rules", "*.md"))
	}
	if hasStyle {
		instructions = append(instructions, filepath.Join(renderRoot, opencodeStyleFile))
	}
	instructions = append(instructions, "CLAUDE.md")
	cfg["instructions"] = instructions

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
	return writeRenderFileIfChanged(filepath.Join(renderRoot, "opencode.json"), data, 0600)
}

func isOpencodeManagedInstruction(s, renderRoot string) bool {
	if s == "CLAUDE.md" || s == opencodeStyleFile {
		return true
	}
	if strings.Contains(s, ".claude/rules/") || strings.HasSuffix(s, "/"+opencodeStyleFile) {
		return true
	}
	return strings.HasPrefix(s, renderRoot+string(os.PathSeparator))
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
		clean := stripJSONC(stripBOM(data))
		var cfg map[string]any
		if err := json.Unmarshal(clean, &cfg); err != nil {
			return nil, fmt.Errorf("cannot parse %s: %w", path, err)
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
		return cfg, nil
	}
	return map[string]any{}, nil
}

// stripJSONC removes // line comments, /* */ block comments, and trailing commas
// outside strings so opencode.jsonc parses as standard JSON.
func stripJSONC(src []byte) []byte {
	var noComments []byte
	inString := false
	escaped := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inString {
			noComments = append(noComments, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			noComments = append(noComments, c)
			continue
		}
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' {
					i++
				}
				if i < len(src) {
					noComments = append(noComments, '\n')
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				i++
				continue
			}
		}
		noComments = append(noComments, c)
	}

	// Strip trailing commas before '}' or ']'.
	out := make([]byte, 0, len(noComments))
	inString = false
	escaped = false
	for i := 0; i < len(noComments); i++ {
		c := noComments[i]
		if inString {
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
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
