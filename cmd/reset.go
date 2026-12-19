package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/migration"
	"github.com/samhvw8/harness-ordo/internal/profile"
)

var (
	resetForce bool
)

var resetCmd = &cobra.Command{
	Use:   "reset",
	Short: "Remove hordo and restore original ~/.claude directory",
	Long: `Undo hordo initialization and restore ~/.claude as a regular directory.

This command:
1. Copies the active profile contents to ~/.claude (replacing the symlink)
2. Removes ~/.hordo directory entirely

WARNING: This will remove all profiles except the currently active one.
Hub items are preserved in the restored ~/.claude directory.`,
	RunE: runReset,
}

func init() {
	resetCmd.Flags().BoolVarP(&resetForce, "force", "f", false, "Skip confirmation prompt")
	rootCmd.AddCommand(resetCmd)
}

func runReset(cmd *cobra.Command, args []string) error {
	resolved, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	// Reset restores ~/.claude itself. Inside an account or project session
	// CLAUDE_CONFIG_DIR names another folder: a real one (never a symlink to
	// restore) or a symlinked one whose target is not what ~/.claude uses.
	global := *resolved
	global.ClaudeDir = resolved.GlobalClaudeDir
	paths := &global

	// Check if hordo is initialized
	if !paths.IsInitialized() {
		return fmt.Errorf("hordo is not initialized (no ~/.hordo directory)")
	}

	// Check if ~/.claude is a symlink
	if !paths.ClaudeDirIsSymlink() {
		return fmt.Errorf("~/.claude is not a symlink - hordo may not be properly initialized")
	}

	// Get the active profile (symlink target)
	target, err := os.Readlink(paths.ClaudeDir)
	if err != nil {
		return fmt.Errorf("failed to read symlink: %w", err)
	}

	fmt.Println("Reset Plan:")
	fmt.Println()
	fmt.Printf("  Active profile: %s\n", target)
	fmt.Printf("  Will restore to: %s\n", paths.ClaudeDir)
	fmt.Printf("  Will remove: %s\n", paths.HordoDir)
	// omp links point into ~/.hordo, so leaving them behind would leave dangling
	// symlinks and a stale RULES.md in every omp session.
	ompManaged, ompErr := profile.OmpManaged(paths)
	if ompErr != nil {
		fmt.Printf("  Warning: cannot inspect omp links: %v\n", ompErr)
	} else if len(ompManaged) > 0 {
		fmt.Printf("  Will remove: %d hordo link(s) in %s\n", len(ompManaged), profile.OmpAgentDir())
	}
	// agy and codex links point into ~/.hordo too.
	agyLinks := profile.AgyManagedLinks(paths)
	if len(agyLinks) > 0 {
		fmt.Printf("  Will remove: %d hordo link(s) in %s\n", len(agyLinks), profile.AgyConfigDir())
	}
	codexLinks := profile.CodexManagedLinks(paths)
	if len(codexLinks) > 0 {
		fmt.Printf("  Will remove: %d hordo link(s) in %s\n", len(codexLinks), profile.CodexHomeDir())
	}
	customHarnessLinks := profile.PiManagedLinks(paths)
	for _, root := range sortedKeys(customHarnessLinks) {
		fmt.Printf("  Will remove: %d hordo link(s) in %s\n", len(customHarnessLinks[root]), root)
	}
	customHarnessCopies := profile.PiManagedCopies(paths)
	for _, root := range sortedKeys(customHarnessCopies) {
		fmt.Printf("  Will remove: %d hordo generated file(s) in %s (unless hand-edited)\n", len(customHarnessCopies[root]), root)
	}
	// Output-style carriers in omp, pi, opencode and agy are listed now, while the
	// ledger that proves hordo wrote them still exists; left behind, nothing would
	// keep them current.
	styleCarriers, err := profile.OwnedStyleCarriers(paths, "")
	if err != nil {
		fmt.Printf("  Warning: cannot read the output-style ledger: %v\n", err)
	}
	for _, c := range styleCarriers {
		fmt.Printf("  Will remove: %s (output style hordo generated)\n", c.Path)
	}
	for _, line := range accountResetLines(paths, runtime.GOOS) {
		fmt.Println(line)
	}
	fmt.Println()

	if !resetForce {
		ok, err := confirmPrompt("This will remove all profiles except the active one. Continue? [y/N] ")
		if err != nil {
			return err
		}
		if !ok {
			fmt.Println("Aborted")
			return nil
		}
	}

	fmt.Println("Executing reset...")

	resetter := migration.NewResetter(paths)
	// Clean up external harness links/copies after ~/.claude is restored and before ~/.hordo is deleted,
	// so harness teardown still has access to ~/.hordo/state while keeping failure recovery safe.
	resetter.BeforeRemoveCcp = func() {
		if len(ompManaged) > 0 {
			removed, err := profile.OmpTeardown(paths)
			if err != nil {
				fmt.Printf("Warning: could not remove omp links: %v\n", err)
			} else {
				fmt.Printf("Removed %d hordo link(s) from %s\n", len(removed), profile.OmpAgentDir())
			}
		}

		agyRemoved := 0
		for _, link := range agyLinks {
			if err := os.Remove(link); err != nil && !os.IsNotExist(err) {
				fmt.Printf("Warning: could not remove %s: %v\n", link, err)
				continue
			}
			agyRemoved++
		}
		if agyRemoved > 0 {
			fmt.Printf("Removed %d hordo link(s) from %s\n", agyRemoved, profile.AgyConfigDir())
		}
		codexRemoved := 0
		for _, link := range codexLinks {
			if err := os.Remove(link); err != nil && !os.IsNotExist(err) {
				fmt.Printf("Warning: could not remove %s: %v\n", link, err)
				continue
			}
			codexRemoved++
		}
		if codexRemoved > 0 {
			fmt.Printf("Removed %d hordo link(s) from %s\n", codexRemoved, profile.CodexHomeDir())
		}

		for _, root := range sortedKeys(customHarnessLinks) {
			n := 0
			for _, link := range customHarnessLinks[root] {
				if !profile.HarnessLinkUnchanged(link) {
					continue
				}
				if err := os.Remove(link.Path); err != nil && !os.IsNotExist(err) {
					fmt.Printf("Warning: could not remove %s: %v\n", link.Path, err)
					continue
				}
				n++
			}
			if n > 0 {
				fmt.Printf("Removed %d hordo link(s) from %s\n", n, root)
			}
		}

		for _, root := range sortedKeys(customHarnessCopies) {
			removed, kept := profile.RemoveHarnessCopies(customHarnessCopies[root])
			for _, path := range removed {
				fmt.Printf("Removed %s\n", path)
			}
			for _, path := range kept {
				fmt.Printf("Kept %s: it changed since hordo wrote it\n", path)
			}
		}

		removed, kept := profile.RemoveStyleCarriers(styleCarriers)
		for _, path := range removed {
			fmt.Printf("Removed %s\n", path)
		}
		for _, path := range kept {
			fmt.Printf("Kept %s: it changed since hordo wrote it\n", path)
		}
	}
	if err := resetter.Execute(); err != nil {
		return fmt.Errorf("reset failed: %w", err)
	}

	fmt.Println()
	fmt.Println("Reset complete!")
	fmt.Println()
	fmt.Printf("Your Claude Code configuration has been restored to %s\n", paths.ClaudeDir)

	return nil
}

