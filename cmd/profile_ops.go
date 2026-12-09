package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var (
	captureDry    bool
	fixDryRun     bool
	fixForce      bool
	fixAll        bool
	syncAll       bool
	syncForce     bool
	syncHarnesses []string
)

var builtinHarnesses = []string{"agy", "codex", "omp", "opencode", "pi"}

var profileCaptureCmd = &cobra.Command{
	Use:   "capture [name]",
	Short: "Capture settings changes as a fragment",
	Long: `Capture the diff between current settings.json and the base template,
saving the result as settings-fragment.json.

This preserves manual edits (permissions, env, model overrides) so they
survive the next 'ccp use' or 'ccp profile sync'.

Hooks are excluded — they are managed separately by the hub.

Examples:
  ccp profile capture             # Capture from active profile
  ccp profile capture dev         # Capture from named profile
  ccp profile capture --dry-run   # Show diff without saving`,
	Args:              cobra.MaximumNArgs(1),
	ValidArgsFunction: completeProfileNames,
	RunE:              runProfileCapture,
}

var profileCheckCmd = &cobra.Command{
	Use:    "check <name>",
	Hidden: true,
	Short:  "Validate profile against its manifest",
	Long: `Check if a profile directory matches its profile.toml manifest.

Reports:
  - missing: items in manifest but not in directory
  - extra: items in directory but not in manifest
  - broken: symlinks that point to non-existent targets
  - mismatched: symlinks pointing to wrong hub items

Exit codes:
  0 - profile is valid
  1 - drift detected`,
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: completeProfileNames,
	RunE:              runProfileCheck,
}

var profileFixCmd = &cobra.Command{
	Use:   "fix [name]",
	Short: "Reconcile profile to match its manifest",
	Long: `Fix configuration drift by reconciling the profile directory to match profile.toml.

Actions taken:
  - Create missing symlinks
  - Remove extra items not in manifest
  - Recreate broken or mismatched symlinks
  - Remove references to non-existent hub items from manifest

Use --dry-run to preview changes without executing.
Use --force to auto-remove non-existent hub items without confirmation.
Use --all to fix all profiles at once.`,
	Args:              cobra.MaximumNArgs(1),
	ValidArgsFunction: completeProfileNames,
	RunE:              runProfileFix,
}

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

func init() {
	profileCaptureCmd.Flags().BoolVar(&captureDry, "dry-run", false, "Show fragment without saving")
	profileFixCmd.Flags().BoolVar(&fixDryRun, "dry-run", false, "Preview changes without executing")
	profileFixCmd.Flags().BoolVarP(&fixForce, "force", "f", false, "Auto-remove non-existent hub items from manifest")
	profileFixCmd.Flags().BoolVar(&fixAll, "all", false, "Fix all profiles")
	profileSyncCmd.Flags().BoolVar(&syncAll, "all", false, "Sync all profiles")
	profileSyncCmd.Flags().StringSliceVar(&syncHarnesses, "harness", nil, "Also sync these harnesses (agy, omp, opencode, pi or a custom harness id), opting them in")
	profileSyncCmd.Flags().BoolVarP(&syncForce, "force", "f", false, "Regenerate settings.json even if it discards edits not captured in settings-fragment.json")
	profileCmd.AddCommand(profileCaptureCmd, profileCheckCmd, profileFixCmd, profileSyncCmd)
}

func resolveTargetProfile(mgr *profile.Manager, args []string) (*profile.Profile, error) {
	if len(args) > 0 {
		p, err := mgr.Get(args[0])
		if err != nil {
			return nil, fmt.Errorf("failed to get profile: %w", err)
		}
		if p == nil {
			return nil, fmt.Errorf("profile not found: %s", args[0])
		}
		return p, nil
	}
	active, err := mgr.GetActive()
	if err != nil {
		return nil, fmt.Errorf("failed to get active profile: %w", err)
	}
	if active == nil {
		return nil, fmt.Errorf("no active profile and no profile name specified")
	}
	return active, nil
}

func runProfileCapture(_ *cobra.Command, args []string) error {
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	p, err := resolveTargetProfile(mgr, args)
	if err != nil {
		return err
	}
	if captureDry {
		fragment, err := profile.PreviewFragment(paths, p.Path, p.Manifest)
		if err != nil {
			return err
		}
		if len(fragment) == 0 {
			fmt.Printf("No differences between settings.json and template '%s'\n", p.Manifest.SettingsTemplate)
			return nil
		}
		data, _ := json.MarshalIndent(fragment, "", "  ")
		fmt.Println(string(data))
		return nil
	}
	fragment, err := profile.UpdateFragment(paths, p.Path, p.Manifest)
	if err != nil {
		return err
	}
	if len(fragment) == 0 {
		tmplName := p.Manifest.SettingsTemplate
		if tmplName == "" {
			tmplName = "(none)"
		}
		fmt.Printf("No differences found (base template: %s)\n", tmplName)
		return nil
	}
	fmt.Printf("Captured %d setting keys into fragment for profile '%s'\n", countKeys(fragment), p.Name)
	return nil
}

