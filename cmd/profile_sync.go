package cmd

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var profileSyncCmd = &cobra.Command{
	Use:   "sync [name]",
	Short: "Regenerate profile symlinks and settings.json",
	Long: `Sync a profile by regenerating hub item symlinks and settings.json based on profile.toml.

This command is useful when:
- Hub items have been added/removed and you want to update the profile
- Settings.json hooks are out of sync with the hub
- Symlinks are broken or missing

If no profile name is given, syncs the active profile.

Examples:
  ccp profile sync           # Sync active profile
  ccp profile sync default   # Sync the 'default' profile
  ccp profile sync --all     # Sync all profiles
  ccp profile sync --harness agy,omp   # Also sync agy and omp, opting them in

settings.json is regenerated from the settings template, settings-fragment.json
and linked hub hooks. If it holds edits that regeneration would drop (made by
hand or by Claude Code since the last 'ccp profile capture'), only its hooks are
updated and the affected keys are listed. Capture them to keep them, or pass
--force to discard them.

The harnesses ccp mirrors into (agy, omp, opencode, pi and custom harnesses)
hold one profile each: the active one. When you sync the active profile, every
harness you synced once before gets a full sync too, omp's links included.
--harness names harnesses to sync now, opting in the ones you never synced; with
a profile that is not active, it switches those harnesses to that profile.`,
	Args:              cobra.MaximumNArgs(1),
	ValidArgsFunction: completeProfileNames,
	RunE:              runProfileSync,
}

var (
	syncAll       bool
	syncForce     bool
	syncHarnesses []string
)

func init() {
	profileSyncCmd.Flags().BoolVar(&syncAll, "all", false, "Sync all profiles")
	profileSyncCmd.Flags().StringSliceVar(&syncHarnesses, "harness", nil, "Also sync these harnesses (agy, omp, opencode, pi or a custom harness id), opting them in")
	profileSyncCmd.Flags().BoolVarP(&syncForce, "force", "f", false, "Regenerate settings.json even if it discards edits not captured in settings-fragment.json")
	profileCmd.AddCommand(profileSyncCmd)
}

func runProfileSync(cmd *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}

	if !paths.IsInitialized() {
		return fmt.Errorf("ccp not initialized: run 'ccp init' first")
	}

	mgr := profile.NewManager(paths)

	if len(syncHarnesses) > 0 {
		if syncAll {
			return fmt.Errorf("--harness cannot take --all: each harness holds one profile")
		}
		// Check every name before anything is written.
		if err := checkHarnessIDs(paths, syncHarnesses); err != nil {
			return err
		}
	}

	if syncAll {
		// Sync all profiles
		profiles, err := mgr.List()
		if err != nil {
			return fmt.Errorf("failed to list profiles: %w", err)
		}

		for _, p := range profiles {
			fmt.Printf("Syncing profile: %s\n", p.Name)
			if err := syncProfile(paths, p, syncForce); err != nil {
				fmt.Fprintf(os.Stderr, "  Warning: %v\n", err)
			} else {
				fmt.Println("  Done")
				followHarnesses(paths, p.Name)
				syncOptedInOmp(paths, p.Name)
			}
		}
		return nil
	}

	// Get target profile
	var profileName string
	if len(args) > 0 {
		profileName = args[0]
	} else {
		// Use active profile
		active, err := mgr.GetActive()
		if err != nil {
			return fmt.Errorf("failed to get active profile: %w", err)
		}
		if active == nil {
			return fmt.Errorf("no active profile and no profile name specified")
		}
		profileName = active.Name
	}

	p, err := mgr.Get(profileName)
	if err != nil {
		return fmt.Errorf("failed to get profile: %w", err)
	}
	if p == nil {
		return fmt.Errorf("profile not found: %s", profileName)
	}

	fmt.Printf("Syncing profile: %s\n", p.Name)
	if err := syncProfile(paths, p, syncForce); err != nil {
		return err
	}
	fmt.Println("Done")
	if err := syncNamedHarnesses(paths, p, syncHarnesses); err != nil {
		return err
	}
	followHarnesses(paths, p.Name)
	if !slices.Contains(syncHarnesses, "omp") {
		syncOptedInOmp(paths, p.Name)
	}
	if len(syncHarnesses) == 0 {
		if active := globalActive(paths); active != nil && active.Name != p.Name {
			fmt.Printf("  note: the other harnesses hold the active profile ('%s'); pass --harness to switch them to '%s'\n",
				active.Name, p.Name)
		}
	}
	return nil
}

// builtinHarnesses are the harnesses 'profile sync --harness' knows by name.
var builtinHarnesses = []string{"agy", "omp", "opencode", "pi"}

// checkHarnessIDs rejects a name that is neither a built-in harness nor a
// custom harness ccp can load.
func checkHarnessIDs(paths *config.Paths, ids []string) error {
	valid := slices.Clone(builtinHarnesses)
	plugins, err := profile.DiscoverHarnesses(paths)
	if err != nil {
		return err
	}
	for _, pl := range plugins {
		if pl.Err == nil {
			valid = append(valid, pl.ID)
		}
	}
	for _, id := range ids {
		if !slices.Contains(valid, id) {
			return fmt.Errorf("unknown harness %q: use one of %s (Claude Code always syncs)", id, strings.Join(valid, ", "))
		}
	}
	return nil
}

