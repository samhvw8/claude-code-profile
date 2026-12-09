package profile

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

// SyncLinks reconciles a profile's hub item symlinks with its manifest.
func SyncLinks(paths *config.Paths, p *Profile, logf func(format string, args ...any)) error {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	symMgr := p.symMgr
	if symMgr == nil {
		symMgr = NewManager(paths).symMgr
	}
	if err := checkProfileItemDirs(p.Path); err != nil {
		return err
	}

	for _, itemType := range config.AllHubItemTypes() {
		itemDir := filepath.Join(p.Path, string(itemType))
		if err := os.MkdirAll(itemDir, 0755); err != nil {
			return fmt.Errorf("failed to create %s directory: %w", itemType, err)
		}

		expected := BundleMemberLinks(paths, p.Manifest, itemType)
		for _, name := range p.Manifest.GetHubItems(itemType) {
			expected[ruleLinkName(itemType, name)] = paths.HubItemPath(itemType, name)
		}
		if itemType == config.HubRules {
			for linkName, target := range expected {
				if !ruleFileMatchesHarness(target, "claude") {
					delete(expected, linkName)
				}
			}
		}

		entries, err := os.ReadDir(itemDir)
		if err != nil {
			return fmt.Errorf("failed to read %s directory: %w", itemType, err)
		}
		for _, entry := range entries {
			if _, ok := expected[entry.Name()]; ok {
				continue
			}
			linkPath := filepath.Join(itemDir, entry.Name())
			if !ccpMayRemove(paths, itemType, linkPath) {
				logf("  Keeping %s: %s (not a hub link — link the style through ccp to manage it)\n", itemType, entry.Name())
				continue
			}
			if isLink, _ := symMgr.IsSymlink(linkPath); isLink {
				logf("  Removing unlinked %s: %s\n", itemType, entry.Name())
				_ = os.Remove(linkPath)
			}
		}

		for linkName, target := range expected {
			linkPath := filepath.Join(itemDir, linkName)
			if _, err := os.Stat(target); err != nil {
				logf("  Warning: hub item not found: %s/%s\n", itemType, linkName)
				continue
			}
			if isLink, _ := symMgr.IsSymlink(linkPath); isLink {
				if ok, _ := symMgr.Validate(linkPath, target); ok {
					continue
				}
				_ = os.Remove(linkPath)
			}
			logf("  Linking %s: %s\n", itemType, linkName)
			if err := symMgr.Create(linkPath, target); err != nil {
				logf("  Warning: failed to create symlink for %s/%s: %v\n", itemType, linkName, err)
			}
		}
	}
	return nil
}

func profileItemDir(profilePath string, itemType config.HubItemType) (string, error) {
	dir := filepath.Join(profilePath, string(itemType))
	if info, err := os.Lstat(dir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%s is a symlink, not a directory ccp manages: remove it (the link only, not its target), then run 'ccp profile sync %s'",
			dir, filepath.Base(profilePath))
	}
	return dir, nil
}

func checkProfileItemDirs(profilePath string) error {
	for _, itemType := range config.AllHubItemTypes() {
		if _, err := profileItemDir(profilePath, itemType); err != nil {
			return err
		}
	}
	return nil
}

func ccpMayRemove(paths *config.Paths, itemType config.HubItemType, path string) bool {
	return itemType != config.HubOutputStyles || isHubLink(paths, path)
}

func isHubLink(paths *config.Paths, path string) bool {
	return symlink.PointsInto(path, paths.HubDir)
}
