package config

import (
	"os"
	"path/filepath"
	"strings"
)

// Paths holds all resolved paths for ccp operations
type Paths struct {
	CcpDir          string // ~/.ccp (ccp data directory)
	ClaudeDir       string // ~/.claude or $CLAUDE_CONFIG_DIR (may be project-specific)
	GlobalClaudeDir string // ~/.claude (always the global path, ignores CLAUDE_CONFIG_DIR)
	HubDir          string // ~/.ccp/hub
	ProfilesDir     string // ~/.ccp/profiles
	SharedDir       string // ~/.ccp/profiles/shared
	StoreDir        string // ~/.ccp/store (shared downloadable resources)
}

// HubItemType represents the type of item in the hub
type HubItemType string

const (
	HubSkills            HubItemType = "skills"
	HubAgents            HubItemType = "agents"
	HubHooks             HubItemType = "hooks"
	HubRules             HubItemType = "rules"
	HubCommands          HubItemType = "commands"
	HubOutputStyles      HubItemType = "output-styles"
	HubSettingsTemplates HubItemType = "settings-templates"

	// HubBundles is a composite item type: an atomic, non-separable group of
	// other items (skills/agents/hooks/rules/commands) stored together under
	// hub/bundles/<name>/. It is deliberately NOT part of AllHubItemTypes() —
	// bundles are scanned and linked on their own path so the generic leaf-item
	// loops (scanning, drift, settings) never mistake a composite for a leaf.
	HubBundles HubItemType = "bundles"
)

// AllHubItemTypes returns all leaf hub item types in order.
// Note: HubBundles is intentionally excluded — it is a composite type handled
// separately (see scanner.Scan and profile.LinkHubBundle).
func AllHubItemTypes() []HubItemType {
	return []HubItemType{HubSkills, HubAgents, HubHooks, HubRules, HubCommands, HubOutputStyles, HubSettingsTemplates}
}

// DataItemType represents data directories that can be shared or isolated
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

// AllDataItemTypes returns all data item types
func AllDataItemTypes() []DataItemType {
	return []DataItemType{
		DataTasks, DataTodos, DataPasteCache, DataHistory,
		DataFileHistory, DataSessionEnv, DataProjects, DataPlans,
	}
}

// DefaultDataConfig returns the default sharing configuration
func DefaultDataConfig() map[DataItemType]ShareMode {
	return map[DataItemType]ShareMode{
		DataTasks:       ShareModeShared,
		DataTodos:       ShareModeShared,
		DataPasteCache:  ShareModeShared,
		DataHistory:     ShareModeIsolated,
		DataFileHistory: ShareModeIsolated,
		DataSessionEnv:  ShareModeIsolated,
		DataProjects:    ShareModeShared,
		DataPlans:       ShareModeIsolated,
	}
}

// ShareMode indicates whether data is shared or isolated
type ShareMode string

const (
	ShareModeShared   ShareMode = "shared"
	ShareModeIsolated ShareMode = "isolated"
)

// PluginStoreItem represents items in the plugin store
type PluginStoreItem string

const (
	PluginStoreMarketplaces       PluginStoreItem = "marketplaces"
	PluginStoreCache              PluginStoreItem = "cache"
	PluginStoreKnownMarketplaces  PluginStoreItem = "known_marketplaces.json"
	PluginStoreInstallCountsCache PluginStoreItem = "install-counts-cache.json"
)

// SharedPluginStoreItems returns items that should be shared across profiles
func SharedPluginStoreItems() []PluginStoreItem {
	return []PluginStoreItem{
		PluginStoreMarketplaces,
		PluginStoreCache,
		PluginStoreKnownMarketplaces,
		PluginStoreInstallCountsCache,
	}
}

// ResolvePaths resolves all paths based on environment and defaults
func ResolvePaths() (*Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}

	// CCP data directory (can be overridden)
	ccpDir := os.Getenv("CCP_DIR")
	if ccpDir == "" {
		ccpDir = filepath.Join(home, ".ccp")
	}

	// Claude config directory (symlink target)
	claudeDir := os.Getenv("CLAUDE_CONFIG_DIR")
	if claudeDir == "" {
		claudeDir = filepath.Join(home, ".claude")
	}

	globalClaudeDir := filepath.Join(home, ".claude")

	return &Paths{
		CcpDir:          ccpDir,
		ClaudeDir:       claudeDir,
		GlobalClaudeDir: globalClaudeDir,
		HubDir:          filepath.Join(ccpDir, "hub"),
		ProfilesDir:     filepath.Join(ccpDir, "profiles"),
		SharedDir:       filepath.Join(ccpDir, "profiles", "shared"),
		StoreDir:        filepath.Join(ccpDir, "store"),
	}, nil
}

// ProfileDir returns the directory for a specific profile
func (p *Paths) ProfileDir(name string) string {
	return filepath.Join(p.ProfilesDir, name)
}

