package migration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func forEachProfileDir(paths *config.Paths, fn func(name, dir string) (stop bool, err error)) error {
	entries, err := os.ReadDir(paths.ProfilesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "shared" {
			continue
		}
		stop, err := fn(entry.Name(), filepath.Join(paths.ProfilesDir, entry.Name()))
		if err != nil || stop {
			return err
		}
	}
	return nil
}

func hasFile(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TOMLMigrator handles YAML-to-TOML and v2-to-v3 profile migrations.
type TOMLMigrator struct{ paths *config.Paths }

func NewTOMLMigrator(paths *config.Paths) *TOMLMigrator { return &TOMLMigrator{paths: paths} }

func (m *TOMLMigrator) MigrateProfiles() ([]string, error) {
	var migrated []string
	err := forEachProfileDir(m.paths, func(name, dir string) (bool, error) {
		yamlPath, tomlPath := filepath.Join(dir, "profile.yaml"), filepath.Join(dir, "profile.toml")
		if hasFile(tomlPath) || !hasFile(yamlPath) {
			return false, nil
		}
		manifest, err := profile.LoadManifest(yamlPath)
		if err != nil {
			return false, fmt.Errorf("load %s: %w", yamlPath, err)
		}
		if err := manifest.SaveTOML(dir); err != nil {
			return false, fmt.Errorf("save %s: %w", tomlPath, err)
		}
		if err := os.Rename(yamlPath, yamlPath+".bak"); err != nil {
			fmt.Printf("Warning: could not backup %s: %v\n", yamlPath, err)
		}
		migrated = append(migrated, name)
		return false, nil
	})
	return migrated, err
}

func (m *TOMLMigrator) NeedsMigration() bool {
	needed := false
	_ = forEachProfileDir(m.paths, func(_, dir string) (bool, error) {
		if hasFile(filepath.Join(dir, "profile.yaml")) && !hasFile(filepath.Join(dir, "profile.toml")) {
			needed = true
			return true, nil
		}
		return false, nil
	})
	return needed
}

func (m *TOMLMigrator) UpgradeV2ToV3() ([]string, error) {
	var upgraded []string
	err := forEachProfileDir(m.paths, func(name, dir string) (bool, error) {
		manifest, err := profile.LoadManifest(filepath.Join(dir, "profile.toml"))
		if err != nil || manifest.Version >= profile.ManifestVersion {
			return false, nil
		}
		if err := manifest.SaveTOML(dir); err != nil {
			return false, fmt.Errorf("upgrade %s: %w", name, err)
		}
		upgraded = append(upgraded, name)
		return false, nil
	})
	return upgraded, err
}

func (m *TOMLMigrator) CleanupYAML() ([]string, error) {
	var cleaned []string
	err := forEachProfileDir(m.paths, func(name, dir string) (bool, error) {
		if !hasFile(filepath.Join(dir, "profile.toml")) {
			return false, nil
		}
		removed := false
		for _, suffix := range []string{"profile.yaml", "profile.yaml.bak"} {
			if p := filepath.Join(dir, suffix); hasFile(p) {
				_ = os.Remove(p)
				removed = true
			}
		}
		if removed {
			cleaned = append(cleaned, name)
		}
		return false, nil
	})
	return cleaned, err
}

func (m *TOMLMigrator) NeedsYAMLCleanup() bool {
	needed := false
	_ = forEachProfileDir(m.paths, func(_, dir string) (bool, error) {
		if hasFile(filepath.Join(dir, "profile.toml")) && hasFile(filepath.Join(dir, "profile.yaml")) {
			needed = true
			return true, nil
		}
		return false, nil
	})
	return needed
}

func (m *TOMLMigrator) NeedsV2ToV3Upgrade() bool {
	needed := false
	_ = forEachProfileDir(m.paths, func(_, dir string) (bool, error) {
		if manifest, err := profile.LoadManifest(filepath.Join(dir, "profile.toml")); err == nil && manifest.Version < profile.ManifestVersion {
			needed = true
			return true, nil
		}
		return false, nil
	})
	return needed
}

// FlattenMigrator flattens engine/context references into inline profile hub items.
type FlattenMigrator struct{ paths *config.Paths }

type legacyEngineHub struct {
	Hooks []string `toml:"hooks,omitempty"`
}

type legacyEngine struct {
	Name             string          `toml:"name"`
	Description      string          `toml:"description,omitempty"`
	SettingsTemplate string          `toml:"settings-template,omitempty"`
	Hub              legacyEngineHub `toml:"hub"`
}

type legacyContextHub struct {
	Skills   []string `toml:"skills,omitempty"`
	Agents   []string `toml:"agents,omitempty"`
	Rules    []string `toml:"rules,omitempty"`
	Commands []string `toml:"commands,omitempty"`
	Hooks    []string `toml:"hooks,omitempty"`
}

type legacyContext struct {
	Name        string           `toml:"name"`
	Description string           `toml:"description,omitempty"`
	Hub         legacyContextHub `toml:"hub"`
}

func NewFlattenMigrator(paths *config.Paths) *FlattenMigrator { return &FlattenMigrator{paths: paths} }

func (m *FlattenMigrator) NeedsMigration() bool {
	needed := false
	_ = forEachProfileDir(m.paths, func(_, dir string) (bool, error) {
		if manifest, err := profile.LoadManifest(profile.ManifestPath(dir)); err == nil && (manifest.Engine != "" || manifest.Context != "") {
			needed = true
			return true, nil
		}
		return false, nil
	})
	return needed
}

func (m *FlattenMigrator) Migrate() (int, error) {
	count := 0
	err := forEachProfileDir(m.paths, func(_, dir string) (bool, error) {
		manifestPath := profile.ManifestPath(dir)
		manifest, err := profile.LoadManifest(manifestPath)
		if err != nil || (manifest.Engine == "" && manifest.Context == "") {
			return false, nil
		}
		if err := m.flattenProfile(manifest, manifestPath); err != nil {
			return false, err
		}
		count++
		return false, nil
	})
	return count, err
}

func (m *FlattenMigrator) flattenProfile(manifest *profile.Manifest, manifestPath string) error {
	var allSkills, allAgents, allHooks, allRules, allCommands []string
	if manifest.Engine != "" {
		if engine, err := loadLegacyTOML[legacyEngine](filepath.Join(m.paths.CcpDir, "engines", manifest.Engine, "engine.toml")); err == nil {
			allHooks = append(allHooks, engine.Hub.Hooks...)
			if manifest.SettingsTemplate == "" && engine.SettingsTemplate != "" {
				manifest.SettingsTemplate = engine.SettingsTemplate
			}
		}
	}
	if manifest.Context != "" {
		if ctx, err := loadLegacyTOML[legacyContext](filepath.Join(m.paths.CcpDir, "contexts", manifest.Context, "context.toml")); err == nil {
			allSkills = append(allSkills, ctx.Hub.Skills...)
			allAgents = append(allAgents, ctx.Hub.Agents...)
			allRules = append(allRules, ctx.Hub.Rules...)
			allCommands = append(allCommands, ctx.Hub.Commands...)
			allHooks = append(allHooks, ctx.Hub.Hooks...)
		}
	}
	manifest.Hub.Skills = dedupStrings(append(allSkills, manifest.Hub.Skills...))
	manifest.Hub.Agents = dedupStrings(append(allAgents, manifest.Hub.Agents...))
	manifest.Hub.Hooks = dedupStrings(append(allHooks, manifest.Hub.Hooks...))
	manifest.Hub.Rules = dedupStrings(append(allRules, manifest.Hub.Rules...))
	manifest.Hub.Commands = dedupStrings(append(allCommands, manifest.Hub.Commands...))
	manifest.Engine, manifest.Context = "", ""
	return manifest.Save(manifestPath)
}

func loadLegacyTOML[T any](path string) (*T, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out T
	if err := toml.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func dedupStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var result []string
	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			result = append(result, item)
		}
	}
	return result
}

