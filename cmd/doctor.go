package cmd

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/samhvw8/harness-ordo/internal/accountusage"
	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/migration"
	"github.com/samhvw8/harness-ordo/internal/profile"
	"github.com/samhvw8/harness-ordo/internal/source"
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
	Long: `Check for common hordo issues and optionally fix them.

Use --fix to automatically repair issues that can be fixed.
--verify-omp asks a live omp what its system prompt carries (starts omp in RPC mode; spends no model tokens).
--probe [harness] checks isolation flags and temp rendering for agy, opencode, omp, and pi.`,
	RunE: runDoctor,
}

func init() {
	doctorCmd.Flags().BoolVar(&doctorFix, "fix", false, "Automatically fix issues where possible")
	doctorCmd.Flags().BoolVar(&doctorVerifyOmp, "verify-omp", false, "Ask a live omp what its system prompt carries (starts omp in RPC mode)")
	doctorCmd.Flags().StringVar(&doctorProbe, "probe", "", "Check harness isolation flags and temp rendering (agy, codex, opencode, omp, pi, or all)")
	doctorCmd.Flags().Lookup("probe").NoOptDefVal = "all"
	rootCmd.AddCommand(doctorCmd)
}

func runDoctor(cmd *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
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

	fmt.Println("=== Hordo Doctor ===")
	fmt.Println()
	fmt.Print("Checking initialization... ")
	if !paths.IsInitialized() {
		fmt.Println("FAIL")
		if hasLegacyCcpHub(paths) {
			fmt.Printf("  → hordo is not initialized. Legacy ccp directory found at %s.\n", migration.LegacyCcpDir(paths))
			fmt.Println("  → Run 'hordo migrate --dry-run' then 'hordo migrate' to upgrade, or 'hordo init' first.")
		} else {
			fmt.Println("  → hordo is not initialized. Run 'hordo init' first.")
		}
		if legacyVars := migration.LegacyEnvVarsSet(); len(legacyVars) > 0 {
			fmt.Printf("  → Warning: legacy env var(s) set: %s; switch to HORDO_* equivalents\n", strings.Join(legacyVars, ", "))
		}
		return nil
	}
	fmt.Println("OK")

	if !doctorFix {
		return runDoctorFast(paths, probeTarget)
	}

	issues, fixed := 0, 0
	accounts, accErr := profile.ListAccounts(paths)
	entries, _ := os.ReadDir(paths.ProfilesDir)

	issues += checkGlobalSymlinkWriter(os.Stdout, paths)
	issues += checkAccountsWriter(os.Stdout, paths, accounts, accErr, true)
	hi, hf, _ := checkHubStructureWriter(os.Stdout, paths, true)
	issues, fixed = issues+hi, fixed+hf
	issues += checkProfileManifestsWriter(os.Stdout, paths, entries)
	li, lf, _ := checkBrokenSymlinksWriter(os.Stdout, paths, entries, true)
	issues, fixed = issues+li, fixed+lf

	fmt.Print("Checking source items... ")
	si, sf := checkSourceItems(paths, true)
	issues, fixed = issues+si, fixed+sf

	oi, of := checkOmpLinksFixWriter(os.Stdout, paths)
	issues, fixed = issues+oi, fixed+of
	if runtime.GOOS == "darwin" {
		issues += checkKeychainOrphansWriter(os.Stdout, paths)
	}
	if doctorVerifyOmp {
		issues += checkVerifyOmpWriter(os.Stdout, paths)
	}
	checkHarnessShims(paths, &issues, &fixed)
	issues += checkLegacyCcpWriter(os.Stdout, paths)
	if probeTarget != "" {
		out, pi := runDoctorProbeCollect(paths, probeTarget, nil)
		fmt.Print(out)
		issues += pi
	}

	fmt.Println()
	switch {
	case issues == 0 && fixed == 0:
		fmt.Println("All checks passed!")
	case fixed > 0:
		fmt.Printf("Fixed %d issue(s)\n", fixed)
		if issues > 0 {
			fmt.Printf("%d issue(s) require manual intervention\n", issues)
		}
	default:
		fmt.Printf("Found %d issue(s)\n", issues)
	}
	return nil
}

type doctorSlot struct {
	buf     bytes.Buffer
	issues  int
	hintFix bool
}

func runDoctorFast(paths *config.Paths, probeTarget string) error {
	activeProfile, _ := profile.NewManager(paths).GetActive()
	entries, _ := os.ReadDir(paths.ProfilesDir)
	var (
		slots [12]doctorSlot
		wg    sync.WaitGroup
	)
	launch := func(fn func()) {
		wg.Add(1)
		go func() { defer wg.Done(); fn() }()
	}

	launch(func() { slots[0].issues += checkGlobalSymlinkWriter(&slots[0].buf, paths) })
	launch(func() {
		accounts, accErr := profile.ListAccounts(paths)
		slots[1].issues += checkAccountsWriter(&slots[1].buf, paths, accounts, accErr, false)
	})
	launch(func() { slots[2].issues, _, slots[2].hintFix = checkHubStructureWriter(&slots[2].buf, paths, false) })
	launch(func() { slots[3].issues += checkProfileManifestsWriter(&slots[3].buf, paths, entries) })
	launch(func() {
		slots[4].issues, _, slots[4].hintFix = checkBrokenSymlinksWriter(&slots[4].buf, paths, entries, false)
	})
	launch(func() {
		s := &slots[5]
		fmt.Fprint(&s.buf, "Checking source items... ")
		srcIssues, _ := checkSourceItemsWriter(&s.buf, paths, false)
		s.issues += srcIssues
		s.hintFix = srcIssues > 0
	})
	launch(func() { slots[6].issues += checkOmpLinksFastWriter(&slots[6].buf, paths, activeProfile) })
	if runtime.GOOS == "darwin" {
		launch(func() { slots[7].issues += checkKeychainOrphansWriter(&slots[7].buf, paths) })
	}
	if doctorVerifyOmp {
		launch(func() { slots[8].issues += checkVerifyOmpWriter(&slots[8].buf, paths) })
	}
	launch(func() { slots[9].issues += checkLegacyCcpWriter(&slots[9].buf, paths) })
	launch(func() { slots[10].issues, _ = checkHarnessShimsWriter(&slots[10].buf, paths, false) })
	if probeTarget != "" {
		launch(func() {
			out, probeIssues := runDoctorProbeCollect(paths, probeTarget, activeProfile)
			slots[11].buf.WriteString(out)
			slots[11].issues += probeIssues
		})
	}
	wg.Wait()

	issues, hintFix := 0, false
	for i := range slots {
		if slots[i].buf.Len() > 0 {
			fmt.Print(slots[i].buf.String())
		}
		issues += slots[i].issues
		hintFix = hintFix || slots[i].hintFix
	}
	fmt.Println()
	if issues == 0 {
		fmt.Println("All checks passed!")
	} else {
		fmt.Printf("Found %d issue(s)\n", issues)
		if hintFix {
			fmt.Println("Run 'hordo doctor --fix' to attempt automatic repair")
		}
	}
	return nil
}

