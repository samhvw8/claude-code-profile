package profile

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

// Profile represents a Claude Code profile
type Profile struct {
	Name     string
	Path     string
	Manifest *Manifest
	symMgr   *symlink.Manager
}

// Manager handles profile operations
type Manager struct {
	paths  *config.Paths
	symMgr *symlink.Manager
}

// NewManager creates a new profile manager
func NewManager(paths *config.Paths) *Manager {
	return &Manager{
		paths:  paths,
		symMgr: symlink.New(),
	}
}

// Get retrieves a profile by name
func (m *Manager) Get(name string) (*Profile, error) {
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

	manifestPath := ManifestPath(profileDir)
	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Profile exists but no manifest - create a basic one
			manifest = NewManifest(name, "")
		} else {
			return nil, err
		}
	}

	return &Profile{
		Name:     name,
		Path:     profileDir,
		Manifest: manifest,
		symMgr:   m.symMgr,
	}, nil
}

// List returns all profiles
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
		if !entry.IsDir() {
			continue
		}
		// Skip special directories
		if entry.Name() == "shared" {
			continue
		}

		profile, err := m.Get(entry.Name())
		if err != nil {
			continue
		}
		if profile != nil {
			profiles = append(profiles, profile)
		}
	}

	return profiles, nil
}

// Create creates a new profile
func (m *Manager) Create(name string, manifest *Manifest) (*Profile, error) {
	profileDir := m.paths.ProfileDir(name)

	// Check if already exists
	if _, err := os.Stat(profileDir); err == nil {
		return nil, os.ErrExist
	}

	// Get default permissions from ~/.claude if it exists (resolved through symlink)
	defaultPerm := os.FileMode(0755)
	if info, err := os.Stat(m.paths.ClaudeDir); err == nil {
		defaultPerm = info.Mode().Perm()
	}

	// Create profile directory
	if err := os.MkdirAll(profileDir, defaultPerm); err != nil {
		return nil, err
	}

	// Create hub item directories
	for _, itemType := range config.AllHubItemTypes() {
		itemDir := filepath.Join(profileDir, string(itemType))

		// Preserve subdir permissions from ~/.claude if they exist
		itemPerm := defaultPerm
		srcItemDir := filepath.Join(m.paths.ClaudeDir, string(itemType))
		if info, err := os.Stat(srcItemDir); err == nil {
			itemPerm = info.Mode().Perm()
		}

		if err := os.MkdirAll(itemDir, itemPerm); err != nil {
			return nil, err
		}
	}

	// Create data directories — all shared by default
	for _, dataType := range config.AllDataItemTypes() {
		dataDir := filepath.Join(profileDir, string(dataType))

		// Preserve data dir permissions from ~/.claude if they exist
		dataPerm := defaultPerm
		srcDataDir := filepath.Join(m.paths.ClaudeDir, string(dataType))
		if info, err := os.Stat(srcDataDir); err == nil {
			dataPerm = info.Mode().Perm()
		}

		// Create symlink to shared directory
		sharedDir := m.paths.SharedDataDir(dataType)
		if err := os.MkdirAll(sharedDir, dataPerm); err != nil {
			return nil, err
		}
		if err := m.symMgr.Create(dataDir, sharedDir); err != nil {
			return nil, err
		}
	}

	// Create plugins directory and symlink shared items to store
	pluginsDir := filepath.Join(profileDir, "plugins")
	if err := os.MkdirAll(pluginsDir, defaultPerm); err != nil {
		return nil, err
	}
	for _, item := range config.SharedPluginStoreItems() {
		storeItemPath := m.paths.StorePluginItemPath(item)
		profileItemPath := filepath.Join(pluginsDir, string(item))
		// Only create symlink if store item exists
		if _, err := os.Stat(storeItemPath); err == nil {
			if err := m.symMgr.Create(profileItemPath, storeItemPath); err != nil {
				return nil, err
			}
		}
	}

	// Create symlinks for hub items
	for _, itemType := range config.AllHubItemTypes() {
		for _, itemName := range manifest.GetHubItems(itemType) {
			hubItemPath := m.paths.HubItemPath(itemType, itemName)
			profileItemPath := filepath.Join(profileDir, string(itemType), itemName)
			if err := m.symMgr.Create(profileItemPath, hubItemPath); err != nil {
				return nil, err
			}
		}
	}

	// Save manifest
	manifest.Name = name
	if err := manifest.SaveTOML(profileDir); err != nil {
		return nil, err
	}

	// Generate settings.json with hooks from manifest
	if len(manifest.Hub.Hooks) > 0 {
		if err := RegenerateSettings(m.paths, profileDir, manifest); err != nil {
			// Non-fatal - log and continue
			fmt.Fprintf(os.Stderr, "Warning: failed to generate settings.json: %v\n", err)
		}
	} else if len(manifest.Hooks) > 0 {
		// Legacy: Sync hooks from old-style manifest.Hooks
		settingsMgr := NewSettingsManager(m.paths)
		if err := settingsMgr.SyncHooksFromManifest(profileDir, manifest); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to sync hooks to settings.json: %v\n", err)
		}
	}

	return &Profile{
		Name:     name,
		Path:     profileDir,
		Manifest: manifest,
		symMgr:   m.symMgr,
	}, nil
}

