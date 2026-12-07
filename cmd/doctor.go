package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/accountusage"
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/migration"
	"github.com/samhvw8/claude-code-profile/internal/profile"
	"github.com/samhvw8/claude-code-profile/internal/source"
)

var (
	doctorFix                  bool
	doctorVerifyOmp            bool
	doctorProbe                string
	newDoctorKeychainInspector = func() migration.KeychainInspector { return migration.NewKeychainStore() }
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Diagnose and fix common issues",
	Long: `Check for common ccp issues and optionally fix them.

Checks:
- Is ~/.claude a symlink?
- Are there broken symlinks?
- Are profile manifests valid?
- Is the hub structure correct?
- Are items installed from sources shadows (links into the clone), not copies?

Use --fix to automatically repair issues that can be fixed.

--verify-omp additionally asks a live omp what its system prompt actually
carries, which is the only ground truth about what omp loads: ccp's own checks
predict omp's loader, and a wrong prediction makes an item silently absent. The
probe starts omp in RPC mode, so it needs a configured model, touches omp's own
state, and spends no model tokens.

--probe [harness] runs a non-model isolation check for agy, opencode, omp, and
pi (or one named harness): it checks binary flags on PATH and renders the
active profile into a temporary render directory.`,
	RunE: runDoctor,
}

func init() {
	doctorCmd.Flags().BoolVar(&doctorFix, "fix", false, "Automatically fix issues where possible")
	doctorCmd.Flags().BoolVar(&doctorVerifyOmp, "verify-omp", false, "Ask a live omp what its system prompt carries (starts omp in RPC mode)")
	doctorCmd.Flags().StringVar(&doctorProbe, "probe", "", "Check harness isolation flags and temp rendering (agy, opencode, omp, pi, or all)")
	doctorCmd.Flags().Lookup("probe").NoOptDefVal = "all"
	rootCmd.AddCommand(doctorCmd)
}

