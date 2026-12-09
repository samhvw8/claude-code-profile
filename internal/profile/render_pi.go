package profile

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

const harnessPi = "pi"

var piAllowlistEntries = []string{"auth.json", "models.json", "models-store.json", "mcp.json", "settings.json", "extensions", "npm", "pi-subagents"}

var piSubcommands = map[string]bool{
	"install": true, "remove": true, "uninstall": true, "update": true,
	"list": true, "config": true, "auth": true, "mcp": true,
}

var piValueFlags = map[string]bool{
	"provider": true, "model": true, "api-key": true, "system-prompt": true,
	"append-system-prompt": true, "mode": true, "session": true, "session-id": true,
	"fork": true, "session-dir": true, "agent-dir": true, "name": true, "n": true,
	"models": true, "tools": true, "t": true, "exclude-tools": true, "xt": true,
	"thinking": true, "extension": true, "e": true, "skill": true,
	"prompt-template": true, "theme": true, "use-theme": true, "export": true,
	"list-models": true, "tui-mode": true,
}

func RenderPiSession(paths *config.Paths, p *Profile, styleOverride string) (string, error) {
	return renderSession(harnessPi, paths, p, styleOverride, RenderPiSessionAt)
}

func RenderPiSessionAt(paths *config.Paths, p *Profile, styleOverride, renderRoot string) (string, error) {
	return renderWithCache(harnessPi, paths, p, styleOverride, renderRoot, "AGENTS.md", []string{".ccp-state.json"}, func(root string) error {
		_, m, err := FindBuiltinHarness(paths, harnessPi)
		if err != nil {
			return err
		}
		plan, err := buildManifestHarnessPlan(paths, harnessPi, m, p)
		if err != nil {
			return err
		}
		if err := validateHarnessPlan(paths, &plan, false); err != nil {
			return err
		}
		desiredCopies := make(map[string][]byte, len(plan.Copies))
		for rel, content := range plan.Copies {
			desiredCopies[rel] = []byte(content)
		}
		if err := syncRenderCopies(root, desiredCopies); err != nil {
			return err
		}
		linkGroups := map[string]map[string]string{"skills": {}, "prompts": {}}
		for rel, target := range plan.Links {
			dirName := filepath.Dir(filepath.FromSlash(rel))
			if dirName == "." {
				return fmt.Errorf("unexpected top-level pi link %q", rel)
			}
			if linkGroups[dirName] == nil {
				linkGroups[dirName] = map[string]string{}
			}
			linkGroups[dirName][filepath.Base(filepath.FromSlash(rel))] = target
		}
		for sub, desired := range linkGroups {
			if err := syncRenderSymlinks(filepath.Join(root, sub), desired, paths.CcpDir); err != nil {
				return err
			}
		}
		if err := syncDirectStyleFile(filepath.Join(root, "APPEND_SYSTEM.md"), p, styleOverride); err != nil {
			return err
		}
		if globalDir := PiAgentDir(); globalDir != "" {
			if err := syncAllowlistLinks(globalDir, root, piAllowlistEntries); err != nil {
				return err
			}
		}
		return nil
	})
}

func PiSessionLaunch(paths *config.Paths, p *Profile, styleOverride string, userArgs, baseEnv []string) (flags []string, env []string, usedRender string, err error) {
	nestedRender := envValue(baseEnv, "PI_CODING_AGENT_DIR") != "" || envValue(baseEnv, "CCP_RENDER") != ""
	if strings.TrimSpace(styleOverride) == "" && !nestedRender &&
		harnessSyncedProfileFast(paths, harnessPi) == p.Name &&
		globalCarrierCurrent(paths, p, carrierGroupPi, PiAgentDir(), "APPEND_SYSTEM.md") {
		return nil, []string{"CCP_PROFILE=" + p.Name}, "", nil
	}
	renderRoot, err := RenderPiSession(paths, p, styleOverride)
	if err != nil {
		return nil, nil, "", err
	}
	globalDir := PiAgentDir()
	env = []string{"CCP_PROFILE=" + p.Name, "CCP_RENDER=" + renderRoot}
	if piSubcommands[firstPositionalArg(userArgs, piValueFlags)] {
		if !hasCLIFlag(userArgs, "agent-dir") {
			env = append(env, "PI_CODING_AGENT_DIR="+renderRoot)
		}
		if !hasCLIFlag(userArgs, "session-dir") && globalDir != "" {
			env = append(env, "PI_CODING_AGENT_SESSION_DIR="+filepath.Join(globalDir, "sessions"))
		}
		return nil, env, renderRoot, nil
	}
	if !hasCLIFlag(userArgs, "agent-dir") {
		flags = append(flags, "--agent-dir", renderRoot)
	}
	if !hasCLIFlag(userArgs, "session-dir") && globalDir != "" {
		flags = append(flags, "--session-dir", filepath.Join(globalDir, "sessions"))
	}
	return flags, env, renderRoot, nil
}
