package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/migration"
)

var (
	migrateDryRun             bool
	migrateFrom               string
	newMigrateCredentialStore func(goos string) (migration.CredentialStore, error)
)

var migrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "Upgrade legacy ccp setup and install/update global harness shims",
	Long: `Upgrade a legacy ~/.ccp installation to ~/.hordo and ensure global harness
shims in ~/.hordo/bin are present and up to date.

This command is idempotent and safe to run multiple times.`,
	RunE: runMigrate,
}

func init() {
	migrateCmd.Flags().BoolVar(&migrateDryRun, "dry-run", false, "Show what would be updated without making changes")
	migrateCmd.Flags().StringVar(&migrateFrom, "from", "", "Legacy ccp directory to migrate from (default: sibling .ccp of HORDO_DIR)")
	rootCmd.AddCommand(migrateCmd)
}

func runMigrate(_ *cobra.Command, _ []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}

	legacyDir := strings.TrimSpace(migrateFrom)
	if legacyDir == "" {
		legacyDir = migration.LegacyCcpDir(paths)
	}
	_, legacyStatErr := os.Lstat(legacyDir)
	if !paths.IsInitialized() && legacyStatErr != nil {
		return fmt.Errorf("hordo is not initialized; run 'hordo init' first")
	}

	var credStore migration.CredentialStore
	if newMigrateCredentialStore != nil {
		cs, err := newMigrateCredentialStore("")
		if err != nil {
			return err
		}
		credStore = cs
	}

	cwd, _ := os.Getwd()
	report, err := migration.UpgradeLegacyCcp(migration.LegacyMigrateOptions{
		Paths:     paths,
		LegacyDir: legacyDir,
		Cwd:       cwd,
		DryRun:    migrateDryRun,
		CredStore: credStore,
	})
	if err != nil {
		return fmt.Errorf("migration failed: %w", err)
	}

	missingShims := missingOrStaleGlobalShims(paths)
	if len(report.Actions) == 0 && len(missingShims) == 0 && len(report.Warnings) == 0 && len(report.Notes) == 0 {
		fmt.Println("No migrations needed - everything is up to date.")
		return nil
	}

	for _, w := range report.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	for _, n := range report.Notes {
		fmt.Printf("Note: %s\n", n)
	}

	if migrateDryRun {
		if len(report.Actions) > 0 || len(missingShims) > 0 {
			fmt.Println("Migrations that would run:")
			for _, a := range report.Actions {
				fmt.Printf("  - %s\n", a)
			}
			if len(missingShims) > 0 {
				fmt.Printf("  - Install/update global harness shims in %s (%s)\n", globalBinDir(paths), strings.Join(missingShims, ", "))
			}
			fmt.Println()
			fmt.Println("Run without --dry-run to apply migrations.")
		}
		return nil
	}

	if len(report.Actions) > 0 {
		fmt.Println("Applied migrations:")
		for _, a := range report.Actions {
			fmt.Printf("  - %s\n", a)
		}
	}

	written, err := ensureAllGlobalShims(paths)
	if err != nil {
		return fmt.Errorf("global shim migration failed: %w", err)
	}
	binDir := globalBinDir(paths)
	if len(written) > 0 {
		fmt.Printf("  Updated shims in %s: %s\n", binDir, strings.Join(written, ", "))
	}
	if !dirOnPath(binDir) && (len(written) > 0 || len(report.Actions) > 0) {
		fmt.Printf("  Put %s first on PATH (for example via mise _.path) so plain harnesses follow your workspace profile automatically.\n", binDir)
	}
	fmt.Println()
	if len(report.Warnings) > 0 && len(report.Actions) == 0 && len(written) == 0 {
		fmt.Println("Migrations finished with warnings.")
		return nil
	}
	fmt.Println("Migrations complete!")
	return nil
}
