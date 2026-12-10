package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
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
opencode, omp, pi, or an opted-in custom harness).

Examples:
  ccp which                   # Active Claude Code profile
  ccp which --path            # Directory path only
  ccp which --all             # Effective profiles for all harnesses here
  ccp which -a --json         # Machine-readable per-harness view
  ccp which --harness codex   # Effective Codex profile in this folder`,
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
	Harness     string `json:"harness"`
	Profile     string `json:"profile"`
	Source      string `json:"source"`
	AccountRule string `json:"account_rule,omitempty"`
	ShimStatus  string `json:"shim_status"`
	ShimPath    string `json:"shim_path,omitempty"`
	ProfilePath string `json:"profile_path,omitempty"`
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

	if envDir := os.Getenv("CLAUDE_CONFIG_DIR"); envDir != "" {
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
			fmt.Println("ccp not initialized")
		}
		return nil
	}
	if !paths.ClaudeDirIsSymlink() {
		if whichPathFlag {
			fmt.Println(paths.ClaudeDir)
		} else {
			fmt.Println("none (not using ccp profiles)")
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
			"bypass":            strings.TrimSpace(os.Getenv("CCP_BYPASS")) != "",
			"harnesses":         entries,
		}
		return encodeJSONStdout(payload)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "HARNESS\tPROFILE\tSOURCE\tACCOUNT RULE\tSHIM")
	var shadowedOverrides []harnessWhichEntry
	for _, e := range entries {
		acct := e.AccountRule
		if acct == "" {
			acct = "-"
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
		fmt.Fprintf(os.Stderr, "\nNote: %s have active overrides here, but plain calls resolve outside %s.\n  Run 'ccp migrate' and put %s first on PATH.\n",
			strings.Join(names, ", "), shortenHomePath(globalBinDir(paths)), shortenHomePath(globalBinDir(paths)))
	}
	return nil
}

func runWhichHarness(paths *config.Paths, rawHarness string) error {
	h, customPlugin, err := normalizeWhichHarness(paths, rawHarness)
	if err != nil {
		return err
	}
	var entry harnessWhichEntry
	if customPlugin != nil {
		entry = customPluginWhichEntry(paths, *customPlugin)
	} else {
		entry = resolveHarnessWhich(paths, h, globalProfileName(paths))
	}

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
		line += fmt.Sprintf(" [account rule: %s]", entry.AccountRule)
	}
	if entry.Harness != profile.HarnessClaude && entry.ShimStatus == "shadowed" && isActiveOverrideSource(entry.Source) {
		line += fmt.Sprintf(" [shim shadowed by %s]", shortenHomePath(entry.ShimPath))
	}
	fmt.Println(line)
	return nil
}

func normalizeWhichHarness(paths *config.Paths, raw string) (string, *profile.HarnessPlugin, error) {
	if norm, err := profile.NormalizeUseHarness(raw); err == nil {
		return norm, nil, nil
	}
	want := strings.ToLower(strings.TrimSpace(raw))
	if plugins, err := profile.DiscoverHarnesses(paths); err == nil {
		for i := range plugins {
			if plugins[i].Err == nil && plugins[i].ID == want {
				return plugins[i].ID, &plugins[i], nil
			}
		}
	}
	_, origErr := profile.NormalizeUseHarness(raw)
	return "", nil, origErr
}

func globalProfileName(paths *config.Paths) string {
	if paths == nil || !paths.IsInitialized() {
		return ""
	}
	globalPaths := *paths
	globalPaths.ClaudeDir = paths.GlobalClaudeDir
	if active, err := profile.NewManager(&globalPaths).GetActive(); err == nil && active != nil {
		return active.Name
	}
	return ""
}

func resolveAllHarnessWhich(paths *config.Paths) []harnessWhichEntry {
	globalActive := globalProfileName(paths)
	entries := make([]harnessWhichEntry, 0, len(globalShimmedHarnesses)+2)
	for _, h := range globalShimmedHarnesses {
		entries = append(entries, resolveHarnessWhich(paths, h, globalActive))
	}
	if plugins, err := profile.DiscoverHarnesses(paths); err == nil {
		for _, pl := range plugins {
			if pl.ID == "pi" || pl.Err != nil || !pl.OptedIn {
				continue
			}
			entries = append(entries, customPluginWhichEntry(paths, pl))
		}
	}
	return entries
}

