package source

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"gopkg.in/yaml.v3"
)

type Installer struct {
	paths    *config.Paths
	registry *Registry
}

func NewInstaller(paths *config.Paths, registry *Registry) *Installer {
	return &Installer{paths: paths, registry: registry}
}

type pluginJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
	Skills      any    `json:"skills"`
	Commands    any    `json:"commands"`
	Agents      any    `json:"agents"`
	Hooks       any    `json:"hooks"`
}

type marketplaceJSON struct {
	Plugins []struct {
		Name   string `json:"name"`
		Source string `json:"source"`
	} `json:"plugins"`
}

var (
	claudeDirs      = []string{".claude"}
	harnessDirs     = []string{".agents", ".codex"}
	validExtensions = []string{".md", ".yaml", ".yml", ".json", ".toml"}
)

// Install places items from a source into the hub.
func (i *Installer) Install(sourceID string, items []string, mode InstallMode) ([]string, error) {
	if _, err := i.registry.GetSource(sourceID); err != nil {
		return nil, err
	}
	sourceDir := i.paths.SourceDir(sourceID)
	if _, err := os.Stat(sourceDir); err != nil {
		return nil, &SourceError{Op: "install", Source: sourceID, Err: fmt.Errorf("source not downloaded: %s", sourceDir)}
	}

	var installed []string
	for _, item := range items {
		if mode == Clone && validItem(item) && i.tracks(sourceID, item) {
			dstPath := filepath.Join(i.paths.HubDir, filepath.FromSlash(item))
			if _, err := os.Lstat(dstPath); err == nil && !i.IsShadow(dstPath) {
				if err := i.registry.RemoveInstalled(sourceID, item); err != nil {
					return installed, err
				}
				installed = append(installed, item)
				continue
			}
		}

		srcPath, dstItem, err := i.resolveItemPaths(sourceDir, item)
		if err != nil {
			found, findErr := i.resolveInstalled(sourceDir, item)
			if findErr != nil {
				return installed, &SourceError{Op: "install", Source: sourceID, Err: err}
			}
			srcPath, dstItem = found, item
		}
		if _, err := os.Stat(srcPath); err != nil {
			return installed, &SourceError{Op: "install", Source: sourceID, Err: fmt.Errorf("item not found: %s", item)}
		}
		if !validItem(dstItem) {
			return installed, &SourceError{Op: "install", Source: sourceID, Err: fmt.Errorf("invalid item format: %s", dstItem)}
		}
		dstPath := filepath.Join(i.paths.HubDir, filepath.FromSlash(dstItem))
		if err := i.place(sourceID, sourceDir, srcPath, dstItem, dstPath, mode); err != nil {
			return installed, err
		}
		installed = append(installed, dstItem)
	}
	return installed, nil
}

func (i *Installer) place(sourceID, sourceDir, srcPath, dstItem, dstPath string, mode InstallMode) error {
	if info, err := os.Lstat(dstPath); err == nil {
		_, statErr := os.Stat(dstPath)
		isLink := info.Mode()&os.ModeSymlink != 0
		switch {
		case mode == Clone && statErr == nil && i.IsShadow(dstPath):
			if err := i.cloneShadow(sourceID, sourceDir, dstItem, dstPath); err != nil {
				return &SourceError{Op: "clone", Source: sourceID, Err: err}
			}
			return nil
		case mode == Clone && !i.IsShadow(dstPath) && i.tracks(sourceID, dstItem):
			return i.registry.RemoveInstalled(sourceID, dstItem)
		case isLink && statErr != nil && i.IsShadow(dstPath):
			if err := os.Remove(dstPath); err != nil {
				return &SourceError{Op: "install", Source: sourceID, Err: err}
			}
		default:
			return &SourceError{Op: "install", Source: sourceID, Err: fmt.Errorf("item already exists: %s", dstItem)}
		}
	}

	if mode == Clone {
		if err := i.checkContained(srcPath); err != nil {
			return &SourceError{Op: "install", Source: sourceID, Err: err}
		}
		if err := CopyTree(srcPath, dstPath); err != nil {
			return &SourceError{Op: "install", Source: sourceID, Err: err}
		}
		return nil
	}
	if err := i.linkShadow(srcPath, dstPath); err != nil {
		return &SourceError{Op: "install", Source: sourceID, Err: err}
	}
	if err := i.registry.AddInstalled(sourceID, dstItem); err != nil {
		_ = os.Remove(dstPath)
		return err
	}
	return nil
}

