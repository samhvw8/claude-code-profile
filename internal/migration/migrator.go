package migration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/profile"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

// MigrationPlan describes what will be migrated during ccp init.
type MigrationPlan struct {
	HubItems           map[config.HubItemType][]string
	FilesToCopy        []string
	DataDirs           []string
	HookClassification *HookClassification
	HookMigrationPlan  *HookMigrationPlan
	MigratedHooks      []MigratedHook
	SettingsTemplate   map[string]any
}

// Migrator handles the init migration process.
type Migrator struct {
	paths    *config.Paths
	symMgr   *symlink.Manager
	rollback *Rollback
}

// NewMigrator creates a new migrator.
func NewMigrator(paths *config.Paths) *Migrator {
	return &Migrator{paths: paths, symMgr: symlink.New(), rollback: NewRollback()}
}

func dirPermOrDefault(path string, fallback os.FileMode) os.FileMode {
	if info, err := os.Stat(path); err == nil {
		return info.Mode().Perm()
	}
	return fallback
}

func hasFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// Plan scans the existing claude directory to build a migration plan.
func (m *Migrator) Plan() (*MigrationPlan, error) {
	plan := &MigrationPlan{HubItems: make(map[config.HubItemType][]string)}
	h, err := hub.NewScanner().ScanSource(m.paths.ClaudeDir)
	if err != nil {
		return nil, fmt.Errorf("failed to scan source: %w", err)
	}
	for itemType, items := range h.Items {
		for _, item := range items {
			plan.HubItems[itemType] = append(plan.HubItems[itemType], item.Name)
		}
	}
	for _, f := range []string{"CLAUDE.md", "settings.json", "settings.local.json"} {
		if hasFile(filepath.Join(m.paths.ClaudeDir, f)) {
			plan.FilesToCopy = append(plan.FilesToCopy, f)
		}
	}
	for _, dataType := range config.AllDataItemTypes() {
		if info, err := os.Stat(filepath.Join(m.paths.ClaudeDir, string(dataType))); err == nil && info.IsDir() {
			plan.DataDirs = append(plan.DataDirs, string(dataType))
		}
	}

	settingsPath := filepath.Join(m.paths.ClaudeDir, "settings.json")
	if hasFile(settingsPath) {
		if settings, err := ParseSettings(settingsPath); err == nil && settings.Hooks != nil {
			plan.HookClassification = ClassifyHooks(ExtractHookPaths(settings, m.paths.ClaudeDir), m.paths.ClaudeDir)
			plan.HookMigrationPlan = &HookMigrationPlan{
				Inside: plan.HookClassification.Inside,
				Inline: plan.HookClassification.Inline,
			}
			for _, hook := range plan.HookClassification.Outside {
				plan.HookMigrationPlan.Decisions = append(plan.HookMigrationPlan.Decisions, HookMigrationDecision{
					Hook:   hook,
					Choice: HookChoiceCopy,
				})
			}
		}
		if tmplSettings, err := hub.ExtractFromSettings(settingsPath); err == nil && len(tmplSettings) > 0 {
			plan.SettingsTemplate = tmplSettings
		}
	}
	return plan, nil
}

// GuardClaudeDir refuses migrating when ClaudeDir is a real folder inside CcpDir.
func GuardClaudeDir(paths *config.Paths) error {
	info, err := os.Lstat(paths.ClaudeDir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil
	}
	if profile.InsideCcp(paths, paths.ClaudeDir) {
		return fmt.Errorf("the Claude config folder %s is inside %s (a ccp profile or account, from CLAUDE_CONFIG_DIR); unset CLAUDE_CONFIG_DIR and rerun", paths.ClaudeDir, paths.CcpDir)
	}
	return nil
}