func runDoctor(cmd *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}

	fmt.Println("=== CCP Doctor ===")
	fmt.Println()

	issues := 0
	fixed := 0

	// Check 1: Is ccp initialized?
	fmt.Print("Checking initialization... ")
	if !paths.IsInitialized() {
		fmt.Println("FAIL")
		fmt.Println("  → ccp is not initialized. Run 'ccp init' first.")
		return nil
	}
	fmt.Println("OK")

	// Check 2: Is ~/.claude a symlink?
	fmt.Print("Checking ~/.claude symlink... ")
	if target, problems := checkGlobalSymlink(paths); len(problems) > 0 {
		fmt.Println("FAIL")
		for _, p := range problems {
			fmt.Printf("  → %s\n", p)
		}
		issues++
	} else {
		fmt.Printf("OK → %s\n", filepath.Base(target))
	}

	// Check 2b: accounts linked to a missing profile or with broken links
	if accountProblems := checkAccounts(paths); len(accountProblems) > 0 {
		fmt.Print("Checking accounts... ")
		fmt.Println("FAIL")
		for _, p := range accountProblems {
			fmt.Printf("  → %s\n", p)
		}
		issues += len(accountProblems)
	} else if accounts, _ := profile.ListAccounts(paths); len(accounts) > 0 {
		fmt.Printf("Checking accounts... OK (%d)\n", len(accounts))
	}
	for _, n := range accountNotes(paths) {
		fmt.Printf("  info: %s\n", n)
	}
	for _, n := range mcpNotes(paths, doctorFix) {
		fmt.Printf("  info: %s\n", n)
	}

	// Check 3: Hub structure
	fmt.Print("Checking hub structure... ")
	missingHubDirs := []config.HubItemType{}
	for _, itemType := range config.AllHubItemTypes() {
		dir := paths.HubItemDir(itemType)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			missingHubDirs = append(missingHubDirs, itemType)
		}
	}
	if len(missingHubDirs) > 0 {
		if doctorFix {
			// Fix: create missing hub directories
			for _, itemType := range missingHubDirs {
				dir := paths.HubItemDir(itemType)
				if err := os.MkdirAll(dir, 0755); err != nil {
					fmt.Printf("FAIL\n  → Could not create %s: %v\n", dir, err)
					issues++
				} else {
					fixed++
				}
			}
			fmt.Printf("FIXED (%d directories created)\n", len(missingHubDirs))
		} else {
			fmt.Printf("WARN (%d missing directories)\n", len(missingHubDirs))
			fmt.Println("  → Run 'ccp doctor --fix' or 'ccp init --force' to fix")
			issues += len(missingHubDirs)
		}
	} else {
		fmt.Println("OK")
	}

	// Check 4: Profile manifests
	fmt.Print("Checking profile manifests... ")
	profileIssues := 0
	entries, _ := os.ReadDir(paths.ProfilesDir)
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "shared" {
			continue
		}
		profileDir := filepath.Join(paths.ProfilesDir, entry.Name())
		manifestPath := profile.ManifestPath(profileDir)
		if _, err := profile.LoadManifest(manifestPath); err != nil {
			profileIssues++
			fmt.Printf("\n  → Invalid manifest in profile '%s': %v", entry.Name(), err)
		}
	}
	if profileIssues > 0 {
		fmt.Println()
		issues += profileIssues
	} else {
		fmt.Println("OK")
	}

	// Check 5: Broken symlinks and profile drift
	fmt.Print("Checking for broken symlinks... ")
	brokenLinks := findBrokenSymlinks(paths)
	if len(brokenLinks) > 0 && doctorFix {
		fixed += fixProfileDrift(paths, entries)
		removed, err := pruneBrokenLinks(paths, brokenLinks)
		fixed += removed
		if err != nil {
			fmt.Printf("\n  → %v\n", err)
		}
		// Report what is actually left, not what the fix attempted
		if remaining := findBrokenSymlinks(paths); len(remaining) > 0 {
			brokenLinks = remaining
		} else {
			fmt.Printf("FIXED (%d broken link(s) removed)\n", len(brokenLinks))
			brokenLinks = nil
		}
	} else if len(brokenLinks) == 0 {
		fmt.Println("OK")
	}
	if len(brokenLinks) > 0 {
		fmt.Printf("WARN (%d broken)\n", len(brokenLinks))
		for _, link := range brokenLinks[:min(5, len(brokenLinks))] {
			fmt.Printf("  → %s\n", link)
		}
		if len(brokenLinks) > 5 {
			fmt.Printf("  → ... and %d more\n", len(brokenLinks)-5)
		}
		if !doctorFix {
			fmt.Println("  → Run 'ccp doctor --fix' to repair")
		}
		issues += len(brokenLinks)
	}

	// Check 6: items installed from sources are shadows, not copies
	fmt.Print("Checking source items... ")
	srcIssues, srcFixed := checkSourceItems(paths, doctorFix)
	issues += srcIssues
	fixed += srcFixed

	// Check 7: omp links. Informational — only inspected once ccp has linked
	// items there, so users who never ran 'ccp omp link' see nothing.
	fmt.Print("Checking omp links... ")
	ompManaged, managedErr := profile.OmpManaged(paths)
	if managedErr != nil {
		fmt.Println("SKIP")
		fmt.Printf("  → %v\n", managedErr)
	} else if len(ompManaged) == 0 {
		// Nothing of ccp's there, so nothing to check — including a context-only
		// setup, which OmpManaged covers.
		fmt.Println("OK (nothing linked)")
	} else {
		broken, err := profile.OmpBroken(paths)
		switch {
		case err != nil:
			fmt.Println("FAIL")
			fmt.Printf("  → %v\n", err)
			issues++
		case len(broken) > 0 && doctorFix:
			pruned, err := profile.OmpPruneBroken(paths)
			if err != nil {
				fmt.Println("FAIL")
				fmt.Printf("  → %v\n", err)
				issues++
			} else {
				fmt.Printf("FIXED (%d broken link(s) removed)\n", len(pruned))
				fixed += len(pruned)
			}
		case len(broken) > 0:
			fmt.Printf("WARN (%d broken)\n", len(broken))
			fmt.Printf("  → hub items gone: %s\n", summarizeRefs(broken))
			fmt.Println("  → Run 'ccp doctor --fix' to remove them, or 'ccp omp sync' to relink")
			issues++
		default:
			reportOmpDrift(paths, len(ompManaged))
		}
	}

	// Check 8: orphan Claude Keychain items (macOS only; informational WARN, never --fix)
	if runtime.GOOS == "darwin" {
		fmt.Print("Checking Claude Keychain logins... ")
		orphans, err := findOrphanKeychainLogins(paths, runtime.GOOS, newDoctorKeychainInspector())
		switch {
		case err != nil:
			fmt.Println("SKIP")
			fmt.Printf("  → %v\n", err)
		case len(orphans) == 0:
			fmt.Println("OK")
		default:
			fmt.Printf("WARN (%d orphan)\n", len(orphans))
			for _, svc := range orphans {
				fmt.Printf("  → orphan Claude login %s; created by a CLAUDE_CONFIG_DIR ccp does not know; remove it with: security delete-generic-password -s '%s'\n", svc, svc)
			}
			issues += len(orphans)
		}
	}

	// Opt-in check: what omp actually loads. Predictions about another program's
	// loader fail silently — an item in no bucket is simply absent — so the only
	// honest check is to read the prompt omp built for a session.
	if doctorVerifyOmp {
		fmt.Print("Checking what omp loads... ")
		p, err := profile.NewManager(paths).GetActive()
		switch {
		case err != nil || p == nil:
			fmt.Println("SKIP (no active profile)")
		default:
			report, err := profile.OmpVerifyProfile(paths, p)
			switch {
			case err != nil:
				fmt.Println("SKIP")
				fmt.Printf("  → %v\n", err)
				fmt.Println("  → the probe needs omp with a configured model; it starts no session and spends no tokens")
			default:
				if !report.Verified() {
					fmt.Printf("WARN (%d of %d carriers missing)\n", len(report.Missing), report.Carriers)
					fmt.Printf("  → omp's system prompt does not carry: %s\n", summarizeRefs(report.Missing))
					fmt.Println("  → those are the files ccp generates for omp: run 'ccp omp sync', then check for a competing RULES.md")
					issues++
				} else {
					fmt.Printf("OK (%d of %d linked items named, %d chars of prompt)\n", report.Named, report.Items, report.Chars)
				}
				if len(report.Unnamed) > 0 {
					fmt.Printf("  → not named in omp's answer: %s\n", summarizeRefs(report.Unnamed))
					fmt.Println("  → links are in place: omp lists skills under its own ignoredSkills/includeSkills filters, and names agents through tool schemas")
				}
			}
		}
	}

	// Check 7b: custom harness plugins (only shown when any exist or fail)
	if plugins, err := profile.DiscoverHarnesses(paths); err != nil {
		fmt.Println("Checking custom harnesses... FAIL")
		fmt.Printf("  → %v\n", err)
		issues++
	} else {
		var customCount int
		var bad []string
		for _, pl := range plugins {
			if pl.Builtin {
				if pl.OptedIn && pl.Err != nil {
					bad = append(bad, fmt.Sprintf("%s: %v", pl.ID, pl.Err))
				}
				continue
			}
			customCount++
			if pl.Err != nil {
				bad = append(bad, fmt.Sprintf("%s: %v", pl.ID, pl.Err))
			}
		}
		if len(bad) > 0 {
			fmt.Printf("Checking custom harnesses... FAIL (%d invalid)\n", len(bad))
			for _, b := range bad {
				fmt.Printf("  → %s\n", b)
			}
			issues += len(bad)
		} else if customCount > 0 {
			fmt.Printf("Checking custom harnesses... OK (%d)\n", customCount)
		}
	}

	probeTarget := doctorProbe
	switch {
	case probeTarget == "" && len(args) > 0:
		return fmt.Errorf("unexpected argument(s): %s", strings.Join(args, " "))
	case probeTarget == "all" && len(args) == 1:
		probeTarget = args[0]
	case probeTarget != "" && len(args) > 0:
		return fmt.Errorf("unexpected argument(s): %s", strings.Join(args, " "))
	}
	if probeTarget != "" {
		runDoctorProbe(paths, probeTarget, &issues)
	}

	// Summary
	fmt.Println()
	if issues == 0 && fixed == 0 {
		fmt.Println("All checks passed!")
	} else if doctorFix && fixed > 0 {
		fmt.Printf("Fixed %d issue(s)\n", fixed)
		if issues > 0 {
			fmt.Printf("%d issue(s) require manual intervention\n", issues)
		}
	} else {
		fmt.Printf("Found %d issue(s)\n", issues)
		if !doctorFix && (len(missingHubDirs) > 0 || len(brokenLinks) > 0 || srcIssues > 0) {
			fmt.Println("Run 'ccp doctor --fix' to attempt automatic repair")
		}
	}

	return nil
}

