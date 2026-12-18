package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
)

func resolveHooksJSON(profileHookDir, fallbackDir string, errCtx string, hooks map[config.HookType][]config.SettingsHookEntry) (bool, error) {
	hooksJSON, err := hub.GetHooksJSON(profileHookDir)
	if errors.Is(err, os.ErrNotExist) {
		hooksJSON, err = hub.GetHooksJSON(fallbackDir)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("failed to read hooks.json for %s: %w", errCtx, err)
	}
	if err == nil && hooksJSON != nil {
		processHooksJSON(hooksJSON, profileHookDir, hooks)
		return true, nil
	}
	return false, nil
}

// GenerateSettingsHooks generates the hooks section for settings.json from linked hub hooks.
func GenerateSettingsHooks(paths *config.Paths, profileDir string, manifest *Manifest) (map[config.HookType][]config.SettingsHookEntry, error) {
	hooks := make(map[config.HookType][]config.SettingsHookEntry)
	profileHooksDir := filepath.Join(profileDir, "hooks")
	seen := make(map[string]bool)

	for _, hookName := range manifest.Hub.Hooks {
		if seen[hookName] {
			continue
		}
		seen[hookName] = true
		hookDir := filepath.Join(profileHooksDir, hookName)
		ok, err := resolveHooksJSON(hookDir, paths.HubItemPath(config.HubHooks, hookName), "hook "+hookName, hooks)
		if err != nil {
			return nil, err
		}
		if ok {
			continue
		}
		if hookManifest, err := hub.GetHookManifest(paths.HubDir, hookName); err == nil {
			processLegacyHook(hookManifest, profileHooksDir, hookName, hooks)
		}
	}

	for hookType, entries := range legacyManifestHooks(profileDir, manifest) {
		hooks[hookType] = append(hooks[hookType], entries...)
	}

	for _, bundleName := range manifest.Hub.Bundles {
		bundle, err := hub.LoadBundle(paths.BundlesDir(), bundleName)
		if err != nil {
			continue
		}
		for _, hookName := range bundle.Members.Hooks {
			if seen[hookName] {
				continue
			}
			seen[hookName] = true
			hookDir := filepath.Join(profileHooksDir, hookName)
			if _, err := resolveHooksJSON(hookDir, filepath.Join(paths.BundleDir(bundleName), "hooks", hookName), "bundle hook "+bundleName+"/"+hookName, hooks); err != nil {
				return nil, err
			}
		}
	}
	return hooks, nil
}

func processHooksJSON(hooksJSON *config.HooksJSON, hookDir string, hooks map[config.HookType][]config.SettingsHookEntry) {
	for hookType, entries := range hooksJSON.Hooks {
		for _, hookEntry := range entries {
			for _, cmd := range hookEntry.Hooks {
				timeout := cmd.Timeout
				if timeout == 0 {
					timeout = config.DefaultHookTimeout()
				}
				entry := config.NewSettingsHookEntry(hookEntry.Matcher, resolvePluginRootPath(cmd.Command, hookDir), timeout)
				if cmd.Type != "" {
					entry.Hooks[0].Type = cmd.Type
				}
				hooks[hookType] = append(hooks[hookType], entry)
			}
		}
	}
}

func processLegacyHook(hookManifest *hub.HookManifest, profileHooksDir, hookName string, hooks map[config.HookType][]config.SettingsHookEntry) {
	command := buildLegacyCommand(hookManifest, profileHooksDir, hookName)
	if hookManifest.Interpreter != "" && hookManifest.Inline == "" {
		command = hookManifest.Interpreter + " " + command
	}
	timeout := hookManifest.Timeout
	if timeout == 0 {
		timeout = config.DefaultHookTimeout()
	}
	hooks[hookManifest.Type] = append(hooks[hookManifest.Type], config.NewSettingsHookEntry(hookManifest.Matcher, command, timeout))
}

func resolvePluginRootPath(command, hookDir string) string {
	if !strings.Contains(command, "${CLAUDE_PLUGIN_ROOT}") {
		return command
	}
	return strings.ReplaceAll(command, "${CLAUDE_PLUGIN_ROOT}", config.ToPortablePath(hookDir))
}

