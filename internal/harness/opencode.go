package harness

import (
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func opencodeSummary(r profile.OpencodeResult) SyncSummary {
	return SyncSummary{
		Root:         profile.OpencodeConfigDir(),
		Written:      r.Written,
		Removed:      r.Removed,
		Edited:       r.Edited,
		Occupied:     r.Occupied,
		Skipped:      r.Skipped,
		Style:        r.Style,
		Hooks:        r.Hooks,
		Instructions: r.Instructions,
	}
}

var opencodeHarness = &Harness{
	ID:            "opencode",
	Binary:        "opencode",
	EnvProfileVar: "CCP_OPENCODE_PROFILE",
	GlobalDir:     func(*config.Paths) string { return profile.OpencodeConfigDir() },
	OptedIn:       profile.OpencodeOptedIn,
	SyncedProfile: profile.OpencodeSyncedProfile,
	Sync: func(paths *config.Paths, p *profile.Profile) (SyncSummary, error) {
		r, err := profile.OpencodeSync(paths, p)
		return opencodeSummary(r), err
	},
	Follow: func(paths *config.Paths, p *profile.Profile) (SyncSummary, bool, error) {
		r, ran, err := profile.OpencodeFollowProfile(paths, p)
		return opencodeSummary(r), ran, err
	},
	SessionLaunch: func(paths *config.Paths, p *profile.Profile, opts LaunchOptions) (SessionLaunchResult, error) {
		flags, env, used, err := profile.OpencodeSessionLaunch(paths, p, opts.StyleOverride, opts.UserArgs, opts.BaseEnv)
		return SessionLaunchResult{Flags: flags, Env: env, UsedRender: used}, err
	},
}