// InstallPath installs a single skill from an explicit directory within the source.
func (i *Installer) InstallPath(sourceID, relDir string, mode InstallMode) (string, error) {
	sourceDir := i.paths.SourceDir(sourceID)
	skillDir := sourceDir
	if relDir != "" && relDir != "." {
		skillDir = filepath.Join(sourceDir, filepath.FromSlash(relDir))
	}
	name := rootSkillName(skillDir)
	if name == "" {
		return "", &SourceError{Op: "install", Source: sourceID, Err: fmt.Errorf("no SKILL.md found at %q", relDir)}
	}
	dstItem := "skills/" + name
	dstPath := filepath.Join(i.paths.HubDir, "skills", name)
	if err := i.place(sourceID, sourceDir, skillDir, dstItem, dstPath, mode); err != nil {
		return "", err
	}
	return dstItem, nil
}

func (i *Installer) tracks(sourceID, item string) bool {
	src, err := i.registry.GetSource(sourceID)
	return err == nil && slices.Contains(src.Installed, item)
}

func (i *Installer) tryFileExtensions(baseDir, itemType, itemName string) (string, string) {
	for _, e := range validExtensions {
		candidate := filepath.Join(baseDir, itemType, itemName+e)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, e
		}
	}
	return "", ""
}

func formatPluginDstItem(pluginName, itemType, itemName, ext string) string {
	if itemName == pluginName {
		return fmt.Sprintf("%s/%s%s", itemType, itemName, ext)
	}
	return fmt.Sprintf("%s/%s-%s%s", itemType, pluginName, itemName, ext)
}

func (i *Installer) resolveItemPaths(sourceDir, item string) (srcPath, dstItem string, err error) {
	parts := strings.Split(item, "/")
	if len(parts) == 2 {
		itemType, itemName := parts[0], parts[1]
		for _, sub := range append([]string{""}, append(claudeDirs, harnessDirs...)...) {
			base := sourceDir
			if sub != "" {
				base = filepath.Join(sourceDir, sub)
			}
			candidate := filepath.Join(base, itemType, itemName)
			if _, statErr := os.Stat(candidate); statErr == nil {
				return candidate, item, nil
			}
			if fp, ext := i.tryFileExtensions(base, itemType, itemName); fp != "" {
				return fp, fmt.Sprintf("%s/%s%s", itemType, itemName, ext), nil
			}
		}
		if found := i.findInMarketplace(sourceDir, itemType, itemName); found != "" {
			return found, item, nil
		}
		if itemType == "skills" && rootSkillName(sourceDir) == itemName {
			return sourceDir, item, nil
		}
		return "", "", fmt.Errorf("item not found: %s (checked %s/)", item, itemType)
	}

	if len(parts) == 4 && (parts[0] == "plugins" || parts[0] == "external_plugins") {
		pluginName, itemType, itemName := parts[1], parts[2], parts[3]
		baseDir := filepath.Join(sourceDir, parts[0], pluginName)
		candidate := filepath.Join(baseDir, itemType, itemName)
		if _, statErr := os.Stat(candidate); statErr == nil {
			return candidate, formatPluginDstItem(pluginName, itemType, itemName, ""), nil
		}
		if fp, ext := i.tryFileExtensions(baseDir, itemType, itemName); fp != "" {
			return fp, formatPluginDstItem(pluginName, itemType, itemName, ext), nil
		}
		return candidate, formatPluginDstItem(pluginName, itemType, itemName, ""), nil
	}

	if len(parts) == 3 && slices.Contains(append(claudeDirs, harnessDirs...), parts[0]) {
		plain := parts[1] + "/" + parts[2]
		if !validItem(plain) {
			return "", "", fmt.Errorf("invalid item format: %s", item)
		}
		if srcPath, dstItem, err = i.resolveItemPaths(sourceDir, plain); err != nil {
			return
		}
		want := filepath.Join(sourceDir, parts[0], parts[1])
		if filepath.Dir(srcPath) != want {
			rel, _ := filepath.Rel(sourceDir, srcPath)
			err = fmt.Errorf("%s: installed items are found again by hub name, and %s resolves to %s; install %s to get that one",
				item, plain, filepath.ToSlash(rel), plain)
		}
		return
	}

	return "", "", fmt.Errorf("invalid item format: %s", item)
}