func checkGlobalSymlinkWriter(w io.Writer, paths *config.Paths) int {
	fmt.Fprint(w, "Checking ~/.claude symlink... ")
	if target, problems := checkGlobalSymlink(paths); len(problems) > 0 {
		fmt.Fprintln(w, "FAIL")
		for _, p := range problems {
			fmt.Fprintf(w, "  → %s\n", p)
		}
		return 1
	} else {
		fmt.Fprintf(w, "OK → %s\n", filepath.Base(target))
		return 0
	}
}

func checkAccountsWriter(w io.Writer, paths *config.Paths, accounts []profile.Account, accErr error, fix bool) int {
	issues := 0
	if accountProblems := checkAccountsFrom(paths, accounts, accErr); len(accountProblems) > 0 {
		fmt.Fprintln(w, "Checking accounts... FAIL")
		for _, p := range accountProblems {
			fmt.Fprintf(w, "  → %s\n", p)
		}
		issues += len(accountProblems)
	} else if len(accounts) > 0 {
		fmt.Fprintf(w, "Checking accounts... OK (%d)\n", len(accounts))
	}
	for _, n := range accountNotesFrom(paths, accounts) {
		fmt.Fprintf(w, "  info: %s\n", n)
	}
	for _, n := range mcpNotesFrom(paths, accounts, fix) {
		fmt.Fprintf(w, "  info: %s\n", n)
	}
	return issues
}

func checkHubStructureWriter(w io.Writer, paths *config.Paths, fix bool) (issues, fixed int, hintFix bool) {
	fmt.Fprint(w, "Checking hub structure... ")
	var missing []config.HubItemType
	for _, itemType := range config.AllHubItemTypes() {
		if _, err := os.Stat(paths.HubItemDir(itemType)); os.IsNotExist(err) {
			missing = append(missing, itemType)
		}
	}
	if len(missing) == 0 {
		fmt.Fprintln(w, "OK")
		return 0, 0, false
	}
	if !fix {
		fmt.Fprintf(w, "WARN (%d missing directories)\n  → Run 'hordo doctor --fix' or 'hordo init --force' to fix\n", len(missing))
		return len(missing), 0, true
	}
	for _, itemType := range missing {
		dir := paths.HubItemDir(itemType)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintf(w, "FAIL\n  → Could not create %s: %v\n", dir, err)
			issues++
		} else {
			fixed++
		}
	}
	fmt.Fprintf(w, "FIXED (%d directories created)\n", len(missing))
	return issues, fixed, false
}

func checkProfileManifestsWriter(w io.Writer, paths *config.Paths, entries []os.DirEntry) int {
	fmt.Fprint(w, "Checking profile manifests... ")
	profileIssues := 0
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "shared" {
			continue
		}
		manifestPath := profile.ManifestPath(filepath.Join(paths.ProfilesDir, entry.Name()))
		if _, err := profile.LoadManifest(manifestPath); err != nil {
			profileIssues++
			fmt.Fprintf(w, "\n  → Invalid manifest in profile '%s': %v", entry.Name(), err)
		}
	}
	if profileIssues > 0 {
		fmt.Fprintln(w)
	} else {
		fmt.Fprintln(w, "OK")
	}
	return profileIssues
}

func checkBrokenSymlinksWriter(w io.Writer, paths *config.Paths, entries []os.DirEntry, fix bool) (issues, fixed int, hintFix bool) {
	fmt.Fprint(w, "Checking for broken symlinks... ")
	brokenLinks := findBrokenSymlinksFrom(paths, entries)
	if fix && len(brokenLinks) > 0 {
		fixed += fixProfileDrift(paths, entries)
		removed, err := pruneBrokenLinks(paths, brokenLinks)
		fixed += removed
		if err != nil {
			fmt.Fprintf(w, "\n  → %v\n", err)
		}
		if remaining := findBrokenSymlinks(paths); len(remaining) > 0 {
			brokenLinks = remaining
		} else {
			fmt.Fprintf(w, "FIXED (%d broken link(s) removed)\n", len(brokenLinks))
			brokenLinks = nil
		}
	} else if len(brokenLinks) == 0 {
		fmt.Fprintln(w, "OK")
	}
	if len(brokenLinks) > 0 {
		fmt.Fprintf(w, "WARN (%d broken)\n", len(brokenLinks))
		for _, link := range brokenLinks[:min(5, len(brokenLinks))] {
			fmt.Fprintf(w, "  → %s\n", link)
		}
		if len(brokenLinks) > 5 {
			fmt.Fprintf(w, "  → ... and %d more\n", len(brokenLinks)-5)
		}
		if !fix {
			fmt.Fprintln(w, "  → Run 'hordo doctor --fix' to repair")
			hintFix = true
		}
		issues += len(brokenLinks)
	}
	return issues, fixed, hintFix
}

