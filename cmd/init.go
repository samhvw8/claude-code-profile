package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/migration"
)

var (
	initDryRun bool
	initForce  bool
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize hordo from existing ~/.claude",
	Long: `Migrate existing ~/.claude configuration to hordo structure.

This command:
1. Creates ~/.hordo/hub/ with all hub-eligible items (skills, agents, hooks, etc.)
2. Creates ~/.hordo/profiles/default/ as the default profile
3. Creates ~/.hordo/profiles/shared/ for shared data
4. Replaces ~/.claude with a symlink to the active profile

Settings are extracted as a reusable template that can be applied to other profiles.`,
	RunE: runInit,
}

func init() {
	initCmd.Flags().BoolVar(&initDryRun, "dry-run", false, "Show migration plan without executing")
	initCmd.Flags().BoolVar(&initForce, "force", false, "Overwrite existing hub structure")
	rootCmd.AddCommand(initCmd)
}

func runInit(cmd *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}

	// An account or profile folder from CLAUDE_CONFIG_DIR is a real folder too,
	// but migrating it would empty and delete it.
	if err := migration.GuardClaudeDir(paths); err != nil {
		return err
	}

	// Check if claude directory exists as a real directory (not symlink)
	if !paths.ClaudeDirExistsAsDir() {
		if paths.ClaudeDirIsSymlink() {
			if !initForce {
				return fmt.Errorf("~/.claude is already a symlink (hordo may already be initialized)\n\nUse --force to reinitialize")
			}
			// Force mode: we need to reset first, then reinit won't work without a real directory
			return fmt.Errorf("~/.claude is a symlink - run 'hordo reset' first to restore, then 'hordo init'")
		}
		return fmt.Errorf("~/.claude directory not found\n\nPlease create a Claude Code configuration first by running claude")
	}

	// Check if already initialized
	if paths.IsInitialized() && !initForce {
		return fmt.Errorf("hordo already initialized (~/.hordo exists)\n\nUse --force to reinitialize (this may cause data loss)")
	}

	migrator := migration.NewMigrator(paths)

	// Create migration plan
	plan, err := migrator.Plan()
	if err != nil {
		return fmt.Errorf("failed to create migration plan: %w", err)
	}

	// Print plan
	fmt.Println("Migration Plan:")
	fmt.Println()

	totalItems := 0
	for itemType, items := range plan.HubItems {
		if len(items) > 0 {
			fmt.Printf("  %s: %d items\n", itemType, len(items))
			totalItems += len(items)
		}
	}

	if totalItems == 0 {
		fmt.Println("  No hub-eligible items found")
	}

	if len(plan.FilesToCopy) > 0 {
		fmt.Printf("\n  Config files: %v\n", plan.FilesToCopy)
	}

	if len(plan.DataDirs) > 0 {
		fmt.Printf("  Data directories: %v\n", plan.DataDirs)
	}

	// Settings template info
	if len(plan.SettingsTemplate) > 0 {
		fmt.Printf("  Settings template: %d keys (will be saved as 'default' template)\n", len(plan.SettingsTemplate))
	}

	fmt.Println()

	if initDryRun {
		fmt.Println("Dry run - no changes made")
		return nil
	}

	// Execute migration
	fmt.Println("Executing migration...")
	if err := migrator.Execute(plan, false); err != nil {
		return fmt.Errorf("migration failed: %w", err)
	}

	// Initialize config file
	if err := initConfigFile(paths); err != nil {
		fmt.Printf("Warning: could not create config file: %v\n", err)
	}

	if written, err := ensureAllGlobalShims(paths); err != nil {
		fmt.Printf("Warning: could not create global harness shims: %v\n", err)
	} else if len(written) > 0 {
		binDir := globalBinDir(paths)
		fmt.Printf("Installed global harness shims in %s: %s\n", binDir, strings.Join(written, ", "))
		if !dirOnPath(binDir) {
			fmt.Printf("Put %s first on PATH (for example via mise _.path) so plain harnesses follow your workspace profile automatically.\n", binDir)
		}
	}

	fmt.Println()
	fmt.Println("Your Claude Code configuration is now managed by hordo.")
	fmt.Println()
	fmt.Println("Next steps:")
	fmt.Printf("  1. Verify: hordo profile check default\n")
	fmt.Printf("  2. List profiles: hordo profile list\n")
	fmt.Printf("  3. Create new profile: hordo profile create <name>\n")
	fmt.Println()
	fmt.Println("To use a profile per-project, add to your .mise.toml:")
	fmt.Printf("  export CLAUDE_CONFIG_DIR=\"%s/profiles/<name>\"\n", paths.HordoDir)

	return nil
}

// initConfigFile creates the default hordo.toml if it doesn't exist
func initConfigFile(paths *config.Paths) error {
	configPath := filepath.Join(paths.HordoDir, "hordo.toml")
	if _, err := os.Stat(configPath); err == nil {
		return nil // Already exists
	}

	cfg := config.DefaultHordoConfig()
	if err := cfg.Save(paths.HordoDir); err != nil {
		return err
	}
	fmt.Printf("Created config: %s\n", configPath)
	return nil
}
