package cmd

import (
	"fmt"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

// followHarnesses brings every harness the user opted into in step after the
// given profile changed, when that profile is the active one. It is the one
// place a change reaches the other harnesses, so they all follow the same
// events. omp gets only its output style here: its links and context follow
// profile switches ('ccp use -g', bootstrap) on their own. Failures are
// warnings: the change itself already happened.
func followHarnesses(paths *config.Paths, profileName string) {
	followHarnessesExcept(paths, profileName, nil)
}

func followHarnessesExcept(paths *config.Paths, profileName string, skip []string) {
	// Accounts and token-run folders linked to the profile see its new
	// top-level entries now, not only when 'ccp run/session/env --account' runs again.
	profile.RefreshAccounts(paths, profileName)

	// A corrupt output-style ledger is repaired before anything follows, so the
	// loss is reported once, here, rather than as a warning per harness.
	notes, err := profile.RepairStyleLedger(paths)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: %v\n", err)
	}
	for _, note := range notes {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", note)
	}

	if !slices.Contains(skip, "opencode") {
		followOpencode(paths, profileName)
	}
	if !slices.Contains(skip, "agy") {
		followAgy(paths, profileName)
	}
	if !slices.Contains(skip, "codex") {
		followCodex(paths, profileName)
	}
	followCustomHarnessesExcept(paths, profileName, skip)

	active := harnessProfile(paths, profileName)
	if active == nil {
		return
	}
	if !slices.Contains(skip, "pi") {
		if res, err := profile.PiFollowProfile(paths, active); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not sync pi: %v\n", err)
		} else if res.HasChanges() {
			fmt.Println("pi:")
			reportHarnessResult(res, false)
		}
	}
	if !slices.Contains(skip, "omp") {
		lines, err := profile.OmpRefreshStyle(paths, active)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not sync omp: %v\n", err)
			return
		}
		for _, line := range lines {
			fmt.Printf("omp: %s\n", line)
		}
	}
}

// Commands that change hub items in place — renaming, removing or updating
// them, installing from a source — follow the active profile when they
// succeed: a renamed or rewritten style would otherwise keep loading its old
// text in the other harnesses until some unrelated command removed it.
func init() {
	for _, cmd := range []*cobra.Command{hubRenameCmd, hubRemoveCmd, hubUpdateCmd, installCmd, sourceInstallCmd, sourceUpdateCmd} {
		cmd.PostRun = followActive
	}
}

// followActive runs followHarnesses for the active profile, if there is one.
func followActive(*cobra.Command, []string) {
	paths, err := config.ResolvePaths()
	if err != nil || !paths.IsInitialized() {
		return
	}
	if active := globalActive(paths); active != nil {
		followHarnesses(paths, active.Name)
	}
}

// warnInactiveCarrier says, for a manual sync of a profile that is not the
// active one, that the global style carrier will not keep its style.
func warnInactiveCarrier(paths *config.Paths, p *profile.Profile) {
	active := globalActive(paths)
	if active != nil && active.Name != p.Name {
		fmt.Printf("  note: output-style carriers follow the active profile ('%s'); its next change replaces '%s''s style\n",
			active.Name, p.Name)
	}
}

// globalActive is the profile ~/.claude points at. The global harnesses (pi,
// omp, opencode, agy) mirror that one only, whatever CLAUDE_CONFIG_DIR says:
// a command run from an account or project session must not push its profile
// into every other harness session.
func globalActive(paths *config.Paths) *profile.Profile {
	global := *paths
	global.ClaudeDir = paths.GlobalClaudeDir
	if !global.ClaudeDirIsSymlink() {
		return nil
	}
	active, err := profile.NewManager(&global).GetActive()
	if err != nil {
		return nil
	}
	return active
}

// harnessProfile returns the profile the global harnesses should follow after
// profileName changed: the ~/.claude profile when it is profileName, else nil.
func harnessProfile(paths *config.Paths, profileName string) *profile.Profile {
	if active := globalActive(paths); active != nil && active.Name == profileName {
		return active
	}
	return nil
}