func checkOmpLinksFixWriter(w io.Writer, paths *config.Paths) (issues, fixed int) {
	fmt.Fprint(w, "Checking omp links... ")
	ompManaged, managedErr := profile.OmpManaged(paths)
	if managedErr != nil {
		fmt.Fprintf(w, "SKIP\n  → %v\n", managedErr)
		return 0, 0
	}
	if len(ompManaged) == 0 {
		fmt.Fprintln(w, "OK (nothing linked)")
		return 0, 0
	}
	broken, err := profile.OmpBroken(paths)
	switch {
	case err != nil:
		fmt.Fprintf(w, "FAIL\n  → %v\n", err)
		return 1, 0
	case len(broken) > 0:
		pruned, err := profile.OmpPruneBroken(paths)
		if err != nil {
			fmt.Fprintf(w, "FAIL\n  → %v\n", err)
			return 1, 0
		}
		fmt.Fprintf(w, "FIXED (%d broken link(s) removed)\n", len(pruned))
		return 0, len(pruned)
	default:
		p, _ := profile.NewManager(paths).GetActive()
		if p == nil {
			fmt.Fprintf(w, "OK (%d linked)\n", len(ompManaged))
			return 0, 0
		}
		diff, err := profile.OmpStatus(paths, p.Manifest)
		if err != nil {
			fmt.Fprintf(w, "OK (%d linked, matches '%s')\n", len(ompManaged), p.Name)
			return 0, 0
		}
		ctx, err := profile.OmpContextStatus(paths, p)
		writeOmpSyncSummary(w, len(ompManaged), p, err == nil, diff, ctx)
		return 0, 0
	}
}

func writeOmpSyncSummary(w io.Writer, linked int, active *profile.Profile, hasCtx bool, diff profile.OmpDiff, ctx profile.OmpContextReport) {
	if !diff.Empty() {
		fmt.Fprintf(w, "OK (%d linked)\n  → out of sync with profile '%s' (%d missing, %d stale)\n  → Run 'hordo omp sync' to reconcile\n",
			linked, active.Name, len(diff.Missing), len(diff.Stale))
		return
	}
	fmt.Fprintf(w, "OK (%d linked, matches '%s')\n", linked, active.Name)
	if !hasCtx {
		return
	}
	for _, state := range ctx.Stale {
		fmt.Fprintf(w, "  → context %s\n", state)
	}
	if ctx.OutOfDate() {
		fmt.Fprintln(w, "  → Run 'hordo omp sync' to refresh omp's context files")
	}
	for _, state := range ctx.Occupied {
		fmt.Fprintf(w, "  → %s is occupied by a file hordo did not create\n", state)
	}
}

func checkOmpLinksFastWriter(w io.Writer, paths *config.Paths, active *profile.Profile) int {
	fmt.Fprint(w, "Checking omp links... ")
	sum, err := profile.OmpDoctorCheck(paths, active)
	if err != nil {
		fmt.Fprintf(w, "SKIP\n  → %v\n", err)
		return 0
	}
	if sum.ManagedCount == 0 {
		fmt.Fprintln(w, "OK (nothing linked)")
		return 0
	}
	if len(sum.BrokenRefs) > 0 {
		fmt.Fprintf(w, "WARN (%d broken)\n  → hub items gone: %s\n  → Run 'hordo doctor --fix' to remove them, or 'hordo omp sync' to relink\n",
			len(sum.BrokenRefs), summarizeRefs(sum.BrokenRefs))
		return 1
	}
	if active == nil || !sum.HasDiff {
		fmt.Fprintf(w, "OK (%d linked)\n", sum.ManagedCount)
		return 0
	}
	writeOmpSyncSummary(w, sum.ManagedCount, active, true, sum.Diff, sum.Ctx)
	return 0
}

func checkKeychainOrphansWriter(w io.Writer, paths *config.Paths) int {
	fmt.Fprint(w, "Checking Claude Keychain logins... ")
	orphans, err := findOrphanKeychainLogins(paths, runtime.GOOS, newDoctorKeychainInspector())
	switch {
	case err != nil:
		fmt.Fprintf(w, "SKIP\n  → %v\n", err)
		return 0
	case len(orphans) == 0:
		fmt.Fprintln(w, "OK")
		return 0
	default:
		fmt.Fprintf(w, "WARN (%d orphan)\n", len(orphans))
		for _, svc := range orphans {
			fmt.Fprintf(w, "  → orphan Claude login %s; created by a CLAUDE_CONFIG_DIR hordo does not know; remove it with: security delete-generic-password -s '%s'\n", svc, svc)
		}
		return len(orphans)
	}
}