func runDoctorProbe(paths *config.Paths, target string, issues *int) {
	all := []string{profile.HarnessAgy, "opencode", "omp", "pi"}
	var targets []string
	if target == "all" {
		targets = all
	} else {
		switch target {
		case profile.HarnessAgy, "opencode", "omp", "pi":
			targets = []string{target}
		default:
			fmt.Printf("Probing %s... FAIL (unknown harness; use agy, opencode, omp, pi, or all)\n", target)
			*issues++
			return
		}
	}

	mgr := profile.NewManager(paths)
	p, _ := mgr.GetActive()
	if p == nil {
		if profiles, err := mgr.List(); err == nil && len(profiles) > 0 {
			p = profiles[0]
		}
	}

	probeRoot, err := os.MkdirTemp("", "ccp-doctor-probe-*")
	if err != nil {
		fmt.Printf("Probing harnesses... FAIL (%v)\n", err)
		*issues++
		return
	}
	defer os.RemoveAll(probeRoot)

	for _, h := range targets {
		fmt.Printf("Probing %s... ", h)
		exe, err := exec.LookPath(h)
		if err != nil {
			if target == "all" {
				fmt.Println("SKIP (not installed)")
			} else {
				fmt.Println("FAIL (not found on PATH)")
				*issues++
			}
			continue
		}
		if err := probeHarnessBinary(h, exe, probeRoot); err != nil {
			fmt.Printf("FAIL (%v)\n", err)
			*issues++
			continue
		}
		if p != nil {
			if err := probeHarnessRender(paths, probeRoot, h, p); err != nil {
				fmt.Printf("FAIL (render %s: %v)\n", p.Name, err)
				*issues++
				continue
			}
			fmt.Printf("OK (flags + temp render of '%s')\n", p.Name)
		} else {
			fmt.Println("OK (flags verified; no profile to render)")
		}
	}
}

