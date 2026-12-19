package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/migration"
)

var Version = "dev"

var rootCmd = &cobra.Command{
	Use:   "hordo",
	Short: "Management and profile wrapper for unmodified AI coding harnesses",
	Long: `Harness Ordo (hordo) manages a central hub of reusable bricks, profiles,
Hook IR adapters, and multi-account routing across unmodified AI coding
harnesses (claude, codex, agy, omp, opencode, pi).`,
	Version:           Version,
	Run:               runRoot,
	PersistentPostRun: suggestGlobalShimMigration,
}

var skipShimHintCommands = map[string]bool{
	"init":             true,
	"migrate":          true,
	"reset":            true,
	"run":              true,
	"hook-adapt":       true,
	"env":              true,
	"session":          true,
	"which":            true,
	"auto":             true,
	"help":             true,
	"completion":       true,
	"__complete":       true,
	"__completeNoDesc": true,
}

func suggestGlobalShimMigration(cmd *cobra.Command, _ []string) {
	if cmd == nil {
		return
	}
	for c := cmd; c != nil && c.HasParent(); c = c.Parent() {
		if skipShimHintCommands[c.Name()] {
			return
		}
	}
	if f := cmd.Flags().Lookup("json"); f != nil && f.Value.String() == "true" {
		return
	}
	paths, err := config.ResolvePaths()
	if err != nil || !paths.IsInitialized() {
		return
	}
	if missing := missingOrStaleGlobalShims(paths); len(missing) > 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "Hint: global harness shims are missing or outdated in %s (%s). Run 'hordo migrate' so all harnesses inherit your workspace profile automatically.\n", globalBinDir(paths), strings.Join(missing, ", "))
	}
}

func runRoot(cmd *cobra.Command, args []string) {
	// Check if hordo is initialized
	paths, err := config.ResolvePaths()
	if err != nil {
		cmd.Help()
		return
	}

	if !paths.IsInitialized() {
		fmt.Println("hordo - Harness Ordo (Management and profile wrapper for unmodified AI coding harnesses)")
		fmt.Println()
		if hasLegacyCcpHub(paths) {
			fmt.Printf("Legacy ccp installation detected at %s.\n", migration.LegacyCcpDir(paths))
			fmt.Println("Upgrade to hordo with:")
			fmt.Println()
			fmt.Println("  hordo migrate --dry-run   Preview legacy ccp -> hordo migration")
			fmt.Println("  hordo migrate             Migrate profiles, hub, accounts, and shims")
			fmt.Println()
		} else {
			fmt.Println("Not initialized. Get started with:")
			fmt.Println()
		}
		fmt.Println("  hordo init       Initialize hordo (migrates existing ~/.claude)")
		fmt.Println("  hordo --help     Show all commands")
		fmt.Println()
		fmt.Println("Learn more: https://github.com/samhvw8/harness-ordo")
		return
	}

	// If initialized, show help
	cmd.Help()
}

func Execute() {
	// Cobra would print the error too; print it once, here.
	rootCmd.SilenceErrors = true
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

// harnessAnnotation marks a hidden command that mirrors a profile into
// another harness. The command surface keeps them out of the command list
// (decisions/command-surface.md); 'hordo --help' names them in a footer built
// from this mark, so a new harness command only needs the annotation.
const harnessAnnotation = "hordo-harness"

// harnessFooter lists the hidden harness commands of the root command, or ""
// below the root and when there are none.
func harnessFooter(c *cobra.Command) string {
	if c.HasParent() {
		return ""
	}
	var b strings.Builder
	for _, sub := range c.Commands() {
		if sub.Annotations[harnessAnnotation] == "" {
			continue
		}
		fmt.Fprintf(&b, "  %-*s %s\n", c.NamePadding(), sub.Name(), sub.Short)
	}
	if b.Len() == 0 {
		return ""
	}
	return "\nOther harnesses (hidden; after the first sync, 'hordo use -g', link and unlink keep them current):\n" + b.String()
}

func init() {
	rootCmd.CompletionOptions.HiddenDefaultCmd = true
	cobra.AddTemplateFunc("harnessFooter", harnessFooter)
	rootCmd.SetUsageTemplate(rootCmd.UsageTemplate() + "{{harnessFooter .}}")
}