func buildLegacyCommand(hookManifest *hub.HookManifest, profileHooksDir, hookName string) string {
	if hookManifest.Inline != "" {
		return hookManifest.Inline
	}
	if len(hookManifest.Command) > 0 && hookManifest.Command[0] == '/' {
		return hookManifest.Command
	}
	return config.ToPortablePath(filepath.Join(profileHooksDir, hookName, hookManifest.Command))
}

func snapshotPath(paths *config.Paths, profileDir string) string {
	return filepath.Join(paths.CcpDir, "state", "settings", filepath.Base(profileDir)+".json")
}

// MoveSettingsSnapshot follows a profile rename; RemoveSettingsSnapshot a delete.
func MoveSettingsSnapshot(paths *config.Paths, oldDir, newDir string) error {
	err := os.Rename(snapshotPath(paths, oldDir), snapshotPath(paths, newDir))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func RemoveSettingsSnapshot(paths *config.Paths, profileDir string) error {
	err := os.Remove(snapshotPath(paths, profileDir))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func buildSettings(paths *config.Paths, profileDir string, manifest *Manifest) (final, generated map[string]any, err error) {
	raw, err := GenerateSettings(manifest, paths, profileDir)
	if err != nil {
		return nil, nil, err
	}
	if generated, err = toGeneric(raw); err != nil {
		return nil, nil, err
	}
	if final, err = toGeneric(raw); err != nil {
		return nil, nil, err
	}
	current, _ := readSettingsMap(profileDir)
	setHooks(final, mergeForeignHooks(hooksOf(final), foreignHooks(paths, profileDir, manifest, current)))
	return final, generated, nil
}

// PreviewSettings generates what settings.json would contain without writing it.
func PreviewSettings(paths *config.Paths, profileDir string, manifest *Manifest) ([]byte, error) {
	final, _, err := buildSettings(paths, profileDir, manifest)
	if err != nil {
		return nil, err
	}
	return marshalJSON(final)
}

// SettingsChanged reports whether generated settings differ from current settings.json.
func SettingsChanged(paths *config.Paths, profileDir string, manifest *Manifest) (bool, error) {
	newData, err := PreviewSettings(paths, profileDir, manifest)
	if err != nil {
		return false, err
	}
	oldData, err := os.ReadFile(filepath.Join(profileDir, "settings.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return true, nil
		}
		return false, err
	}
	return string(oldData) != string(newData), nil
}

// ApplySettings brings settings.json in line with the manifest without losing edits.
func ApplySettings(paths *config.Paths, profileDir string, manifest *Manifest, force bool) ([]string, error) {
	uncaptured, err := applySettings(paths, profileDir, manifest, force)
	if err == nil {
		if name, ok := CcpConfigDirProfile(paths, profileDir); ok {
			RefreshAccounts(paths, name)
		}
	}
	return uncaptured, err
}

func applySettings(paths *config.Paths, profileDir string, manifest *Manifest, force bool) ([]string, error) {
	if !force {
		uncaptured, err := UncapturedSettings(paths, profileDir, manifest)
		if err != nil {
			return nil, err
		}
		if len(uncaptured) > 0 {
			return uncaptured, SyncHooks(paths, profileDir, manifest)
		}
	}
	return nil, RegenerateSettings(paths, profileDir, manifest)
}

// UncapturedSettings returns top-level non-hook keys of settings.json that regenerating would lose.
func UncapturedSettings(paths *config.Paths, profileDir string, manifest *Manifest) ([]string, error) {
	current, err := readSettingsMap(profileDir)
	if err != nil || current == nil {
		return nil, err
	}
	_, generated, err := buildSettings(paths, profileDir, manifest)
	if err != nil {
		return nil, err
	}
	snapshot := loadSnapshot(paths, profileDir)
	current, generated, snapshot = stripNullsMap(current), stripNullsMap(generated), stripNullsMap(snapshot)
	delete(current, "hooks")
	delete(generated, "hooks")

	var keys []string
	for k, v := range current {
		if reflect.DeepEqual(generated[k], v) || (snapshot != nil && reflect.DeepEqual(snapshot[k], v)) {
			continue
		}
		keys = append(keys, k)
	}
	for k := range snapshot {
		if k != "hooks" && current[k] == nil && generated[k] != nil {
			_, onDisk := current[k]
			_, regenerated := generated[k]
			if !onDisk && regenerated {
				keys = append(keys, k)
			}
		}
	}
	sort.Strings(keys)
	return keys, nil
}

// SyncHooks rewrites only the hooks key of settings.json from linked hub hooks.
func SyncHooks(paths *config.Paths, profileDir string, manifest *Manifest) error {
	current, err := readSettingsMap(profileDir)
	if err != nil {
		return err
	}
	if current == nil {
		return RegenerateSettings(paths, profileDir, manifest)
	}
	final, generated, err := buildSettings(paths, profileDir, manifest)
	if err != nil {
		return err
	}
	setHooks(current, hooksOf(final))
	if err := writeJSONFile(filepath.Join(profileDir, "settings.json"), current); err != nil {
		return err
	}
	snapshot := loadSnapshot(paths, profileDir)
	if snapshot == nil {
		snapshot = generated
	}
	setHooks(snapshot, hooksOf(generated))
	return saveSnapshot(paths, profileDir, snapshot)
}

func foreignHooks(paths *config.Paths, profileDir string, manifest *Manifest, current map[string]any) map[string][]any {
	written := hooksOf(loadSnapshot(paths, profileDir))
	known := knownHookEntries(paths, profileDir, manifest)
	var dirs []string
	for _, dir := range []string{filepath.Join(profileDir, "hooks"), paths.HubItemDir(config.HubHooks), paths.BundlesDir()} {
		dir += string(filepath.Separator)
		dirs = append(dirs, dir, config.ToPortablePath(dir))
	}

	foreign := make(map[string][]any)
	for hookType, entries := range hooksOf(current) {
		list, _ := entries.([]any)
	entry:
		for _, entry := range list {
			data, _ := marshalJSON(entry)
			for _, dir := range dirs {
				if strings.Contains(string(data), dir) {
					continue entry
				}
			}
			if containsEntry(written[hookType], entry) || containsEntry(known[hookType], entry) {
				continue
			}
			foreign[hookType] = append(foreign[hookType], entry)
		}
	}
	return foreign
}

func knownHookEntries(paths *config.Paths, profileDir string, manifest *Manifest) map[string]any {
	hooks := make(map[config.HookType][]config.SettingsHookEntry)
	profileHooksDir := filepath.Join(profileDir, "hooks")
	if entries, err := os.ReadDir(paths.HubItemDir(config.HubHooks)); err == nil {
		for _, e := range entries {
			if hj, err := hub.GetHooksJSON(filepath.Join(paths.HubItemDir(config.HubHooks), e.Name())); err == nil && hj != nil {
				processHooksJSON(hj, filepath.Join(profileHooksDir, e.Name()), hooks)
			} else if hm, err := hub.GetHookManifest(paths.HubDir, e.Name()); err == nil {
				processLegacyHook(hm, profileHooksDir, e.Name(), hooks)
			}
		}
	}
	if bundles, err := os.ReadDir(paths.BundlesDir()); err == nil {
		for _, b := range bundles {
			bundle, err := hub.LoadBundle(paths.BundlesDir(), b.Name())
			if err != nil {
				continue
			}
			for _, name := range bundle.Members.Hooks {
				if hj, err := hub.GetHooksJSON(filepath.Join(paths.BundleDir(b.Name()), "hooks", name)); err == nil && hj != nil {
					processHooksJSON(hj, filepath.Join(profileHooksDir, name), hooks)
				}
			}
		}
	}
	for hookType, list := range legacyManifestHooks(profileDir, manifest) {
		hooks[hookType] = append(hooks[hookType], list...)
	}
	generic, _ := toGeneric(map[string]any{"hooks": hooks})
	return hooksOf(generic)
}

func mergeForeignHooks(hooks map[string]any, foreign map[string][]any) map[string]any {
	if len(foreign) == 0 {
		return hooks
	}
	if hooks == nil {
		hooks = make(map[string]any)
	}
	for hookType, entries := range foreign {
		for _, entry := range entries {
			if !containsEntry(hooks[hookType], entry) {
				list, _ := hooks[hookType].([]any)
				hooks[hookType] = append(list, entry)
			}
		}
	}
	return hooks
}

func containsEntry(list any, entry any) bool {
	entries, _ := list.([]any)
	for _, e := range entries {
		if reflect.DeepEqual(e, entry) {
			return true
		}
	}
	return false
}

func hooksOf(settings map[string]any) map[string]any {
	hooks, _ := settings["hooks"].(map[string]any)
	return hooks
}

func setHooks(settings, hooks map[string]any) {
	if len(hooks) == 0 {
		delete(settings, "hooks")
		return
	}
	settings["hooks"] = hooks
}

func stripNullsMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if v == nil {
			continue
		}
		if sub, ok := v.(map[string]any); ok {
			v = stripNullsMap(sub)
		}
		out[k] = v
	}
	return out
}

