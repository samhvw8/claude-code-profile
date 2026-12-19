package cmd

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/migration"
	"github.com/samhvw8/harness-ordo/internal/profile"
)

var hordoHarnessEnvVars = map[string]string{
	profile.HarnessAgy:   "HORDO_AGY_PROFILE",
	profile.HarnessCodex: "HORDO_CODEX_PROFILE",
	"opencode":           "HORDO_OPENCODE_PROFILE",
	"omp":                "HORDO_OMP_PROFILE",
	"pi":                 "HORDO_PI_PROFILE",
}

func harnessProfileEnvVar(h string) string {
	return hordoHarnessEnvVars[strings.ToLower(strings.TrimSpace(h))]
}

func legacyHarnessProfileEnvVar(h string) string {
	return profile.HarnessProfileEnvVar(h)
}

func resolveHarnessEnvOverride(h string) (varName, val string) {
	if primary := harnessProfileEnvVar(h); primary != "" {
		if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
			return primary, v
		}
	}
	if legacy := legacyHarnessProfileEnvVar(h); legacy != "" {
		if v := strings.TrimSpace(os.Getenv(legacy)); v != "" {
			return legacy, v
		}
	}
	return "", ""
}

func isBypassActive() bool {
	return strings.TrimSpace(config.Env("HORDO_BYPASS", "CCP_BYPASS")) != ""
}

func hasLegacyCcpHub(paths *config.Paths) bool {
	legacy := migration.LegacyCcpDir(paths)
	if legacy == "" || filepath.Clean(legacy) == filepath.Clean(paths.HordoDir) {
		return false
	}
	return migration.LegacyCcpExists(legacy)
}

func requireInitPaths() (*config.Paths, error) {
	paths, err := config.ResolvePaths()
	if err != nil {
		return nil, err
	}
	if !paths.IsInitialized() {
		if hasLegacyCcpHub(paths) {
			return nil, fmt.Errorf("hordo is not initialized, but legacy %s was found; run 'hordo migrate --dry-run' then 'hordo migrate' to upgrade, or 'hordo init' first", migration.LegacyCcpDir(paths))
		}
		return nil, fmt.Errorf("hordo is not initialized; run 'hordo init' first")
	}
	return paths, nil
}

func requireProfileManager() (*config.Paths, *profile.Manager, error) {
	paths, err := requireInitPaths()
	if err != nil {
		return nil, nil, err
	}
	return paths, profile.NewManager(paths), nil
}

func gitHeadCommit(repoDir string) string {
	out, err := exec.Command("git", "-C", repoDir, "rev-parse", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func findProfilesUsingItem(paths *config.Paths, itemType config.HubItemType, itemName string) ([]string, error) {
	entries, err := os.ReadDir(paths.ProfilesDir)
	if err != nil {
		return nil, err
	}

	var usedBy []string
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "shared" {
			continue
		}
		manifest, err := profile.LoadManifest(profile.ManifestPath(filepath.Join(paths.ProfilesDir, entry.Name())))
		if err != nil {
			continue
		}
		if slices.Contains(manifest.GetHubItems(itemType), itemName) {
			usedBy = append(usedBy, entry.Name())
		}
	}
	return usedBy, nil
}

func confirmPrompt(prompt string) (bool, error) {
	fmt.Print(prompt)
	input, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	ans := strings.TrimSpace(strings.ToLower(input))
	return ans == "y" || ans == "yes", nil
}

func encodeJSONStdout(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
