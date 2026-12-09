package profile

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

// Profile represents a Claude Code profile.
type Profile struct {
	Name     string
	Path     string
	Manifest *Manifest
	symMgr   *symlink.Manager
}

// Manager handles profile operations.
type Manager struct {
	paths  *config.Paths
	symMgr *symlink.Manager
}

// NewManager creates a new profile manager.
func NewManager(paths *config.Paths) *Manager {
	return &Manager{paths: paths, symMgr: symlink.New()}
}

func ruleLinkName(itemType config.HubItemType, name string) string {
	if itemType == config.HubRules {
		return filepath.Base(name)
	}
	return name
}

func permFromOrDefault(path string, fallback os.FileMode) os.FileMode {
	if info, err := os.Stat(path); err == nil {
		return info.Mode().Perm()
	}
	return fallback
}

// Get retrieves a profile by name.
func (m *Manager) Get(name string) (*Profile, error) {
	if ValidateProfileName(name) != nil {
		return nil, nil
	}
	profileDir := m.paths.ProfileDir(name)
	info, err := os.Stat(profileDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}

	manifest, err := LoadManifest(ManifestPath(profileDir))
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		manifest = NewManifest(name, "")
	}
	return &Profile{Name: name, Path: profileDir, Manifest: manifest, symMgr: m.symMgr}, nil
}

func (m *Manager) getRequired(name string) (*Profile, error) {
	p, err := m.Get(name)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, os.ErrNotExist
	}
	return p, nil
}

// List returns all profiles.
func (m *Manager) List() ([]*Profile, error) {
	entries, err := os.ReadDir(m.paths.ProfilesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var profiles []*Profile
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "shared" {
			continue
		}
		if p, err := m.Get(entry.Name()); err == nil && p != nil {
			profiles = append(profiles, p)
		}
	}
	return profiles, nil
}

// Create creates a new profile.
func (m *Manager) Create(name string, manifest *Manifest) (*Profile, error) {
	if err := ValidateProfileName(name); err != nil {
		return nil, err
	}
	profileDir := m.paths.ProfileDir(name)
	if _, err := os.Stat(profileDir); err == nil {
		return nil, os.ErrExist
	}

	defaultPerm := permFromOrDefault(m.paths.ClaudeDir, 0755)
	if err := os.MkdirAll(profileDir, defaultPerm); err != nil {
		return nil, err
	}

	for _, itemType := range config.AllHubItemTypes() {
		itemPerm := permFromOrDefault(filepath.Join(m.paths.ClaudeDir, string(itemType)), defaultPerm)
		if err := os.MkdirAll(filepath.Join(profileDir, string(itemType)), itemPerm); err != nil {
			return nil, err
		}
	}

	for _, dataType := range config.AllDataItemTypes() {
		dataPerm := permFromOrDefault(filepath.Join(m.paths.ClaudeDir, string(dataType)), defaultPerm)
		sharedDir := m.paths.SharedDataDir(dataType)
		if err := os.MkdirAll(sharedDir, dataPerm); err != nil {
			return nil, err
		}
		if err := m.symMgr.Create(filepath.Join(profileDir, string(dataType)), sharedDir); err != nil {
			return nil, err
		}
	}

	pluginsDir := filepath.Join(profileDir, "plugins")
	if err := os.MkdirAll(pluginsDir, defaultPerm); err != nil {
		return nil, err
	}
	for _, item := range config.SharedPluginStoreItems() {
		storePath := m.paths.StorePluginItemPath(item)
		if _, err := os.Stat(storePath); err == nil {
			if err := m.symMgr.Create(filepath.Join(pluginsDir, string(item)), storePath); err != nil {
				return nil, err
			}
		}
	}

	for _, itemType := range config.AllHubItemTypes() {
		for _, itemName := range manifest.GetHubItems(itemType) {
			if err := m.symMgr.Create(filepath.Join(profileDir, string(itemType), itemName), m.paths.HubItemPath(itemType, itemName)); err != nil {
				return nil, err
			}
		}
	}

	manifest.Name = name
	if err := manifest.SaveTOML(profileDir); err != nil {
		return nil, err
	}

	if len(manifest.Hub.Hooks) > 0 {
		if err := RegenerateSettings(m.paths, profileDir, manifest); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to generate settings.json: %v\n", err)
		}
	} else if len(manifest.Hooks) > 0 {
		if err := NewSettingsManager(m.paths).SyncHooksFromManifest(profileDir, manifest); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to sync hooks to settings.json: %v\n", err)
		}
	}

	return &Profile{Name: name, Path: profileDir, Manifest: manifest, symMgr: m.symMgr}, nil
}

