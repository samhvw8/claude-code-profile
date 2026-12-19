package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/harness"
	"github.com/samhvw8/harness-ordo/internal/plan"
	"github.com/samhvw8/harness-ordo/internal/profile"
)

var (
	whichPathFlag    bool
	whichAllFlag     bool
	whichHarnessFlag string
	whichJSONFlag    bool
)

var whichCmd = &cobra.Command{
	Use:     "which",
	Aliases: []string{"w"},
	Short:   "Show which profile is currently active",
	Long: `Display the currently active profile in this folder.

Without flags, shows the active Claude Code profile from CLAUDE_CONFIG_DIR
or the ~/.claude symlink.

With --all (-a), shows the effective profile, source, account rule, and
shim status for every harness in the current directory.
With --harness <h> (-H), inspects a single harness (claude, agy, codex,
opencode, omp, pi).

Examples:
  hordo which                   # Active Claude Code profile
  hordo which --path            # Directory path only
  hordo which --all             # Effective profiles for all harnesses here
  hordo which -a --json         # Machine-readable per-harness view
  hordo which --harness codex   # Effective Codex profile in this folder`,
	RunE: runWhich,
}

func init() {
	whichCmd.Flags().BoolVar(&whichPathFlag, "path", false, "Output only the profile directory path")
	whichCmd.Flags().BoolVarP(&whichAllFlag, "all", "a", false, "Show effective profile for every harness in the current folder")
	whichCmd.Flags().StringVarP(&whichHarnessFlag, "harness", "H", "", "Show effective profile for a single harness (claude, agy, codex, opencode, omp, pi)")
	whichCmd.Flags().BoolVarP(&whichJSONFlag, "json", "j", false, "Output as JSON")
	_ = whichCmd.RegisterFlagCompletionFunc("harness", completeUseHarness)
	rootCmd.AddCommand(whichCmd)
}

type harnessWhichEntry struct {
	Harness          string `json:"harness"`
	Profile          string `json:"profile"`
	Source           string `json:"source"`
	AccountRule      string `json:"account_rule,omitempty"`
	AccountRuleScope string `json:"account_rule_scope,omitempty"`
	ShimStatus       string `json:"shim_status"`
	ShimPath         string `json:"shim_path,omitempty"`
	ProfilePath      string `json:"profile_path,omitempty"`
}

func runWhich(_ *cobra.Command, _ []string) error {
	if whichAllFlag && whichHarnessFlag != "" {
		return fmt.Errorf("--all cannot be combined with --harness")
	}
	if whichAllFlag && whichPathFlag {
		return fmt.Errorf("--all cannot be combined with --path")
	}
	if whichJSONFlag && whichPathFlag {
		return fmt.Errorf("--json cannot be combined with --path")
	}

	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}

	if whichAllFlag {
		return runWhichAll(paths)
	}
	if whichHarnessFlag != "" {
		return runWhichHarness(paths, whichHarnessFlag)
	}
	if whichJSONFlag {
		return runWhichAll(paths)
	}

	if envDir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); envDir != "" {
		if whichPathFlag {
			fmt.Println(envDir)
			return nil
		}
		profileName, account := profile.ConfigDirProfile(paths, envDir)
		switch {
		case account == "":
			fmt.Printf("%s (from CLAUDE_CONFIG_DIR)\n", profileName)
		case profileName == "":
			fmt.Printf("unknown (account %s, not linked to a profile, from CLAUDE_CONFIG_DIR)\n", account)
		default:
			fmt.Printf("%s (account %s, from CLAUDE_CONFIG_DIR)\n", profileName, account)
		}
		return nil
	}
	if !paths.IsInitialized() {
		if !whichPathFlag {
			fmt.Println("hordo not initialized")
		}
		return nil
	}
	if !paths.ClaudeDirIsSymlink() {
		if whichPathFlag {
			fmt.Println(paths.ClaudeDir)
		} else {
			fmt.Println("none (not using hordo profiles)")
		}
		return nil
	}
	target, err := os.Readlink(paths.ClaudeDir)
	if err != nil {
		return fmt.Errorf("failed to read symlink: %w", err)
	}
	if whichPathFlag {
		fmt.Println(target)
	} else {
		fmt.Println(filepath.Base(target))
	}
	return nil
}