func probeHarnessBinary(h, exe, scratch string) error {
	runHelp := func(extraEnv []string, args ...string) (string, error) {
		cmd := exec.Command(exe, args...)
		if len(extraEnv) > 0 {
			cmd.Env = profile.WithEnv(os.Environ(), extraEnv...)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			return string(out), fmt.Errorf("%s %s failed: %w", h, strings.Join(args, " "), err)
		}
		return string(out), nil
	}
	switch h {
	case profile.HarnessAgy:
		acpOut, err := runHelp(nil, "acp", "--help")
		if err != nil {
			return err
		}
		if !strings.Contains(acpOut, "--gemini_dir") || !strings.Contains(acpOut, "--app_data_dir") {
			return fmt.Errorf("agy acp --help missing --gemini_dir/--app_data_dir")
		}
		mainOut, err := runHelp(nil, "--help")
		if err != nil {
			return err
		}
		if !strings.Contains(mainOut, "--settings") {
			return fmt.Errorf("agy --help missing --settings")
		}
	case "opencode":
		xdg := filepath.Join(scratch, "xdg-config")
		_ = os.MkdirAll(xdg, 0755)
		out, err := runHelp([]string{"XDG_CONFIG_HOME=" + xdg}, "--help")
		if err != nil {
			return err
		}
		if !strings.Contains(out, "--standalone") {
			return fmt.Errorf("opencode --help missing --standalone")
		}
	case "omp":
		out, err := runHelp(nil, "--help")
		if err != nil {
			return err
		}
		if !strings.Contains(out, "--config") {
			return fmt.Errorf("omp --help missing --config")
		}
	case "pi":
		piTmp := filepath.Join(scratch, "pi-bin-probe")
		_ = os.MkdirAll(piTmp, 0755)
		out, err := runHelp(nil, "--agent-dir", piTmp, "--session-dir", piTmp, "--help")
		if err != nil {
			return err
		}
		if !strings.Contains(out, "--agent-dir") || !strings.Contains(out, "--session-dir") {
			return fmt.Errorf("pi --help missing --agent-dir/--session-dir")
		}
	}
	return nil
}

func probeHarnessRender(paths *config.Paths, probeRoot, h string, p *profile.Profile) error {
	targetRoot := filepath.Join(probeRoot, h)
	switch h {
	case profile.HarnessAgy:
		root, err := profile.RenderAgySessionAt(paths, p, "", targetRoot)
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(root, "config")); err != nil {
			return err
		}
	case "opencode":
		root, err := profile.RenderOpencodeSessionAt(paths, p, "", targetRoot)
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(root, "opencode.json")); err != nil {
			return err
		}
	case "omp":
		root, err := profile.RenderOmpSessionAt(paths, p, "", targetRoot)
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(root, "overlay.yml")); err != nil {
			return err
		}
	case "pi":
		root, err := profile.RenderPiSessionAt(paths, p, "", targetRoot)
		if err != nil {
			return err
		}
		if _, err := os.Stat(root); err != nil {
			return err
		}
	}
	return nil
}

// reportOmpDrift prints omp's link count, noting when omp no longer matches the
// active profile. Drift is informational: omp links are optional.
func reportOmpDrift(paths *config.Paths, linked int) {
	p, _ := profile.NewManager(paths).GetActive()
	if p == nil {
		fmt.Printf("OK (%d linked)\n", linked)
		return
	}

	diff, err := profile.OmpStatus(paths, p.Manifest)
	if err != nil {
		fmt.Printf("OK (%d linked, matches '%s')\n", linked, p.Name)
		return
	}
	if !diff.Empty() {
		fmt.Printf("OK (%d linked)\n", linked)
		fmt.Printf("  → out of sync with profile '%s' (%d missing, %d stale)\n", p.Name, len(diff.Missing), len(diff.Stale))
		fmt.Println("  → Run 'ccp omp sync' to reconcile")
		return
	}

	context, err := profile.OmpContextStatus(paths, p)
	if err != nil {
		fmt.Printf("OK (%d linked, matches '%s')\n", linked, p.Name)
		return
	}

	fmt.Printf("OK (%d linked, matches '%s')\n", linked, p.Name)
	for _, state := range context.Stale {
		fmt.Printf("  → context %s\n", state)
	}
	if context.OutOfDate() {
		fmt.Println("  → Run 'ccp omp sync' to refresh omp's context files")
	}
	for _, state := range context.Occupied {
		fmt.Printf("  → %s is occupied by a file ccp did not create\n", state)
	}
}