func checkVerifyOmpWriter(w io.Writer, paths *config.Paths) int {
	fmt.Fprint(w, "Checking what omp loads... ")
	p, err := profile.NewManager(paths).GetActive()
	if err != nil || p == nil {
		fmt.Fprintln(w, "SKIP (no active profile)")
		return 0
	}
	report, err := profile.OmpVerifyProfile(paths, p)
	if err != nil {
		fmt.Fprintf(w, "SKIP\n  → %v\n  → the probe needs omp with a configured model; it starts no session and spends no tokens\n", err)
		return 0
	}
	issues := 0
	if !report.Verified() {
		fmt.Fprintf(w, "WARN (%d of %d carriers missing)\n  → omp's system prompt does not carry: %s\n  → those are the files hordo generates for omp: run 'hordo omp sync', then check for a competing RULES.md\n",
			len(report.Missing), report.Carriers, summarizeRefs(report.Missing))
		issues++
	} else {
		fmt.Fprintf(w, "OK (%d of %d linked items named, %d chars of prompt)\n", report.Named, report.Items, report.Chars)
	}
	if len(report.Unnamed) > 0 {
		fmt.Fprintf(w, "  → not named in omp's answer: %s\n  → links are in place: omp lists skills under its own ignoredSkills/includeSkills filters, and names agents through tool schemas\n",
			summarizeRefs(report.Unnamed))
	}
	return issues
}

func runDoctorProbeCollect(paths *config.Paths, target string, activeProfile *profile.Profile) (string, int) {
	all := []string{profile.HarnessAgy, profile.HarnessCodex, "opencode", "omp", "pi"}
	var targets []string
	switch target {
	case "all":
		targets = all
	case profile.HarnessAgy, profile.HarnessCodex, "opencode", "omp", "pi":
		targets = []string{target}
	default:
		return fmt.Sprintf("Probing %s... FAIL (unknown harness; use agy, codex, opencode, omp, pi, or all)\n", target), 1
	}

	p := activeProfile
	if p == nil {
		mgr := profile.NewManager(paths)
		if p, _ = mgr.GetActive(); p == nil {
			if profiles, err := mgr.List(); err == nil && len(profiles) > 0 {
				p = profiles[0]
			}
		}
	}
	probeRoot, err := os.MkdirTemp("", "hordo-doctor-probe-*")
	if err != nil {
		return fmt.Sprintf("Probing harnesses... FAIL (%v)\n", err), 1
	}
	defer os.RemoveAll(probeRoot)

	type probeSlot struct {
		line   string
		issues int
	}
	results := make([]probeSlot, len(targets))
	var wg sync.WaitGroup
	wg.Add(len(targets))
	for i, h := range targets {
		go func(idx int, harness string) {
			defer wg.Done()
			hRoot := filepath.Join(probeRoot, harness)
			_ = os.MkdirAll(hRoot, 0755)
			exe, err := exec.LookPath(resolveOutsideHarnessShims(harness, globalBinDir(paths)))
			if err == nil && isCcpShimDir(filepath.Dir(exe), paths) {
				err = fmt.Errorf("only shim present in %s", filepath.Dir(exe))
			}
			if err != nil {
				if target == "all" {
					results[idx] = probeSlot{line: fmt.Sprintf("Probing %s... SKIP (not installed)\n", harness)}
				} else {
					results[idx] = probeSlot{line: fmt.Sprintf("Probing %s... FAIL (not found on PATH)\n", harness), issues: 1}
				}
				return
			}

			var (
				probeDetail string
				binErr      error
				renderErr   error
				subWG       sync.WaitGroup
			)
			subWG.Add(1)
			go func() { defer subWG.Done(); probeDetail, binErr = probeHarnessBinary(harness, exe, hRoot) }()
			if p != nil {
				subWG.Add(1)
				go func() {
					defer subWG.Done()
					renderErr = probeHarnessRenderAt(paths, filepath.Join(hRoot, "render"), harness, p)
				}()
			}
			subWG.Wait()

			if binErr != nil {
				results[idx] = probeSlot{line: fmt.Sprintf("Probing %s... FAIL (%v)\n", harness, binErr), issues: 1}
			} else if renderErr != nil {
				results[idx] = probeSlot{line: fmt.Sprintf("Probing %s... FAIL (render %s: %v)\n", harness, p.Name, renderErr), issues: 1}
			} else if p != nil {
				if harness == profile.HarnessAgy && strings.Contains(probeDetail, "contract") {
					if valDetail, valErr := validateRenderedAgyPlugins(exe, filepath.Join(hRoot, "render")); valErr != nil {
						results[idx] = probeSlot{line: fmt.Sprintf("Probing %s... FAIL (%v)\n", harness, valErr), issues: 1}
						return
					} else if valDetail != "" {
						probeDetail += " + " + valDetail
					}
				}
				results[idx] = probeSlot{line: fmt.Sprintf("Probing %s... OK (%s + temp render of '%s')\n", harness, probeDetail, p.Name)}
			} else {
				results[idx] = probeSlot{line: fmt.Sprintf("Probing %s... OK (%s verified; no profile to render)\n", harness, probeDetail)}
			}
		}(i, h)
	}
	wg.Wait()

	var b strings.Builder
	issues := 0
	for _, r := range results {
		b.WriteString(r.line)
		issues += r.issues
	}
	return b.String(), issues
}

func checkHarnessShims(paths *config.Paths, issues, fixed *int) {
	i, f := checkHarnessShimsWriter(os.Stdout, paths, doctorFix)
	*issues += i
	*fixed += f
}

func checkHarnessShimsWriter(w io.Writer, paths *config.Paths, fix bool) (issues, fixed int) {
	dir := globalBinDir(paths)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return 0, 0
	}
	var bad []string
	for _, h := range globalShimmedHarnesses {
		shim := globalShimPathFor(paths, h)
		sInfo, statErr := os.Stat(shim)
		switch {
		case statErr != nil:
			bad = append(bad, fmt.Sprintf("%s: missing", h))
		case sInfo.Mode().Perm()&0111 == 0:
			bad = append(bad, fmt.Sprintf("%s: not executable", h))
		default:
			if data, readErr := os.ReadFile(shim); readErr != nil || string(data) != globalShimScriptFor(h) {
				bad = append(bad, fmt.Sprintf("%s: stale script", h))
			}
		}
	}
	if len(bad) == 0 {
		fmt.Fprintf(w, "Checking harness shims... OK (%d)\n", len(globalShimmedHarnesses))
		return 0, 0
	}
	if fix {
		if _, err := ensureAllGlobalShims(paths); err == nil {
			fmt.Fprintf(w, "Checking harness shims... FIXED (%d refreshed)\n", len(bad))
			return 0, 1
		}
	}
	fmt.Fprintf(w, "Checking harness shims... FAIL (%s)\n", strings.Join(bad, ", "))
	return len(bad), 0
}