// Execute performs the migration.
func (m *Migrator) Execute(plan *MigrationPlan, dryRun bool) error {
	if err := GuardClaudeDir(m.paths); err != nil {
		return err
	}
	if dryRun {
		return nil
	}
	if err := os.MkdirAll(m.paths.CcpDir, 0755); err != nil {
		return m.rollbackAndReturn(fmt.Errorf("failed to create ccp dir %s: %w (check permissions)", m.paths.CcpDir, err))
	}
	m.rollback.AddDir(m.paths.CcpDir)

	if err := m.createHubStructure(); err != nil {
		return m.rollbackAndReturn(err)
	}
	if len(plan.SettingsTemplate) > 0 {
		if err := hub.NewTemplateManager(m.paths.HubDir).Save(&hub.Template{Name: "default", Settings: plan.SettingsTemplate}); err != nil {
			return m.rollbackAndReturn(fmt.Errorf("failed to save settings template: %w", err))
		}
	}
	if err := m.moveHubItems(plan); err != nil {
		return m.rollbackAndReturn(err)
	}
	for _, dir := range []string{m.paths.ProfilesDir, m.paths.SharedDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return m.rollbackAndReturn(fmt.Errorf("failed to create dir %s: %w", dir, err))
		}
		m.rollback.AddDir(dir)
	}
	if err := m.createDefaultProfile(plan); err != nil {
		return m.rollbackAndReturn(err)
	}

	defaultDir := m.paths.ProfileDir("default")
	if plan.HookMigrationPlan != nil {
		migratedHooks, err := NewHookMigrator(m.paths, m.rollback).MigrateHooks(plan.HookMigrationPlan, defaultDir)
		if err != nil {
			return m.rollbackAndReturn(fmt.Errorf("failed to migrate hooks: %w", err))
		}
		plan.MigratedHooks = migratedHooks
		if len(migratedHooks) > 0 {
			if err := updateDefaultManifest(defaultDir, func(manifest *profile.Manifest) {
				for _, hook := range migratedHooks {
					manifest.AddHubItem(config.HubHooks, hook.Name)
				}
			}); err != nil {
				return m.rollbackAndReturn(err)
			}
			if err := m.rewriteSettingsHooks(filepath.Join(defaultDir, "settings.json"), filepath.Join(defaultDir, "hooks"), migratedHooks, plan.HookMigrationPlan); err != nil {
				return m.rollbackAndReturn(fmt.Errorf("failed to rewrite settings.json: %w", err))
			}
		}
	}
	if len(plan.SettingsTemplate) > 0 {
		if err := updateDefaultManifest(defaultDir, func(manifest *profile.Manifest) {
			manifest.SettingsTemplate = "default"
		}); err != nil {
			return m.rollbackAndReturn(err)
		}
	}
	if err := m.activateDefaultProfile(); err != nil {
		return m.rollbackAndReturn(err)
	}
	return nil
}

func updateDefaultManifest(dir string, fn func(*profile.Manifest)) error {
	manifestPath := profile.ManifestPath(dir)
	manifest, err := profile.LoadManifest(manifestPath)
	if err != nil {
		return fmt.Errorf("failed to load manifest: %w", err)
	}
	fn(manifest)
	if err := manifest.Save(manifestPath); err != nil {
		return fmt.Errorf("failed to save manifest: %w", err)
	}
	return nil
}

func (m *Migrator) createHubStructure() error {
	if err := os.MkdirAll(m.paths.HubDir, 0755); err != nil {
		return fmt.Errorf("failed to create hub dir: %w", err)
	}
	m.rollback.AddDir(m.paths.HubDir)
	for _, itemType := range config.AllHubItemTypes() {
		if err := os.MkdirAll(m.paths.HubItemDir(itemType), 0755); err != nil {
			return fmt.Errorf("failed to create hub/%s: %w", itemType, err)
		}
	}
	return nil
}