// accountResetLines lists the account folders a reset deletes with ~/.ccp and
// what happens to each login, which ccp does not move back.
func accountResetLines(paths *config.Paths, goos string) []string {
	accounts, err := profile.ListAccounts(paths)
	if err != nil {
		return []string{fmt.Sprintf("  Warning: cannot list accounts: %v", err)}
	}
	if len(accounts) == 0 {
		return nil
	}
	lines := []string{fmt.Sprintf("  Will remove: %d account folder(s) in %s", len(accounts), paths.AccountsDir())}
	for _, a := range accounts {
		bound := a.Profile
		if a.Err != nil {
			bound = "unknown profile"
		}
		if a.Harness == profile.HarnessAgy || (a.Err != nil && profile.IsAgyAccountDir(a.Name, a.Dir)) {
			tokenLoc, err := profile.AgyTokenPath(a.Name)
			if err != nil {
				tokenLoc = filepath.Join("~", ".gemini", profile.AgyAppDataDirName(a.Name), "antigravity-oauth-token")
			}
			lines = append(lines, fmt.Sprintf("    %s (%s, agy): login %s is kept outside ~/.hordo", a.Name, bound, tokenLoc))
			continue
		}
		if a.Harness == profile.HarnessCodex || (a.Err != nil && profile.IsCodexAccountDir(a.Dir)) {
			lines = append(lines, fmt.Sprintf("    %s (%s, codex): codex-home inside %s will be removed", a.Name, bound, a.Dir))
			continue
		}
		fate := "is left orphaned"
		if goos != "darwin" {
			fate = "is deleted with the folder"
		}
		lines = append(lines, fmt.Sprintf("    %s (%s): login %s %s", a.Name, bound, migration.LoginLocation(goos, a.Dir), fate))
	}
	lines = append(lines, "  Warning: account logins are not moved back to ~/.claude; log in again after the reset")
	return lines
}