func runWhichAll(paths *config.Paths) error {
	entries := resolveAllHarnessWhich(paths)
	if whichJSONFlag {
		cwd, _ := os.Getwd()
		payload := map[string]any{
			"cwd":               cwd,
			"global_profile":    globalProfileName(paths),
			"workspace_profile": workspaceProfileFromEnv(paths),
			"bypass":            isBypassActive(),
			"harnesses":         entries,
		}
		return encodeJSONStdout(payload)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "HARNESS\tPROFILE\tSOURCE\tACCOUNT RULE\tSHIM")
	var shadowedOverrides []harnessWhichEntry
	for _, e := range entries {
		acct := e.AccountRule
		switch {
		case acct == "":
			acct = "-"
		case e.AccountRuleScope == "global":
			acct += " (global)"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", e.Harness, e.Profile, e.Source, acct, formatShimCell(e))
		if e.Harness != profile.HarnessClaude && e.ShimStatus == "shadowed" && isActiveOverrideSource(e.Source) {
			shadowedOverrides = append(shadowedOverrides, e)
		}
	}
	_ = w.Flush()

	if len(shadowedOverrides) > 0 {
		names := make([]string, 0, len(shadowedOverrides))
		for _, e := range shadowedOverrides {
			names = append(names, e.Harness)
		}
		fmt.Fprintf(os.Stderr, "\nNote: %s have active overrides here, but plain calls resolve outside %s.\n  Run 'hordo migrate' and put %s first on PATH.\n",
			strings.Join(names, ", "), shortenHomePath(globalBinDir(paths)), shortenHomePath(globalBinDir(paths)))
	}
	return nil
}

func runWhichHarness(paths *config.Paths, rawHarness string) error {
	h, err := harness.Normalize(rawHarness)
	if err != nil {
		return err
	}
	entry := resolveHarnessWhich(paths, h.ID, globalProfileName(paths))

	if whichJSONFlag {
		return encodeJSONStdout(entry)
	}
	if whichPathFlag {
		if entry.ProfilePath == "" {
			return fmt.Errorf("no profile directory resolved for harness %s", entry.Harness)
		}
		fmt.Println(entry.ProfilePath)
		return nil
	}

	line := fmt.Sprintf("%s (%s)", entry.Profile, entry.Source)
	if entry.AccountRule != "" {
		if entry.AccountRuleScope == "global" {
			line += fmt.Sprintf(" [account rule: %s (global)]", entry.AccountRule)
		} else {
			line += fmt.Sprintf(" [account rule: %s]", entry.AccountRule)
		}
	}
	if entry.Harness != profile.HarnessClaude && entry.ShimStatus == "shadowed" && isActiveOverrideSource(entry.Source) {
		line += fmt.Sprintf(" [shim shadowed by %s]", shortenHomePath(entry.ShimPath))
	}
	fmt.Println(line)
	return nil
}

func globalProfileName(paths *config.Paths) string {
	if h, ok := harness.Lookup(profile.HarnessClaude); ok && h.SyncedProfile != nil {
		return h.SyncedProfile(paths)
	}
	return ""
}

func resolveAllHarnessWhich(paths *config.Paths) []harnessWhichEntry {
	globalActive := globalProfileName(paths)
	entries := make([]harnessWhichEntry, 0, len(globalShimmedHarnesses))
	for _, h := range globalShimmedHarnesses {
		entries = append(entries, resolveHarnessWhich(paths, h, globalActive))
	}
	return entries
}

func resolveHarnessWhich(paths *config.Paths, h, globalActive string) harnessWhichEntry {
	bypass := isBypassActive()
	shimStatus, shimPath := detectShimStatus(paths, h, bypass)

	entry := harnessWhichEntry{
		Harness:    h,
		Profile:    "-",
		Source:     "not synced",
		ShimStatus: shimStatus,
		ShimPath:   shimPath,
	}

	if h == profile.HarnessClaude {
		if envDir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); envDir != "" {
			profName, acct := profile.ConfigDirProfile(paths, envDir)
			switch {
			case acct == "":
				entry.Profile = profName
				entry.Source = "CLAUDE_CONFIG_DIR"
			case profName == "":
				entry.Profile = "unknown"
				entry.Source = fmt.Sprintf("CLAUDE_CONFIG_DIR (account %s)", acct)
			default:
				entry.Profile = profName
				entry.Source = fmt.Sprintf("CLAUDE_CONFIG_DIR (account %s)", acct)
			}
			entry.ProfilePath = envDir
		} else if globalActive != "" {
			entry.Profile = globalActive
			entry.Source = "global ~/.claude"
			entry.ProfilePath = paths.ProfileDir(globalActive)
		} else if paths == nil || !paths.IsInitialized() {
			entry.Source = "hordo not initialized"
		} else {
			entry.Source = "none (not using hordo)"
		}
	} else {
		synced, globalDir := globalSyncedHarnessInfo(paths, h)
		envVar, envVal := resolveHarnessEnvOverride(h)
		resolved := plan.Resolve(plan.Input{
			Harness:          h,
			Bypass:           bypass,
			EnvVarName:       envVar,
			EnvVarProfile:    envVal,
			WorkspaceProfile: workspaceProfileFromEnv(paths),
			GlobalProfile:    synced,
		})
		switch resolved.ProfileSource {
		case "":
		case "global":
			entry.Profile = resolved.Profile
			entry.Source = "global (" + globalDir + ")"
			if candidate := paths.ProfileDir(resolved.Profile); pathExists(candidate) {
				entry.ProfilePath = candidate
			}
		default:
			entry.Profile = resolved.Profile
			entry.Source = resolved.ProfileSource
			if candidate := paths.ProfileDir(resolved.Profile); pathExists(candidate) {
				entry.ProfilePath = candidate
			} else {
				entry.Source = resolved.ProfileSource + " (not found)"
			}
		}
		if entry.Profile == "-" && synced != "" {
			entry.Profile = synced
			entry.Source = "global (" + globalDir + ")"
			if candidate := paths.ProfileDir(synced); pathExists(candidate) {
				entry.ProfilePath = candidate
			}
		}
	}

	if paths != nil && !bypass {
		var m *profile.Manifest
		if entry.ProfilePath != "" && entry.Profile != "" && entry.Profile != "-" && entry.Profile != "unknown" {
			if loaded, err := profile.LoadManifest(profile.ManifestPath(paths.ProfileDir(entry.Profile))); err == nil {
				m = loaded
			}
		}
		if rule, isGlobal := effectiveAccountRuleFromManifest(paths, m, h); rule != "" {
			entry.AccountRule = rule
			if isGlobal {
				entry.AccountRuleScope = "global"
			} else {
				entry.AccountRuleScope = "profile"
			}
		}
	}
	return entry
}