func probeHarnessBinary(h, exe, scratch string) (string, error) {
	runHelp := func(extraEnv []string, args ...string) (string, error) {
		cmd := exec.Command(exe, args...)
		cmd.Env = profile.WithEnv(os.Environ(), append([]string{"HORDO_BYPASS=1", "CCP_BYPASS=1"}, extraEnv...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return string(out), fmt.Errorf("%s %s failed: %w", h, strings.Join(args, " "), err)
		}
		return string(out), nil
	}
	switch h {
	case profile.HarnessAgy:
		var (
			acpOut, mainOut string
			acpErr, mainErr error
			wg              sync.WaitGroup
		)
		wg.Add(2)
		go func() { defer wg.Done(); acpOut, acpErr = runHelp(nil, "acp", "--help") }()
		go func() { defer wg.Done(); mainOut, mainErr = runHelp(nil, "--help") }()
		wg.Wait()
		if acpErr != nil {
			return "", acpErr
		}
		if !strings.Contains(acpOut, "--gemini_dir") || !strings.Contains(acpOut, "--app_data_dir") {
			return "", fmt.Errorf("agy acp --help missing --gemini_dir/--app_data_dir")
		}
		if mainErr != nil {
			return "", mainErr
		}
		if !strings.Contains(mainOut, "--settings") {
			return "", fmt.Errorf("agy --help missing --settings")
		}
		if strings.Contains(mainOut, "Available subcommands:") {
			if err := profile.VerifyAgyHelpContract(mainOut, acpOut); err != nil {
				return "", err
			}
			return "flags + contract", nil
		}
	case profile.HarnessCodex:
		out, err := runHelp(nil, "--help")
		if err != nil {
			return "", err
		}
		if !strings.Contains(out, "--config") {
			return "", fmt.Errorf("codex --help missing --config")
		}
		if strings.Contains(out, "Commands:") && strings.Contains(out, "Options:") {
			if err := profile.VerifyCodexHelpContract(out); err != nil {
				return "", err
			}
			if err := profile.ProbeCodexNoLeak(exe, scratch); err != nil {
				return "", err
			}
			return "flags + contract + render-load", nil
		}
	case "opencode":
		xdgCfg, xdgData := filepath.Join(scratch, "xdg-config"), filepath.Join(scratch, "xdg-data")
		_ = os.MkdirAll(xdgCfg, 0755)
		_ = os.MkdirAll(xdgData, 0755)
		ocEnv := []string{"XDG_CONFIG_HOME=" + xdgCfg, "XDG_DATA_HOME=" + xdgData}
		out, err := runHelp(ocEnv, "--help")
		if err != nil {
			return "", err
		}
		if !strings.Contains(out, "--standalone") {
			return "", fmt.Errorf("opencode --help missing --standalone")
		}
		if strings.Contains(out, "SUBCOMMANDS") {
			if err := profile.VerifyOpencodeHelpContract(out, func(sub string) error {
				_, err := runHelp(ocEnv, "--standalone", sub, "--help")
				return err
			}); err != nil {
				return "", err
			}
			return "flags + contract", nil
		}
	case "omp":
		var (
			out              string
			helpErr, leakErr error
			wg               sync.WaitGroup
		)
		wg.Add(2)
		go func() { defer wg.Done(); out, helpErr = runHelp(nil, "--help") }()
		go func() { defer wg.Done(); leakErr = profile.ProbeOmpNoLeak(exe, scratch) }()
		wg.Wait()
		if helpErr != nil {
			return "", helpErr
		}
		if !strings.Contains(out, "--config") {
			return "", fmt.Errorf("omp --help missing --config")
		}
		if strings.Contains(out, "FLAGS") && strings.Contains(out, "--mode") {
			if err := profile.VerifyOmpHelpContract(out); err != nil {
				return "", err
			}
			if leakErr != nil {
				return "", leakErr
			}
			return "flags + contract + no-leak", nil
		}
	case "pi":
		piTmp := filepath.Join(scratch, "pi-bin-probe")
		_ = os.MkdirAll(piTmp, 0755)
		out, err := runHelp(nil, "--agent-dir", piTmp, "--session-dir", piTmp, "--help")
		if err != nil {
			return "", err
		}
		if !strings.Contains(out, "--agent-dir") || !strings.Contains(out, "--session-dir") {
			return "", fmt.Errorf("pi --help missing --agent-dir/--session-dir")
		}
		if strings.Contains(out, "Options:") || strings.Contains(out, "Commands:") {
			if err := profile.VerifyPiHelpContract(out); err != nil {
				return "", err
			}
			return "flags + contract", nil
		}
	}
	return "flags", nil
}

func probeHarnessRenderAt(paths *config.Paths, targetRoot, h string, p *profile.Profile) error {
	var renderFn func(*config.Paths, *profile.Profile, string, string) (string, error)
	checkFile := ""
	switch h {
	case profile.HarnessAgy:
		renderFn, checkFile = profile.RenderAgySessionAt, "config"
	case profile.HarnessCodex:
		renderFn, checkFile = profile.RenderCodexSessionAt, "config.toml"
	case "opencode":
		renderFn, checkFile = profile.RenderOpencodeSessionAt, "opencode.json"
	case "omp":
		renderFn, checkFile = profile.RenderOmpSessionAt, "overlay.yml"
	case "pi":
		renderFn = profile.RenderPiSessionAt
	default:
		return nil
	}
	root, err := renderFn(paths, p, "", targetRoot)
	if err != nil {
		return err
	}
	target := root
	if checkFile != "" {
		target = filepath.Join(root, checkFile)
	}
	_, err = os.Stat(target)
	return err
}

func validateRenderedAgyPlugins(exe, renderRoot string) (string, error) {
	manifests, err := filepath.Glob(filepath.Join(renderRoot, "config", "plugins", "*", "plugin.json"))
	if err != nil || len(manifests) == 0 {
		return "", err
	}
	for _, m := range manifests {
		pluginDir := filepath.Dir(m)
		cmd := exec.Command(exe, "plugin", "validate", pluginDir, "--json")
		cmd.Env = profile.WithEnv(os.Environ(), "HORDO_BYPASS=1", "CCP_BYPASS=1")
		out, runErr := cmd.CombinedOutput()
		var report struct {
			Findings []struct {
				Severity string `json:"severity"`
				File     string `json:"file"`
				Message  string `json:"message"`
			} `json:"findings"`
		}
		var errs []string
		if json.Unmarshal(out, &report) == nil {
			for _, f := range report.Findings {
				if f.Severity == "error" {
					errs = append(errs, fmt.Sprintf("%s: %s", f.File, f.Message))
				}
			}
		}
		if len(errs) > 0 {
			return "", fmt.Errorf("agy plugin validate %s: %s", filepath.Base(pluginDir), strings.Join(errs, "; "))
		}
		if runErr != nil {
			return "", fmt.Errorf("agy plugin validate %s failed: %w (%s)", filepath.Base(pluginDir), runErr, strings.TrimSpace(string(out)))
		}
	}
	return fmt.Sprintf("plugin-validate(%d)", len(manifests)), nil
}

func findBrokenSymlinks(paths *config.Paths) []string {
	entries, _ := os.ReadDir(paths.ProfilesDir)
	return findBrokenSymlinksFrom(paths, entries)
}

func findBrokenSymlinksFrom(paths *config.Paths, entries []os.DirEntry) []string {
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != "shared" {
			dirs = append(dirs, filepath.Join(paths.ProfilesDir, entry.Name()))
		}
	}
	if len(dirs) <= 1 {
		var broken []string
		for _, d := range dirs {
			broken = append(broken, brokenHubLinks(d)...)
		}
		return broken
	}
	perProfile := make([][]string, len(dirs))
	var wg sync.WaitGroup
	wg.Add(len(dirs))
	for i, d := range dirs {
		go func(idx int, dir string) { defer wg.Done(); perProfile[idx] = brokenHubLinks(dir) }(i, d)
	}
	wg.Wait()
	var broken []string
	for _, list := range perProfile {
		broken = append(broken, list...)
	}
	return broken
}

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