// AccountsDir returns the directory holding account folders (~/.ccp/accounts).
// An account folder is a CLAUDE_CONFIG_DIR of its own that links a profile's
// entries, so one profile can run under several Claude logins.
func (p *Paths) AccountsDir() string {
	return filepath.Join(p.CcpDir, "accounts")
}

// AccountDir returns the folder for a specific account
func (p *Paths) AccountDir(name string) string {
	return filepath.Join(p.AccountsDir(), name)
}

// HarnessesDir returns the directory holding custom harness plugins (~/.ccp/harnesses).
func (p *Paths) HarnessesDir() string {
	return filepath.Join(p.CcpDir, "harnesses")
}

// TokenRunsDir returns the directory holding token-run folders
// (~/.ccp/state/token-runs/<account>/<profile>): the CLAUDE_CONFIG_DIR of an
// account run with its token on a profile it is not linked to.
func (p *Paths) TokenRunsDir() string {
	return filepath.Join(p.CcpDir, "state", "token-runs")
}

// HarnessStateDir returns the directory holding per-harness sync state (~/.ccp/state/harnesses).
func (p *Paths) HarnessStateDir() string {
	return filepath.Join(p.CcpDir, "state", "harnesses")
}

// RenderRootDir returns the root directory holding per-session harness renders (~/.ccp/state/render).
func (p *Paths) RenderRootDir() string {
	return filepath.Join(p.CcpDir, "state", "render")
}

// RenderDir returns the per-session render directory for a harness and render key.
func (p *Paths) RenderDir(harness, key string) string {
	return filepath.Join(p.RenderRootDir(), harness, key)
}

// HubItemDir returns the directory for a specific hub item type
func (p *Paths) HubItemDir(itemType HubItemType) string {
	return filepath.Join(p.HubDir, string(itemType))
}

// BundlesDir returns the directory holding all bundles
func (p *Paths) BundlesDir() string {
	return filepath.Join(p.HubDir, string(HubBundles))
}

// BundleDir returns the directory for a specific bundle
func (p *Paths) BundleDir(name string) string {
	return filepath.Join(p.HubDir, string(HubBundles), name)
}

// HubItemPath returns the full path to a specific hub item
func (p *Paths) HubItemPath(itemType HubItemType, name string) string {
	// Settings templates store settings.json inside a directory
	if itemType == HubSettingsTemplates {
		return filepath.Join(p.HubDir, string(itemType), name, "settings.json")
	}
	return filepath.Join(p.HubDir, string(itemType), name)
}

// SharedDataDir returns the shared data directory for a specific data type
func (p *Paths) SharedDataDir(dataType DataItemType) string {
	return filepath.Join(p.SharedDir, string(dataType))
}

// PluginsDir returns the plugins tracking directory
func (p *Paths) PluginsDir() string {
	return filepath.Join(p.HubDir, "plugins")
}

// IsInitialized checks if ccp has been initialized (hub directory exists)
func (p *Paths) IsInitialized() bool {
	info, err := os.Stat(p.HubDir)
	if err != nil {
		return false
	}
	return info.IsDir()
}

// CcpDirExists checks if the ccp directory exists
func (p *Paths) CcpDirExists() bool {
	info, err := os.Stat(p.CcpDir)
	if err != nil {
		return false
	}
	return info.IsDir()
}

// ClaudeDirExistsAsDir checks if ~/.claude exists as a real directory (not symlink)
// Used to detect existing Claude config that can be migrated
func (p *Paths) ClaudeDirExistsAsDir() bool {
	info, err := os.Lstat(p.ClaudeDir)
	if err != nil {
		return false
	}
	// Must be a directory, not a symlink
	return info.IsDir() && info.Mode()&os.ModeSymlink == 0
}

// ClaudeDirIsSymlink checks if ~/.claude is a symlink
func (p *Paths) ClaudeDirIsSymlink() bool {
	info, err := os.Lstat(p.ClaudeDir)
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeSymlink != 0
}

// SourcesDir returns the directory for cloned sources
func (p *Paths) SourcesDir() string {
	return filepath.Join(p.CcpDir, "sources")
}

// RegistryPath returns the path to registry.toml
func (p *Paths) RegistryPath() string {
	return filepath.Join(p.CcpDir, "registry.toml")
}

// SourceDir returns the directory for a specific source
func (p *Paths) SourceDir(sourceID string) string {
	safeName := strings.ReplaceAll(sourceID, "/", "--")
	return filepath.Join(p.SourcesDir(), safeName)
}

// StorePluginsDir returns the shared plugins store directory
func (p *Paths) StorePluginsDir() string {
	return filepath.Join(p.StoreDir, "plugins")
}

// StorePluginItemPath returns the path to a specific plugin store item
func (p *Paths) StorePluginItemPath(item PluginStoreItem) string {
	return filepath.Join(p.StorePluginsDir(), string(item))
}

// IsPluginStoreItem checks if a filename is a shared plugin store item
func IsPluginStoreItem(name string) bool {
	for _, item := range SharedPluginStoreItems() {
		if string(item) == name {
			return true
		}
	}
	return false
}

// ToPortablePath converts an absolute path to use $HOME for portability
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