// FragmentMigrator converts legacy setting-fragments to settings templates.
type FragmentMigrator struct{ paths *config.Paths }

type legacyFragment struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description,omitempty"`
	Key         string `yaml:"key"`
	Value       any    `yaml:"value"`
}

func NewFragmentMigrator(paths *config.Paths) *FragmentMigrator {
	return &FragmentMigrator{paths: paths}
}

func isYAMLFile(e os.DirEntry) bool {
	return !e.IsDir() && (strings.HasSuffix(e.Name(), ".yaml") || strings.HasSuffix(e.Name(), ".yml"))
}

func (m *FragmentMigrator) NeedsMigration() bool {
	entries, err := os.ReadDir(filepath.Join(m.paths.HubDir, "setting-fragments"))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if isYAMLFile(e) {
			return true
		}
	}
	return false
}

func (m *FragmentMigrator) Migrate() (int, error) {
	fragDir := filepath.Join(m.paths.HubDir, "setting-fragments")
	entries, err := os.ReadDir(fragDir)
	if err != nil {
		return 0, nil
	}
	settings := make(map[string]any)
	count := 0
	for _, e := range entries {
		if !isYAMLFile(e) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(fragDir, e.Name()))
		if err != nil {
			continue
		}
		var frag legacyFragment
		if yaml.Unmarshal(data, &frag) == nil && frag.Key != "" {
			settings[frag.Key] = frag.Value
			count++
		}
	}
	if count == 0 {
		return 0, nil
	}

	tmplMgr := hub.NewTemplateManager(m.paths.HubDir)
	tmplName := "migrated-fragments"
	if tmplMgr.Exists(tmplName) {
		for i := 2; i < 100; i++ {
			if candidate := fmt.Sprintf("%s-%d", tmplName, i); !tmplMgr.Exists(candidate) {
				tmplName = candidate
				break
			}
		}
	}
	if err := tmplMgr.Save(&hub.Template{Name: tmplName, Settings: settings}); err != nil {
		return 0, fmt.Errorf("failed to save template: %w", err)
	}
	_ = forEachProfileDir(m.paths, func(_, dir string) (bool, error) {
		manifestPath := profile.ManifestPath(dir)
		if manifest, err := profile.LoadManifest(manifestPath); err == nil && manifest.SettingsTemplate == "" {
			manifest.SettingsTemplate = tmplName
			_ = manifest.Save(manifestPath)
		}
		return false, nil
	})
	_ = os.RemoveAll(fragDir)
	return count, nil
}
