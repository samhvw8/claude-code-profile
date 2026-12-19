package config

import (
	"os"
	"path/filepath"
	"strings"
)

type Paths struct {
	HordoDir, ClaudeDir, GlobalClaudeDir, HubDir, ProfilesDir, SharedDir, StoreDir string
}

type HubItemType string

const (
	HubSkills            HubItemType = "skills"
	HubAgents            HubItemType = "agents"
	HubHooks             HubItemType = "hooks"
	HubRules             HubItemType = "rules"
	HubCommands          HubItemType = "commands"
	HubOutputStyles      HubItemType = "output-styles"
	HubSettingsTemplates HubItemType = "settings-templates"
	HubBundles           HubItemType = "bundles" // composite; excluded from AllHubItemTypes
)

func AllHubItemTypes() []HubItemType {
	return []HubItemType{HubSkills, HubAgents, HubHooks, HubRules, HubCommands, HubOutputStyles, HubSettingsTemplates}
}

type DataItemType string

const (
	DataTasks       DataItemType = "tasks"
	DataTodos       DataItemType = "todos"
	DataPasteCache  DataItemType = "paste-cache"
	DataHistory     DataItemType = "history"
	DataFileHistory DataItemType = "file-history"
	DataSessionEnv  DataItemType = "session-env"
	DataProjects    DataItemType = "projects"
	DataPlans       DataItemType = "plans"
)

func AllDataItemTypes() []DataItemType {
	return []DataItemType{DataTasks, DataTodos, DataPasteCache, DataHistory, DataFileHistory, DataSessionEnv, DataProjects, DataPlans}
}

type ShareMode string

const (
	ShareModeShared   ShareMode = "shared"
	ShareModeIsolated ShareMode = "isolated"
)

func DefaultDataConfig() map[DataItemType]ShareMode {
	return map[DataItemType]ShareMode{
		DataTasks: ShareModeShared, DataTodos: ShareModeShared, DataPasteCache: ShareModeShared,
		DataHistory: ShareModeIsolated, DataFileHistory: ShareModeIsolated,
		DataSessionEnv: ShareModeIsolated, DataProjects: ShareModeShared, DataPlans: ShareModeIsolated,
	}
}

type PluginStoreItem string

const (
	PluginStoreMarketplaces       PluginStoreItem = "marketplaces"
	PluginStoreCache              PluginStoreItem = "cache"
	PluginStoreKnownMarketplaces  PluginStoreItem = "known_marketplaces.json"
	PluginStoreInstallCountsCache PluginStoreItem = "install-counts-cache.json"
)

func SharedPluginStoreItems() []PluginStoreItem {
	return []PluginStoreItem{PluginStoreMarketplaces, PluginStoreCache, PluginStoreKnownMarketplaces, PluginStoreInstallCountsCache}
}

// Env returns os.Getenv(primary) when non-empty, falling back to os.Getenv(legacy).
func Env(primary, legacy string) string {
	if v := os.Getenv(primary); v != "" {
		return v
	}
	if legacy != "" {
		return os.Getenv(legacy)
	}
	return ""
}

func ResolvePaths() (*Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	hordoDir := Env("HORDO_DIR", "CCP_DIR")
	if hordoDir == "" {
		hordoDir = filepath.Join(home, ".hordo")
	}
	globalClaudeDir := filepath.Join(home, ".claude")
	claudeDir := os.Getenv("CLAUDE_CONFIG_DIR")
	if claudeDir == "" {
		claudeDir = globalClaudeDir
	}
	return &Paths{
		HordoDir:        hordoDir,
		ClaudeDir:       claudeDir,
		GlobalClaudeDir: globalClaudeDir,
		HubDir:          filepath.Join(hordoDir, "hub"),
		ProfilesDir:     filepath.Join(hordoDir, "profiles"),
		SharedDir:       filepath.Join(hordoDir, "profiles", "shared"),
		StoreDir:        filepath.Join(hordoDir, "store"),
	}, nil
}

func (p *Paths) ProfileDir(name string) string { return filepath.Join(p.ProfilesDir, name) }
func (p *Paths) AccountsDir() string           { return filepath.Join(p.HordoDir, "accounts") }
func (p *Paths) AccountDir(name string) string { return filepath.Join(p.AccountsDir(), name) }
func (p *Paths) HarnessesDir() string          { return filepath.Join(p.HordoDir, "harnesses") }
func (p *Paths) HarnessStateDir() string       { return filepath.Join(p.HordoDir, "state", "harnesses") }
func (p *Paths) RenderRootDir() string         { return filepath.Join(p.HordoDir, "state", "render") }
func (p *Paths) RenderDir(harness, key string) string {
	return filepath.Join(p.RenderRootDir(), harness, key)
}
func (p *Paths) HubItemDir(itemType HubItemType) string {
	return filepath.Join(p.HubDir, string(itemType))
}
func (p *Paths) BundlesDir() string { return filepath.Join(p.HubDir, string(HubBundles)) }
func (p *Paths) BundleDir(name string) string {
	return filepath.Join(p.HubDir, string(HubBundles), name)
}
func (p *Paths) SharedDataDir(dataType DataItemType) string {
	return filepath.Join(p.SharedDir, string(dataType))
}
func (p *Paths) PluginsDir() string   { return filepath.Join(p.HubDir, "plugins") }
func (p *Paths) SourcesDir() string   { return filepath.Join(p.HordoDir, "sources") }
func (p *Paths) RegistryPath() string { return filepath.Join(p.HordoDir, "registry.toml") }
func (p *Paths) SourceDir(sourceID string) string {
	return filepath.Join(p.SourcesDir(), strings.ReplaceAll(sourceID, "/", "--"))
}
func (p *Paths) StorePluginsDir() string { return filepath.Join(p.StoreDir, "plugins") }
func (p *Paths) StorePluginItemPath(item PluginStoreItem) string {
	return filepath.Join(p.StorePluginsDir(), string(item))
}

func (p *Paths) HubItemPath(itemType HubItemType, name string) string {
	if itemType == HubSettingsTemplates {
		return filepath.Join(p.HubDir, string(itemType), name, "settings.json")
	}
	return filepath.Join(p.HubDir, string(itemType), name)
}

func (p *Paths) IsInitialized() bool {
	info, err := os.Stat(p.HubDir)
	return err == nil && info.IsDir()
}

func (p *Paths) ClaudeDirExistsAsDir() bool {
	info, err := os.Lstat(p.ClaudeDir)
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}

func (p *Paths) ClaudeDirIsSymlink() bool {
	info, err := os.Lstat(p.ClaudeDir)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func ToPortablePath(absPath string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return absPath
	}
	home = filepath.Clean(home)
	if home == string(filepath.Separator) {
		return absPath
	}
	if absPath == home {
		return "$HOME"
	}
	if strings.HasPrefix(absPath, home+string(filepath.Separator)) {
		return "$HOME" + absPath[len(home):]
	}
	return absPath
}
