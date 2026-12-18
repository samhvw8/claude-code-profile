package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var migrateDryRun bool

var migrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "Install or update global harness shims",
	Long: `Ensure global harness shims in ~/.ccp/bin are present and up to date.

This command is idempotent and safe to run multiple times.`,
	RunE: runMigrate,
}

func init() {
	migrateCmd.Flags().BoolVar(&migrateDryRun, "dry-run", false, "Show what would be updated without making changes")
	rootCmd.AddCommand(migrateCmd)
}

func runMigrate(_ *cobra.Command, _ []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}

	missingShims := missingOrStaleGlobalShims(paths)
	if len(missingShims) == 0 {
		fmt.Println("No migrations needed - everything is up to date.")
		return nil
	}

	if migrateDryRun {
		fmt.Println("Migrations that would run:")
		fmt.Printf("  - Install/update global harness shims in %s (%s)\n", globalBinDir(paths), strings.Join(missingShims, ", "))
		fmt.Println()
		fmt.Println("Run without --dry-run to apply migrations.")
		return nil
	}

	fmt.Println("Installing/updating global harness shims...")
	written, err := ensureAllGlobalShims(paths)
	if err != nil {
		return fmt.Errorf("global shim migration failed: %w", err)
	}
	binDir := globalBinDir(paths)
	if len(written) > 0 {
		fmt.Printf("  Updated shims in %s: %s\n", binDir, strings.Join(written, ", "))
	}
	if !dirOnPath(binDir) {
		fmt.Printf("  Put %s first on PATH (for example via mise _.path) so plain harnesses follow your workspace profile automatically.\n", binDir)
	}
	fmt.Println()
	fmt.Println("Migrations complete!")
	return nil
}
