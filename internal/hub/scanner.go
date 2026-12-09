package hub

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

type Scanner struct{}

func NewScanner() *Scanner { return &Scanner{} }

func (s *Scanner) Scan(hubPath string) (*Hub, error) {
	hub := New(hubPath)
	for _, itemType := range config.AllHubItemTypes() {
		items, err := s.scanItemDir(filepath.Join(hubPath, string(itemType)), itemType)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		hub.Items[itemType] = items
	}
	bundles, err := ListBundles(filepath.Join(hubPath, string(config.HubBundles)))
	if err != nil {
		return nil, err
	}
	hub.Bundles = bundles
	return hub, nil
}

func (s *Scanner) ScanSource(claudeDir string) (*Hub, error) {
	hub := New(claudeDir)
	for _, itemType := range []config.HubItemType{
		config.HubSkills, config.HubAgents, config.HubHooks, config.HubRules, config.HubCommands,
	} {
		items, err := s.scanItemDir(filepath.Join(claudeDir, string(itemType)), itemType)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		hub.Items[itemType] = items
	}
	return hub, nil
}

func (s *Scanner) scanItemDir(dir string, itemType config.HubItemType) ([]Item, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, entry := range entries {
		name := entry.Name()
		if name[0] == '.' {
			continue
		}
		isDir := entry.IsDir()
		if entry.Type()&os.ModeSymlink != 0 {
			if info, err := os.Stat(filepath.Join(dir, name)); err == nil {
				isDir = info.IsDir()
			}
		}
		if itemType == config.HubRules && isDir {
			if subItems, err := s.flattenRuleDir(filepath.Join(dir, name), name); err == nil && len(subItems) > 0 {
				items = append(items, subItems...)
				continue
			}
		}
		item := Item{Name: name, Type: itemType, Path: filepath.Join(dir, name), IsDir: isDir}
		if isDir {
			if source, err := LoadSourceManifest(item.Path); err == nil {
				item.Source = source
			}
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *Scanner) flattenRuleDir(dirPath, groupName string) ([]Item, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, entry := range entries {
		if entry.IsDir() || entry.Name()[0] == '.' || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		items = append(items, Item{
			Name: groupName + "/" + entry.Name(), Type: config.HubRules,
			Path: filepath.Join(dirPath, entry.Name()), IsDir: false,
		})
	}
	return items, nil
}