// findBrokenSymlinks returns dangling hub item symlinks across all profiles.
func findBrokenSymlinks(paths *config.Paths) []string {
	var broken []string
	entries, _ := os.ReadDir(paths.ProfilesDir)
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "shared" {
			continue
		}
		broken = append(broken, brokenHubLinks(filepath.Join(paths.ProfilesDir, entry.Name()))...)
	}
	return broken
}

// brokenHubLinks returns dangling symlinks directly inside a profile's hub item
// directories. Only those are ccp's: everything else — inside a profile-local
// item, or in debug/, projects/, plugins/ — belongs to the user or Claude Code.
func brokenHubLinks(profileDir string) []string {
	var broken []string
	for _, itemType := range config.AllHubItemTypes() {
		dir := filepath.Join(profileDir, string(itemType))
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			if _, err := os.Stat(path); os.IsNotExist(err) {
				broken = append(broken, path)
			}
		}
	}
	return broken
}

// fixProfileDrift reconciles every profile with its manifest and returns the
// number of actions taken.
func fixProfileDrift(paths *config.Paths, entries []os.DirEntry) int {
	fixed := 0
	mgr := profile.NewManager(paths)
	detector := profile.NewDetector(paths)
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "shared" {
			continue
		}
		p, err := mgr.Get(entry.Name())
		if err != nil || p == nil {
			continue
		}
		report, err := detector.Detect(p)
		if err != nil || !report.HasDrift() {
			continue
		}
		result, err := detector.Fix(p, report, profile.FixOptions{Force: true})
		if err == nil {
			fixed += len(result.Actions)
		}
	}
	return fixed
}

// pruneBrokenLinks removes dangling hub item symlinks that drift repair left
// behind, and drops their entries from the profile manifest: the hub item they
// pointed at is gone, so there is nothing to relink.
func pruneBrokenLinks(paths *config.Paths, links []string) (int, error) {
	// Every link dangles when the hub itself is unreachable (an unmounted or
	// missing dotfiles checkout): pruning then would empty the manifests.
	if _, err := os.Stat(paths.HubDir); err != nil {
		return 0, fmt.Errorf("hub not reachable (%v); not removing links", err)
	}
	mgr := profile.NewManager(paths)
	removed := 0
	for _, link := range links {
		if _, err := os.Lstat(link); os.IsNotExist(err) {
			continue // drift repair already removed it
		}
		rel, err := filepath.Rel(paths.ProfilesDir, link)
		if err != nil {
			continue
		}
		parts := strings.SplitN(filepath.ToSlash(rel), "/", 3)
		if len(parts) != 3 {
			continue
		}
		if err := os.Remove(link); err != nil {
			return removed, fmt.Errorf("could not remove %s: %w", link, err)
		}
		removed++

		p, err := mgr.Get(parts[0])
		if err != nil || p == nil {
			continue
		}
		itemType := config.HubItemType(parts[1])
		for _, name := range p.Manifest.GetHubItems(itemType) {
			if name == parts[2] || filepath.Base(name) == parts[2] {
				p.Manifest.RemoveHubItem(itemType, name)
			}
		}
		if err := p.Manifest.Save(profile.ManifestPath(p.Path)); err != nil {
			return removed, fmt.Errorf("could not update %s manifest: %w", p.Name, err)
		}
		if itemType == config.HubHooks || itemType == config.HubBundles {
			// Drop the pruned hook's entry from settings.json too
			if err := profile.SyncHooks(paths, p.Path, p.Manifest); err != nil {
				fmt.Fprintf(os.Stderr, "\n  → %s: settings.json hooks not updated: %v", p.Name, err)
			}
		}
	}
	return removed, nil
}

