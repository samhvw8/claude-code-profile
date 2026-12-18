package harness

import (
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func agySummary(r profile.AgyResult) SyncSummary {
	return SyncSummary{
		Root:     profile.AgyConfigDir(),
		Written:  r.Written,
		Linked:   r.Linked,
		Removed:  r.Removed,
		Edited:   r.Edited,
		Occupied: r.Occupied,
		Skipped:  r.Skipped,
		Notes:    r.Notes,
		Style:    r.Style,
		Hooks:    r.Hooks,
		Commands: r.Commands,
		MCP:      r.MCP,
	}
}

var agyHarness = &Harness{
	ID:            profile.HarnessAgy,
	Binary:        "agy",
	EnvProfileVar: "CCP_AGY_PROFILE",
	GlobalDir:     func(*config.Paths) string { return profile.AgyConfigDir() },
	OptedIn:       profile.AgyOptedIn,
	SyncedProfile: profile.AgySyncedProfile,
	Sync: func(paths *config.Paths, p *profile.Profile) (SyncSummary, error) {
		r, err := profile.AgySync(paths, p)
		return agySummary(r), err
	},
	Follow: func(paths *config.Paths, p *profile.Profile) (SyncSummary, bool, error) {
		r, ran, err := profile.AgyFollowProfile(paths, p)
		return agySummary(r), ran, err
	},
	SessionLaunch: func(paths *config.Paths, p *profile.Profile, opts LaunchOptions) (SessionLaunchResult, error) {
		flags, env, used, err := profile.AgySessionLaunch(paths, p, opts.Account, opts.StyleOverride, opts.SettingsPath, opts.UserArgs)
		return SessionLaunchResult{Flags: flags, Env: env, UsedRender: used}, err
	},
	Account: &AccountDriver{
		Profileless: true,
		TokenPath:   func(_ *config.Paths, name string) string { p, _ := profile.AgyTokenPath(name); return p },
		DataDir:     profile.AgyAccountDataDir,
		Create:      profile.CreateAgyAccount,
	},
}