func (i *Installer) InstallToDir(sourceID string, items []string, targetDir string, allowedTypes map[string]bool) ([]string, error) {
	if _, err := i.registry.GetSource(sourceID); err != nil {
		return nil, err
	}
	sourceDir := i.paths.SourceDir(sourceID)
	if _, err := os.Stat(sourceDir); err != nil {
		return nil, &SourceError{Op: "install", Source: sourceID, Err: fmt.Errorf("source not downloaded: %s", sourceDir)}
	}
	var installed []string
	for _, item := range items {
		srcPath, dstItem, err := i.resolveItemPaths(sourceDir, item)
		if err != nil {
			return installed, &SourceError{Op: "install", Source: sourceID, Err: err}
		}
		if _, err := os.Stat(srcPath); err != nil {
			return installed, &SourceError{Op: "install", Source: sourceID, Err: fmt.Errorf("item not found: %s", item)}
		}
		itemType, itemName, ok := strings.Cut(dstItem, "/")
		if !ok {
			return installed, &SourceError{Op: "install", Source: sourceID, Err: fmt.Errorf("invalid item format: %s", dstItem)}
		}
		if allowedTypes != nil && !allowedTypes[itemType] {
			return installed, &SourceError{Op: "install", Source: sourceID, Err: fmt.Errorf("type not allowed for project install: %s", itemType)}
		}
		dstPath := filepath.Join(targetDir, itemType, itemName)
		if _, err := os.Stat(dstPath); err == nil {
			if err := os.RemoveAll(dstPath); err != nil {
				return installed, &SourceError{Op: "install", Source: sourceID, Err: err}
			}
		}
		if err := CopyTree(srcPath, dstPath); err != nil {
			return installed, &SourceError{Op: "install", Source: sourceID, Err: err}
		}
		installed = append(installed, dstItem)
	}
	return installed, nil
}

func (i *Installer) Uninstall(items []string) error {
	for _, item := range items {
		itemType, itemName, ok := strings.Cut(item, "/")
		if !ok {
			return &SourceError{Op: "uninstall", Err: fmt.Errorf("invalid item: %s", item)}
		}
		if err := os.RemoveAll(filepath.Join(i.paths.HubDir, itemType, itemName)); err != nil && !os.IsNotExist(err) {
			return &SourceError{Op: "uninstall", Err: err}
		}
		if entry := i.registry.FindSourceByItem(item); entry != nil {
			_ = i.registry.RemoveInstalled(entry.ID, item)
		}
	}
	return nil
}

func (i *Installer) DiscoverItems(sourceDir string) []string {
	var items []string
	seen := make(map[string]bool)
	itemTypes := []string{"skills", "agents", "commands", "rules", "hooks", "settings-templates"}
	addItem := func(item string) {
		if !seen[item] {
			seen[item] = true
			items = append(items, item)
		}
	}

	for _, itemType := range itemTypes {
		i.scanItemDir(filepath.Join(sourceDir, itemType), itemType, addItem)
	}
	if name := rootSkillName(sourceDir); name != "" {
		addItem("skills/" + name)
	}
	for _, sub := range append(claudeDirs, harnessDirs...) {
		for _, itemType := range itemTypes {
			i.scanItemDir(filepath.Join(sourceDir, sub, itemType), itemType, addItem)
		}
	}
	for _, metaDir := range []string{".claude-plugin", ".codex-plugin"} {
		if data, err := os.ReadFile(filepath.Join(sourceDir, metaDir, "plugin.json")); err == nil {
			i.discoverFromPluginJSON(sourceDir, data, itemTypes, addItem)
		}
		if data, err := os.ReadFile(filepath.Join(sourceDir, metaDir, "marketplace.json")); err == nil {
			i.discoverFromMarketplace(sourceDir, data, itemTypes, addItem)
		}
	}
	for _, pluginDir := range []string{"plugins", "external_plugins"} {
		plugins, err := os.ReadDir(filepath.Join(sourceDir, pluginDir))
		if err != nil {
			continue
		}
		for _, plugin := range plugins {
			if !plugin.IsDir() {
				continue
			}
			for _, itemType := range itemTypes {
				entries, err := os.ReadDir(filepath.Join(sourceDir, pluginDir, plugin.Name(), itemType))
				if err != nil {
					continue
				}
				for _, entry := range entries {
					if entry.IsDir() {
						addItem(fmt.Sprintf("%s/%s/%s/%s", pluginDir, plugin.Name(), itemType, entry.Name()))
					} else if isValidItemFile(entry.Name()) {
						name := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
						addItem(fmt.Sprintf("%s/%s/%s/%s", pluginDir, plugin.Name(), itemType, name))
					}
				}
			}
		}
	}
	return items
}

