package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/samhvw8/harness-ordo/internal/config"
)

var agyAllowlistEntries = []string{"mcp_config.json", "hooks.json", "hooks"}

func RenderAgySession(paths *config.Paths, p *Profile, styleOverride string) (string, error) {
	return renderSessionStage(HarnessAgy, paths, p, styleOverride, renderAgySessionStage)
}

func RenderAgySessionAt(paths *config.Paths, p *Profile, styleOverride, renderRoot string) (string, error) {
	return renderAgySessionStage(paths, p, styleOverride, renderRoot, renderRoot)
}

func renderAgySessionStage(paths *config.Paths, p *Profile, styleOverride, renderRoot, finalRoot string) (string, error) {
	if finalRoot == "" {
		finalRoot = renderRoot
	} else if abs, err := filepath.Abs(finalRoot); err == nil {
		finalRoot = abs
	}
	return renderWithCache(HarnessAgy, paths, p, styleOverride, renderRoot, filepath.Join("config", "AGENTS.md"), []string{".ccp-state.json", "config"}, func(root string) error {
		configDir := filepath.Join(root, "config")
		pluginsDir := filepath.Join(configDir, "plugins")
		if err := os.MkdirAll(pluginsDir, 0o700); err != nil {
			return err
		}
		if globalDir := AgyConfigDir(); globalDir != "" {
			if err := syncAllowlistLinks(globalDir, configDir, agyAllowlistEntries); err != nil {
				return err
			}
			if err := syncAgyUserPlugins(filepath.Join(globalDir, "plugins"), pluginsDir, agyManagedPlugins(paths)); err != nil {
				return err
			}
		}
		_, err := agySyncTo(paths, p, configDir, filepath.Join(finalRoot, "config"), filepath.Join(root, ".ccp-state.json"), styleOverride, true)
		return err
	})
}

func syncAgyUserPlugins(globalPluginsDir, renderPluginsDir string, managed map[string]bool) error {
	var userPlugins []string
	if entries, err := os.ReadDir(globalPluginsDir); err == nil {
		for _, e := range entries {
			if !managed[e.Name()] && !strings.HasPrefix(e.Name(), ".") {
				userPlugins = append(userPlugins, e.Name())
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := syncAllowlistLinks(globalPluginsDir, renderPluginsDir, userPlugins); err != nil {
		return err
	}
	wanted := make(map[string]bool, len(userPlugins))
	for _, name := range userPlugins {
		wanted[name] = true
	}
	existing, err := os.ReadDir(renderPluginsDir)
	if err != nil {
		return err
	}
	for _, e := range existing {
		if name := e.Name(); !wanted[name] {
			p := filepath.Join(renderPluginsDir, name)
			if info, lerr := os.Lstat(p); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
				if err := os.Remove(p); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func AgySessionLaunch(paths *config.Paths, p *Profile, account, styleOverride, settingsPath string, userArgs []string) (flags []string, env []string, usedRender string, err error) {
	if account != "" {
		if hasCLIFlag(userArgs, "app_data_dir", "app-data-dir") {
			return nil, nil, "", fmt.Errorf("do not pass --app_data_dir with --account; hordo sets it for account %q", account)
		}
		if hasCLIFlag(userArgs, "settings") {
			return nil, nil, "", fmt.Errorf("do not pass --settings with --account; hordo passes the main agy settings for account %q (put the keys in ~/.gemini/antigravity-cli/settings.json)", account)
		}
	}

	if p == nil {
		if strings.TrimSpace(styleOverride) != "" {
			return nil, nil, "", fmt.Errorf("--style requires a profile")
		}
		if account == "" {
			return nil, nil, "", nil
		}
		flagArg, launchEnv := AgyLaunch(account)
		flags = []string{flagArg}
		if settingsPath != "" {
			flags = append(flags, "--settings="+settingsPath)
		}
		return flags, launchEnv, "", nil
	}

	if strings.TrimSpace(styleOverride) == "" && AgySyncedProfile(paths) == p.Name &&
		globalCarrierCurrent(paths, p, carrierGroupAgy, AgyConfigDir(), "GEMINI.md") {
		env = []string{"HORDO_PROFILE=" + p.Name}
		if account != "" {
			flagArg, launchEnv := AgyLaunch(account)
			flags = append(flags, flagArg)
			if settingsPath != "" {
				flags = append(flags, "--settings="+settingsPath)
			}
			env = append(env, launchEnv...)
		}
		return flags, env, "", nil
	}

	if hasCLIFlag(userArgs, "gemini_dir", "gemini-dir") {
		return nil, nil, "", fmt.Errorf("do not pass --gemini_dir when hordo isolates profile %q", p.Name)
	}
	if hasCLIFlag(userArgs, "app_data_dir", "app-data-dir") {
		return nil, nil, "", fmt.Errorf("do not pass --app_data_dir when hordo isolates profile %q", p.Name)
	}

	renderRoot, err := RenderAgySession(paths, p, styleOverride)
	if err != nil {
		return nil, nil, "", err
	}
	var targetAppData string
	if account != "" {
		targetAppData, err = AgyAccountDataDir(account)
	} else {
		targetAppData, err = AgyMainDataDir()
	}
	if err != nil {
		return nil, nil, "", err
	}
	relAppData, err := filepath.Rel(resolveDeepestPath(renderRoot), resolveDeepestPath(absClean(targetAppData)))
	if err != nil {
		return nil, nil, "", err
	}

	flags = []string{"--gemini_dir=" + renderRoot, "--app_data_dir=" + relAppData}
	env = []string{"HORDO_PROFILE=" + p.Name, "HORDO_RENDER=" + renderRoot}
	if account != "" {
		if settingsPath != "" {
			flags = append(flags, "--settings="+settingsPath)
		}
		_, launchEnv := AgyLaunch(account)
		env = append(env, launchEnv...)
	}
	return flags, env, renderRoot, nil
}
