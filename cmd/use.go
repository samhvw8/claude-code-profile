package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/picker"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var (
	useShowFlag     bool
	useGlobalFlag   bool
	useAccountsFlag bool
	useAccountsPool string
	useHarnessFlag  string
	useLocalFlag    bool
	useClearFlag    bool
)

var useCmd = &cobra.Command{
	Use:     "use [profile]",
	Aliases: []string{"u"},
	Short:   "Set or show the active profile",
	Long: `Set which profile to use for the current project or globally.

Without -g flag: Updates project environment (auto-detects mise.toml or .envrc).
With -g flag: Updates global ~/.claude symlink.
With --harness <h>: Sets a project-scoped profile override (CCP_<H>_PROFILE)
for agy, opencode, omp, pi, or claude in mise.local.toml (or .envrc) and enables
shared pass-through shims in ~/.ccp/bin/harnesses via _.path. Plain binaries in
that project then use that harness's profile automatically (set CCP_BYPASS=1
to run the real binary untouched).

Auto-detection order (default claude mode):
  1. mise.toml exists → update it
  2. .envrc exists → update it
  3. mise command available → offer to create mise.toml
  4. Otherwise → print shell export command

Examples:
  ccp use dev                         # Auto-detect and update project env
  ccp use dev --local                 # Write CLAUDE_CONFIG_DIR to mise.local.toml
  ccp use default --harness agy       # Plain 'agy' here uses profile 'default'
  ccp use vlog --harness omp          # Plain 'omp' here uses profile 'vlog'
  ccp use --harness agy --clear       # Remove the agy override from this project
  ccp use dev -g                      # Update global ~/.claude symlink
  ccp use                             # Interactive picker (project env)
  ccp use -g                          # Interactive picker (global symlink)
  ccp use --show                      # Show active profile and harness overrides

To run plain claude on an account wherever a profile loads, bind an account
rule to the profile: ccp account use <name>|auto|auto:<pool>.
--accounts (deprecated) still writes a project shim, .ccp/bin/claude.`,
	Args:              cobra.MaximumNArgs(1),
	ValidArgsFunction: completeProfileNames,
	RunE:              runUse,
}

func init() {
	useCmd.Flags().BoolVar(&useShowFlag, "show", false, "Show current active profile")
	useCmd.Flags().BoolVarP(&useGlobalFlag, "global", "g", false, "Update global ~/.claude symlink")
	useCmd.Flags().StringVar(&useHarnessFlag, "harness", "", "Set project profile for a specific harness (claude, agy, codex, opencode, omp, pi)")
	useCmd.Flags().BoolVar(&useLocalFlag, "local", false, "Write to mise.local.toml (gitignored local override)")
	useCmd.Flags().BoolVar(&useClearFlag, "clear", false, "Remove a project per-harness profile override (requires --harness)")
	useCmd.Flags().BoolVar(&useAccountsFlag, "accounts", false, "Project mode: claude here picks the profile's account with the most limit left")
	useCmd.Flags().StringVar(&useAccountsPool, "pool", "", "With --accounts: pick from this account pool (auto:<pool>) instead")
	_ = useCmd.RegisterFlagCompletionFunc("harness", completeUseHarness)
	// Kept for existing scripts; the profile's account rule replaces them.
	_ = useCmd.Flags().MarkDeprecated("accounts", "bind an account rule to the profile instead: ccp account use auto")
	_ = useCmd.Flags().MarkDeprecated("pool", "bind an account rule to the profile instead: ccp account use auto:<pool>")
	rootCmd.AddCommand(useCmd)
}

