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

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func requireInitPaths() (*config.Paths, error) {
	paths, err := config.ResolvePaths()
	if err != nil {
		return nil, err
	}
	if !paths.IsInitialized() {
		return nil, fmt.Errorf("ccp is not initialized; run 'ccp init' first")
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
