package hub

import (
	"os"
	"path/filepath"
	"time"
)

type PluginManifest struct {
	Name        string        `yaml:"name"`
	Description string        `yaml:"description,omitempty"`
	Version     string        `yaml:"version"`
	GitHub      GitHubSource  `yaml:"github"`
	InstalledAt time.Time     `yaml:"installed_at"`
	UpdatedAt   time.Time     `yaml:"updated_at"`
	Components  ComponentList `yaml:"components"`
}

type ComponentList struct {
	Skills   []string `yaml:"skills,omitempty"`
	Agents   []string `yaml:"agents,omitempty"`
	Commands []string `yaml:"commands,omitempty"`
	Rules    []string `yaml:"rules,omitempty"`
	Hooks    []string `yaml:"hooks,omitempty"`
}

type ComponentRef struct {
	Type string
	Name string
}

func (c *ComponentList) AllComponents() []ComponentRef {
	var result []ComponentRef
	for _, group := range []struct {
		typ   string
		items []string
	}{
		{"skills", c.Skills}, {"agents", c.Agents}, {"commands", c.Commands},
		{"rules", c.Rules}, {"hooks", c.Hooks},
	} {
		for _, n := range group.items {
			result = append(result, ComponentRef{Type: group.typ, Name: n})
		}
	}
	return result
}

func (c *ComponentList) Count() int {
	return len(c.Skills) + len(c.Agents) + len(c.Commands) + len(c.Rules) + len(c.Hooks)
}

func LoadPluginManifest(pluginsDir, name string) (*PluginManifest, error) {
	var m PluginManifest
	if err := loadYAMLFile(filepath.Join(pluginsDir, name, "plugin.yaml"), &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func (m *PluginManifest) Save(pluginsDir string) error {
	m.UpdatedAt = time.Now()
	return saveYAMLFile(filepath.Join(pluginsDir, m.Name), "plugin.yaml", m)
}

func (m *PluginManifest) Delete(pluginsDir string) error {
	return os.RemoveAll(filepath.Join(pluginsDir, m.Name))
}

func ListPlugins(pluginsDir string) ([]*PluginManifest, error) {
	return listManifestDirs(pluginsDir, false, func(name string) (*PluginManifest, error) {
		return LoadPluginManifest(pluginsDir, name)
	})
}

func NewPluginManifest(name, description, version string, github GitHubSource, components ComponentList) *PluginManifest {
	now := time.Now()
	return &PluginManifest{
		Name: name, Description: description, Version: version, GitHub: github,
		InstalledAt: now, UpdatedAt: now, Components: components,
	}
}