// syncNamedHarnesses runs each harness's own explicit sync for p, as
// 'ccp <harness> sync <profile>' would. That also opts the harness in.
func syncNamedHarnesses(paths *config.Paths, p *profile.Profile, ids []string) error {
	if len(ids) > 0 {
		warnInactiveCarrier(paths, p)
	}
	for _, id := range ids {
		fmt.Printf("%s:\n", id)
		switch id {
		case "agy":
			r, err := profile.AgySync(paths, p)
			if err != nil {
				return fmt.Errorf("agy: %w", err)
			}
			reportAgyResult(r, true)
		case "opencode":
			r, err := profile.OpencodeSync(paths, p)
			if err != nil {
				return fmt.Errorf("opencode: %w", err)
			}
			reportOpencodeResult(r, true)
		case "pi":
			lines, err := profile.PiSync(paths, p)
			if err != nil {
				return fmt.Errorf("pi: %w", err)
			}
			if len(lines) == 0 {
				lines = []string{"already up to date"}
			}
			for _, line := range lines {
				fmt.Printf("  %s\n", line)
			}
		case "omp":
			r, err := profile.OmpSync(paths, p)
			if err != nil {
				return fmt.Errorf("omp: %w", err)
			}
			if !reportOmpSync(r) {
				fmt.Println("  already up to date")
			}
		default:
			r, err := profile.HarnessSync(paths, id, p)
			if err != nil {
				return fmt.Errorf("%s: %w", id, err)
			}
			reportHarnessResult(r, true)
		}
	}
	return nil
}

// syncOptedInOmp gives omp a full sync (links, RULES.md, AGENTS.md) when the
// active profile was synced and ccp already owns something in omp. A profile
// switch is the only other event that moves omp's links.
func syncOptedInOmp(paths *config.Paths, profileName string) {
	p := harnessProfile(paths, profileName)
	if p == nil {
		return
	}
	optedIn, err := profile.OmpOptedIn(paths)
	if err != nil || !optedIn {
		return
	}
	r, err := profile.OmpSync(paths, p)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not sync omp: %v\n", err)
		return
	}
	// Notes alone (an agent omp ignores) are standing facts, not changes:
	// 'ccp omp list' shows them, and repeating them on every sync is noise.
	if len(r.Linked)+len(r.Removed)+len(r.Context) > 0 {
		fmt.Println("omp:")
		reportOmpSync(r)
	}
}

// reportOmpSync prints an omp sync indented under its harness heading. It
// reports whether anything changed.
func reportOmpSync(r profile.OmpLinkResult) bool {
	for _, item := range r.Removed {
		fmt.Printf("  removed: %s\n", item)
	}
	for _, item := range r.Linked {
		fmt.Printf("  linked: %s\n", item)
	}
	for _, item := range r.Context {
		fmt.Printf("  %s\n", item)
	}
	for _, note := range r.Notes {
		fmt.Printf("  note: %s\n", note)
	}
	return len(r.Linked)+len(r.Removed)+len(r.Context) > 0
}

func syncProfile(paths *config.Paths, p *profile.Profile, force bool) error {
	if err := profile.SyncLinks(paths, p, func(format string, args ...any) { fmt.Printf(format, args...) }); err != nil {
		return err
	}

	// Regenerate settings.json
	hasFragment := profile.FragmentExists(p.Path)
	hasSources := len(p.Manifest.Hub.Hooks) > 0 || len(p.Manifest.Hub.Bundles) > 0 || len(p.Manifest.Hooks) > 0 ||
		p.Manifest.SettingsTemplate != "" || hasFragment || profile.SettingsHaveHooks(p.Path)

	if hasSources {
		changed, err := profile.SettingsChanged(paths, p.Path, p.Manifest)
		if err != nil {
			return fmt.Errorf("failed to check settings: %w", err)
		}

		if changed {
			uncaptured, err := profile.ApplySettings(paths, p.Path, p.Manifest, force)
			if err != nil {
				return fmt.Errorf("failed to update settings.json: %w", err)
			}
			if len(uncaptured) > 0 {
				fmt.Println("  Synced settings.json hooks; kept the other keys")
				reportUncaptured(p.Name, uncaptured)
				return nil
			}
			fmt.Println("  Regenerated settings.json")
			if p.Manifest.SettingsTemplate != "" {
				fmt.Printf("  Applied settings template: %s\n", p.Manifest.SettingsTemplate)
			}
			if hasFragment {
				fmt.Println("  Applied settings fragment")
			}
			if n := profile.CountHookEntries(paths, p.Path, p.Manifest); n > 0 {
				fmt.Printf("  Configured %d hook entries from hub hooks and bundles\n", n)
			}
		} else {
			fmt.Println("  Settings up to date")
		}
	}
	return nil
}

// reportUncaptured explains why settings.json was not fully regenerated.
func reportUncaptured(profileName string, keys []string) {
	fmt.Printf("  settings.json has edits not captured in settings-fragment.json: %s\n", strings.Join(keys, ", "))
	fmt.Println("  Template and fragment changes are not applied until these are captured or discarded.")
	fmt.Printf("  → keep them: ccp profile capture %s && ccp profile sync %s\n", profileName, profileName)
	fmt.Printf("  → discard them: ccp profile sync %s --force\n", profileName)
}

// noteUncaptured is reportUncaptured in one line, for commands where settings
// are a side effect.
func noteUncaptured(profileName string, keys []string) {
	fmt.Printf("Note: kept settings.json edits not in settings-fragment.json (%s); updated hooks only, template and fragment changes wait — 'ccp profile capture %s' saves them\n",
		strings.Join(keys, ", "), profileName)
}
