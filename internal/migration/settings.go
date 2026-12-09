package migration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

type SettingsHookEntry struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
	Type    string `json:"type"`
}

type SettingsHook struct {
	Hooks   []SettingsHookEntry `json:"hooks"`
	Matcher string              `json:"matcher,omitempty"`
}

type SettingsFile struct {
	Hooks map[string][]SettingsHook `json:"hooks,omitempty"`
	raw   map[string]json.RawMessage
}

type ExtractedHook struct {
	HookType    config.HookType
	Command     string
	FilePath    string
	Interpreter string
	IsInside    bool
	IsInline    bool
	Matcher     string
	Timeout     int
	EntryIndex  int
	HookIndex   int
}

func ParseSettings(path string) (*SettingsFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var settings SettingsFile
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &settings.raw); err != nil {
		settings.raw = make(map[string]json.RawMessage)
	}
	return &settings, nil
}

func ExtractHookPaths(settings *SettingsFile, claudeDir string) []ExtractedHook {
	var hooks []ExtractedHook
	for hookTypeName, hookArray := range settings.Hooks {
		hookType := config.HookType(hookTypeName)
		for entryIdx, hook := range hookArray {
			for hookIdx, entry := range hook.Hooks {
				interpreter, filePath := extractInterpreterAndPath(entry.Command)
				hooks = append(hooks, ExtractedHook{
					HookType:    hookType,
					Command:     entry.Command,
					FilePath:    filePath,
					Interpreter: interpreter,
					IsInside:    filePath != "" && isInsideDir(filePath, claudeDir),
					IsInline:    filePath == "",
					Matcher:     hook.Matcher,
					Timeout:     entry.Timeout,
					EntryIndex:  entryIdx,
					HookIndex:   hookIdx,
				})
			}
		}
	}
	return hooks
}

var (
	inlineShellConstructs = regexp.MustCompile(`\$\([^)]+\)|` + "`[^`]+`|" + `\$\{[^}]+\}`)
	nonAlnumDashRe        = regexp.MustCompile(`[^a-zA-Z0-9-]`)
)

func extractInterpreterAndPath(command string) (interpreter, filePath string) {
	prefixes := []string{
		"bash ", "sh ", "/bin/bash ", "/bin/sh ",
		"node ", "python ", "python3 ", "ruby ",
		"/usr/bin/node ", "/usr/bin/python ", "/usr/bin/python3 ",
	}
	cmdLower, remainingCmd := strings.ToLower(command), command
	for _, prefix := range prefixes {
		if strings.HasPrefix(cmdLower, prefix) {
			interpreter = strings.TrimSpace(prefix)
			if strings.Contains(interpreter, "/") {
				interpreter = filepath.Base(interpreter)
			}
			remainingCmd = command[len(prefix):]
			break
		}
	}
	remainingCmd = expandHome(remainingCmd)
	if isInlineScript(remainingCmd) {
		return interpreter, ""
	}
	tokens := strings.Fields(remainingCmd)
	if len(tokens) == 0 || (!strings.Contains(tokens[0], "/") && !strings.HasPrefix(tokens[0], ".")) {
		return interpreter, ""
	}
	return interpreter, tokens[0]
}

func expandHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	path = strings.ReplaceAll(path, "$HOME", home)
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[2:])
	}
	if path == "~" {
		return home
	}
	return path
}

func isInsideDir(path, dir string) bool {
	absPath, err1 := filepath.Abs(expandHome(path))
	absDir, err2 := filepath.Abs(expandHome(dir))
	if err1 != nil || err2 != nil {
		return false
	}
	if !strings.HasSuffix(absDir, string(filepath.Separator)) {
		absDir += string(filepath.Separator)
	}
	return strings.HasPrefix(absPath, absDir)
}

func isInlineScript(command string) bool {
	for _, pattern := range []string{"<<", "; ", " && ", " || ", "echo ", "cat ", "printf "} {
		if strings.Contains(command, pattern) {
			return true
		}
	}
	return inlineShellConstructs.MatchString(command)
}

func GenerateHookName(hook ExtractedHook) string {
	if hook.FilePath != "" {
		base := filepath.Base(hook.FilePath)
		return sanitizeName(strings.TrimSuffix(base, filepath.Ext(base)))
	}
	name := strings.ToLower(string(hook.HookType))
	if hook.Matcher != "" {
		name += "-" + strings.ToLower(hook.Matcher)
	}
	return sanitizeName(name)
}

func sanitizeName(name string) string {
	name = strings.NewReplacer(" ", "-", "_", "-").Replace(name)
	name = strings.ToLower(nonAlnumDashRe.ReplaceAllString(name, ""))
	for strings.Contains(name, "--") {
		name = strings.ReplaceAll(name, "--", "-")
	}
	if name = strings.Trim(name, "-"); name == "" {
		return "hook"
	}
	return name
}