func countKeys(m map[string]any) int {
	n := 0
	for _, v := range m {
		if sub, ok := v.(map[string]any); ok {
			n += countKeys(sub)
		} else {
			n++
		}
	}
	return n
}

func runProfileCheck(_ *cobra.Command, args []string) error {
	profileName := args[0]
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	p, err := resolveTargetProfile(mgr, []string{profileName})
	if err != nil {
		return err
	}
	report, err := profile.NewDetector(paths).Detect(p)
	if err != nil {
		return fmt.Errorf("failed to detect drift: %w", err)
	}
	if !report.HasDrift() {
		fmt.Printf("Profile '%s' is valid - no drift detected\n", profileName)
		return nil
	}
	byType := report.IssuesByType()
	fmt.Printf("Profile '%s' has configuration drift:\n\n", profileName)
	for _, sec := range []struct {
		typ   profile.DriftType
		title string
	}{
		{profile.DriftHubMissing, "Hub missing (in manifest but not usable in the hub):"},
		{profile.DriftMissing, "Missing (in manifest but not in directory):"},
		{profile.DriftExtra, "Extra (in directory but not in manifest):"},
	} {
		if items, ok := byType[sec.typ]; ok {
			fmt.Println(sec.title)
			for _, item := range items {
				fmt.Printf("  - %s/%s\n", item.ItemType, item.ItemName)
			}
			fmt.Println()
		}
	}
	if items, ok := byType[profile.DriftBroken]; ok {
		fmt.Println("Broken (symlink target does not exist):")
		for _, item := range items {
			fmt.Printf("  - %s/%s -> %s\n", item.ItemType, item.ItemName, item.Actual)
		}
		fmt.Println()
	}
	if items, ok := byType[profile.DriftMismatched]; ok {
		fmt.Println("Mismatched (symlink points to wrong target):")
		for _, item := range items {
			fmt.Printf("  - %s/%s\n      expected: %s\n      actual:   %s\n", item.ItemType, item.ItemName, item.Expected, item.Actual)
		}
		fmt.Println()
	}
	fmt.Printf("Run 'ccp profile fix %s' to reconcile\n", profileName)
	os.Exit(1)
	return nil
}

func runProfileFix(_ *cobra.Command, args []string) error {
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	if fixAll {
		profiles, err := mgr.List()
		if err != nil {
			return fmt.Errorf("failed to list profiles: %w", err)
		}
		for _, p := range profiles {
			fmt.Printf("Fixing profile: %s\n", p.Name)
			if err := fixProfile(paths, p); err != nil {
				fmt.Fprintf(os.Stderr, "  Warning: %v\n", err)
			}
		}
		return nil
	}
	if len(args) == 0 {
		return fmt.Errorf("provide a profile name or use --all")
	}
	p, err := resolveTargetProfile(mgr, args)
	if err != nil {
		return err
	}
	fmt.Printf("Fixing profile: %s\n", p.Name)
	return fixProfile(paths, p)
}

func fixProfile(paths *config.Paths, p *profile.Profile) error {
	detector := profile.NewDetector(paths)
	report, err := detector.Detect(p)
	if err != nil {
		return fmt.Errorf("failed to detect drift: %w", err)
	}
	if !report.HasDrift() {
		fmt.Printf("  Profile '%s' is already in sync - no fixes needed\n", p.Name)
		return nil
	}
	opts := profile.FixOptions{DryRun: fixDryRun, Force: fixForce}
	if !fixDryRun && !fixForce {
		if fixAll {
			opts.ConfirmHubMissing = func(items []profile.DriftItem) ([]profile.DriftItem, error) {
				if len(items) > 0 {
					fmt.Printf("  Skipping %d non-existent hub item(s) (use --force to auto-remove)\n", len(items))
				}
				return nil, nil
			}
		} else {
			opts.ConfirmHubMissing = func(items []profile.DriftItem) ([]profile.DriftItem, error) {
				if len(items) == 0 {
					return nil, nil
				}
				fmt.Printf("Found %d hub item(s) that no longer exist:\n", len(items))
				for _, item := range items {
					fmt.Printf("  - %s/%s\n", item.ItemType, item.ItemName)
				}
				ok, err := confirmPrompt("\nRemove these items from manifest? [y/N]: ")
				if err != nil {
					return nil, err
				}
				if ok {
					return items, nil
				}
				fmt.Println("Skipped removing non-existent hub items from manifest")
				return nil, nil
			}
		}
	}
	result, err := detector.Fix(p, report, opts)
	if err != nil {
		return fmt.Errorf("failed to fix drift: %w", err)
	}
	if len(result.Actions) == 0 {
		fmt.Printf("  Profile '%s' is already in sync - no fixes needed\n", p.Name)
		return nil
	}
	if fixDryRun {
		fmt.Println("  Dry run - changes that would be made:")
	}
	for _, action := range result.Actions {
		fmt.Printf("  - %s\n", action)
	}
	if !fixDryRun {
		fmt.Printf("  Profile '%s' is now in sync\n", p.Name)
	}
	return nil
}

