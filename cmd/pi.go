package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var piCmd = &cobra.Command{
	Annotations: map[string]string{harnessAnnotation: "true"},
	Use:         "pi",
	Short:       "Mirror a profile into pi (AGENTS.md, skills, prompts, output style)",
	Hidden:      true,
	Long: `Mirror a ccp profile into pi (~/.pi/agent, or PI_CODING_AGENT_DIR).

pi natively loads AGENTS.md, skills/, prompts/, and APPEND_SYSTEM.md from its
agent directory, and has no separate rules loader. ccp merges the profile's
CLAUDE.md and profile rules into AGENTS.md (tracked by the copy ledger,
replacing an earlier ccp-profile AGENTS.md symlink and never overwriting a
hand-written AGENTS.md), links skills and commands into skills/ and prompts/,
and writes the active output style into APPEND_SYSTEM.md.

After the first sync, ccp keeps pi current whenever the active profile changes:
'ccp use -g', link and unlink, 'profile edit', 'profile sync' and 'ccp bootstrap'.
Existing non-ccp files and hand-edited copies are left alone.`,
}

var piSyncCmd = &cobra.Command{
	Use:   "sync [profile]",
	Short: "Mirror a profile into pi (default: active profile)",
	Args:  cobra.MaximumNArgs(1),
	RunE:  runPiSync,
}

var piRemoveCmd = &cobra.Command{
	Use:   "remove",
	Short: "Opt out of pi and remove ccp-owned files in pi",
	Args:  cobra.NoArgs,
	RunE:  runPiRemove,
}

func init() {
	piCmd.AddCommand(piSyncCmd)
	piCmd.AddCommand(piRemoveCmd)
	rootCmd.AddCommand(piCmd)
}

func runPiSync(cmd *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	if !paths.IsInitialized() {
		return fmt.Errorf("ccp not initialized: run 'ccp init' first")
	}
	mgr := profile.NewManager(paths)
	var p *profile.Profile
	if len(args) == 1 {
		p, err = mgr.Get(args[0])
	} else {
		p, err = mgr.GetActive()
	}
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("profile not found (no active profile, or no such name)")
	}

	result, err := profile.PiSync(paths, p)
	if err != nil {
		return err
	}
	fmt.Printf("Mirrored profile '%s' into %s\n", p.Name, result.Root)
	warnInactiveCarrier(paths, p)
	reportHarnessResult(result, true)
	return nil
}

func runPiRemove(cmd *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	if !paths.IsInitialized() {
		return fmt.Errorf("ccp not initialized: run 'ccp init' first")
	}
	result, err := profile.PiRemove(paths)
	if err != nil {
		return err
	}
	fmt.Println("Opted out of pi")
	reportHarnessResult(result, false)
	return nil
}