// checkSourceItems reports items installed from sources that are still copies
// in the hub (installs before shadows), and with fix replaces each unchanged
// copy with a shadow link. A copy that differs from its source may hold a local
// edit: it is reported and never touched. It also sweeps what an interrupted
// migration or clone left behind.
func checkSourceItems(paths *config.Paths, fix bool) (issues, fixed int) {
	registry, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		fmt.Println("SKIP")
		fmt.Printf("  → %v\n", err)
		return 0, 0
	}
	installer := source.NewInstaller(paths, registry)

	leftovers, err := source.SweepLeftovers(paths.HubDir, fix)
	if err != nil {
		fmt.Printf("\n  → %v", err)
		issues++
	}
	if fix {
		fixed += len(leftovers)
		leftovers = nil
	}

	var same, differs, unresolved, missing, foreign []string
	sources := registry.ListSources()
	sort.Slice(sources, func(a, b int) bool { return sources[a].ID < sources[b].ID })
	for _, entry := range sources {
		for _, item := range entry.Source.Installed {
			ref := item + " (" + entry.ID + ")"
			switch installer.State(entry.ID, item) {
			case source.ItemCopySame:
				if fix {
					if err := installer.Reshadow(entry.ID, item); err != nil {
						fmt.Printf("\n  → %s: %v", ref, err)
						issues++
						continue
					}
					fixed++
					continue
				}
				same = append(same, ref)
			case source.ItemCopyDiffers:
				differs = append(differs, ref)
			case source.ItemUnresolved:
				unresolved = append(unresolved, ref)
			case source.ItemMissing:
				missing = append(missing, ref)
			case source.ItemForeignLink:
				foreign = append(foreign, ref)
			}
		}
	}

	issues += len(same) + len(differs) + len(unresolved) + len(missing) + len(foreign) + len(leftovers)
	switch {
	case issues == 0 && fixed > 0:
		fmt.Printf("FIXED (%d)\n", fixed)
		return issues, fixed
	case issues == 0:
		fmt.Println("OK")
		return issues, fixed
	}

	if fixed > 0 {
		fmt.Printf("WARN (%d fixed, %d left)\n", fixed, issues)
	} else {
		fmt.Printf("WARN (%d)\n", issues)
	}
	if len(leftovers) > 0 {
		fmt.Printf("  → left by an interrupted migration or clone: %s\n", strings.Join(leftovers, ", "))
		fmt.Println("    run 'ccp doctor --fix' to remove the redundant ones and restore the rest")
	}
	if len(same) > 0 {
		fmt.Printf("  → %d unchanged copies of source items: run 'ccp doctor --fix' to make them shadow links\n", len(same))
	}
	if len(differs) > 0 {
		fmt.Printf("  → copies that differ from their source (a local edit or an older version; left alone): %s\n", strings.Join(differs, ", "))
		fmt.Println("    keep one as a local item: 'ccp install <source> <item> --clone'")
		fmt.Println("    take the source version: 'ccp hub remove <item>', then 'ccp install' recreates it as a shadow")
	}
	if len(foreign) > 0 {
		fmt.Printf("  → links to somewhere outside sources/ (yours; left alone): %s\n", strings.Join(foreign, ", "))
		fmt.Println("    keep one as a local item: 'ccp install <source> <item> --clone'")
	}
	if len(unresolved) > 0 {
		fmt.Printf("  → copies whose source path cannot be found (removed upstream?): %s\n", strings.Join(unresolved, ", "))
		fmt.Println("    keep one as a local item: 'ccp install <source> <item> --clone'")
	}
	if len(missing) > 0 {
		fmt.Printf("  → missing from the hub: %s\n", strings.Join(missing, ", "))
		fmt.Println("    run 'ccp install' to recreate them")
	}
	return issues, fixed
}

// checkGlobalSymlink checks ~/.claude (always the global path: inside an
// account or a CLAUDE_CONFIG_DIR session the config folder is a real one) and
// returns its target, or what is wrong with it.
func checkGlobalSymlink(paths *config.Paths) (target string, problems []string) {
	global := *paths
	global.ClaudeDir = paths.GlobalClaudeDir
	if !global.ClaudeDirIsSymlink() {
		return "", []string{"~/.claude is not a symlink", "Run 'ccp init --force' to reinitialize"}
	}
	target, err := os.Readlink(global.ClaudeDir)
	if err != nil {
		return "", []string{fmt.Sprintf("Cannot read symlink: %v", err)}
	}
	// Resolve relative symlink targets against the symlink's parent dir
	resolved := target
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(filepath.Dir(global.ClaudeDir), resolved)
	}
	if _, err := os.Stat(resolved); os.IsNotExist(err) {
		return target, []string{fmt.Sprintf("Symlink target does not exist: %s", target)}
	}
	return target, nil
}

