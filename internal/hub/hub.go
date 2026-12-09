package hub

import (
	"encoding/json"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

type Hub struct {
	Path    string
	Items   map[config.HubItemType][]Item
	Bundles []*Bundle
}

type Item struct {
	Name   string
	Type   config.HubItemType
	Path   string
	IsDir  bool
	Source *SourceManifest
}

func New(path string) *Hub {
	return &Hub{Path: path, Items: make(map[config.HubItemType][]Item)}
}

func (h *Hub) GetItems(itemType config.HubItemType) []Item { return h.Items[itemType] }

func (h *Hub) GetItem(itemType config.HubItemType, name string) *Item {
	for _, item := range h.Items[itemType] {
		if item.Name == name {
			return &item
		}
	}
	return nil
}

func (h *Hub) HasItem(itemType config.HubItemType, name string) bool {
	return h.GetItem(itemType, name) != nil
}

func (h *Hub) GetBundle(name string) *Bundle {
	for _, b := range h.Bundles {
		if b.Name == name {
			return b
		}
	}
	return nil
}

func (h *Hub) AllItems() []Item {
	var all []Item
	for _, itemType := range config.AllHubItemTypes() {
		all = append(all, h.Items[itemType]...)
	}
	return all
}

func (h *Hub) ItemCount() int {
	count := 0
	for _, items := range h.Items {
		count += len(items)
	}
	return count
}

func (h *Hub) ItemCountByType() map[config.HubItemType]int {
	counts := make(map[config.HubItemType]int)
	for itemType, items := range h.Items {
		counts[itemType] = len(items)
	}
	return counts
}

type HookManifest struct {
	Name        string          `yaml:"name"`
	Type        config.HookType `yaml:"type"`
	Timeout     int             `yaml:"timeout,omitempty"`
	Command     string          `yaml:"command,omitempty"`
	Interpreter string          `yaml:"interpreter,omitempty"`
	Matcher     string          `yaml:"matcher,omitempty"`
	Inline      string          `yaml:"inline,omitempty"`
}

func GetHookManifest(hubDir, hookName string) (*HookManifest, error) {
	hookDir := filepath.Join(hubDir, string(config.HubHooks), hookName)
	if hooksJSON, err := GetHooksJSON(hookDir); err == nil && hooksJSON != nil {
		return hooksJSONToManifest(hooksJSON, hookName)
	}
	var manifest HookManifest
	if err := loadYAMLFile(filepath.Join(hookDir, "hook.yaml"), &manifest); err != nil {
		return nil, err
	}
	return &manifest, nil
}

func loadYAMLFile[T any](path string, out *T) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return yaml.Unmarshal(data, out)
}

func saveYAMLFile(dir, filename string, v any) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := yaml.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, filename), data, 0644)
}

func listManifestDirs[T any](baseDir string, skipHidden bool, loadFn func(string) (*T, error)) ([]*T, error) {
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*T
	for _, e := range entries {
		if !e.IsDir() || (skipHidden && e.Name()[0] == '.') {
			continue
		}
		if item, err := loadFn(e.Name()); err == nil {
			out = append(out, item)
		}
	}
	return out, nil
}

func GetHooksJSON(hookDir string) (*config.HooksJSON, error) {
	data, err := os.ReadFile(filepath.Join(hookDir, "hooks.json"))
	if err != nil {
		return nil, err
	}
	var hooksJSON config.HooksJSON
	if err := json.Unmarshal(data, &hooksJSON); err != nil {
		return nil, err
	}
	return &hooksJSON, nil
}

func SaveHooksJSON(hookDir string, hooksJSON *config.HooksJSON) error {
	data, err := json.MarshalIndent(hooksJSON, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(hookDir, "hooks.json"), data, 0644)
}

func hooksJSONToManifest(hooksJSON *config.HooksJSON, hookName string) (*HookManifest, error) {
	for hookType, entries := range hooksJSON.Hooks {
		if len(entries) > 0 && len(entries[0].Hooks) > 0 {
			cmd := entries[0].Hooks[0]
			return &HookManifest{
				Name: hookName, Type: hookType, Timeout: cmd.Timeout,
				Command: cmd.Command, Matcher: entries[0].Matcher,
			}, nil
		}
	}
	return &HookManifest{Name: hookName}, nil
}

func (m *HookManifest) GetHookCommand(hookDir string) string {
	if m.Inline != "" {
		return m.Inline
	}
	if len(m.Command) > 0 && m.Command[0] == '/' {
		return m.Command
	}
	return filepath.Join(hookDir, m.Command)
}
