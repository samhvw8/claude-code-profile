package config

type HookType string

const (
	HookSessionStart     HookType = "SessionStart"
	HookUserPromptSubmit HookType = "UserPromptSubmit"
	HookPreToolUse       HookType = "PreToolUse"
	HookPostToolUse      HookType = "PostToolUse"
	HookStop             HookType = "Stop"
	HookSubagentStop     HookType = "SubagentStop"
)

func AllHookTypes() []HookType {
	return []HookType{HookSessionStart, HookUserPromptSubmit, HookPreToolUse, HookPostToolUse, HookStop, HookSubagentStop}
}

type HookConfig struct {
	Name        string   `yaml:"name" json:"name"`
	Type        HookType `yaml:"type" json:"type"`
	Command     string   `yaml:"command,omitempty" json:"command,omitempty"`
	Timeout     int      `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Matcher     string   `yaml:"matcher,omitempty" json:"matcher,omitempty"`
	Interpreter string   `yaml:"-" json:"-"` // keep compatible if any
}

func DefaultHookTimeout() int { return 60 }

type HooksJSON struct {
	Hooks map[HookType][]HookEntry `json:"hooks"`
}

type HookEntry struct {
	Matcher string        `json:"matcher,omitempty"`
	Hooks   []HookCommand `json:"hooks"`
}

type HookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

func NewHooksJSON() *HooksJSON { return &HooksJSON{Hooks: make(map[HookType][]HookEntry)} }

func (h *HooksJSON) AddHook(hookType HookType, matcher, command string, timeout int) {
	h.Hooks[hookType] = append(h.Hooks[hookType], HookEntry{
		Matcher: matcher,
		Hooks:   []HookCommand{{Type: "command", Command: command, Timeout: timeout}},
	})
}

func (h *HooksJSON) GetHooks(hookType HookType) []HookEntry { return h.Hooks[hookType] }