// checkAccounts reports accounts whose binding is unreadable, whose profile is
// gone, or that hold broken links.
// accountNotes returns informational lines about accounts: agy accounts
// whose default profile no longer exists (they run on the current profile),
// and agy accounts whose last start did not refresh their own login file.
func accountNotes(paths *config.Paths) []string {
	accounts, err := profile.ListAccounts(paths)
	if err != nil {
		return nil
	}
	mgr := profile.NewManager(paths)
	var notes []string
	for _, a := range accounts {
		if a.Err == nil && a.Harness == profile.HarnessAgy && !mgr.Exists(a.Profile) {
			notes = append(notes, fmt.Sprintf("agy account %s defaults to missing profile '%s'; it runs on the current profile (or the one named), and 'ccp run <profile> --account %s --relink' sets a new default", a.Name, a.Profile, a.Name))
		}
		if a.Harness == profile.HarnessAgy || profile.IsAgyAccountDir(a.Name, a.Dir) {
			if note := agyStaleLoginNote(a); note != "" {
				notes = append(notes, note)
			}
		}
	}
	return notes
}

// agyLoginGap is how much older than its last ccp start an agy account's
// login file may be before doctor reports it. agy refreshes an hourly token
// when it starts on the account's own login, so a larger gap means the last
// start did not use that login.
const agyLoginGap = 2 * time.Hour

// agyStaleLoginNote reports an agy account whose login file was not refreshed
// by its last start. It compares two modification times and never reads the
// login file. Before ccp set AGY_CLI_FORCE_FILE_TOKEN_STORAGE, agy 1.5.16+ ran
// such accounts on the shared Keychain login.
func agyStaleLoginNote(a profile.Account) string {
	tokenPath, err := profile.AgyTokenPath(a.Name)
	if err != nil {
		return ""
	}
	token, err := os.Stat(tokenPath)
	if err != nil || token.Size() == 0 {
		return ""
	}
	used, err := os.Stat(filepath.Join(a.Dir, accountusage.LastUsedFile))
	if err != nil {
		return ""
	}
	if used.ModTime().Sub(token.ModTime()) <= agyLoginGap {
		return ""
	}
	return fmt.Sprintf("agy account %s: its login file was last refreshed %s, long before its last start (%s), so that start may have run on another login (agy 1.5.16+ used the Keychain login when only SSH_CLIENT was set); start it once with 'ccp run --account %s' and check the account agy shows",
		a.Name, token.ModTime().Format("2006-01-02 15:04"), used.ModTime().Format("2006-01-02 15:04"), a.Name)
}

// mcpNotes reports, per profile with Claude accounts, MCP servers that stay on
// one account: with no profile MCP file, that every 'claude mcp add' stays on
// the account it ran on (with fix, the file is created from the profile's own
// servers); with one, the servers an account has that the file lacks. It
// never writes Claude Code's state.
func mcpNotes(paths *config.Paths, fix bool) []string {
	accounts, err := profile.ListAccounts(paths)
	if err != nil {
		return nil
	}
	byProfile := map[string][]profile.Account{}
	var order []string
	for _, a := range accounts {
		if a.Err != nil || a.Harness != profile.HarnessClaude || !profile.NewManager(paths).Exists(a.Profile) {
			continue
		}
		if _, seen := byProfile[a.Profile]; !seen {
			order = append(order, a.Profile)
		}
		byProfile[a.Profile] = append(byProfile[a.Profile], a)
	}
	var notes []string
	for _, p := range order {
		file, ok := profile.ProfileMCPPath(paths, p)
		if !ok {
			if !fix {
				notes = append(notes, fmt.Sprintf("profile %s has no %s: an MCP server added with 'claude mcp add' stays on the account it ran on; 'ccp doctor --fix' creates the file from the profile's servers", p, profile.MCPFile))
				continue
			}
			names, err := profile.CreateProfileMCP(paths, p)
			if err != nil {
				notes = append(notes, fmt.Sprintf("could not create %s: %v", file, err))
				continue
			}
			notes = append(notes, fmt.Sprintf("created %s (0600) with %d MCP servers of profile %s: %s; every 'ccp run' on %s now passes it", file, len(names), p, strings.Join(names, ", "), p))
		}
		for _, a := range byProfile[p] {
			only, err := profile.AccountOnlyMCP(paths, p, a.Dir)
			if err != nil {
				notes = append(notes, fmt.Sprintf("account %s: cannot compare MCP servers: %v", a.Name, err))
			} else if len(only) > 0 {
				notes = append(notes, fmt.Sprintf("MCP servers only on account %s: %s; add them to %s to share them", a.Name, strings.Join(only, ", "), file))
			}
		}
	}
	return notes
}

