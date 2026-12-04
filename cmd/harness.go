package cmd

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var harnessListJSON bool

var harnessCmd = &cobra.Command{
	Annotations: map[string]string{harnessAnnotation: "true"},
	Use:         "harness",
	Short:       "Manage custom harness plugins (TOML manifests and executable plugins)",
	Hidden:      true,
	Long: `Mirror a ccp profile into custom harnesses using declarative TOML manifests
(~/.ccp/harnesses/<id>.toml) or executable stdin/stdout JSON plugins
(~/.ccp/harnesses/<id> or ccp-harness-<id> on PATH).

Both plugin kinds produce a declarative sync plan; ccp validates every path and
owns all file writes, symlinks, and hash-tracked ownership ledgers.

After the first 'ccp harness sync <id>', ccp keeps that harness current on
'ccp use -g', linking or unlinking in the active profile, hub updates, and
'ccp bootstrap'.`,
}

var harnessListCmd = &cobra.Command{
	Use:   "list",
	Short: "List discovered custom harness plugins",
	Args:  cobra.NoArgs,
	RunE:  runHarnessList,
}

var harnessSyncCmd = &cobra.Command{
	Use:   "sync <id> [profile]",
	Short: "Mirror a profile into a custom harness (default: active profile)",
	Args:  cobra.RangeArgs(1, 2),
	RunE:  runHarnessSync,
}

var harnessCheckCmd = &cobra.Command{
	Use:   "check [id] [profile]",
	Short: "Validate custom harness plugin(s) and preview their sync plan without writing",
	Args:  cobra.MaximumNArgs(2),
	RunE:  runHarnessCheck,
}

var harnessRemoveCmd = &cobra.Command{
	Use:   "remove <id>",
	Short: "Remove ccp-managed files and opt out of automatic syncing for a custom harness",
	Args:  cobra.ExactArgs(1),
	RunE:  runHarnessRemove,
}

func init() {
	harnessListCmd.Flags().BoolVarP(&harnessListJSON, "json", "j", false, "Output as JSON")
	harnessCmd.AddCommand(harnessListCmd, harnessSyncCmd, harnessCheckCmd, harnessRemoveCmd)
	rootCmd.AddCommand(harnessCmd)
}

