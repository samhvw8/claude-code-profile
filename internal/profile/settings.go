package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

// SettingsManager handles settings.json synchronization
type SettingsManager struct {
	paths *config.Paths
}

// NewSettingsManager creates a new settings manager
func NewSettingsManager(paths *config.Paths) *SettingsManager {
	return &SettingsManager{paths: paths}
}

// Settings represents the settings.json structure
// Uses config.SettingsHookEntry for hook entries to avoid type duplication
type Settings struct {
	Hooks         map[config.HookType][]config.SettingsHookEntry `json:"hooks,omitempty"`
	OtherSettings map[string]any                                 `json:"-"` // Preserve other settings
	rawData       map[string]any
}

// LoadSettings loads settings.json from a profile directory.
func (sm *SettingsManager) LoadSettings(profileDir string) (*Settings, error) {
	settingsPath := filepath.Join(profileDir, "settings.json")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return &Settings{
				Hooks:   make(map[config.HookType][]config.SettingsHookEntry),
				rawData: make(map[string]any),
			}, nil
		}
		return nil, err
	}

	var rawData map[string]any
	if err := json.Unmarshal(data, &rawData); err != nil {
		return nil, err
	}
	var typed struct {
		Hooks map[config.HookType][]config.SettingsHookEntry `json:"hooks"`
	}
	_ = json.Unmarshal(data, &typed)
	if typed.Hooks == nil {
		typed.Hooks = make(map[config.HookType][]config.SettingsHookEntry)
	}
	return &Settings{Hooks: typed.Hooks, rawData: rawData}, nil
}

// SaveSettings saves settings.json to a profile directory.
func (sm *SettingsManager) SaveSettings(profileDir string, settings *Settings) error {
	output := settings.rawData
	if output == nil {
		output = make(map[string]any)
	}
	if len(settings.Hooks) > 0 {
		output["hooks"] = settings.Hooks
	}
	return writeJSONFile(filepath.Join(profileDir, "settings.json"), output)
}

// SyncHooksFromManifest updates settings.json hooks based on manifest
func (sm *SettingsManager) SyncHooksFromManifest(profileDir string, manifest *Manifest) error {
	settings, err := sm.LoadSettings(profileDir)
	if err != nil {
		return fmt.Errorf("failed to load settings: %w", err)
	}

	// Rebuild the ccp-managed hooks from the manifest
	settings.Hooks = legacyManifestHooks(profileDir, manifest)

	return sm.SaveSettings(profileDir, settings)
}

// GetHookConfig returns the hook configuration for a given hook name from manifest
func (m *Manifest) GetHookConfig(name string) *config.HookConfig {
	for i := range m.Hooks {
		if m.Hooks[i].Name == name {
			return &m.Hooks[i]
		}
	}
	return nil
}

// SetHookConfig adds or updates a hook configuration
func (m *Manifest) SetHookConfig(cfg config.HookConfig) {
	for i := range m.Hooks {
		if m.Hooks[i].Name == cfg.Name {
			m.Hooks[i] = cfg
			return
		}
	}
	m.Hooks = append(m.Hooks, cfg)
}

// RemoveHookConfig removes a hook configuration
func (m *Manifest) RemoveHookConfig(name string) bool {
	for i := range m.Hooks {
		if m.Hooks[i].Name == name {
			m.Hooks = append(m.Hooks[:i], m.Hooks[i+1:]...)
			return true
		}
	}
	return false
}

// legacyManifestHooks builds settings.json hook entries from an old-style
// manifest's Hooks list.
func legacyManifestHooks(profileDir string, manifest *Manifest) map[config.HookType][]config.SettingsHookEntry {
	hooks := make(map[config.HookType][]config.SettingsHookEntry)
	for _, hookCfg := range manifest.Hooks {
		command := hookCfg.Command
		if command == "" {
			// Default to running the hook file
			command = fmt.Sprintf("bash %s", filepath.Join(profileDir, "hooks", hookCfg.Name))
		}
		timeout := hookCfg.Timeout
		if timeout == 0 {
			timeout = config.DefaultHookTimeout()
		}
		hooks[hookCfg.Type] = append(hooks[hookCfg.Type], config.SettingsHookEntry{
			Hooks:   []config.SettingsHookCommand{{Command: command, Timeout: timeout, Type: "command"}},
			Matcher: hookCfg.Matcher,
		})
	}
	return hooks
}
