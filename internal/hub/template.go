package hub

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

type Template struct {
	Name     string
	Settings map[string]any
}

type TemplateManager struct{ hubDir string }

func NewTemplateManager(hubDir string) *TemplateManager { return &TemplateManager{hubDir: hubDir} }

func (m *TemplateManager) templatesDir() string {
	return filepath.Join(m.hubDir, string(config.HubSettingsTemplates))
}
func (m *TemplateManager) templateDir(name string) string {
	return filepath.Join(m.templatesDir(), name)
}
func (m *TemplateManager) settingsPath(name string) string {
	return filepath.Join(m.templateDir(name), "settings.json")
}

func (m *TemplateManager) Load(name string) (*Template, error) {
	data, err := os.ReadFile(m.settingsPath(name))
	if err != nil {
		return nil, err
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, err
	}
	return &Template{Name: name, Settings: settings}, nil
}

func (m *TemplateManager) Save(t *Template) error {
	if err := os.MkdirAll(m.templateDir(t.Name), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(t.Settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.settingsPath(t.Name), append(data, '\n'), 0644)
}

func (m *TemplateManager) List() ([]*Template, error) {
	return listManifestDirs(m.templatesDir(), false, m.Load)
}
func (m *TemplateManager) Delete(name string) error { return os.RemoveAll(m.templateDir(name)) }
func (m *TemplateManager) Exists(name string) bool {
	_, err := os.Stat(m.settingsPath(name))
	return err == nil
}

func ExtractFromSettings(settingsPath string, keys ...string) (map[string]any, error) {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return nil, err
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, err
	}
	delete(settings, "hooks")
	if len(keys) == 0 {
		return settings, nil
	}
	filtered := make(map[string]any, len(keys))
	for _, k := range keys {
		if k == "hooks" {
			continue
		}
		v, ok := settings[k]
		if !ok {
			return nil, fmt.Errorf("key not found in settings: %s", k)
		}
		filtered[k] = v
	}
	return filtered, nil
}
