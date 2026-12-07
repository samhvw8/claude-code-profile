package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var styleProfile string

var profileStyleCmd = &cobra.Command{
	Use:   "style [style|none]",
	Short: "List or switch the active output style for a profile",
	Long: `List linked output styles for a profile, or switch its active output style.

With no argument, lists the profile's linked output-styles/*.md items and marks
the one currently selected by settings.json.

With <style>, writes the canonical style name into settings-fragment.json,
applies it to settings.json, and updates opted-in global harnesses when the
target profile is the active ~/.claude profile (agy GEMINI.md, omp
APPEND_SYSTEM.md, opencode output-style.md, pi APPEND_SYSTEM.md; non-active
profiles still pick up the new style in 'ccp run' session renders).
Pass "none" or "default" to clear the output style.`,
	Args:              cobra.MaximumNArgs(1),
	ValidArgsFunction: completeProfileStyles,
	RunE:              runProfileStyle,
}

func init() {
	profileStyleCmd.Flags().StringVar(&styleProfile, "profile", "", "Profile to inspect or update (default: active profile)")
	_ = profileStyleCmd.RegisterFlagCompletionFunc("profile", completeProfileNames)
	profileCmd.AddCommand(profileStyleCmd)
}

func runProfileStyle(cmd *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	if !paths.IsInitialized() {
		return fmt.Errorf("ccp not initialized: run 'ccp init' first")
	}

	mgr := profile.NewManager(paths)
	var p *profile.Profile
	if styleProfile != "" {
		p, err = mgr.Get(styleProfile)
		if err != nil {
			return fmt.Errorf("profile not found: %s", styleProfile)
		}
	} else {
		p, err = mgr.GetActive()
		if err != nil || p == nil {
			return fmt.Errorf("no active profile; pass --profile <name> or run 'ccp use <profile>'")
		}
	}

	if len(args) == 0 {
		styles, err := profile.ListOutputStyles(p)
		if err != nil {
			return err
		}
		sel := profile.ActiveOutputStyle(p)
		activeName := ""
		if sel.Style != nil {
			activeName = sel.Style.Name
		}
		fmt.Printf("Output styles for profile '%s':\n", p.Name)
		if len(styles) == 0 {
			fmt.Printf("  (none linked — link one with 'ccp link %s output-styles/<file>')\n", p.Name)
		} else {
			for _, s := range styles {
				mark := "  "
				if activeName != "" && s.Name == activeName {
					mark = "* "
				}
				fmt.Printf("  %s%s (%s)\n", mark, s.Name, s.Ref)
			}
		}
		if activeName == "" {
			fmt.Println("  active: (none / built-in)")
		}
		if sel.Note != "" {
			fmt.Printf("  note: %s\n", sel.Note)
		}
		return nil
	}

	canonical, uncaptured, err := profile.SetProfileOutputStyle(paths, p, args[0])
	if err != nil {
		return err
	}
	if len(uncaptured) > 0 {
		fmt.Fprintf(os.Stderr, "Warning: settings.json has uncaptured edits (%s); updated outputStyle in place without regenerating\n",
			strings.Join(uncaptured, ", "))
	}
	if canonical == "" {
		fmt.Printf("Cleared output style for profile '%s' (default)\n", p.Name)
	} else {
		fmt.Printf("Switched profile '%s' output style to '%s'\n", p.Name, canonical)
	}
	followHarnesses(paths, p.Name)
	return nil
}

func completeProfileStyles(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	paths, err := config.ResolvePaths()
	if err != nil || !paths.IsInitialized() {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	mgr := profile.NewManager(paths)
	var p *profile.Profile
	if styleProfile != "" {
		p, err = mgr.Get(styleProfile)
	} else {
		p, err = mgr.GetActive()
	}
	if err != nil || p == nil {
		return []string{"none", "default"}, cobra.ShellCompDirectiveNoFileComp
	}
	styles, err := profile.ListOutputStyles(p)
	if err != nil {
		return []string{"none", "default"}, cobra.ShellCompDirectiveNoFileComp
	}
	out := make([]string, 0, len(styles)+2)
	for _, s := range styles {
		out = append(out, s.Name)
	}
	out = append(out, "none", "default")
	return out, cobra.ShellCompDirectiveNoFileComp
}
