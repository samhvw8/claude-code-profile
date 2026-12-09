package config

// Settings represents the Claude Code settings.json structure
type Settings struct {
	Hooks map[HookType][]SettingsHookEntry `json:"hooks,omitempty"`
}

// SettingsHookEntry represents a hook entry in settings.json
type SettingsHookEntry struct {
	Matcher string                `json:"matcher,omitempty"`
	Hooks   []SettingsHookCommand `json:"hooks"`
}

// SettingsHookCommand represents a command in settings.json
type SettingsHookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

// NewSettingsHookEntry creates a hook entry for settings.json
func NewSettingsHookEntry(matcher, command string, timeout int) SettingsHookEntry {
	return SettingsHookEntry{
		Matcher: matcher,
		Hooks: []SettingsHookCommand{{
			Type:    "command",
			Command: command,
			Timeout: timeout,
		}},
	}
}