// Delete removes a profile
func (m *Manager) Delete(name string) error {
	// Don't allow deleting default if it's the only profile
	profileDir := m.paths.ProfileDir(name)
	if err := os.RemoveAll(profileDir); err != nil {
		return err
	}
	return RemoveSettingsSnapshot(m.paths, profileDir)
}

// Exists checks if a profile exists
func (m *Manager) Exists(name string) bool {
	profileDir := m.paths.ProfileDir(name)
	info, err := os.Stat(profileDir)
	if err != nil {
		return false
	}
	return info.IsDir()
}

// LinkHubItem adds a hub item to a profile
func (m *Manager) LinkHubItem(profileName string, itemType config.HubItemType, itemName string) error {
	return m.thenRefreshAccounts(profileName, m.linkHubItem(profileName, itemType, itemName))
}

func (m *Manager) linkHubItem(profileName string, itemType config.HubItemType, itemName string) error {
	profile, err := m.Get(profileName)
	if err != nil {
		return err
	}
	if profile == nil {
		return os.ErrNotExist
	}

	// Create symlink
	hubItemPath := m.paths.HubItemPath(itemType, itemName)
	linkName := itemName
	if itemType == config.HubRules {
		linkName = filepath.Base(itemName)
	}
	itemDir, err := profileItemDir(profile.Path, itemType)
	if err != nil {
		return err
	}
	profileItemPath := filepath.Join(itemDir, linkName)

	// Check hub item exists
	if _, err := os.Stat(hubItemPath); err != nil {
		return err
	}

	// Create symlink, unless a rule's harness: frontmatter excludes Claude Code.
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

	// Update manifest
	profile.Manifest.AddHubItem(itemType, itemName)
	if err := profile.Manifest.Save(ManifestPath(profile.Path)); err != nil {
		return err
	}
	return m.syncHooksFor(profile, itemType)
}

// UnlinkHubItem removes a hub item from a profile
func (m *Manager) UnlinkHubItem(profileName string, itemType config.HubItemType, itemName string) error {
	return m.thenRefreshAccounts(profileName, m.unlinkHubItem(profileName, itemType, itemName))
}

func (m *Manager) unlinkHubItem(profileName string, itemType config.HubItemType, itemName string) error {
	profile, err := m.Get(profileName)
	if err != nil {
		return err
	}
	if profile == nil {
		return os.ErrNotExist
	}

	// Remove symlink
	linkName := itemName
	if itemType == config.HubRules {
		linkName = filepath.Base(itemName)
	}
	profileItemPath := filepath.Join(profile.Path, string(itemType), linkName)
	if err := os.Remove(profileItemPath); err != nil && !os.IsNotExist(err) {
		return err
	}

	// Update manifest
	profile.Manifest.RemoveHubItem(itemType, itemName)
	if err := profile.Manifest.Save(ManifestPath(profile.Path)); err != nil {
		return err
	}
	return m.syncHooksFor(profile, itemType)
}

// syncHooksFor keeps settings.json's hooks in step with the manifest after a
// hook (or a bundle, which may carry hooks) is linked or unlinked. Only the
// hooks key is rewritten, so other settings are never touched.
func (m *Manager) syncHooksFor(profile *Profile, itemType config.HubItemType) error {
	if itemType != config.HubHooks && itemType != config.HubBundles {
		return nil
	}
	if err := SyncHooks(m.paths, profile.Path, profile.Manifest); err != nil {
		// The link and manifest are already updated; failing now would make a
		// retry hit "file exists". Say what is left to do instead.
		fmt.Fprintf(os.Stderr, "Warning: settings.json hooks not updated: %v\n  → fix settings.json, then run 'ccp profile sync %s'\n", err, profile.Name)
	}
	return nil
}

// LinkHubBundle links an entire bundle to a profile by materializing each of
// its members as a per-member symlink into the profile's leaf directories.
// Only the bundle name is recorded in the manifest, so a bundle is atomic:
// its members cannot be linked or unlinked individually.
func (m *Manager) LinkHubBundle(profileName, bundleName string) error {
	return m.thenRefreshAccounts(profileName, m.linkHubBundle(profileName, bundleName))
}

