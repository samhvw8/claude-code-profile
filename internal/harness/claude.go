package harness

import (
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var claudeHarness = &Harness{
	ID:     profile.HarnessClaude,
	Binary: "claude",
	GlobalDir: func(paths *config.Paths) string {
		if paths == nil {
			return ""
		}
		return paths.GlobalClaudeDir
	},
	OptedIn: func(paths *config.Paths) bool {
		return paths != nil && paths.IsInitialized()
	},
	SyncedProfile: func(paths *config.Paths) string {
		if paths == nil {
			return ""
		}
		globalPaths := *paths
		globalPaths.ClaudeDir = paths.GlobalClaudeDir
		active, err := profile.NewManager(&globalPaths).GetActive()
		if err != nil || active == nil {
			return ""
		}
		return active.Name
	},
	Account: &AccountDriver{
		Profileless: false,
	},
}