func completeUseHarness(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	all := []string{"claude", "agy", "codex", "opencode", "omp", "pi"}
	var out []string
	for _, h := range all {
		if strings.HasPrefix(h, strings.ToLower(toComplete)) {
			out = append(out, h)
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func runUse(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	mgr := profile.NewManager(paths)

	if useShowFlag {
		if useHarnessFlag != "" || useClearFlag || useLocalFlag {
			return fmt.Errorf("--show cannot be combined with --harness, --local, or --clear")
		}
		globalPaths := *paths
		globalPaths.ClaudeDir = paths.GlobalClaudeDir
		active, err := profile.NewManager(&globalPaths).GetActive()
		if err != nil {
			return fmt.Errorf("failed to get active profile: %w", err)
		}
		if active == nil {
			fmt.Println("No active profile (symlink not set)")
		} else {
			fmt.Printf("Active profile: %s\n", active.Name)
			if active.Manifest.Description != "" {
				fmt.Printf("Description: %s\n", active.Manifest.Description)
			}
		}
		wsProfile := workspaceProfileFromEnv(paths)
		if wsProfile != "" {
			fmt.Printf("Workspace profile: %s (CLAUDE_CONFIG_DIR)\n", wsProfile)
		}
		var overrides []string
		for _, h := range profile.ShimmedHarnesses {
			envVar := profile.HarnessProfileEnvVar(h)
			if v := strings.TrimSpace(os.Getenv(envVar)); v != "" {
				overrides = append(overrides, fmt.Sprintf("  %s: %s (%s)", h, v, envVar))
			}
		}
		if len(overrides) > 0 {
			fmt.Println("Harness overrides:")
			for _, line := range overrides {
				fmt.Println(line)
			}
		}
		if wsProfile != "" || len(overrides) > 0 {
			globalName := "none"
			if active != nil {
				globalName = active.Name
			}
			fmt.Println("Effective profiles:")
			for _, h := range globalShimmedHarnesses {
				prof, src := resolveEffectiveHarnessProfile(paths, h)
				if prof == "" {
					prof, src = globalName, "global ~/.claude"
				}
				fmt.Printf("  %s: %s (%s)\n", h, prof, src)
			}
		}
		return nil
	}

	if useHarnessFlag != "" {
		normalized, err := profile.NormalizeUseHarness(useHarnessFlag)
		if err != nil {
			return err
		}
		useHarnessFlag = normalized
	}
	if useGlobalFlag {
		switch {
		case useHarnessFlag != "":
			return fmt.Errorf("--harness configures a project folder; for global sync run 'ccp %s sync <profile>'", useHarnessFlag)
		case useLocalFlag:
			return fmt.Errorf("--local writes mise.local.toml in a project folder; it cannot be used with -g")
		case useClearFlag:
			return fmt.Errorf("--clear removes a project override; it cannot be used with -g")
		}
	}
	if useClearFlag {
		if useHarnessFlag == "" {
			return fmt.Errorf("--clear requires --harness")
		}
		if len(args) > 0 {
			return fmt.Errorf("--clear takes no profile argument")
		}
		return clearHarnessProjectUse(paths, useHarnessFlag, useLocalFlag)
	}
	if useAccountsFlag && useGlobalFlag {
		return fmt.Errorf("--accounts sets up a project folder; it cannot be used with -g")
	}
	if useAccountsFlag && useHarnessFlag != "" {
		return fmt.Errorf("--accounts applies to claude only")
	}
	if useAccountsPool != "" {
		if !useAccountsFlag {
			return fmt.Errorf("--pool needs --accounts")
		}
		if err := profile.ValidatePoolName(useAccountsPool); err != nil {
			return err
		}
	}

	if len(args) == 0 {
		return runUseInteractive(mgr, paths)
	}
	return switchToProfile(mgr, paths, args[0], useGlobalFlag)
}

func runUseInteractive(mgr *profile.Manager, paths *config.Paths) error {
	profiles, err := mgr.List()
	if err != nil {
		return fmt.Errorf("failed to list profiles: %w", err)
	}

	if len(profiles) == 0 {
		fmt.Println("No profiles found. Create one with 'ccp profile create <name>'")
		return nil
	}

	// Get active profile to mark it
	active, _ := mgr.GetActive()
	activeName := ""
	if active != nil {
		activeName = active.Name
	}

	// Build picker items
	items := make([]picker.Item, len(profiles))
	for i, p := range profiles {
		label := p.Name
		if p.Manifest.Description != "" {
			desc := p.Manifest.Description
			if len(desc) > 30 {
				desc = desc[:27] + "..."
			}
			label = fmt.Sprintf("%s - %s", p.Name, desc)
		}
		if p.Name == activeName {
			label = label + " (active)"
		}
		items[i] = picker.Item{
			ID:       p.Name,
			Label:    label,
			Selected: p.Name == activeName,
		}
	}

	selected, err := picker.RunSingle("Select profile", items)
	if err != nil {
		return fmt.Errorf("picker error: %w", err)
	}

	if selected == "" {
		// User cancelled
		return nil
	}

	return switchToProfile(mgr, paths, selected, useGlobalFlag)
}

func switchToProfile(mgr *profile.Manager, paths *config.Paths, profileName string, global bool) error {
	// Check profile exists
	p, err := mgr.Get(profileName)
	if err != nil {
		return fmt.Errorf("failed to get profile: %w", err)
	}
	if p == nil {
		return fmt.Errorf("profile not found: %s", profileName)
	}

	profilePath := paths.ProfileDir(profileName)

	// Global mode: update ~/.claude symlink
	if global {
		// Use the global ~/.claude path, ignoring CLAUDE_CONFIG_DIR
		// This ensures `ccp use -g` works from any directory, even when
		// CLAUDE_CONFIG_DIR is set to a project-specific profile
		globalPaths := *paths
		globalPaths.ClaudeDir = paths.GlobalClaudeDir

		// Check for drift before switching
		detector := profile.NewDetector(paths)
		report, err := detector.Detect(p)
		if err != nil {
			fmt.Printf("Warning: could not check profile health: %v\n", err)
		} else if report.HasDrift() {
			fmt.Printf("Warning: profile '%s' has configuration drift (%d issues)\n", profileName, len(report.Issues))
			fmt.Printf("  Run 'ccp profile fix %s' to reconcile\n\n", profileName)
		}

		globalMgr := profile.NewManager(&globalPaths)
		// Read the outgoing profile before the symlink moves: its manifest is
		// what lets the omp follow-up retire exactly its items.
		previous, _ := globalMgr.GetActive()
		if err := globalMgr.SetActive(profileName); err != nil {
			return fmt.Errorf("failed to set active profile: %w", err)
		}

		if uncaptured, err := profile.ApplySettings(paths, p.Path, p.Manifest, false); err != nil {
			fmt.Printf("Warning: failed to regenerate settings.json: %v\n", err)
		} else if len(uncaptured) > 0 {
			noteUncaptured(p.Name, uncaptured)
		}

		fmt.Printf("Switched global profile to: %s\n", profileName)
		followHarnesses(paths, profileName)

		// Once the user has opted in to omp links, a global switch mirrors the new
		// profile and retires the previous profile's items. Failures are warnings:
		// the switch itself already happened.
		result, err := profile.OmpFollowProfile(paths, previous, p)
		switch {
		case err != nil:
			fmt.Fprintf(os.Stderr, "Warning: could not sync omp links: %v\n", err)
		case len(result.Linked) > 0 || len(result.Removed) > 0 || len(result.Context) > 0:
			reportOmpResult(result)
		}
		if len(result.LeftBehind) > 0 {
			fmt.Printf("Note: %d omp link(s) are not in profile '%s' — 'ccp omp sync' would prune them\n",
				len(result.LeftBehind), p.Name)
		}
		return nil
	}

	// Project mode: per-harness override or default CLAUDE_CONFIG_DIR setup.
	if useHarnessFlag != "" {
		return configureHarnessProjectUse(paths, profileName, useHarnessFlag, useLocalFlag)
	}
	if err := updateProjectEnvFile(profilePath, profileName, useLocalFlag); err != nil {
		return err
	}
	if useAccountsFlag {
		return installAccountShim(useAccountsPool)
	}
	return nil
}

func updateProjectEnv(profilePath, profileName string) error {
	return updateProjectEnvFile(profilePath, profileName, false)
}

func updateProjectEnvFile(profilePath, profileName string, localFlag bool) error {
	envVars := map[string]string{"CLAUDE_CONFIG_DIR": profilePath}

	applyEnvFile := func(target string, update func(map[string]string) error) error {
		if err := update(envVars); err != nil {
			return err
		}
		return removeStaleAddDirEnv(target)
	}

	if localFlag {
		target := "mise.local.toml"
		if err := updateMiseTomlFile(target, envVars); err != nil {
			return err
		}
		if fileExists(target) {
			_ = removeStaleAddDirEnv(target)
		}
		if err := excludeIfUnignored(target); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not add %s to .git/info/exclude: %v\n", target, err)
		}
		fmt.Printf("Profile '%s' configured for this project in %s\n", profileName, target)
		return nil
	}

	if _, err := os.Stat("mise.toml"); err == nil {
		if err := applyEnvFile("mise.toml", updateMiseTomlMulti); err != nil {
			return err
		}
		fmt.Printf("Profile '%s' configured for this project\n", profileName)
		return nil
	}

	if _, err := os.Stat(".envrc"); err == nil {
		if err := applyEnvFile(".envrc", updateEnvrcMulti); err != nil {
			return err
		}
		fmt.Printf("Profile '%s' configured for this project\n", profileName)
		return nil
	}

	if commandExists("mise") {
		fmt.Printf("No mise.toml or .envrc found in current directory.\n")
		fmt.Printf("Create mise.toml with Claude profile env vars? [Y/n] ")
		var response string
		fmt.Scanln(&response)
		if response == "" || response == "y" || response == "Y" {
			var content strings.Builder
			content.WriteString("[env]\n")
			for k, v := range envVars {
				content.WriteString(fmt.Sprintf("%s = \"%s\"\n", k, v))
			}
			if err := os.WriteFile("mise.toml", []byte(content.String()), 0644); err != nil {
				return fmt.Errorf("failed to create mise.toml: %w", err)
			}
			fmt.Printf("Created mise.toml with Claude profile env vars\n")
			fmt.Printf("Profile '%s' configured for this project\n", profileName)
			return nil
		}
	}

	fmt.Printf("No mise.toml or .envrc found.\n\n")
	fmt.Printf("Add to your shell or run:\n")
	for k, v := range envVars {
		fmt.Printf("  export %s=\"%s\"\n", k, v)
	}
	return nil
}

const (
	accountShimDir         = ".ccp/bin"
	accountShimPlaceholder = "@RUN@"
	accountShimTemplate    = `#!/bin/sh
# Written by '@WRITER@'. Do not edit; run it again instead.
# @HARNESS@ here runs through 'ccp run @RUN@': on the account the loaded
# profile's rule picks ('ccp account' lists them). A session already on an
# account keeps it; with no account usable, @HARNESS@ runs as it would without
# this shim.
here=$(cd "$(dirname "$0")" && pwd)
real=$(mise which @HARNESS@ 2>/dev/null)
case "$real" in
	""|"$here/"*|*/.ccp/bin/*|*/.ccp/bin/harnesses/*|*/mise/shims/*)
		real=""
		;;
esac
if [ -n "$real" ] && [ ! -x "$real" ]; then
	real=""
fi
if [ -z "$real" ]; then
	real=$(PATH=$(printf '%s\n' "$PATH" | tr : '\n' | grep -v -x -F "$here" | grep -v '/mise/shims$' | grep -v '/\.ccp/bin$' | grep -v '/\.ccp/bin/harnesses$' | paste -s -d : -) command -v @HARNESS@)
fi
if [ -z "$real" ]; then
	echo "@HARNESS@: not found on PATH (ccp shim in $here)" >&2
	exit 127
fi
if [ -n "${CCP_BYPASS:-}" ]; then
	exec "$real" "$@"
fi
exec ccp run @RUN@ -- "$real" "$@"
`
	globalHarnessShimTemplate = `#!/bin/sh
# Written by 'ccp migrate'. Do not edit; run it again instead.
here=$(cd "$(dirname "$0")" && pwd)
real=$(mise which @HARNESS@ 2>/dev/null)
case "$real" in
	""|"$here/"*|*/.ccp/bin/*|*/.ccp/bin/harnesses/*|*/mise/shims/*)
		real=""
		;;
esac
if [ -n "$real" ] && [ ! -x "$real" ]; then
	real=""
fi
if [ -z "$real" ]; then
	real=$(PATH=$(printf '%s\n' "$PATH" | tr : '\n' | grep -v -x -F "$here" | grep -v '/mise/shims$' | grep -v '/\.ccp/bin$' | grep -v '/\.ccp/bin/harnesses$' | paste -s -d : -) command -v @HARNESS@)
fi
if [ -z "$real" ]; then
	echo "@HARNESS@: not found on PATH (ccp shim in $here)" >&2
	exit 127
fi
if [ -n "${CCP_BYPASS:-}" ]; then
	exec "$real" "$@"
fi
if [ -z "${@ENV_VAR@:-}" ] && [ -z "${CLAUDE_CONFIG_DIR:-}" ]; then
	exec "$real" "$@"
fi
exec ccp run --profile-rule -- "$real" "$@"
`
	harnessShimTemplate = `#!/bin/sh
# Written by 'ccp use --harness'. Do not edit; re-run 'ccp use --harness' instead.
here=$(cd "$(dirname "$0")" && pwd)
real=$(mise which @HARNESS@ 2>/dev/null)
case "$real" in
	""|"$here/"*|*/.ccp/bin/*|*/.ccp/bin/harnesses/*|*/mise/shims/*)
		real=""
		;;
esac
if [ -n "$real" ] && [ ! -x "$real" ]; then
	real=""
fi
if [ -z "$real" ]; then
	clean_path=$(printf '%s\n' "$PATH" | tr : '\n' | grep -v -x -F "$here" | grep -v '/mise/shims$' | grep -v '/\.ccp/bin$' | grep -v '/\.ccp/bin/harnesses$' | paste -s -d : -)
	real=$(PATH="$clean_path" command -v @HARNESS@)
fi
if [ -z "$real" ]; then
	echo "@HARNESS@: not found on PATH (ccp shim in $here)" >&2
	exit 127
fi
if [ -n "${CCP_BYPASS:-}" ]; then
	exec "$real" "$@"
fi
if [ -n "${@ENV_VAR@:-}" ]; then
	exec ccp run "$@ENV_VAR@" -- "$real" "$@"
fi
if [ -n "${CLAUDE_CONFIG_DIR:-}" ]; then
	exec ccp run --profile-rule -- "$real" "$@"
fi
exec "$real" "$@"
`
)

var globalShimmedHarnesses = []string{
	profile.HarnessClaude,
	profile.HarnessAgy,
	profile.HarnessCodex,
	"opencode",
	"omp",
	"pi",
}

func globalBinDir(paths *config.Paths) string {
	return filepath.Join(paths.CcpDir, "bin")
}

func dirOnPath(dir string) bool {
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if entry != "" && profile.SameDir(entry, dir) {
			return true
		}
	}
	return false
}

func missingOrStaleGlobalShims(paths *config.Paths) []string {
	if paths == nil {
		return nil
	}
	var missing []string
	for _, h := range globalShimmedHarnesses {
		shim := globalShimPathFor(paths, h)
		want := globalShimScriptFor(h)
		cur, err := os.ReadFile(shim)
		info, serr := os.Stat(shim)
		if err != nil || string(cur) != want || serr != nil || info.Mode().Perm()&0o111 == 0 {
			missing = append(missing, h)
		}
	}
	return missing
}

func ensureAllGlobalShims(paths *config.Paths) ([]string, error) {
	if paths == nil {
		return nil, nil
	}
	dir := globalBinDir(paths)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var written []string
	for _, h := range globalShimmedHarnesses {
		shim := globalShimPathFor(paths, h)
		want := globalShimScriptFor(h)
		cur, err := os.ReadFile(shim)
		info, serr := os.Stat(shim)
		if err == nil && string(cur) == want && serr == nil && info.Mode().Perm()&0o111 != 0 {
			continue
		}
		if err := os.WriteFile(shim, []byte(want), 0o755); err != nil {
			return written, err
		}
		if err := os.Chmod(shim, 0o755); err != nil {
			return written, err
		}
		written = append(written, h)
	}
	return written, nil
}

func accountShimScript(pool string) string {
	value := profile.AutoAccount
	if pool != "" {
		value += ":" + pool
	}
	return strings.NewReplacer("@HARNESS@", profile.HarnessClaude, "@WRITER@", "ccp use <profile> --accounts", accountShimPlaceholder, "--account "+value+" --or-profile").Replace(accountShimTemplate)
}

func globalShimScript() string {
	return globalShimScriptFor(profile.HarnessClaude)
}

func globalShimScriptFor(harness string) string {
	h := profile.DefaultHarness(harness)
	if envVar := profile.HarnessProfileEnvVar(h); envVar != "" && h != profile.HarnessAgy && h != profile.HarnessCodex {
		return strings.NewReplacer("@HARNESS@", h, "@ENV_VAR@", envVar).Replace(globalHarnessShimTemplate)
	}
	return strings.NewReplacer("@HARNESS@", h, "@WRITER@", "ccp account use", accountShimPlaceholder, profileRuleFlag).Replace(accountShimTemplate)
}

func harnessShimScript(harness string) string {
	return strings.NewReplacer("@HARNESS@", harness, "@ENV_VAR@", profile.HarnessProfileEnvVar(harness)).Replace(harnessShimTemplate)
}

func writeExecutableShim(path, content string) error {
	if cur, err := os.ReadFile(path); err == nil && string(cur) == content {
		return nil
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		return err
	}
	return os.Chmod(path, 0o755)
}

func installAccountShim(pool string) error {
	if err := os.MkdirAll(accountShimDir, 0o755); err != nil {
		return err
	}
	shim := filepath.Join(accountShimDir, "claude")
	if err := writeExecutableShim(shim, accountShimScript(pool)); err != nil {
		return err
	}
	switch {
	case fileExists("mise.toml"):
		if err := ensureMisePath("mise.toml"); err != nil {
			return err
		}
	case fileExists(".envrc"):
		if err := ensureEnvrcPath(".envrc"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("--accounts needs mise.toml or .envrc to put %s on PATH; create one and run again", accountShimDir)
	}
	if err := excludeFromGit(".ccp/"); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not add .ccp/ to .git/info/exclude: %v\n", err)
	}
	if pool != "" {
		fmt.Printf("Wrote %s: claude here now picks the account of pool %s with the most limit left\n", shim, pool)
		return nil
	}
	fmt.Printf("Wrote %s: claude here now picks the profile's account with the most limit left\n", shim)
	fmt.Println("Add accounts with 'ccp account add <name>' and log in once with 'ccp run --account <name>'")
	return nil
}

func ensureHarnessShims(paths *config.Paths) error {
	dir := paths.HarnessBinDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, h := range profile.ShimmedHarnesses {
		if err := writeExecutableShim(filepath.Join(dir, h), harnessShimScript(h)); err != nil {
			return err
		}
	}
	return nil
}

func resolveOutsideHarnessShims(cmd, harnessBinDir string) string {
	if strings.ContainsRune(cmd, os.PathSeparator) || harnessBinDir == "" {
		return cmd
	}
	ccpBinDir := filepath.Dir(harnessBinDir)
	isShimPath := func(candidate string) bool {
		dir := filepath.Dir(candidate)
		if profile.SameDir(dir, harnessBinDir) || profile.SameDir(dir, ccpBinDir) {
			return true
		}
		cleanDir := filepath.Clean(dir)
		return strings.HasSuffix(cleanDir, string(os.PathSeparator)+"mise"+string(os.PathSeparator)+"shims") ||
			strings.HasSuffix(cleanDir, string(os.PathSeparator)+".ccp"+string(os.PathSeparator)+"bin") ||
			strings.HasSuffix(cleanDir, string(os.PathSeparator)+".ccp"+string(os.PathSeparator)+"bin"+string(os.PathSeparator)+"harnesses")
	}
	found, err := exec.LookPath(cmd)
	if err != nil || !isShimPath(found) {
		return cmd
	}
	isExec := func(cand string) bool {
		if cand == "" || isShimPath(cand) {
			return false
		}
		info, err := os.Stat(cand)
		return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
	}
	if commandExists("mise") {
		if out, err := exec.Command("mise", "which", cmd).Output(); err == nil {
			if cand := strings.TrimSpace(string(out)); isExec(cand) {
				return cand
			}
		}
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		if cand := filepath.Join(dir, cmd); isExec(cand) {
			return cand
		}
	}
	return cmd
}

func configureHarnessProjectUse(paths *config.Paths, profileName, harness string, localFlag bool) error {
	h, err := profile.NormalizeUseHarness(harness)
	if err != nil {
		return err
	}
	if h == profile.HarnessClaude {
		return updateProjectEnvFile(paths.ProfileDir(profileName), profileName, localFlag)
	}
	if err := ensureHarnessShims(paths); err != nil {
		return err
	}
	envVar := profile.HarnessProfileEnvVar(h)
	binEntry := fmt.Sprintf("%q", paths.HarnessBinDir())
	hasMiseLocal, hasMise, hasEnvrc := fileExists("mise.local.toml"), fileExists("mise.toml"), fileExists(".envrc")

	switch {
	case !localFlag && !hasMiseLocal && !hasMise && hasEnvrc:
		if err := updateEnvrcFile(".envrc", map[string]string{envVar: profileName}); err != nil {
			return err
		}
		if err := ensureEnvrcPathEntry(".envrc", paths.HarnessBinDir()); err != nil {
			return err
		}
		fmt.Printf("Profile '%s' configured for %s in .envrc (%s)\n", profileName, h, envVar)
	case localFlag || hasMiseLocal || hasMise || commandExists("mise"):
		target := "mise.local.toml"
		if err := updateMiseTomlFile(target, map[string]string{envVar: profileName}); err != nil {
			return err
		}
		if err := ensureMisePathEntry(target, binEntry); err != nil {
			return err
		}
		if err := excludeIfUnignored(target); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not add %s to .git/info/exclude: %v\n", target, err)
		}
		fmt.Printf("Profile '%s' configured for %s in %s (%s)\n", profileName, h, target, envVar)
	default:
		fmt.Printf("No mise or .envrc found.\n\n")
		fmt.Printf("Add to your shell or run:\n")
		fmt.Printf("  export %s=%q\n", envVar, profileName)
		fmt.Printf("  export PATH=%q\n", paths.HarnessBinDir()+":"+os.Getenv("PATH"))
	}
	return nil
}