func (m *Manager) linkHubBundle(profileName, bundleName string) error {
	profile, err := m.Get(profileName)
	if err != nil {
		return err
	}
	if profile == nil {
		return os.ErrNotExist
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
		src := filepath.Join(bundleDir, member.Type, member.Name)
		if _, err := os.Stat(src); err != nil {
			return err
		}
		linkName := member.Name
		if member.Type == string(config.HubRules) {
			linkName = filepath.Base(member.Name)
		}
		dst := filepath.Join(profile.Path, member.Type, linkName)
		if member.Type == string(config.HubRules) && !ruleFileMatchesHarness(src, "claude") {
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
	if err := profile.Manifest.Save(ManifestPath(profile.Path)); err != nil {
		return err
	}
	return m.syncHooksFor(profile, config.HubBundles)
}

// UnlinkHubBundle removes a linked bundle and all of its materialized member
// symlinks from a profile. Members are resolved from the bundle manifest (the
// source of truth); if the bundle no longer exists in the hub, only the
// manifest entry is removed and any orphaned member symlinks are left for
// drift detection to report.
func (m *Manager) UnlinkHubBundle(profileName, bundleName string) error {
	return m.thenRefreshAccounts(profileName, m.unlinkHubBundle(profileName, bundleName))
}

func (m *Manager) unlinkHubBundle(profileName, bundleName string) error {
	profile, err := m.Get(profileName)
	if err != nil {
		return err
	}
	if profile == nil {
		return os.ErrNotExist
	}

	if bundle, err := hub.LoadBundle(m.paths.BundlesDir(), bundleName); err == nil {
		bundleDir := m.paths.BundleDir(bundleName)
		for _, member := range bundle.Members.AllComponents() {
			linkName := member.Name
			if member.Type == string(config.HubRules) {
				linkName = filepath.Base(member.Name)
			}
			dst := filepath.Join(profile.Path, member.Type, linkName)
			// The profile may link a hub item of the same name directly;
			// that link is not the bundle's to remove.
			if !symlink.PointsInto(dst, bundleDir) {
				continue
			}
			if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}

	profile.Manifest.RemoveHubItem(config.HubBundles, bundleName)
	if err := profile.Manifest.Save(ManifestPath(profile.Path)); err != nil {
		return err
	}
	return m.syncHooksFor(profile, config.HubBundles)
}

// GetActive returns the currently active profile (via symlink)
func (m *Manager) GetActive() (*Profile, error) {
	// Check if ClaudeDir is a symlink
	isSymlink, err := m.symMgr.IsSymlink(m.paths.ClaudeDir)
	if err != nil {
		return nil, err
	}
	if !isSymlink {
		return nil, nil
	}

	// Read the symlink target
	target, err := m.symMgr.ReadLink(m.paths.ClaudeDir)
	if err != nil {
		return nil, err
	}

	// Extract profile name from path
	profileName := filepath.Base(target)
	return m.Get(profileName)
}

// GetCurrent returns the profile this shell's Claude Code uses: the target of
// a symlinked config folder (~/.claude), or the profile a CLAUDE_CONFIG_DIR
// folder belongs to — a profile folder or an account folder (its bound
// profile). Guards that protect a profile in use call this, not GetActive,
// which sees only symlinks.
func (m *Manager) GetCurrent() (*Profile, error) {
	if p, err := m.GetActive(); err != nil || p != nil {
		return p, err
	}
	if name, ok := CcpConfigDirProfile(m.paths, m.paths.ClaudeDir); ok {
		return m.Get(name)
	}
	return nil, nil
}

// SetActive sets the active profile by updating the symlink
func (m *Manager) SetActive(name string) error {
	profileDir := m.paths.ProfileDir(name)

	// Verify profile exists
	if _, err := os.Stat(profileDir); err != nil {
		return err
	}

	// Swap symlink
	return m.symMgr.Swap(m.paths.ClaudeDir, profileDir)
}

// copyFile copies a single file preserving permissions
func copyFile(src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}

	source, err := os.Open(src)
	if err != nil {
		return err
	}
	defer source.Close()

	dest, err := os.OpenFile(dst, os.O_RDWR|os.O_CREATE|os.O_TRUNC, srcInfo.Mode())
	if err != nil {
		return err
	}
	defer dest.Close()

	_, err = io.Copy(dest, source)
	return err
}


// thenRefreshAccounts relinks the accounts bound to profileName after a
// successful change to its folder, and passes err through.
func (m *Manager) thenRefreshAccounts(profileName string, err error) error {
	if err == nil {
		RefreshAccounts(m.paths, profileName)
	}
	return err
}