func customPluginWhichEntry(paths *config.Paths, pl profile.HarnessPlugin) harnessWhichEntry {
	prof := profile.HarnessSyncedProfile(paths, pl.ID)
	src := "not synced"
	var profPath string
	if prof != "" {
		src = "global (" + shortenHomePath(pl.Root) + ")"
		if candidate := paths.ProfileDir(prof); pathExists(candidate) {
			profPath = candidate
		}
	} else {
		prof = "-"
	}
	return harnessWhichEntry{
		Harness:     pl.ID,
		Profile:     prof,
		Source:      src,
		ShimStatus:  "global-only",
		ProfilePath: profPath,
	}
}

func resolveHarnessWhich(paths *config.Paths, h, globalActive string) harnessWhichEntry {
	bypass := strings.TrimSpace(os.Getenv("CCP_BYPASS")) != ""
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
			entry.Source = "ccp not initialized"
		} else {
			entry.Source = "none (not using ccp)"
		}
	} else {
		if !bypass {
			if prof, src := resolveEffectiveHarnessProfile(paths, h); prof != "" {
				entry.Profile = prof
				entry.Source = src
				if candidate := paths.ProfileDir(prof); pathExists(candidate) {
					entry.ProfilePath = candidate
				}
			}
		}
		if entry.Profile == "-" {
			synced, globalDir := globalSyncedHarnessInfo(paths, h)
			if synced != "" {
				entry.Profile = synced
				entry.Source = "global (" + globalDir + ")"
				if candidate := paths.ProfileDir(synced); pathExists(candidate) {
					entry.ProfilePath = candidate
				}
			}
		}
	}

	if entry.Profile != "" && entry.Profile != "-" && entry.Profile != "unknown" && paths != nil {
		if m, err := profile.LoadManifest(profile.ManifestPath(paths.ProfileDir(entry.Profile))); err == nil {
			entry.AccountRule = m.AccountForHarness(h)
		}
	}
	return entry
}

func globalSyncedHarnessInfo(paths *config.Paths, h string) (synced, dirLabel string) {
	if paths == nil {
		return "", ""
	}
	switch h {
	case profile.HarnessAgy:
		return profile.AgySyncedProfile(paths), shortenHomePath(profile.AgyConfigDir())
	case profile.HarnessCodex:
		return profile.CodexSyncedProfile(paths), shortenHomePath(profile.CodexHomeDir())
	case "opencode":
		return profile.OpencodeSyncedProfile(paths), shortenHomePath(profile.OpencodeConfigDir())
	case "omp":
		return profile.OmpSyncedProfile(paths), shortenHomePath(profile.OmpAgentDir())
	case "pi":
		return profile.HarnessSyncedProfile(paths, "pi"), shortenHomePath(profile.PiAgentDir())
	default:
		return "", ""
	}
}

func detectShimStatus(paths *config.Paths, h string, bypass bool) (status, foundPath string) {
	if bypass {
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
		if profile.SameDir(dir, paths.HarnessBinDir()) {
			return "harness", found
		}
	}
	cleanDir := filepath.Clean(dir)
	if strings.HasSuffix(cleanDir, string(os.PathSeparator)+".ccp"+string(os.PathSeparator)+"bin") {
		return "project", found
	}
	return "shadowed", found
}

func formatShimCell(e harnessWhichEntry) string {
	switch e.ShimStatus {
	case "global", "harness", "project", "shadowed":
		if e.ShimPath != "" {
			return fmt.Sprintf("%s (%s)", e.ShimStatus, shortenHomePath(e.ShimPath))
		}
	}
	return e.ShimStatus
}

func isActiveOverrideSource(src string) bool {
	return src == "CLAUDE_CONFIG_DIR" || strings.HasPrefix(src, "CCP_")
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