func toGeneric(v any) (map[string]any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = make(map[string]any)
	}
	return m, nil
}

func loadSnapshot(paths *config.Paths, profileDir string) map[string]any {
	path := snapshotPath(paths, profileDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "Warning: ignoring %s: %v\n", path, err)
		}
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: ignoring corrupt %s: %v\n", path, err)
		return nil
	}
	if m == nil {
		m = make(map[string]any)
	}
	return m
}

func saveSnapshot(paths *config.Paths, profileDir string, snapshot map[string]any) error {
	path := snapshotPath(paths, profileDir)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return writeJSONFile(path, snapshot)
}

func readSettingsMap(profileDir string) (map[string]any, error) {
	data, err := os.ReadFile(filepath.Join(profileDir, "settings.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("settings.json is not valid JSON (%v): fix it, or regenerate it with 'ccp profile sync --force', which keeps the old file as settings.json.bak", err)
	}
	if m == nil {
		m = make(map[string]any)
	}
	return m, nil
}

// RegenerateSettings regenerates settings.json from template, fragment, and hub hooks.
func RegenerateSettings(paths *config.Paths, profileDir string, manifest *Manifest) error {
	settingsPath := filepath.Join(profileDir, "settings.json")
	if _, err := readSettingsMap(profileDir); err != nil {
		if data, readErr := os.ReadFile(settingsPath); readErr == nil {
			if err := os.WriteFile(settingsPath+".bak", data, 0644); err != nil {
				return fmt.Errorf("could not back up unreadable settings.json: %w", err)
			}
			fmt.Fprintf(os.Stderr, "Warning: settings.json was not valid JSON; kept it as settings.json.bak\n")
		}
	}
	final, generated, err := buildSettings(paths, profileDir, manifest)
	if err != nil {
		return err
	}
	if err := writeJSONFile(settingsPath, final); err != nil {
		return err
	}
	return saveSnapshot(paths, profileDir, generated)
}

func marshalJSON(data any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeJSONFile(path string, data any) error {
	b, err := marshalJSON(data)
	if err != nil {
		return err
	}
	return writeFileAtomicMode(path, b, 0644)
}

// SettingsHaveHooks reports whether settings.json has a hooks key.
func SettingsHaveHooks(profileDir string) bool {
	current, err := readSettingsMap(profileDir)
	return err == nil && hooksOf(current) != nil
}

// CountHookEntries returns how many settings.json hook entries the profile generates.
func CountHookEntries(paths *config.Paths, profileDir string, manifest *Manifest) int {
	hooks, err := GenerateSettingsHooks(paths, profileDir, manifest)
	if err != nil {
		return 0
	}
	n := 0
	for _, entries := range hooks {
		n += len(entries)
	}
	return n
}