func globalSyncedHarnessInfo(paths *config.Paths, h string) (synced, dirLabel string) {
	if paths == nil {
		return "", ""
	}
	drv, ok := harness.Lookup(h)
	if !ok || drv.SyncedProfile == nil || drv.GlobalDir == nil {
		return "", ""
	}
	return drv.SyncedProfile(paths), shortenHomePath(drv.GlobalDir(paths))
}

func detectShimStatus(paths *config.Paths, h string, bypass bool) (status, foundPath string) {
	if bypass {
		if strings.TrimSpace(os.Getenv("HORDO_BYPASS")) != "" {
			return "bypassed (HORDO_BYPASS=1)", ""
		}
		return "bypassed (CCP_BYPASS=1)", ""
	}
	found, err := exec.LookPath(h)
	if err != nil {
		return "not installed", ""
	}
	dir := filepath.Dir(found)
	if paths != nil {
		if profile.SameDir(found, globalShimPathFor(paths, h)) || (profile.SameDir(dir, globalBinDir(paths)) && filepath.Base(found) == h) {
			return "global", found
		}
	}
	cleanDir := filepath.Clean(dir)
	if strings.HasSuffix(cleanDir, string(os.PathSeparator)+".hordo"+string(os.PathSeparator)+"bin") ||
		strings.HasSuffix(cleanDir, string(os.PathSeparator)+".ccp"+string(os.PathSeparator)+"bin") {
		return "project", found
	}
	return "shadowed", found
}

func formatShimCell(e harnessWhichEntry) string {
	switch e.ShimStatus {
	case "global", "project", "shadowed":
		if e.ShimPath != "" {
			return fmt.Sprintf("%s (%s)", e.ShimStatus, shortenHomePath(e.ShimPath))
		}
	}
	return e.ShimStatus
}

func isActiveOverrideSource(src string) bool {
	return src == "CLAUDE_CONFIG_DIR" || strings.HasPrefix(src, "HORDO_") || strings.HasPrefix(src, "CCP_")
}

func shortenHomePath(p string) string {
	if p == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	cleanP := filepath.Clean(p)
	cleanHome := filepath.Clean(home)
	if cleanP == cleanHome {
		return "~"
	}
	if strings.HasPrefix(cleanP, cleanHome+string(os.PathSeparator)) {
		return "~" + cleanP[len(cleanHome):]
	}
	return cleanP
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