func fixProfileDrift(paths *config.Paths, entries []os.DirEntry) int {
	fixed := 0
	mgr, detector := profile.NewManager(paths), profile.NewDetector(paths)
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
		if result, err := detector.Fix(p, report, profile.FixOptions{Force: true}); err == nil {
			fixed += len(result.Actions)
		}
	}
	return fixed
}

func pruneBrokenLinks(paths *config.Paths, links []string) (int, error) {
	if _, err := os.Stat(paths.HubDir); err != nil {
		return 0, fmt.Errorf("hub not reachable (%v); not removing links", err)
	}
	mgr := profile.NewManager(paths)
	removed := 0
	for _, link := range links {
		if _, err := os.Lstat(link); os.IsNotExist(err) {
			continue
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
			if err := profile.SyncHooks(paths, p.Path, p.Manifest); err != nil {
				fmt.Fprintf(os.Stderr, "\n  → %s: settings.json hooks not updated: %v", p.Name, err)
			}
		}
	}
	return removed, nil
}

func checkSourceItems(paths *config.Paths, fix bool) (issues, fixed int) {
	return checkSourceItemsWriter(os.Stdout, paths, fix)
}

func checkSourceItemsWriter(w io.Writer, paths *config.Paths, fix bool) (issues, fixed int) {
	registry, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		fmt.Fprintf(w, "SKIP\n  → %v\n", err)
		return 0, 0
	}
	installer := source.NewInstaller(paths, registry)

	leftovers, err := source.SweepLeftovers(paths.HubDir, fix)
	if err != nil {
		fmt.Fprintf(w, "\n  → %v", err)
		issues++
	}
	if fix {
		fixed += len(leftovers)
		leftovers = nil
	}

	type checkItem struct {
		entryID, item, ref string
		state              source.ItemState
	}
	sources := registry.ListSources()
	sort.Slice(sources, func(a, b int) bool { return sources[a].ID < sources[b].ID })
	var allItems []checkItem
	for _, entry := range sources {
		for _, item := range entry.Source.Installed {
			allItems = append(allItems, checkItem{entryID: entry.ID, item: item, ref: item + " (" + entry.ID + ")"})
		}
	}
	if !fix && len(allItems) > 1 {
		var wg sync.WaitGroup
		jobs := make(chan int, len(allItems))
		for i := range allItems {
			jobs <- i
		}
		close(jobs)
		workers := min(8, len(allItems))
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for idx := range jobs {
					allItems[idx].state = installer.State(allItems[idx].entryID, allItems[idx].item)
				}
			}()
		}
		wg.Wait()
	} else {
		for i := range allItems {
			allItems[i].state = installer.State(allItems[i].entryID, allItems[i].item)
		}
	}

	var same, differs, unresolved, missing, foreign []string
	for _, it := range allItems {
		switch it.state {
		case source.ItemCopySame:
			if fix {
				if err := installer.Reshadow(it.entryID, it.item); err != nil {
					fmt.Fprintf(w, "\n  → %s: %v", it.ref, err)
					issues++
					continue
				}
				fixed++
				continue
			}
			same = append(same, it.ref)
		case source.ItemCopyDiffers:
			differs = append(differs, it.ref)
		case source.ItemUnresolved:
			unresolved = append(unresolved, it.ref)
		case source.ItemMissing:
			missing = append(missing, it.ref)
		case source.ItemForeignLink:
			foreign = append(foreign, it.ref)
		}
	}

	issues += len(same) + len(differs) + len(unresolved) + len(missing) + len(foreign) + len(leftovers)
	switch {
	case issues == 0 && fixed > 0:
		fmt.Fprintf(w, "FIXED (%d)\n", fixed)
		return issues, fixed
	case issues == 0:
		fmt.Fprintln(w, "OK")
		return issues, fixed
	}
	if fixed > 0 {
		fmt.Fprintf(w, "WARN (%d fixed, %d left)\n", fixed, issues)
	} else {
		fmt.Fprintf(w, "WARN (%d)\n", issues)
	}
	if len(leftovers) > 0 {
		fmt.Fprintf(w, "  → left by an interrupted migration or clone: %s\n    run 'hordo doctor --fix' to remove the redundant ones and restore the rest\n", strings.Join(leftovers, ", "))
	}
	if len(same) > 0 {
		fmt.Fprintf(w, "  → %d unchanged copies of source items: run 'hordo doctor --fix' to make them shadow links\n", len(same))
	}
	if len(differs) > 0 {
		fmt.Fprintf(w, "  → copies that differ from their source (a local edit or an older version; left alone): %s\n    keep one as a local item: 'hordo install <source> <item> --clone'\n    take the source version: 'hordo hub remove <item>', then 'hordo install' recreates it as a shadow\n", strings.Join(differs, ", "))
	}
	if len(foreign) > 0 {
		fmt.Fprintf(w, "  → links to somewhere outside sources/ (yours; left alone): %s\n    keep one as a local item: 'hordo install <source> <item> --clone'\n", strings.Join(foreign, ", "))
	}
	if len(unresolved) > 0 {
		fmt.Fprintf(w, "  → copies whose source path cannot be found (removed upstream?): %s\n    keep one as a local item: 'hordo install <source> <item> --clone'\n", strings.Join(unresolved, ", "))
	}
	if len(missing) > 0 {
		fmt.Fprintf(w, "  → missing from the hub: %s\n    run 'hordo install' to recreate them\n", strings.Join(missing, ", "))
	}
	return issues, fixed
}

