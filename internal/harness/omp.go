package harness

import (
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func ompSummary(r profile.OmpLinkResult) SyncSummary {
	return SyncSummary{
		Root:     profile.OmpAgentDir(),
		Linked:   r.Linked,
		Removed:  r.Removed,
		Skipped:  r.Skipped,
		Notes:    r.Notes,
		Style:    r.Context,
		Occupied: r.LeftBehind,
	}
}

var ompHarness = &Harness{
	ID:            "omp",
	Binary:        "omp",
	EnvProfileVar: "CCP_OMP_PROFILE",
	GlobalDir:     func(*config.Paths) string { return profile.OmpAgentDir() },
	OptedIn: func(paths *config.Paths) bool {
		ok, err := profile.OmpOptedIn(paths)
		return err == nil && ok
	},
	SyncedProfile: profile.OmpSyncedProfile,
	Sync: func(paths *config.Paths, p *profile.Profile) (SyncSummary, error) {
		r, err := profile.OmpSync(paths, p)
		return ompSummary(r), err
	},
	SessionLaunch: func(paths *config.Paths, p *profile.Profile, opts LaunchOptions) (SessionLaunchResult, error) {
		flags, env, unset, used, err := profile.OmpSessionLaunch(paths, p, opts.StyleOverride, opts.UserArgs, opts.BaseEnv)
		return SessionLaunchResult{Flags: flags, Env: env, UnsetEnv: unset, UsedRender: used}, err
	},
}
