package profile

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
)

const SettingsFragmentFile = "settings-fragment.json"

// GenerateSettings creates a complete settings map: base template → deep merge fragment → hooks.
func GenerateSettings(manifest *Manifest, paths *config.Paths, profileDir string) (map[string]any, error) {
	settings := make(map[string]any)
	if manifest.SettingsTemplate != "" {
		tmpl, err := hub.NewTemplateManager(paths.HubDir).Load(manifest.SettingsTemplate)
		if err != nil {
			return nil, fmt.Errorf("failed to load template %s: %w", manifest.SettingsTemplate, err)
		}
		maps.Copy(settings, tmpl.Settings)
	}
	fragment, err := loadFragment(profileDir)
	if err != nil {
		return nil, err
	}
	if fragment != nil {
		settings = deepMerge(settings, fragment)
	}
	hubHooks, err := GenerateSettingsHooks(paths, profileDir, manifest)
	if err != nil {
		return nil, err
	}
	if len(hubHooks) > 0 {
		mergeHubHooks(settings, hubHooks)
	}
	return settings, nil
}

// FragmentExists reports whether settings-fragment.json exists in the profile directory.
func FragmentExists(profileDir string) bool {
	_, err := os.Stat(filepath.Join(profileDir, SettingsFragmentFile))
	return err == nil
}

func mergeHubHooks(settings map[string]any, hubHooks map[config.HookType][]config.SettingsHookEntry) {
	existing, hasExisting := settings["hooks"].(map[string]any)
	if !hasExisting {
		settings["hooks"] = hubHooks
		return
	}
	for hookType, entries := range hubHooks {
		key := string(hookType)
		if _, exists := existing[key]; exists {
			continue
		}
		data, err := json.Marshal(entries)
		if err != nil {
			continue
		}
		var arr any
		_ = json.Unmarshal(data, &arr)
		existing[key] = arr
	}
	settings["hooks"] = existing
}

func loadFragment(profileDir string) (map[string]any, error) {
	data, err := os.ReadFile(filepath.Join(profileDir, SettingsFragmentFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to read settings fragment: %w", err)
	}
	var fragment map[string]any
	if err := json.Unmarshal(data, &fragment); err != nil {
		return nil, fmt.Errorf("failed to parse settings fragment: %w", err)
	}
	return fragment, nil
}

// DiffSettings returns keys in current that differ from base.
func DiffSettings(base, current map[string]any) map[string]any {
	return diffSettingsMap(base, current, false)
}

// PreviewFragment computes the fragment diff without writing to disk.
func PreviewFragment(paths *config.Paths, profileDir string, manifest *Manifest) (map[string]any, error) {
	return computeFragment(paths, profileDir, manifest)
}

// UpdateFragment computes and writes settings-fragment.json (removing it when empty).
func UpdateFragment(paths *config.Paths, profileDir string, manifest *Manifest) (map[string]any, error) {
	fragment, err := computeFragment(paths, profileDir, manifest)
	if err != nil {
		return nil, err
	}
	fragmentPath := filepath.Join(profileDir, SettingsFragmentFile)
	if len(fragment) == 0 {
		_ = os.Remove(fragmentPath)
		return fragment, nil
	}
	if err := writeJSONFile(fragmentPath, fragment); err != nil {
		return nil, fmt.Errorf("failed to write fragment: %w", err)
	}
	return fragment, nil
}

func computeFragment(paths *config.Paths, profileDir string, manifest *Manifest) (map[string]any, error) {
	currentData, err := os.ReadFile(filepath.Join(profileDir, "settings.json"))
	if err != nil {
		return nil, fmt.Errorf("failed to read settings.json: %w", err)
	}
	var current map[string]any
	if err := json.Unmarshal(currentData, &current); err != nil {
		return nil, fmt.Errorf("failed to parse settings.json: %w", err)
	}
	delete(current, "hooks")

	base := make(map[string]any)
	if manifest.SettingsTemplate != "" {
		tmpl, err := hub.NewTemplateManager(paths.HubDir).Load(manifest.SettingsTemplate)
		if err != nil {
			return nil, fmt.Errorf("failed to load template %s: %w", manifest.SettingsTemplate, err)
		}
		base = tmpl.Settings
	}
	return diffSettingsMap(base, current, true), nil
}

func diffSettingsMap(base, current map[string]any, markRemovals bool) map[string]any {
	diff := make(map[string]any)
	for k, cv := range current {
		bv, exists := base[k]
		if !exists {
			diff[k] = cv
			continue
		}
		cm, cok := cv.(map[string]any)
		bm, bok := bv.(map[string]any)
		if cok && bok {
			if sub := diffSettingsMap(bm, cm, markRemovals); len(sub) > 0 {
				diff[k] = sub
			}
			continue
		}
		if !reflect.DeepEqual(bv, cv) {
			diff[k] = cv
		}
	}
	if markRemovals {
		for k := range base {
			if _, ok := current[k]; !ok && k != "hooks" {
				diff[k] = nil
			}
		}
	}
	return diff
}

func deepMerge(dst, src map[string]any) map[string]any {
	result := make(map[string]any, len(dst))
	maps.Copy(result, dst)
	for k, srcVal := range src {
		if srcVal == nil {
			delete(result, k)
			continue
		}
		srcMap, srcOK := srcVal.(map[string]any)
		dstMap, dstOK := result[k].(map[string]any)
		switch {
		case srcOK && dstOK:
			result[k] = deepMerge(dstMap, srcMap)
		case srcOK:
			result[k] = stripNullsMap(srcMap)
		default:
			result[k] = srcVal
		}
	}
	return result
}