func (i *Installer) scanItemDir(typeDir, itemType string, addItem func(string)) {
	entries, err := os.ReadDir(typeDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			addItem(itemType + "/" + entry.Name())
		} else if isValidItemFile(entry.Name()) {
			addItem(itemType + "/" + strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())))
		}
	}
}

func isValidItemFile(name string) bool {
	return !strings.HasPrefix(name, ".") && slices.Contains(validExtensions, strings.ToLower(filepath.Ext(name)))
}

func rootSkillName(sourceDir string) string {
	data, err := os.ReadFile(filepath.Join(sourceDir, "SKILL.md"))
	if err != nil {
		return ""
	}
	if name := parseFrontmatterName(data); name != "" {
		return name
	}
	return filepath.Base(sourceDir)
}

func parseFrontmatterName(data []byte) string {
	content := string(data)
	if !strings.HasPrefix(content, "---") {
		return ""
	}
	front, _, found := strings.Cut(content[len("---"):], "\n---")
	if !found {
		return ""
	}
	var fm struct {
		Name string `yaml:"name"`
	}
	if yaml.Unmarshal([]byte(front), &fm) != nil {
		return ""
	}
	return strings.TrimSpace(fm.Name)
}

func (i *Installer) discoverFromPluginJSON(sourceDir string, data []byte, _ []string, addItem func(string)) {
	var plugin pluginJSON
	if json.Unmarshal(data, &plugin) != nil {
		return
	}
	for itemType, pathVal := range map[string]any{"skills": plugin.Skills, "commands": plugin.Commands, "agents": plugin.Agents} {
		if pathVal == nil {
			continue
		}
		var paths []string
		switch v := pathVal.(type) {
		case string:
			paths = []string{v}
		case []any:
			for _, p := range v {
				if s, ok := p.(string); ok {
					paths = append(paths, s)
				}
			}
		}
		for _, p := range paths {
			p = strings.TrimPrefix(p, "./")
			fullPath := filepath.Join(sourceDir, p)
			info, err := os.Stat(fullPath)
			if err != nil {
				continue
			}
			if info.IsDir() {
				i.scanItemDir(fullPath, itemType, addItem)
			} else if strings.HasSuffix(p, ".md") {
				addItem(itemType + "/" + strings.TrimSuffix(filepath.Base(p), ".md"))
			}
		}
	}
}

func (i *Installer) discoverFromMarketplace(sourceDir string, data []byte, itemTypes []string, addItem func(string)) {
	var marketplace marketplaceJSON
	if json.Unmarshal(data, &marketplace) != nil {
		return
	}
	for _, plugin := range marketplace.Plugins {
		if plugin.Source == "" {
			continue
		}
		pluginDir := filepath.Join(sourceDir, strings.TrimPrefix(plugin.Source, "./"))
		for _, itemType := range itemTypes {
			i.scanItemDir(filepath.Join(pluginDir, itemType), itemType, addItem)
		}
		if pData, err := os.ReadFile(filepath.Join(pluginDir, ".claude-plugin", "plugin.json")); err == nil {
			i.discoverFromPluginJSON(pluginDir, pData, itemTypes, addItem)
		}
	}
}

func (i *Installer) findInMarketplace(sourceDir, itemType, itemName string) string {
	for _, metaDir := range []string{".claude-plugin", ".codex-plugin"} {
		data, err := os.ReadFile(filepath.Join(sourceDir, metaDir, "marketplace.json"))
		if err != nil {
			continue
		}
		var marketplace marketplaceJSON
		if json.Unmarshal(data, &marketplace) != nil {
			continue
		}
		for _, plugin := range marketplace.Plugins {
			if plugin.Source == "" {
				continue
			}
			candidate := filepath.Join(sourceDir, strings.TrimPrefix(plugin.Source, "./"), itemType, itemName)
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
	}
	return ""
}

func CopyTree(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return CopyDir(src, dst)
	}
	return CopyFileItem(src, dst)
}

func CopyDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == ".git" {
			continue
		}
		srcPath, dstPath := filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())
		info, err := os.Stat(srcPath)
		if err != nil {
			return err
		}
		if info.IsDir() {
			err = CopyDir(srcPath, dstPath)
		} else if info.Mode().IsRegular() {
			err = CopyFileItem(srcPath, dstPath)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func CopyFileItem(src, dst string) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()
	srcInfo, err := srcFile.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	dstFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, srcInfo.Mode())
	if err != nil {
		return err
	}
	defer dstFile.Close()
	_, err = io.Copy(dstFile, srcFile)
	return err
}