// Delete removes a profile and its settings snapshot.
func (m *Manager) Delete(name string) error {
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	profileDir := m.paths.ProfileDir(name)
	if err := os.RemoveAll(profileDir); err != nil {
		return err
	}
	return RemoveSettingsSnapshot(m.paths, profileDir)
}

// Exists reports whether a profile directory exists.
func (m *Manager) Exists(name string) bool {
	if ValidateProfileName(name) != nil {
		return false
	}
	info, err := os.Stat(m.paths.ProfileDir(name))
	return err == nil && info.IsDir()
}

// LinkHubItem adds a hub item to a profile.
func (m *Manager) LinkHubItem(profileName string, itemType config.HubItemType, itemName string) error {
	return m.thenRefreshAccounts(profileName, m.linkHubItem(profileName, itemType, itemName))
}

func (m *Manager) linkHubItem(profileName string, itemType config.HubItemType, itemName string) error {
	profile, err := m.getRequired(profileName)
	if err != nil {
		return err
	}
	itemDir, err := profileItemDir(profile.Path, itemType)
	if err != nil {
		return err
	}
	hubItemPath := m.paths.HubItemPath(itemType, itemName)
	if _, err := os.Stat(hubItemPath); err != nil {
		return err
	}
	profileItemPath := filepath.Join(itemDir, ruleLinkName(itemType, itemName))

	if itemType == config.HubRules && !ruleFileMatchesHarness(hubItemPath, "claude") {
		if isLink, _ := m.symMgr.IsSymlink(profileItemPath); isLink {
			if err := os.Remove(profileItemPath); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	} else if ok, _ := m.symMgr.Validate(profileItemPath, hubItemPath); !ok {
		if err := m.symMgr.Create(profileItemPath, hubItemPath); err != nil {
			return err
		}
	}

	profile.Manifest.AddHubItem(itemType, itemName)
	return m.saveAndSyncHooks(profile, itemType)
}

// UnlinkHubItem removes a hub item from a profile.
func (m *Manager) UnlinkHubItem(profileName string, itemType config.HubItemType, itemName string) error {
	return m.thenRefreshAccounts(profileName, m.unlinkHubItem(profileName, itemType, itemName))
}

func (m *Manager) unlinkHubItem(profileName string, itemType config.HubItemType, itemName string) error {
	profile, err := m.getRequired(profileName)
	if err != nil {
		return err
	}
	profileItemPath := filepath.Join(profile.Path, string(itemType), ruleLinkName(itemType, itemName))
	if err := os.Remove(profileItemPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	profile.Manifest.RemoveHubItem(itemType, itemName)
	return m.saveAndSyncHooks(profile, itemType)
}

func (m *Manager) saveAndSyncHooks(profile *Profile, itemType config.HubItemType) error {
	if err := profile.Manifest.Save(ManifestPath(profile.Path)); err != nil {
		return err
	}
	return m.syncHooksFor(profile, itemType)
}

func (m *Manager) syncHooksFor(profile *Profile, itemType config.HubItemType) error {
	if itemType != config.HubHooks && itemType != config.HubBundles {
		return nil
	}
	if err := SyncHooks(m.paths, profile.Path, profile.Manifest); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: settings.json hooks not updated: %v\n  → fix settings.json, then run 'ccp profile sync %s'\n", err, profile.Name)
	}
	return nil
}

// LinkHubBundle links a composite bundle into a profile.
func (m *Manager) LinkHubBundle(profileName, bundleName string) error {
	return m.thenRefreshAccounts(profileName, m.linkHubBundle(profileName, bundleName))
}

func (m *Manager) linkHubBundle(profileName, bundleName string) error {
	profile, err := m.getRequired(profileName)
	if err != nil {
		return err
	}
	if err := checkProfileItemDirs(profile.Path); err != nil {
		return err
	}
	bundleDir := m.paths.BundleDir(bundleName)
	bundle, err := hub.LoadBundle(m.paths.BundlesDir(), bundleName)
	if err != nil {
		return err
	}
	for _, member := range bundle.Members.AllComponents() {
		itemType := config.HubItemType(member.Type)
		src := filepath.Join(bundleDir, member.Type, member.Name)
		if _, err := os.Stat(src); err != nil {
			return err
		}
		dst := filepath.Join(profile.Path, member.Type, ruleLinkName(itemType, member.Name))
		if itemType == config.HubRules && !ruleFileMatchesHarness(src, "claude") {
			if symlink.PointsInto(dst, bundleDir) {
				if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
			continue
		}
		if err := m.symMgr.Create(dst, src); err != nil {
			return err
		}
	}
	profile.Manifest.AddHubItem(config.HubBundles, bundleName)
	return m.saveAndSyncHooks(profile, config.HubBundles)
}

// UnlinkHubBundle removes a linked bundle and its materialized member symlinks.
func (m *Manager) UnlinkHubBundle(profileName, bundleName string) error {
	return m.thenRefreshAccounts(profileName, m.unlinkHubBundle(profileName, bundleName))
}

func (m *Manager) unlinkHubBundle(profileName, bundleName string) error {
	profile, err := m.getRequired(profileName)
	if err != nil {
		return err
	}
	if bundle, err := hub.LoadBundle(m.paths.BundlesDir(), bundleName); err == nil {
		bundleDir := m.paths.BundleDir(bundleName)
		for _, member := range bundle.Members.AllComponents() {
			dst := filepath.Join(profile.Path, member.Type, ruleLinkName(config.HubItemType(member.Type), member.Name))
			if !symlink.PointsInto(dst, bundleDir) {
				continue
			}
			if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	profile.Manifest.RemoveHubItem(config.HubBundles, bundleName)
	return m.saveAndSyncHooks(profile, config.HubBundles)
}

// GetActive returns the currently active profile (via symlink).
func (m *Manager) GetActive() (*Profile, error) {
	isSymlink, err := m.symMgr.IsSymlink(m.paths.ClaudeDir)
	if err != nil || !isSymlink {
		return nil, err
	}
	target, err := m.symMgr.ReadLink(m.paths.ClaudeDir)
	if err != nil {
		return nil, err
	}
	return m.Get(filepath.Base(target))
}

// GetCurrent returns the profile this shell's Claude Code uses.
func (m *Manager) GetCurrent() (*Profile, error) {
	if p, err := m.GetActive(); err != nil || p != nil {
		return p, err
	}
	if name, ok := CcpConfigDirProfile(m.paths, m.paths.ClaudeDir); ok {
		return m.Get(name)
	}
	return nil, nil
}

// SetActive sets the active profile by swapping the global Claude symlink.
func (m *Manager) SetActive(name string) error {
	profileDir := m.paths.ProfileDir(name)
	if _, err := os.Stat(profileDir); err != nil {
		return err
	}
	return m.symMgr.Swap(m.paths.ClaudeDir, profileDir)
}

func (m *Manager) thenRefreshAccounts(profileName string, err error) error {
	if err == nil {
		RefreshAccounts(m.paths, profileName)
	}
	return err
}