func (m *Migrator) moveHubItems(plan *MigrationPlan) error {
	for itemType, items := range plan.HubItems {
		if itemType == config.HubHooks {
			continue
		}
		for _, itemName := range items {
			src := filepath.Join(m.paths.ClaudeDir, string(itemType), itemName)
			dst := m.paths.HubItemPath(itemType, itemName)
			if err := moveItem(src, dst); err != nil {
				return fmt.Errorf("failed to move %s/%s: %w", itemType, itemName, err)
			}
			m.rollback.AddMove(dst, src)
		}
	}
	return nil
}

func moveItem(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyRecursive(src, dst); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

func (m *Migrator) createDefaultProfile(plan *MigrationPlan) error {
	defaultDir := m.paths.ProfileDir("default")
	profilePerm := dirPermOrDefault(m.paths.ClaudeDir, 0755)
	if err := os.MkdirAll(defaultDir, profilePerm); err != nil {
		return fmt.Errorf("failed to create default profile dir: %w", err)
	}
	m.rollback.AddDir(defaultDir)

	manifest := profile.NewManifest("default", "Migrated from original ~/.claude")
	for itemType, items := range plan.HubItems {
		if itemType != config.HubHooks {
			manifest.SetHubItems(itemType, items)
		}
	}
	for _, itemType := range config.AllHubItemTypes() {
		if itemType == config.HubHooks {
			continue
		}
		itemDir := filepath.Join(defaultDir, string(itemType))
		if err := os.MkdirAll(itemDir, dirPermOrDefault(filepath.Join(m.paths.ClaudeDir, string(itemType)), 0755)); err != nil {
			return err
		}
		for _, itemName := range manifest.GetHubItems(itemType) {
			linkPath := filepath.Join(itemDir, itemName)
			if err := m.symMgr.Create(linkPath, m.paths.HubItemPath(itemType, itemName)); err != nil {
				return fmt.Errorf("failed to create symlink %s: %w", linkPath, err)
			}
		}
	}
	for _, f := range plan.FilesToCopy {
		if err := copyFile(filepath.Join(m.paths.ClaudeDir, f), filepath.Join(defaultDir, f)); err != nil {
			return fmt.Errorf("failed to copy %s: %w", f, err)
		}
	}
	for _, dataType := range config.AllDataItemTypes() {
		srcDir := filepath.Join(m.paths.ClaudeDir, string(dataType))
		dstDir := filepath.Join(defaultDir, string(dataType))
		srcPerm := dirPermOrDefault(srcDir, 0755)
		sharedDir := m.paths.SharedDataDir(dataType)
		if err := os.MkdirAll(sharedDir, srcPerm); err != nil {
			return err
		}
		if info, err := os.Stat(srcDir); err == nil && info.IsDir() {
			entries, err := os.ReadDir(srcDir)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				srcItem := filepath.Join(srcDir, entry.Name())
				dstItem := filepath.Join(sharedDir, entry.Name())
				if err := moveItem(srcItem, dstItem); err != nil {
					return err
				}
				m.rollback.AddMove(dstItem, srcItem)
			}
		}
		if err := m.symMgr.Create(dstDir, sharedDir); err != nil {
			return err
		}
	}
	if err := manifest.Save(profile.ManifestPath(defaultDir)); err != nil {
		return fmt.Errorf("failed to save manifest: %w", err)
	}
	return nil
}

func (m *Migrator) activateDefaultProfile() error {
	defaultProfileDir := m.paths.ProfileDir("default")
	if err := m.cleanupSourceDir(); err != nil {
		return fmt.Errorf("failed to cleanup source dir: %w", err)
	}
	if err := m.moveRemainingItems(defaultProfileDir); err != nil {
		return fmt.Errorf("failed to move remaining items: %w", err)
	}
	if err := GuardClaudeDir(m.paths); err != nil {
		return err
	}
	backupDir := m.paths.ClaudeDir + ".init-bak"
	_ = os.RemoveAll(backupDir)
	if err := os.Rename(m.paths.ClaudeDir, backupDir); err != nil {
		return fmt.Errorf("failed to move source dir aside: %w", err)
	}
	if err := m.symMgr.Create(m.paths.ClaudeDir, defaultProfileDir); err != nil {
		_ = os.Rename(backupDir, m.paths.ClaudeDir)
		return fmt.Errorf("failed to create symlink: %w", err)
	}
	_ = os.RemoveAll(backupDir)
	return nil
}

