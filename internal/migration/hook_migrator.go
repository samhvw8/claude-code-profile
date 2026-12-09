package migration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

// HookMigrator handles the migration of hooks to the hub.
type HookMigrator struct {
	paths    *config.Paths
	symMgr   *symlink.Manager
	rollback *Rollback
}

func NewHookMigrator(paths *config.Paths, rollback *Rollback) *HookMigrator {
	return &HookMigrator{paths: paths, symMgr: symlink.New(), rollback: rollback}
}

// MigratedHook represents a successfully migrated hook.
type MigratedHook struct {
	Name         string
	HubPath      string
	OriginalPath string
	HooksJSON    *config.HooksJSON
	HookType     config.HookType
}

// MigrateHooks migrates all hooks according to the plan.
func (m *HookMigrator) MigrateHooks(plan *HookMigrationPlan, profileDir string) ([]MigratedHook, error) {
	hooksHubDir := m.paths.HubItemDir(config.HubHooks)
	if err := os.MkdirAll(hooksHubDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create hooks hub dir: %w", err)
	}

	var migrated []MigratedHook
	usedNames := make(map[string]int)
	addHooks := func(hooks []ClassifiedHook, label string, inline, external bool) error {
		for _, h := range hooks {
			mh, err := m.writeMigratedHook(h, usedNames, hooksHubDir, inline, external)
			if err != nil {
				return fmt.Errorf("failed to migrate %s hook: %w", label, err)
			}
			migrated = append(migrated, *mh)
		}
		return nil
	}

	if err := addHooks(plan.Inside, "inside", false, false); err != nil {
		return nil, err
	}
	if err := addHooks(plan.Inline, "inline", true, false); err != nil {
		return nil, err
	}
	for _, d := range plan.Decisions {
		switch d.Choice {
		case HookChoiceCopy:
			mh, err := m.writeMigratedHook(d.Hook, usedNames, hooksHubDir, false, false)
			if err != nil {
				return nil, fmt.Errorf("failed to migrate outside hook: %w", err)
			}
			migrated = append(migrated, *mh)
		case HookChoiceKeep:
			mh, err := m.writeMigratedHook(d.Hook, usedNames, hooksHubDir, false, true)
			if err != nil {
				return nil, fmt.Errorf("failed to create external hook reference: %w", err)
			}
			migrated = append(migrated, *mh)
		}
	}
	if err := m.createProfileSymlinks(migrated, profileDir); err != nil {
		return nil, err
	}
	return migrated, nil
}

func (m *HookMigrator) writeMigratedHook(hook ClassifiedHook, usedNames map[string]int, hooksHubDir string, inline, external bool) (*MigratedHook, error) {
	name := m.uniqueName(GenerateHookName(hook.ExtractedHook), usedNames)
	hookDir := filepath.Join(hooksHubDir, name)
	targetDir := hookDir
	if !inline && !external {
		targetDir = filepath.Join(hookDir, "scripts")
	}
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return nil, err
	}
	m.rollback.AddDir(hookDir)

	var cmd string
	origPath := hook.FilePath
	switch {
	case inline:
		cmd = hook.Command
		origPath = ""
	case external:
		cmd = expandHome(hook.FilePath)
	default:
		scriptName := filepath.Base(hook.FilePath)
		srcPath, dstPath := expandHome(hook.FilePath), filepath.Join(targetDir, scriptName)
		if hook.Location == HookLocationInside {
			if err := moveItem(srcPath, dstPath); err != nil {
				return nil, fmt.Errorf("failed to move hook file: %w", err)
			}
			m.rollback.AddMove(dstPath, srcPath)
		} else if err := copyRecursive(srcPath, dstPath); err != nil {
			return nil, fmt.Errorf("failed to copy hook file: %w", err)
		}
		cmd = "${CLAUDE_PLUGIN_ROOT}/scripts/" + scriptName
		if hook.Interpreter != "" {
			cmd = hook.Interpreter + " " + cmd
		}
	}

	timeout := hook.Timeout
	if timeout == 0 {
		timeout = config.DefaultHookTimeout()
	}
	hooksJSON := config.NewHooksJSON()
	hooksJSON.AddHook(hook.HookType, hook.Matcher, cmd, timeout)
	if err := writeJSONFile(filepath.Join(hookDir, "hooks.json"), hooksJSON); err != nil {
		return nil, fmt.Errorf("failed to marshal hooks.json: %w", err)
	}
	return &MigratedHook{Name: name, HubPath: hookDir, OriginalPath: origPath, HooksJSON: hooksJSON, HookType: hook.HookType}, nil
}

func (m *HookMigrator) createProfileSymlinks(migrated []MigratedHook, profileDir string) error {
	profileHooksDir := filepath.Join(profileDir, string(config.HubHooks))
	if err := os.MkdirAll(profileHooksDir, 0755); err != nil {
		return fmt.Errorf("failed to create profile hooks dir: %w", err)
	}
	for _, hook := range migrated {
		if err := m.symMgr.Create(filepath.Join(profileHooksDir, hook.Name), hook.HubPath); err != nil {
			return fmt.Errorf("failed to create symlink for %s: %w", hook.Name, err)
		}
	}
	return nil
}

func (m *HookMigrator) uniqueName(base string, used map[string]int) string {
	name := base
	if count, exists := used[base]; exists {
		name = fmt.Sprintf("%s-%d", base, count+1)
	}
	used[base]++
	return name
}

func toHomeRelative(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home) {
		return "$HOME" + p[len(home):]
	}
	return p
}

// BuildSettingsCommandFromHooksJSON replaces ${CLAUDE_PLUGIN_ROOT} with portable $HOME path.
func BuildSettingsCommandFromHooksJSON(command, hookDir string) string {
	if strings.Contains(command, "${CLAUDE_PLUGIN_ROOT}") {
		return strings.ReplaceAll(command, "${CLAUDE_PLUGIN_ROOT}", toHomeRelative(hookDir))
	}
	return command
}

// BuildSettingsCommand builds the command string for legacy HookManifest entries.
func BuildSettingsCommand(manifest *HookManifest, profileHooksDir string) string {
	if manifest.Inline != "" {
		return manifest.Inline
	}
	absPath := manifest.Command
	if !strings.HasPrefix(absPath, "/") {
		absPath = toHomeRelative(filepath.Join(profileHooksDir, manifest.Name, manifest.Command))
	}
	if manifest.Interpreter != "" {
		return manifest.Interpreter + " " + absPath
	}
	return absPath
}