func clearHarnessProjectUse(paths *config.Paths, harness string, localFlag bool) error {
	h, err := profile.NormalizeUseHarness(harness)
	if err != nil {
		return err
	}
	key := "CLAUDE_CONFIG_DIR"
	if h != profile.HarnessClaude {
		key = profile.HarnessProfileEnvVar(h)
	}
	candidates := []string{"mise.local.toml", "mise.toml"}
	if localFlag {
		candidates = []string{"mise.local.toml"}
	}
	clearedAny := false
	binQuoted := fmt.Sprintf("%q", paths.HarnessBinDir())
	for _, f := range candidates {
		if !fileExists(f) {
			continue
		}
		removed, err := removeEnvKey(f, key, false)
		if err != nil {
			return err
		}
		if removed {
			clearedAny = true
			fmt.Printf("Removed %s (%s) from %s\n", h, key, f)
			if h != profile.HarnessClaude && !fileHasAnyHarnessEnv(f) {
				if err := removeMisePathEntry(f, binQuoted); err != nil {
					return err
				}
			}
		}
	}
	if !localFlag && fileExists(".envrc") {
		removed, err := removeEnvKey(".envrc", key, true)
		if err != nil {
			return err
		}
		if removed {
			clearedAny = true
			fmt.Printf("Removed %s (%s) from .envrc\n", h, key)
			if h != profile.HarnessClaude && !fileHasAnyHarnessEnv(".envrc") {
				if err := removeEnvrcPathEntry(".envrc", paths.HarnessBinDir()); err != nil {
					return err
				}
			}
		}
	}
	if !clearedAny {
		fmt.Printf("No %s override (%s) found in project config\n", h, key)
	}
	return nil
}