func checkAccounts(paths *config.Paths) []string {
	accounts, err := profile.ListAccounts(paths)
	if err != nil {
		return []string{fmt.Sprintf("cannot list accounts: %v", err)}
	}
	mgr := profile.NewManager(paths)
	var problems []string
	for _, a := range accounts {
		switch {
		case a.Err != nil:
			relinkCmd := fmt.Sprintf("ccp env <profile> --account %s --relink", a.Name)
			if profile.OnlyPoolInvalid(a.Dir) {
				relinkCmd = fmt.Sprintf("ccp account pool %s --clear", a.Name)
			} else if profile.IsAgyAccountDir(a.Name, a.Dir) {
				relinkCmd = fmt.Sprintf("ccp run <profile> --account %s --relink -- agy", a.Name)
			}
			problems = append(problems, fmt.Sprintf("account %s: %v; run '%s'", a.Name, a.Err, relinkCmd))
			continue
		case !mgr.Exists(a.Profile):
			// An agy account runs on any profile; a missing default is a
			// note (accountNotes), not a problem.
			if a.Harness != profile.HarnessAgy {
				problems = append(problems, fmt.Sprintf("account %s is linked to missing profile '%s'; run 'ccp env <profile> --account %s --relink'", a.Name, a.Profile, a.Name))
			}
			continue
		}
		if a.Harness == profile.HarnessAgy {
			continue
		}
		entries, err := os.ReadDir(a.Dir)
		if err != nil {
			problems = append(problems, fmt.Sprintf("account %s: %v", a.Name, err))
			continue
		}
		var broken []string
		for _, e := range entries {
			if e.Type()&os.ModeSymlink == 0 {
				continue
			}
			if _, err := os.Stat(filepath.Join(a.Dir, e.Name())); err != nil {
				broken = append(broken, e.Name())
			}
		}
		if len(broken) > 0 {
			problems = append(problems, fmt.Sprintf("account %s has %d broken link(s) (%s); run 'ccp env %s --account %s' to relink", a.Name, len(broken), strings.Join(broken, ", "), a.Profile, a.Name))
		}
	}
	return problems
}

const claudeKeychainPrefix = "Claude Code-credentials-"

// findOrphanKeychainLogins returns macOS Keychain items named
// "Claude Code-credentials-<8 hex>" whose hash matches none of ccp's profile
// dirs, account dirs, ~/.claude, or their symlink-resolved targets.
func findOrphanKeychainLogins(paths *config.Paths, goos string, inspector migration.KeychainInspector) ([]string, error) {
	if goos != "darwin" || inspector == nil {
		return nil, nil
	}
	services, err := inspector.ListServices(claudeKeychainPrefix)
	if err != nil {
		return nil, err
	}
	known := knownConfigDirHashes(paths)
	var orphans []string
	for _, svc := range services {
		suffix, ok := strings.CutPrefix(svc, claudeKeychainPrefix)
		if !ok || !isEightHex(suffix) {
			continue
		}
		if _, found := known[strings.ToLower(suffix)]; found {
			continue
		}
		orphans = append(orphans, svc)
	}
	return orphans, nil
}

func knownConfigDirHashes(paths *config.Paths) map[string]struct{} {
	hashes := map[string]struct{}{}
	addDir := func(dir string) {
		if dir == "" {
			return
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			abs = filepath.Clean(dir)
		} else {
			abs = filepath.Clean(abs)
		}
		hashes[migration.ConfigDirHash(abs)] = struct{}{}
		if target, err := os.Readlink(abs); err == nil {
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(abs), target)
			}
			hashes[migration.ConfigDirHash(filepath.Clean(target))] = struct{}{}
		}
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			hashes[migration.ConfigDirHash(filepath.Clean(real))] = struct{}{}
		}
	}

	addDir(paths.GlobalClaudeDir)

	if entries, err := os.ReadDir(paths.ProfilesDir); err == nil {
		for _, e := range entries {
			if e.Name() == "shared" {
				continue
			}
			pDir := filepath.Join(paths.ProfilesDir, e.Name())
			if info, err := os.Stat(pDir); err == nil && info.IsDir() {
				addDir(pDir)
			}
		}
	}

	if entries, err := os.ReadDir(paths.AccountsDir()); err == nil {
		for _, e := range entries {
			aDir := filepath.Join(paths.AccountsDir(), e.Name())
			if info, err := os.Stat(aDir); err == nil && info.IsDir() {
				addDir(aDir)
			}
		}
	}

	// Token-run folders (state/token-runs/<account>/<profile>): Claude Code
	// may keep MCP server sign-ins under their path.
	if accts, err := os.ReadDir(paths.TokenRunsDir()); err == nil {
		for _, e := range accts {
			if dirs, err := profile.TokenRunDirs(paths, e.Name()); err == nil {
				for _, d := range dirs {
					addDir(d)
				}
			}
		}
	}

	return hashes
}

func isEightHex(s string) bool {
	if len(s) != 8 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
