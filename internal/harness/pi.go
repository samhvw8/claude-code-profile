package harness

import (
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func piSummary(r profile.HarnessResult) SyncSummary {
	return SyncSummary{
		Root:     r.Root,
		Written:  r.Written,
		Linked:   r.Linked,
		Removed:  r.Removed,
		Edited:   r.Edited,
		Occupied: r.Occupied,
		Skipped:  r.Skipped,
		Style:    r.Style,
		Notes:    r.Notes,
	}
}

var piHarness = &Harness{
	ID:            "pi",
	Binary:        "pi",
	EnvProfileVar: "CCP_PI_PROFILE",
	GlobalDir:     func(*config.Paths) string { return profile.PiAgentDir() },
	OptedIn:       profile.PiOptedIn,
	SyncedProfile: profile.PiSyncedProfile,
	Sync: func(paths *config.Paths, p *profile.Profile) (SyncSummary, error) {
		r, err := profile.PiSync(paths, p)
		return piSummary(r), err
	},
	Follow: func(paths *config.Paths, p *profile.Profile) (SyncSummary, bool, error) {
		if !profile.PiOptedIn(paths) {
			return SyncSummary{}, false, nil
		}
		r, err := profile.PiFollowProfile(paths, p)
		return piSummary(r), true, err
	},
	Remove: func(paths *config.Paths) (SyncSummary, error) {
		r, err := profile.PiRemove(paths)
		return piSummary(r), err
	},
	SessionLaunch: func(paths *config.Paths, p *profile.Profile, opts LaunchOptions) (SessionLaunchResult, error) {
		flags, env, used, err := profile.PiSessionLaunch(paths, p, opts.StyleOverride, opts.UserArgs, opts.BaseEnv)
		return SessionLaunchResult{Flags: flags, Env: env, UsedRender: used}, err
	},
}
