package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
)

const (
	ManifestVersion   = 3
	ManifestVersionV2 = 2
)

// AgyConfig holds agy-specific overrides in profile.toml ([agy]).
type AgyConfig struct {
	// CustomAgents controls whether ccp mirrors profile agents/*.md into agy
	// and allows define_subagent / non-built-in invoke_subagent calls.
	// Nil (omitted) defaults to true.
	CustomAgents *bool `toml:"custom_agents,omitempty" yaml:"-"`
}

func (a *AgyConfig) Clone() *AgyConfig {
	if a == nil {
		return nil
	}
	out := &AgyConfig{}
	if a.CustomAgents != nil {
		v := *a.CustomAgents
		out.CustomAgents = &v
	}
	return out
}

// Manifest represents profile.toml.
type Manifest struct {
	Version          int                 `toml:"version" yaml:"-"`
	Name             string              `toml:"name" yaml:"name"`
	Description      string              `toml:"description,omitempty" yaml:"description,omitempty"`
	Engine           string              `toml:"engine,omitempty" yaml:"engine,omitempty"`
	Context          string              `toml:"context,omitempty" yaml:"context,omitempty"`
	SettingsTemplate string              `toml:"settings-template,omitempty" yaml:"settings-template,omitempty"`
	Account          string              `toml:"account,omitempty" yaml:"-"`
	AccountAgy       string              `toml:"account_agy,omitempty" yaml:"-"`
	AccountCodex     string              `toml:"account_codex,omitempty" yaml:"-"`
	Agy              *AgyConfig          `toml:"agy,omitempty" yaml:"-"`
	Created          time.Time           `toml:"created" yaml:"created"`
	Hub              HubLinks            `toml:"hub" yaml:"hub"`
	Hooks            []config.HookConfig `toml:"hooks,omitempty" yaml:"hooks,omitempty"`
}

func (m *Manifest) AgyCustomAgentsEnabled() bool {
	if m == nil || m.Agy == nil || m.Agy.CustomAgents == nil {
		return true
	}
	return *m.Agy.CustomAgents
}

// HubLinks defines which hub items are linked to this profile.
type HubLinks struct {
	Skills       []string `toml:"skills,omitempty" yaml:"skills,omitempty"`
	Agents       []string `toml:"agents,omitempty" yaml:"agents,omitempty"`
	Hooks        []string `toml:"hooks,omitempty" yaml:"hooks,omitempty"`
	Rules        []string `toml:"rules,omitempty" yaml:"rules,omitempty"`
	Commands     []string `toml:"commands,omitempty" yaml:"commands,omitempty"`
	OutputStyles []string `toml:"output-styles,omitempty" yaml:"output-styles,omitempty"`
	Bundles      []string `toml:"bundles,omitempty" yaml:"bundles,omitempty"`
}

func (m *Manifest) AccountForHarness(harness string) string {
	if m == nil {
		return ""
	}
	switch DefaultHarness(harness) {
	case HarnessClaude:
		return m.Account
	case HarnessAgy:
		return m.AccountAgy
	case HarnessCodex:
		return m.AccountCodex
	default:
		return ""
	}
}

func (m *Manifest) SetAccountForHarness(harness, rule string) {
	if m == nil {
		return
	}
	switch DefaultHarness(harness) {
	case HarnessClaude:
		m.Account = rule
	case HarnessAgy:
		m.AccountAgy = rule
	case HarnessCodex:
		m.AccountCodex = rule
	}
}

// NewManifest creates a new manifest with defaults.
func NewManifest(name, description string) *Manifest {
	return &Manifest{Version: ManifestVersion, Name: name, Description: description, Created: time.Now()}
}

// LoadManifest reads a manifest from file (TOML or legacy YAML).
func LoadManifest(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := toml.Unmarshal(data, &m); err == nil && m.Version >= ManifestVersionV2 {
		return &m, m.validateItemNames()
	}
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m.Version == 0 {
		m.Version = 1
	}
	return &m, m.validateItemNames()
}

func (m *Manifest) validateItemNames() error {
	for _, itemType := range config.AllHubItemTypes() {
		for _, name := range m.GetHubItems(itemType) {
			if err := hub.ValidateItemName(name); err != nil {
				return fmt.Errorf("%s: %w", itemType, err)
			}
		}
	}
	for _, name := range m.Hub.Bundles {
		if err := hub.ValidateItemName(name); err != nil {
			return fmt.Errorf("%s: %w", config.HubBundles, err)
		}
		if strings.ContainsAny(name, `/\`) {
			return fmt.Errorf("%s: %w: %q must be a single bundle directory name", config.HubBundles, hub.ErrInvalidItemName, name)
		}
	}
	return nil
}

// Save writes the manifest to file as TOML.
func (m *Manifest) Save(path string) error {
	m.Version = ManifestVersion
	data, err := toml.Marshal(m)
	if err != nil {
		return err
	}
	return writeFileAtomicMode(path, data, 0644)
}

// SaveTOML writes profile.toml inside dir.
func (m *Manifest) SaveTOML(dir string) error {
	return m.Save(filepath.Join(dir, "profile.toml"))
}

// NeedsMigration reports whether the manifest uses legacy YAML format.
func (m *Manifest) NeedsMigration() bool {
	return m.Version < ManifestVersionV2
}

// ManifestPath checks profile.toml first, falling back to profile.yaml if present.
func ManifestPath(profileDir string) string {
	tomlPath := filepath.Join(profileDir, "profile.toml")
	if _, err := os.Stat(tomlPath); err == nil {
		return tomlPath
	}
	yamlPath := filepath.Join(profileDir, "profile.yaml")
	if _, err := os.Stat(yamlPath); err == nil {
		return yamlPath
	}
	return tomlPath
}

func (m *Manifest) hubField(itemType config.HubItemType) *[]string {
	switch itemType {
	case config.HubSkills:
		return &m.Hub.Skills
	case config.HubAgents:
		return &m.Hub.Agents
	case config.HubHooks:
		return &m.Hub.Hooks
	case config.HubRules:
		return &m.Hub.Rules
	case config.HubCommands:
		return &m.Hub.Commands
	case config.HubOutputStyles:
		return &m.Hub.OutputStyles
	case config.HubBundles:
		return &m.Hub.Bundles
	default:
		return nil
	}
}

func (m *Manifest) GetHubItems(itemType config.HubItemType) []string {
	if f := m.hubField(itemType); f != nil {
		return *f
	}
	return nil
}

func (m *Manifest) SetHubItems(itemType config.HubItemType, items []string) {
	if f := m.hubField(itemType); f != nil {
		*f = items
	}
}

func (m *Manifest) AddHubItem(itemType config.HubItemType, name string) {
	if f := m.hubField(itemType); f != nil && !slices.Contains(*f, name) {
		*f = append(*f, name)
	}
}

func (m *Manifest) RemoveHubItem(itemType config.HubItemType, name string) bool {
	f := m.hubField(itemType)
	if f == nil {
		return false
	}
	for i, existing := range *f {
		if existing == name {
			*f = append((*f)[:i], (*f)[i+1:]...)
			return true
		}
	}
	return false
}

// AllHubItemsFlat returns all hub items as type/name pairs.
func (m *Manifest) AllHubItemsFlat() []struct {
	Type config.HubItemType
	Name string
} {
	var result []struct {
		Type config.HubItemType
		Name string
	}
	for _, itemType := range config.AllHubItemTypes() {
		for _, name := range m.GetHubItems(itemType) {
			result = append(result, struct {
				Type config.HubItemType
				Name string
			}{Type: itemType, Name: name})
		}
	}
	return result
}