func runHarnessList(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	if !paths.IsInitialized() {
		return fmt.Errorf("ccp not initialized: run 'ccp init' first")
	}
	plugins, err := profile.DiscoverHarnesses(paths)
	if err != nil {
		return err
	}
	if harnessListJSON {
		type itemJSON struct {
			ID      string `json:"id"`
			Name    string `json:"name,omitempty"`
			Kind    string `json:"kind"`
			Builtin bool   `json:"builtin"`
			Path    string `json:"path"`
			Root    string `json:"root,omitempty"`
			OptedIn bool   `json:"opted_in"`
			Error   string `json:"error,omitempty"`
		}
		out := make([]itemJSON, len(plugins))
		for i, p := range plugins {
			j := itemJSON{ID: p.ID, Name: p.Name, Kind: p.Kind, Builtin: p.Builtin, Path: p.Path, Root: p.Root, OptedIn: p.OptedIn}
			if p.Err != nil {
				j.Error = p.Err.Error()
			}
			out[i] = j
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  ID\tKIND\tOPTED IN\tROOT\tPATH")
	for _, p := range plugins {
		opted := "no"
		if p.OptedIn {
			opted = "yes"
		}
		root := p.Root
		if root == "" {
			root = "-"
		}
		if p.Err != nil {
			root = "ERROR: " + p.Err.Error()
		}
		fmt.Fprintf(w, "  %s\t%s\t%s\t%s\t%s\n", p.ID, p.Kind, opted, root, p.Path)
	}
	w.Flush()
	return nil
}

func resolveHarnessTargetProfile(paths *config.Paths, profileName string) (*profile.Profile, error) {
	mgr := profile.NewManager(paths)
	if profileName != "" {
		p, err := mgr.Get(profileName)
		if err != nil {
			return nil, err
		}
		if p == nil {
			return nil, fmt.Errorf("profile not found: %s", profileName)
		}
		return p, nil
	}
	p, err := mgr.GetActive()
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("no active profile; name one explicitly")
	}
	return p, nil
}

func runHarnessSync(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	if !paths.IsInitialized() {
		return fmt.Errorf("ccp not initialized: run 'ccp init' first")
	}
	profileName := ""
	if len(args) == 2 {
		profileName = args[1]
	}
	p, err := resolveHarnessTargetProfile(paths, profileName)
	if err != nil {
		return err
	}
	result, err := profile.HarnessSync(paths, args[0], p)
	if err != nil {
		return err
	}
	fmt.Printf("Mirrored profile '%s' into %s (%s)\n", p.Name, result.Root, args[0])
	warnInactiveCarrier(paths, p)
	reportHarnessResult(result, true)
	return nil
}

func runHarnessCheck(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	if !paths.IsInitialized() {
		return fmt.Errorf("ccp not initialized: run 'ccp init' first")
	}
	var plugins []profile.HarnessPlugin
	profileName := ""
	failed := 0
	if len(args) >= 1 {
		all, err := profile.DiscoverHarnesses(paths)
		if err != nil {
			return err
		}
		for _, pl := range all {
			if pl.ID != args[0] {
				continue
			}
			if pl.Err != nil {
				fmt.Printf("%s: FAIL — %v\n", pl.ID, pl.Err)
				failed++
				continue
			}
			plugins = append(plugins, pl)
		}
		if len(plugins) == 0 && failed == 0 {
			if _, fErr := profile.FindHarness(paths, args[0]); fErr != nil {
				fmt.Printf("%s: FAIL — %v\n", args[0], fErr)
				return fmt.Errorf("1 harness plugin(s) failed check")
			}
		}
		if len(args) == 2 {
			profileName = args[1]
		}
	} else {
		var err error
		plugins, err = profile.DiscoverHarnesses(paths)
		if err != nil {
			return err
		}
	}
	var p *profile.Profile
	if len(plugins) > 0 {
		var err error
		p, err = resolveHarnessTargetProfile(paths, profileName)
		if err != nil {
			return err
		}
	}

	for _, pl := range plugins {
		if pl.Err != nil {
			fmt.Printf("%s: FAIL — %v\n", pl.ID, pl.Err)
			failed++
			continue
		}
		plan, err := profile.HarnessBuildPlan(paths, pl, p)
		if err != nil {
			fmt.Printf("%s: FAIL — %v\n", pl.ID, err)
			failed++
			continue
		}
		styleNote := ""
		if plan.StyleFile != "" {
			styleNote = ", style=" + plan.StyleFile
		}
		fmt.Printf("%s: OK — root=%s (%d links, %d copies%s)\n",
			pl.ID, plan.Root, len(plan.Links), len(plan.Copies), styleNote)
		for _, s := range plan.Skipped {
			fmt.Printf("  skipped: %s\n", s)
		}
		for _, n := range plan.Notes {
			fmt.Printf("  note: %s\n", n)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d harness plugin(s) failed check", failed)
	}
	return nil
}

func runHarnessRemove(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	if !paths.IsInitialized() {
		return fmt.Errorf("ccp not initialized: run 'ccp init' first")
	}
	result, err := profile.HarnessRemove(paths, args[0])
	if err != nil {
		return err
	}
	fmt.Printf("Opted out of custom harness '%s'\n", args[0])
	reportHarnessResult(result, false)
	return nil
}

func reportHarnessResult(r profile.HarnessResult, verbose bool) {
	line := func(label string, items []string) {
		if len(items) > 0 {
			fmt.Printf("  %s: %s\n", label, strings.Join(items, ", "))
		}
	}
	line("written", r.Written)
	line("linked", r.Linked)
	line("removed", r.Removed)
	line("left alone (edited by hand since ccp wrote it)", r.Edited)
	line("left alone (not made by ccp — remove it to let ccp manage it)", r.Occupied)
	line("skipped", r.Skipped)
	for _, s := range append(r.Notes, r.Style...) {
		fmt.Printf("  %s\n", s)
	}
	if verbose && !r.HasChanges() {
		fmt.Println("  already up to date")
	}
}

// followCustomHarnesses re-syncs every opted-in custom harness after the active
// profile changed. Failures are warnings: the profile change already happened.
func followCustomHarnesses(paths *config.Paths, profileName string) {
	followCustomHarnessesExcept(paths, profileName, nil)
}

func followCustomHarnessesExcept(paths *config.Paths, profileName string, skip []string) {
	active := harnessProfile(paths, profileName)
	if active == nil {
		return
	}
	for _, res := range profile.HarnessFollowExcept(paths, active, skip) {
		if res.Err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not sync harness %s: %v\n", res.ID, res.Err)
			continue
		}
		if res.Result.HasChanges() {
			fmt.Printf("%s:\n", res.ID)
			reportHarnessResult(res.Result, false)
		}
	}
}

func sortedHarnessRoots[T any](m map[string][]T) []string {
	return slices.Sorted(maps.Keys(m))
}