func checkLegacyCcpWriter(w io.Writer, paths *config.Paths) int {
	legacyVars := migration.LegacyEnvVarsSet()
	legacyDir := migration.LegacyCcpDir(paths)
	legacyExists := false
	if legacyDir != "" && filepath.Clean(legacyDir) != filepath.Clean(paths.HordoDir) && !profile.SameDir(legacyDir, paths.HordoDir) {
		if _, err := os.Lstat(legacyDir); err == nil {
			legacyExists = true
		}
	}
	if len(legacyVars) == 0 && !legacyExists {
		return 0
	}
	issues := 0
	fmt.Fprintln(w, "Checking legacy ccp state... WARN")
	if legacyExists {
		fmt.Fprintf(w, "  → legacy %s exists alongside %s; run 'hordo migrate --dry-run' or remove %s once verified\n", legacyDir, paths.HordoDir, legacyDir)
		issues++
	}
	if len(legacyVars) > 0 {
		fmt.Fprintf(w, "  → legacy env var(s) set: %s; switch to HORDO_* equivalents\n", strings.Join(legacyVars, ", "))
		issues++
	}
	return issues
}

func checkGlobalSymlink(paths *config.Paths) (target string, problems []string) {
	global := *paths
	global.ClaudeDir = paths.GlobalClaudeDir
	if !global.ClaudeDirIsSymlink() {
		return "", []string{"~/.claude is not a symlink", "Run 'hordo init --force' to reinitialize"}
	}
	target, err := os.Readlink(global.ClaudeDir)
	if err != nil {
		return "", []string{fmt.Sprintf("Cannot read symlink: %v", err)}
	}
	resolved := target
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(filepath.Dir(global.ClaudeDir), resolved)
	}
	if _, err := os.Stat(resolved); os.IsNotExist(err) {
		return target, []string{fmt.Sprintf("Symlink target does not exist: %s", target)}
	}
	return target, nil
}

func accountNotes(paths *config.Paths) []string {
	accounts, err := profile.ListAccounts(paths)
	if err != nil {
		return nil
	}
	return accountNotesFrom(paths, accounts)
}

func accountNotesFrom(paths *config.Paths, accounts []profile.Account) []string {
	var notes []string
	for _, a := range accounts {
		if a.Harness == profile.HarnessAgy || profile.IsAgyAccountDir(a.Name, a.Dir) {
			if note := agyStaleLoginNote(a); note != "" {
				notes = append(notes, note)
			}
		}
	}
	return notes
}

const agyLoginGap = 2 * time.Hour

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
	if err != nil || used.ModTime().Sub(token.ModTime()) <= agyLoginGap {
		return ""
	}
	return fmt.Sprintf("agy account %s: its login file was last refreshed %s, long before its last start (%s), so that start may have run on another login (agy 1.5.16+ used the Keychain login when only SSH_CLIENT was set); start it once with 'hordo run --account %s' and check the account agy shows",
		a.Name, token.ModTime().Format("2006-01-02 15:04"), used.ModTime().Format("2006-01-02 15:04"), a.Name)
}