func runProfileSync(_ *cobra.Command, args []string) error {
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	if len(syncHarnesses) > 0 {
		if syncAll {
			return fmt.Errorf("--harness cannot take --all: each harness holds one profile")
		}
		if err := checkHarnessIDs(paths, syncHarnesses); err != nil {
			return err
		}
	}
	if syncAll {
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
	p, err := resolveTargetProfile(mgr, args)
	if err != nil {
		return err
	}
	fmt.Printf("Syncing profile: %s\n", p.Name)
	if err := syncProfile(paths, p, syncForce); err != nil {
		return err
	}
	fmt.Println("Done")
	if err := syncNamedHarnesses(paths, p, syncHarnesses); err != nil {
		return err
	}
	followHarnessesExcept(paths, p.Name, syncHarnesses)
	if !slices.Contains(syncHarnesses, "omp") {
		syncOptedInOmp(paths, p.Name)
	}
	if len(syncHarnesses) == 0 {
		if active := globalActive(paths); active != nil && active.Name != p.Name {
			fmt.Printf("  note: the other harnesses hold the active profile ('%s'); pass --harness to switch them to '%s'\n", active.Name, p.Name)
		}
	}
	return nil
}

func checkHarnessIDs(paths *config.Paths, ids []string) error {
	valid := slices.Clone(builtinHarnesses)
	plugins, err := profile.DiscoverHarnesses(paths)
	if err != nil {
		return err
	}
	for _, pl := range plugins {
		if pl.Err == nil && !slices.Contains(valid, pl.ID) {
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
		case "codex":
			r, err := profile.CodexSync(paths, p)
			if err != nil {
				return fmt.Errorf("codex: %w", err)
			}
			reportCodexResult(r, true)
		case "opencode":
			r, err := profile.OpencodeSync(paths, p)
			if err != nil {
				return fmt.Errorf("opencode: %w", err)
			}
			reportOpencodeResult(r, true)
		case "pi":
			r, err := profile.PiSync(paths, p)
			if err != nil {
				return fmt.Errorf("pi: %w", err)
			}
			reportHarnessResult(r, true)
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
	if len(r.Linked)+len(r.Removed)+len(r.Context) > 0 {
		fmt.Println("omp:")
		reportOmpSync(r)
	}
}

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
	hasFragment := profile.FragmentExists(p.Path)
	hasSources := len(p.Manifest.Hub.Hooks) > 0 || len(p.Manifest.Hub.Bundles) > 0 || len(p.Manifest.Hooks) > 0 ||
		p.Manifest.SettingsTemplate != "" || hasFragment || profile.SettingsHaveHooks(p.Path)
	if !hasSources {
		return nil
	}
	changed, err := profile.SettingsChanged(paths, p.Path, p.Manifest)
	if err != nil {
		return fmt.Errorf("failed to check settings: %w", err)
	}
	if !changed {
		fmt.Println("  Settings up to date")
		return nil
	}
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
	return nil
}

func reportUncaptured(profileName string, keys []string) {
	fmt.Printf("  settings.json has edits not captured in settings-fragment.json: %s\n  Template and fragment changes are not applied until these are captured or discarded.\n  → keep them: ccp profile capture %s && ccp profile sync %s\n  → discard them: ccp profile sync %s --force\n",
		strings.Join(keys, ", "), profileName, profileName, profileName)
}

func noteUncaptured(profileName string, keys []string) {
	fmt.Printf("Note: kept settings.json edits not in settings-fragment.json (%s); updated hooks only, template and fragment changes wait — 'ccp profile capture %s' saves them\n",
		strings.Join(keys, ", "), profileName)
}
