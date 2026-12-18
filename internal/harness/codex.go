package harness

import (
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func codexSummary(r profile.CodexResult) SyncSummary {
	return SyncSummary{
		Root:     profile.CodexHomeDir(),
		Written:  r.Written,
		Linked:   r.Linked,
		Removed:  r.Removed,
		Edited:   r.Edited,
		Occupied: r.Occupied,
		Skipped:  r.Skipped,
		Notes:    r.Notes,
		Hooks:    r.Hooks,
		MCP:      r.MCP,
	}
}

var codexHarness = &Harness{
	ID:            profile.HarnessCodex,
	Binary:        "codex",
	EnvProfileVar: "CCP_CODEX_PROFILE",
	GlobalDir:     func(*config.Paths) string { return profile.CodexHomeDir() },
	OptedIn:       profile.CodexOptedIn,
	SyncedProfile: profile.CodexSyncedProfile,
	Sync: func(paths *config.Paths, p *profile.Profile) (SyncSummary, error) {
		r, err := profile.CodexSync(paths, p)
		return codexSummary(r), err
	},
	Follow: func(paths *config.Paths, p *profile.Profile) (SyncSummary, bool, error) {
		r, ran, err := profile.CodexFollowProfile(paths, p)
		return codexSummary(r), ran, err
	},
	Remove: func(paths *config.Paths) (SyncSummary, error) {
		r, err := profile.CodexRemove(paths)
		return codexSummary(r), err
	},
	SessionLaunch: func(paths *config.Paths, p *profile.Profile, opts LaunchOptions) (SessionLaunchResult, error) {
		flags, env, used, err := profile.CodexSessionLaunch(paths, p, opts.Account, opts.StyleOverride, opts.UserArgs, opts.BaseEnv)
		return SessionLaunchResult{Flags: flags, Env: env, UsedRender: used}, err
	},
	Account: &AccountDriver{
		Profileless: true,
		TokenPath:   profile.CodexTokenPath,
		Create:      profile.CreateCodexAccount,
	},
}