func mcpNotes(paths *config.Paths, fix bool) []string {
	accounts, err := profile.ListAccounts(paths)
	if err != nil {
		return nil
	}
	return mcpNotesFrom(paths, accounts, fix)
}

func mcpNotesFrom(paths *config.Paths, accounts []profile.Account, fix bool) []string {
	byProfile := map[string][]profile.Account{}
	var order []string
	mgr := profile.NewManager(paths)
	for _, a := range accounts {
		if a.Err != nil || a.Harness != profile.HarnessClaude || !mgr.Exists(a.Profile) {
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
				notes = append(notes, fmt.Sprintf("profile %s has no %s: an MCP server added with 'claude mcp add' stays on the account it ran on; 'hordo doctor --fix' creates the file from the profile's servers", p, profile.MCPFile))
				continue
			}
			names, err := profile.CreateProfileMCP(paths, p)
			if err != nil {
				notes = append(notes, fmt.Sprintf("could not create %s: %v", file, err))
				continue
			}
			notes = append(notes, fmt.Sprintf("created %s (0600) with %d MCP servers of profile %s: %s; every 'hordo run' on %s now passes it", file, len(names), p, strings.Join(names, ", "), p))
		}
		for _, a := range byProfile[p] {
			if only, err := profile.AccountOnlyMCP(paths, p, a.Dir); err != nil {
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
	return checkAccountsFrom(paths, accounts, err)
}

func checkAccountsFrom(paths *config.Paths, accounts []profile.Account, err error) []string {
	if err != nil {
		return []string{fmt.Sprintf("cannot list accounts: %v", err)}
	}
	mgr := profile.NewManager(paths)
	var problems []string
	for _, a := range accounts {
		switch {
		case a.Err != nil:
			fixCmd := fmt.Sprintf("fix %s", filepath.Join(a.Dir, profile.AccountFile))
			if profile.OnlyPoolInvalid(a.Dir) {
				fixCmd = fmt.Sprintf("run 'hordo account pool %s --clear'", a.Name)
			} else if profile.IsAgyAccountDir(a.Name, a.Dir) {
				fixCmd = fmt.Sprintf("fix %s (ensure harness = %q)", filepath.Join(a.Dir, profile.AccountFile), profile.HarnessAgy)
			} else if profile.IsCodexAccountDir(a.Dir) {
				fixCmd = fmt.Sprintf("fix %s (ensure harness = %q)", filepath.Join(a.Dir, profile.AccountFile), profile.HarnessCodex)
			}
			problems = append(problems, fmt.Sprintf("account %s: %v; %s", a.Name, a.Err, fixCmd))
			continue
		case profile.IsProfilelessHarness(a.Harness):
			continue
		case !mgr.Exists(a.Profile):
			problems = append(problems, fmt.Sprintf("account %s is linked to missing profile '%s'; remove it with 'hordo account remove %s --all'", a.Name, a.Profile, a.Name))
			continue
		}
		entries, err := os.ReadDir(a.Dir)
		if err != nil {
			problems = append(problems, fmt.Sprintf("account %s: %v", a.Name, err))
			continue
		}
		var broken []string
		for _, e := range entries {
			if e.Type()&os.ModeSymlink != 0 {
				if _, err := os.Stat(filepath.Join(a.Dir, e.Name())); err != nil {
					broken = append(broken, e.Name())
				}
			}
		}
		if len(broken) > 0 {
			problems = append(problems, fmt.Sprintf("account %s has %d broken link(s) (%s); run 'hordo profile sync %s'", a.Name, len(broken), strings.Join(broken, ", "), a.Profile))
		}
	}
	if paths != nil {
		harnesses := []string{profile.HarnessClaude, profile.HarnessAgy, profile.HarnessCodex}
		if cfg, cfgErr := config.LoadHordoConfig(paths.HordoDir); cfgErr == nil && cfg != nil {
			for _, h := range harnesses {
				if rule := cfg.GlobalAccountRule(h); rule != "" {
					if rErr := validateAccountRuleForHarness(paths, "", rule, h); rErr != nil {
						problems = append(problems, fmt.Sprintf("global %s account rule %q: %v; run 'hordo account use --global --harness %s --clear'", h, rule, rErr, h))
					}
				}
			}
		}
		if profiles, listErr := mgr.List(); listErr == nil {
			for _, p := range profiles {
				if p == nil || p.Manifest == nil {
					continue
				}
				for _, h := range harnesses {
					if rule := p.Manifest.AccountForHarness(h); rule != "" {
						if rErr := validateAccountRuleForHarness(paths, p.Name, rule, h); rErr != nil {
							problems = append(problems, fmt.Sprintf("profile %s (%s) account rule %q: %v; run 'hordo account use --profile %s --harness %s --clear'", p.Name, h, rule, rErr, p.Name, h))
						}
					}
				}
			}
		}
	}
	return problems
}

const claudeKeychainPrefix = "Claude Code-credentials-"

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
		if _, found := known[strings.ToLower(suffix)]; !found {
			orphans = append(orphans, svc)
		}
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
	for _, base := range []struct {
		dir        string
		skipShared bool
	}{{paths.ProfilesDir, true}, {paths.AccountsDir(), false}} {
		if entries, err := os.ReadDir(base.dir); err == nil {
			for _, e := range entries {
				if base.skipShared && e.Name() == "shared" {
					continue
				}
				sub := filepath.Join(base.dir, e.Name())
				if info, err := os.Stat(sub); err == nil && info.IsDir() {
					addDir(sub)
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
	_, err := hex.DecodeString(s)
	return err == nil
}