func (m *Migrator) moveRemainingItems(profileDir string) error {
	entries, err := os.ReadDir(m.paths.ClaudeDir)
	if err != nil {
		return err
	}
	knownNames := map[string]bool{
		"CLAUDE.md": true, "settings.json": true, "settings.local.json": true,
		"profile.toml": true, "profile.yaml": true,
	}
	for _, t := range config.AllHubItemTypes() {
		if t != config.HubOutputStyles {
			knownNames[string(t)] = true
		}
	}
	for _, t := range config.AllDataItemTypes() {
		knownNames[string(t)] = true
	}
	for _, entry := range entries {
		if knownNames[entry.Name()] {
			continue
		}
		src := filepath.Join(m.paths.ClaudeDir, entry.Name())
		dst := filepath.Join(profileDir, entry.Name())
		if entry.Name() == string(config.HubOutputStyles) {
			_ = os.Remove(dst)
		}
		if err := moveItem(src, dst); err != nil {
			return fmt.Errorf("failed to move %s: %w", entry.Name(), err)
		}
		m.rollback.AddMove(dst, src)
	}
	return nil
}

func (m *Migrator) cleanupSourceDir() error {
	for _, itemType := range config.AllHubItemTypes() {
		dir := filepath.Join(m.paths.ClaudeDir, string(itemType))
		if info, err := os.Lstat(dir); err == nil && info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		_ = os.Remove(dir)
	}
	for _, dataType := range config.AllDataItemTypes() {
		_ = os.Remove(filepath.Join(m.paths.ClaudeDir, string(dataType)))
	}
	return nil
}

func (m *Migrator) rollbackAndReturn(err error) error {
	if rbErr := m.rollback.Execute(); rbErr != nil {
		return fmt.Errorf("%w (rollback also failed: %v; manual cleanup of %s may be needed)", err, rbErr, m.paths.CcpDir)
	}
	return err
}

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

func copyRecursive(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return copyDir(src, dst)
	}
	return copyFile(src, dst)
}

func copyDir(src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, srcInfo.Mode()); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath, dstPath := filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			err = copyDir(srcPath, dstPath)
		} else {
			err = copyFile(srcPath, dstPath)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func makeHookEntry(matcher, command string, timeout int, typ string) map[string]any {
	entry := map[string]any{
		"hooks": []map[string]any{{"command": command, "timeout": timeout, "type": typ}},
	}
	if matcher != "" {
		entry["matcher"] = matcher
	}
	return entry
}

func (m *Migrator) rewriteSettingsHooks(settingsPath, _ string, migrated []MigratedHook, plan *HookMigrationPlan) error {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		return fmt.Errorf("failed to parse settings.json: %w", err)
	}

	newHooks := make(map[string][]map[string]any)
	for _, hook := range migrated {
		if hook.HooksJSON == nil {
			continue
		}
		for hookType, entries := range hook.HooksJSON.Hooks {
			for _, hookEntry := range entries {
				for _, cmd := range hookEntry.Hooks {
					newHooks[string(hookType)] = append(newHooks[string(hookType)],
						makeHookEntry(hookEntry.Matcher, BuildSettingsCommandFromHooksJSON(cmd.Command, hook.HubPath), cmd.Timeout, cmd.Type))
				}
			}
		}
	}
	if plan != nil {
		for _, hook := range plan.GetHooksToKeep() {
			ht := string(hook.HookType)
			newHooks[ht] = append(newHooks[ht], makeHookEntry(hook.Matcher, hook.Command, hook.Timeout, "command"))
		}
	}
	settings["hooks"] = newHooks
	return writeJSONFile(settingsPath, settings)
}

func writeJSONFile(path string, data any) error {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(data); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
