package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

var agyAllowlistEntries = []string{"mcp_config.json", "hooks.json", "hooks"}

// RenderAgySession renders a self-contained agy --gemini_dir for profile p
// (with an optional output style override) under ~/.ccp/state/render/agy/<key>.
func RenderAgySession(paths *config.Paths, p *Profile, styleOverride string) (string, error) {
	key, canonicalOverride, err := resolveRenderStyleKey(p, styleOverride)
	if err != nil {
		return "", err
	}
	return RenderAgySessionAt(paths, p, canonicalOverride, paths.RenderDir(HarnessAgy, key))
}

// RenderAgySessionAt renders an isolated agy --gemini_dir into renderRoot.
func RenderAgySessionAt(paths *config.Paths, p *Profile, styleOverride, renderRoot string) (string, error) {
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
	configDir := filepath.Join(renderRoot, "config")
	pluginsDir := filepath.Join(configDir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0700); err != nil {
		return "", err
	}

	if globalDir := AgyConfigDir(); globalDir != "" {
		if err := syncAllowlistLinks(globalDir, configDir, agyAllowlistEntries); err != nil {
			return "", err
		}
		if err := syncAgyUserPlugins(filepath.Join(globalDir, "plugins"), pluginsDir); err != nil {
			return "", err
		}
	}

	statePath := filepath.Join(renderRoot, ".ccp-state.json")
	if _, err := agySyncTo(paths, p, configDir, statePath, styleOverride, true); err != nil {
		return "", err
	}
	return renderRoot, nil
}

// syncAgyUserPlugins symlinks non-ccp user plugins from globalPluginsDir into
// renderPluginsDir and prunes stale plugin symlinks that disappeared globally.
func syncAgyUserPlugins(globalPluginsDir, renderPluginsDir string) error {
	var userPlugins []string
	if entries, err := os.ReadDir(globalPluginsDir); err == nil {
		for _, e := range entries {
			if e.Name() == "ccp" || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			userPlugins = append(userPlugins, e.Name())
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
		name := e.Name()
		if name == "ccp" || wanted[name] {
			continue
		}
		p := filepath.Join(renderPluginsDir, name)
		if info, lerr := os.Lstat(p); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			if err := os.Remove(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// AgySessionLaunch resolves CLI flags and environment variables for running agy
// on profile p (with optional account, output style override, and account
// session settings file). It uses the global config directly when it already
// matches p and no style override is set, and otherwise renders an isolated
// --gemini_dir session folder.
func AgySessionLaunch(paths *config.Paths, p *Profile, account, styleOverride, settingsPath string, userArgs []string) (flags []string, env []string, usedRender string, err error) {
	if account != "" {
		if hasCLIFlag(userArgs, "app_data_dir", "app-data-dir") {
			return nil, nil, "", fmt.Errorf("do not pass --app_data_dir with --account; ccp sets it for account %q", account)
		}
		if hasCLIFlag(userArgs, "settings") {
			return nil, nil, "", fmt.Errorf("do not pass --settings with --account; ccp passes the main agy settings for account %q (put the keys in ~/.gemini/antigravity-cli/settings.json)", account)
		}
	}

	if strings.TrimSpace(styleOverride) == "" && AgySyncedProfile(paths) == p.Name && agyGlobalStyleCurrent(paths, p) {
		env = []string{"CCP_PROFILE=" + p.Name}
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
		return nil, nil, "", fmt.Errorf("do not pass --gemini_dir when ccp isolates profile %q", p.Name)
	}
	if hasCLIFlag(userArgs, "app_data_dir", "app-data-dir") {
		return nil, nil, "", fmt.Errorf("do not pass --app_data_dir when ccp isolates profile %q", p.Name)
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
	if abs, absErr := filepath.Abs(targetAppData); absErr == nil {
		targetAppData = abs
	}
	realRender := symlink.RealPath(renderRoot)
	realTarget := symlink.RealPath(targetAppData)
	relAppData, err := filepath.Rel(realRender, realTarget)
	if err != nil {
		return nil, nil, "", err
	}

	flags = []string{
		"--gemini_dir=" + renderRoot,
		"--app_data_dir=" + relAppData,
	}
	env = []string{
		"CCP_PROFILE=" + p.Name,
		"CCP_RENDER=" + renderRoot,
	}
	if account != "" {
		if settingsPath != "" {
			flags = append(flags, "--settings="+settingsPath)
		}
		_, launchEnv := AgyLaunch(account)
		env = append(env, launchEnv...)
	}
	return flags, env, renderRoot, nil
}

func agyGlobalStyleCurrent(paths *config.Paths, p *Profile) bool {
	globalDir := AgyConfigDir()
	if globalDir == "" {
		return false
	}
	return globalStyleCarrierCurrent(paths, p, carrierGroupAgy, filepath.Join(globalDir, "GEMINI.md"))
}
