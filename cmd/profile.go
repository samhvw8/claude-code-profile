package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/profile"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

var (
	createSkills      []string
	createHooks       []string
	createRules       []string
	createCommands    []string
	createFrom        string
	createInteractive bool
	createEmpty       bool
	createDescription string
	createTemplate    string

	deleteForce        bool
	profileListJSON    bool
	styleProfile       string
	editAddSkills      []string
	editAddHooks       []string
	editAddRules       []string
	editAddCommands    []string
	editRemoveSkills   []string
	editRemoveHooks    []string
	editRemoveRules    []string
	editRemoveCommands []string
	editInteractive    bool
	editTemplate       string
)

var profileCmd = &cobra.Command{
	Use:     "profile",
	Aliases: []string{"p"},
	Short:   "Manage profiles",
	Long:    `Create, list, check, fix, and delete profiles.`,
}

var profileCreateCmd = &cobra.Command{
	Use:     "create <name>",
	Aliases: []string{"c", "new"},
	Short:   "Create a new profile",
	Long: `Create a new profile by selecting items from the hub.

Examples:
  ccp profile create quickfix --skills=debugging-core,git-basics
  ccp profile create dev --interactive
  ccp profile create minimal --from=default
  ccp profile create empty-profile --empty`,
	Args: cobra.ExactArgs(1),
	RunE: runProfileCreate,
}

var profileCloneCmd = &cobra.Command{
	Use:    "clone <source> <new-name>",
	Hidden: true,
	Short:  "Clone an existing profile",
	Long: `Create a new profile by copying an existing one.

This is equivalent to: ccp profile create <new-name> --from=<source>

Examples:
  ccp profile clone default dev
  ccp profile clone minimal quickfix`,
	Args:              cobra.ExactArgs(2),
	ValidArgsFunction: completeProfileNames,
	RunE:              runProfileClone,
}

var profileListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls", "l"},
	Short:   "List all profiles",
	Long:    `List all profiles and indicate which one is currently active.`,
	RunE:    runProfileList,
}

var profileEditCmd = &cobra.Command{
	Use:   "edit [name]",
	Short: "Edit profile hub items",
	Long: `Edit a profile by adding or removing hub items.

If no profile name is given, edits the active profile.

Examples:
  ccp profile edit                                    # Interactive edit of active profile
  ccp profile edit default -i                         # Interactive edit
  ccp profile edit default --add-skills=git-basics   # Add a skill
  ccp profile edit default --remove-hooks=session-start  # Remove a hook
  ccp profile edit default --add-skills=a,b --remove-rules=c`,
	Args:              cobra.MaximumNArgs(1),
	ValidArgsFunction: completeProfileNames,
	RunE:              runProfileEdit,
}

var profileRenameCmd = &cobra.Command{
	Use:   "rename <old-name> <new-name>",
	Short: "Rename a profile",
	Long: `Rename a profile to a new name.

Examples:
  ccp profile rename default my-profile
  ccp profile rename dev development`,
	Args:              cobra.ExactArgs(2),
	ValidArgsFunction: completeProfileNames,
	RunE:              runProfileRename,
}

var profileDeleteCmd = &cobra.Command{
	Use:   "delete <name>",
	Short: "Delete a profile",
	Long: `Delete a profile and all its contents.

This action is irreversible. Use --force to skip confirmation.
Note: The 'default' profile cannot be deleted if it's the only profile.`,
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: completeProfileNames,
	RunE:              runProfileDelete,
}

var profileDiffCmd = &cobra.Command{
	Use:    "diff <profile-a> [profile-b]",
	Hidden: true,
	Short:  "Compare two profiles",
	Long: `Show differences between two profiles.

If only one profile is specified, compares against the active profile.

Examples:
  ccp profile diff dev prod
  ccp profile diff minimal  # compares to active profile`,
	Args:              cobra.RangeArgs(1, 2),
	ValidArgsFunction: completeProfileNames,
	RunE:              runProfileDiff,
}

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
	profileCreateCmd.Flags().StringSliceVar(&createSkills, "skills", nil, "Skills to include")
	profileCreateCmd.Flags().StringSliceVar(&createHooks, "hooks", nil, "Hooks to include")
	profileCreateCmd.Flags().StringSliceVar(&createRules, "rules", nil, "Rules to include")
	profileCreateCmd.Flags().StringSliceVar(&createCommands, "commands", nil, "Commands to include")
	profileCreateCmd.Flags().StringVar(&createFrom, "from", "", "Copy configuration from existing profile")
	profileCreateCmd.Flags().BoolVarP(&createInteractive, "interactive", "i", false, "Interactive picker mode")
	profileCreateCmd.Flags().BoolVarP(&createEmpty, "empty", "e", false, "Create empty profile without hub items")
	profileCreateCmd.Flags().StringVarP(&createDescription, "description", "d", "", "Profile description")
	profileCreateCmd.Flags().StringVar(&createTemplate, "template", "", "Settings template to use")

	profileListCmd.Flags().BoolVarP(&profileListJSON, "json", "j", false, "Output as JSON")
	profileDeleteCmd.Flags().BoolVarP(&deleteForce, "force", "f", false, "Skip confirmation")

	profileEditCmd.Flags().StringSliceVar(&editAddSkills, "add-skills", nil, "Skills to add")
	profileEditCmd.Flags().StringSliceVar(&editAddHooks, "add-hooks", nil, "Hooks to add")
	profileEditCmd.Flags().StringSliceVar(&editAddRules, "add-rules", nil, "Rules to add")
	profileEditCmd.Flags().StringSliceVar(&editAddCommands, "add-commands", nil, "Commands to add")
	profileEditCmd.Flags().StringSliceVar(&editRemoveSkills, "remove-skills", nil, "Skills to remove")
	profileEditCmd.Flags().StringSliceVar(&editRemoveHooks, "remove-hooks", nil, "Hooks to remove")
	profileEditCmd.Flags().StringSliceVar(&editRemoveRules, "remove-rules", nil, "Rules to remove")
	profileEditCmd.Flags().StringSliceVar(&editRemoveCommands, "remove-commands", nil, "Commands to remove")
	profileEditCmd.Flags().BoolVarP(&editInteractive, "interactive", "i", false, "Interactive picker mode")
	profileEditCmd.Flags().StringVar(&editTemplate, "template", "", "Set settings template")

	profileStyleCmd.Flags().StringVar(&styleProfile, "profile", "", "Profile to inspect or update (default: active profile)")
	_ = profileStyleCmd.RegisterFlagCompletionFunc("profile", completeProfileNames)

	profileCmd.AddCommand(profileCreateCmd, profileCloneCmd, profileListCmd, profileEditCmd, profileRenameCmd, profileDeleteCmd, profileDiffCmd, profileStyleCmd)
	rootCmd.AddCommand(profileCmd)
}

func formatHubSummary(m *profile.Manifest) string {
	var parts []string
	for _, itemType := range config.AllHubItemTypes() {
		if items := m.GetHubItems(itemType); len(items) > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", len(items), itemType))
		}
	}
	return strings.Join(parts, ", ")
}

func runProfileCreate(_ *cobra.Command, args []string) error {
	profileName := args[0]
	if err := profile.ValidateProfileName(profileName); err != nil {
		return err
	}
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	if mgr.Exists(profileName) {
		return fmt.Errorf("profile already exists: %s", profileName)
	}
	manifest := profile.NewManifest(profileName, createDescription)
	if createTemplate != "" {
		if !hub.NewTemplateManager(paths.HubDir).Exists(createTemplate) {
			return fmt.Errorf("settings template not found: %s", createTemplate)
		}
		manifest.SettingsTemplate = createTemplate
	}
	if createFrom != "" {
		src, err := mgr.Get(createFrom)
		if err != nil {
			return fmt.Errorf("failed to get source profile: %w", err)
		}
		if src == nil {
			return fmt.Errorf("source profile not found: %s", createFrom)
		}
		for _, itemType := range config.AllHubItemTypes() {
			manifest.SetHubItems(itemType, src.Manifest.GetHubItems(itemType))
		}
		if createTemplate == "" && src.Manifest.SettingsTemplate != "" {
			manifest.SettingsTemplate = src.Manifest.SettingsTemplate
		}
		if src.Manifest.Agy != nil {
			manifest.Agy = src.Manifest.Agy.Clone()
		}
		if createDescription == "" {
			manifest.Description = fmt.Sprintf("Created from %s", createFrom)
		}
	}
	if len(createSkills) > 0 {
		manifest.Hub.Skills = createSkills
	}
	if len(createHooks) > 0 {
		manifest.Hub.Hooks = createHooks
	}
	if len(createRules) > 0 {
		manifest.Hub.Rules = createRules
	}
	if len(createCommands) > 0 {
		manifest.Hub.Commands = createCommands
	}

	hasFlags := len(createSkills) > 0 || len(createHooks) > 0 || len(createRules) > 0 ||
		len(createCommands) > 0 || createFrom != "" || createEmpty || createTemplate != ""
	if createInteractive || !hasFlags {
		h, err := hub.NewScanner().Scan(paths.HubDir)
		if err != nil {
			return fmt.Errorf("failed to scan hub: %w", err)
		}
		tabs := buildHubTabs(h, config.AllHubItemTypes(), manifest, false)
		selections, err := pickHubTabs(tabs, "", "No hub items available")
		if err != nil || selections == nil {
			return err
		}
		for _, itemType := range config.AllHubItemTypes() {
			if items, ok := selections[string(itemType)]; ok {
				manifest.SetHubItems(itemType, items)
			}
		}
		if n := len(manifest.GetHubItems(config.HubHooks)); n > 0 {
			fmt.Printf("\nLinked %d hooks from hub (types defined in hook.yaml)\n", n)
		}
	}

	p, err := mgr.Create(profileName, manifest)
	if err != nil {
		return fmt.Errorf("failed to create profile: %w", err)
	}
	fmt.Printf("Created profile: %s\nLocation: %s\n", p.Name, p.Path)
	if s := formatHubSummary(manifest); s != "" {
		fmt.Printf("Linked: %s\n", s)
	}
	fmt.Printf("\nTo activate this profile:\n  ccp use %s\nOr set CLAUDE_CONFIG_DIR in your project's .envrc or .mise.toml\n", profileName)
	return nil
}

func runProfileClone(_ *cobra.Command, args []string) error {
	sourceName, newName := args[0], args[1]
	if err := profile.ValidateProfileName(newName); err != nil {
		return err
	}
	_, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	src, err := mgr.Get(sourceName)
	if err != nil {
		return fmt.Errorf("failed to get source profile: %w", err)
	}
	if src == nil {
		return fmt.Errorf("source profile not found: %s", sourceName)
	}
	if mgr.Exists(newName) {
		return fmt.Errorf("profile already exists: %s", newName)
	}
	manifest := profile.NewManifest(newName, fmt.Sprintf("Cloned from %s", sourceName))
	for _, itemType := range config.AllHubItemTypes() {
		manifest.SetHubItems(itemType, src.Manifest.GetHubItems(itemType))
	}
	p, err := mgr.Create(newName, manifest)
	if err != nil {
		return fmt.Errorf("failed to create profile: %w", err)
	}
	fmt.Printf("Cloned %s -> %s\nLocation: %s\n", sourceName, newName, p.Path)
	if s := formatHubSummary(manifest); s != "" {
		fmt.Printf("Linked: %s\n", s)
	}
	return nil
}

func runProfileList(_ *cobra.Command, _ []string) error {
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	profiles, err := mgr.List()
	if err != nil {
		return fmt.Errorf("failed to list profiles: %w", err)
	}
	if len(profiles) == 0 {
		fmt.Println("No profiles found")
		return nil
	}
	globalPaths := *paths
	globalPaths.ClaudeDir = paths.GlobalClaudeDir
	active, _ := profile.NewManager(&globalPaths).GetActive()
	activeName := ""
	if active != nil {
		activeName = active.Name
	}
	envProfile := os.Getenv("CLAUDE_CONFIG_DIR")
	envName, envAccount := "", ""
	if envProfile != "" {
		envName, envAccount = profile.ConfigDirProfile(paths, envProfile)
	}
	activeEnv := func(p *profile.Profile) bool {
		if envAccount != "" {
			return envName == p.Name
		}
		return envProfile != "" && profile.SamePath(envProfile, p.Path)
	}
	if profileListJSON {
		type profileJSON struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Path        string `json:"path"`
			Active      bool   `json:"active"`
			ActiveEnv   bool   `json:"active_env,omitempty"`
			Account     string `json:"account,omitempty"`
		}
		var output []profileJSON
		for _, p := range profiles {
			pj := profileJSON{Name: p.Name, Description: p.Manifest.Description, Path: p.Path, Active: p.Name == activeName}
			if activeEnv(p) {
				pj.ActiveEnv, pj.Account = true, envAccount
			}
			output = append(output, pj)
		}
		return encodeJSONStdout(output)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tDESCRIPTION\tSTATUS")
	for _, p := range profiles {
		status := ""
		if p.Name == activeName {
			status = "active (symlink)"
		}
		if activeEnv(p) {
			if status != "" {
				status += ", "
			}
			if envAccount != "" {
				status += "active (env, account " + envAccount + ")"
			} else {
				status += "active (env)"
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", p.Name, truncateDesc(p.Manifest.Description, 40), status)
	}
	w.Flush()
	return nil
}

func runProfileEdit(_ *cobra.Command, args []string) error {
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	p, err := resolveTargetProfile(mgr, args)
	if err != nil {
		return err
	}
	if editTemplate != "" {
		if !hub.NewTemplateManager(paths.HubDir).Exists(editTemplate) {
			return fmt.Errorf("settings template not found: %s", editTemplate)
		}
		p.Manifest.SettingsTemplate = editTemplate
		fmt.Printf("Set settings template: %s\n", editTemplate)
	}
	hasFlags := len(editAddSkills) > 0 || len(editAddHooks) > 0 || len(editAddRules) > 0 || len(editAddCommands) > 0 ||
		len(editRemoveSkills) > 0 || len(editRemoveHooks) > 0 || len(editRemoveRules) > 0 || len(editRemoveCommands) > 0 || editTemplate != ""
	if editInteractive || !hasFlags {
		if err := runInteractiveEdit(paths, p); err != nil {
			return err
		}
	} else if err := runFlagEdit(paths, p); err != nil {
		return err
	}
	fmt.Println("\nSyncing profile...")
	if err := syncProfileEdit(paths, p); err != nil {
		return fmt.Errorf("failed to sync profile: %w", err)
	}
	fmt.Printf("Profile '%s' updated successfully\n", p.Name)
	followHarnesses(paths, p.Name)
	return nil
}

func runInteractiveEdit(paths *config.Paths, p *profile.Profile) error {
	h, err := hub.NewScanner().Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}
	tabs := buildHubTabs(h, config.AllHubItemTypes(), p.Manifest, false)
	selections, err := pickHubTabs(tabs, "", "No hub items available to edit")
	if err != nil || selections == nil {
		return err
	}
	for _, itemType := range config.AllHubItemTypes() {
		if items, ok := selections[string(itemType)]; ok {
			p.Manifest.SetHubItems(itemType, items)
		}
	}
	if err := p.Manifest.Save(profile.ManifestPath(p.Path)); err != nil {
		return fmt.Errorf("failed to save manifest: %w", err)
	}
	return nil
}

func runFlagEdit(paths *config.Paths, p *profile.Profile) error {
	for itemType, items := range map[config.HubItemType][]string{
		config.HubSkills: editAddSkills, config.HubHooks: editAddHooks,
		config.HubRules: editAddRules, config.HubCommands: editAddCommands,
	} {
		for _, name := range items {
			if _, err := os.Stat(paths.HubItemPath(itemType, name)); err != nil {
				fmt.Printf("Warning: hub item not found: %s/%s\n", itemType, name)
				continue
			}
			p.Manifest.AddHubItem(itemType, name)
			fmt.Printf("Added %s: %s\n", itemType, name)
		}
	}
	for itemType, items := range map[config.HubItemType][]string{
		config.HubSkills: editRemoveSkills, config.HubHooks: editRemoveHooks,
		config.HubRules: editRemoveRules, config.HubCommands: editRemoveCommands,
	} {
		for _, name := range items {
			if p.Manifest.RemoveHubItem(itemType, name) {
				fmt.Printf("Removed %s: %s\n", itemType, name)
			} else {
				fmt.Printf("Warning: %s not found in profile: %s\n", itemType, name)
			}
		}
	}
	if err := p.Manifest.Save(profile.ManifestPath(p.Path)); err != nil {
		return fmt.Errorf("failed to save manifest: %w", err)
	}
	return nil
}

func syncProfileEdit(paths *config.Paths, p *profile.Profile) error {
	if err := profile.SyncLinks(paths, p, nil); err != nil {
		return err
	}
	uncaptured, err := profile.ApplySettings(paths, p.Path, p.Manifest, false)
	if err != nil {
		return fmt.Errorf("failed to regenerate settings.json: %w", err)
	}
	if len(uncaptured) > 0 {
		noteUncaptured(p.Name, uncaptured)
	}
	return nil
}

func runProfileRename(_ *cobra.Command, args []string) error {
	oldName, newName := args[0], args[1]
	if err := profile.ValidateProfileName(oldName); err != nil {
		return err
	}
	if oldName == newName {
		return fmt.Errorf("old and new names are the same")
	}
	if err := profile.ValidateProfileName(newName); err != nil {
		return err
	}
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	if !mgr.Exists(oldName) {
		return fmt.Errorf("profile not found: %s", oldName)
	}
	if mgr.Exists(newName) {
		return fmt.Errorf("profile already exists: %s", newName)
	}
	oldPath, newPath := paths.ProfileDir(oldName), paths.ProfileDir(newName)
	if os.Getenv("CLAUDE_CONFIG_DIR") != "" && profile.SamePath(paths.ClaudeDir, oldPath) {
		return fmt.Errorf("profile '%s' is in use through CLAUDE_CONFIG_DIR in this shell; leave that session (and update the variable wherever it is set) before renaming", oldName)
	}
	globalPaths := *paths
	globalPaths.ClaudeDir = paths.GlobalClaudeDir
	isActive := false
	if globalPaths.ClaudeDirIsSymlink() {
		active, err := profile.NewManager(&globalPaths).GetActive()
		if err != nil {
			return fmt.Errorf("failed to check active profile: %w", err)
		}
		isActive = active != nil && active.Name == oldName
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return fmt.Errorf("failed to rename profile directory: %w", err)
	}
	if err := profile.MoveSettingsSnapshot(paths, oldPath, newPath); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not move the settings snapshot: %v\n", err)
	}
	manifestPath := profile.ManifestPath(newPath)
	if manifest, err := profile.LoadManifest(manifestPath); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not update manifest name: %v\n", err)
	} else if manifest != nil {
		manifest.Name = newName
		if err := manifest.Save(manifestPath); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not save updated manifest: %v\n", err)
		}
	}
	if isActive {
		if err := symlink.New().Swap(paths.GlobalClaudeDir, newPath); err != nil {
			return fmt.Errorf("profile renamed but failed to update active symlink: %w", err)
		}
	}
	if all, err := profile.ListAccounts(paths); err == nil {
		for _, a := range all {
			if a.Err != nil {
				relinkCmd := fmt.Sprintf("ccp env %s --account %s --relink", newName, a.Name)
				switch {
				case profile.IsAgyAccountDir(a.Name, a.Dir):
					relinkCmd = fmt.Sprintf("ccp run %s --account %s --relink -- agy", newName, a.Name)
				case profile.IsCodexAccountDir(a.Dir):
					relinkCmd = fmt.Sprintf("ccp run %s --account %s --relink -- codex", newName, a.Name)
				}
				fmt.Fprintf(os.Stderr, "Warning: account %s was not moved: %v; if it belongs to '%s', run '%s'\n", a.Name, a.Err, oldName, relinkCmd)
			}
		}
	}
	warnings, err := profile.RelinkAccounts(paths, oldName, newName)
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	if err != nil {
		return fmt.Errorf("profile renamed but accounts were not all moved: %w\nRun 'ccp env %s --account <name> --relink' (or 'ccp run %s --account <name> --relink -- agy' for agy) for each", err, newName, newName)
	}
	fmt.Printf("Renamed profile '%s' to '%s'\n", oldName, newName)
	if isActive {
		fmt.Println("Updated active profile symlink")
	}
	return nil
}

func runProfileDelete(_ *cobra.Command, args []string) error {
	profileName := args[0]
	if err := profile.ValidateProfileName(profileName); err != nil {
		return err
	}
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	p, err := mgr.Get(profileName)
	if err != nil {
		return fmt.Errorf("failed to get profile: %w", err)
	}
	if p == nil {
		return fmt.Errorf("profile not found: %s", profileName)
	}
	globalPaths := *paths
	globalPaths.ClaudeDir = paths.GlobalClaudeDir
	globalActive, _ := profile.NewManager(&globalPaths).GetActive()
	current, _ := mgr.GetCurrent()
	for _, active := range []*profile.Profile{globalActive, current} {
		if active != nil && active.Name == profileName {
			return fmt.Errorf("cannot delete active profile '%s'\n\nSwitch to another profile first: ccp use <other-profile>", profileName)
		}
	}
	anyProfileAccounts, err := refuseBoundAccounts(paths, profileName)
	if err != nil {
		return err
	}
	profiles, err := mgr.List()
	if err != nil {
		return fmt.Errorf("failed to list profiles: %w", err)
	}
	if len(profiles) == 1 && profiles[0].Name == profileName {
		return fmt.Errorf("cannot delete the only profile\n\nCreate another profile first: ccp profile create <name>")
	}
	if !deleteForce {
		fmt.Printf("Delete profile '%s'? This action is irreversible.\nLocation: %s\n\nType 'yes' to confirm: ", profileName, p.Path)
		input, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return err
		}
		if strings.TrimSpace(strings.ToLower(input)) != "yes" {
			fmt.Println("Cancelled")
			return nil
		}
	}
	if err := mgr.Delete(profileName); err != nil {
		return fmt.Errorf("failed to delete profile: %w", err)
	}
	fmt.Printf("Deleted profile: %s\n", profileName)
	for _, a := range anyProfileAccounts {
		fmt.Printf("Note: %s account(s) %s defaulted to '%s'; they now run on the current profile (or the one named), and 'ccp run <profile> --account <name> --relink' sets a new default\n", a.harness, strings.Join(a.names, ", "), profileName)
	}
	return nil
}

type anyProfileAccountGroup struct {
	harness string
	names   []string
}

func refuseBoundAccounts(paths *config.Paths, profileName string) ([]anyProfileAccountGroup, error) {
	all, err := profile.ListAccounts(paths)
	if err != nil {
		return nil, fmt.Errorf("failed to list accounts: %w", err)
	}
	var unreadable []string
	for _, a := range all {
		if a.Err != nil {
			hint := fmt.Sprintf("ccp env <profile> --account %s --relink", a.Name)
			switch {
			case profile.IsAgyAccountDir(a.Name, a.Dir):
				hint = fmt.Sprintf("ccp run <profile> --account %s --relink -- agy", a.Name)
			case profile.IsCodexAccountDir(a.Dir):
				hint = fmt.Sprintf("ccp run <profile> --account %s --relink -- codex", a.Name)
			}
			unreadable = append(unreadable, fmt.Sprintf("  %s: %v (%s)", a.Name, a.Err, hint))
		}
	}
	if len(unreadable) > 0 {
		return nil, fmt.Errorf("cannot delete profile '%s': the binding of these accounts cannot be read, so they may be linked to it\n%s\n\nFix each %s, or relink with --relink",
			profileName, strings.Join(unreadable, "\n"), profile.AccountFile)
	}
	bound, err := profile.AccountsBoundTo(paths, profileName)
	if err != nil {
		return nil, fmt.Errorf("failed to list accounts: %w", err)
	}
	var agyNames, codexNames []string
	var accounts []profile.Account
	for _, a := range bound {
		switch a.Harness {
		case profile.HarnessAgy:
			agyNames = append(agyNames, a.Name)
		case profile.HarnessCodex:
			codexNames = append(codexNames, a.Name)
		default:
			accounts = append(accounts, a)
		}
	}
	if len(accounts) == 0 {
		var groups []anyProfileAccountGroup
		if len(agyNames) > 0 {
			groups = append(groups, anyProfileAccountGroup{harness: profile.HarnessAgy, names: agyNames})
		}
		if len(codexNames) > 0 {
			groups = append(groups, anyProfileAccountGroup{harness: profile.HarnessCodex, names: codexNames})
		}
		return groups, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "cannot delete profile '%s': %d account(s) are linked to it\n\nRelink each one to another profile first (close its sessions):\n", profileName, len(accounts))
	for _, a := range accounts {
		fmt.Fprintf(&b, "  ccp env <other-profile> --account %s --relink\n", a.Name)
	}
	return nil, errors.New(strings.TrimRight(b.String(), "\n"))
}

func runProfileDiff(_ *cobra.Command, args []string) error {
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	profileA, profileB := args[0], ""
	if len(args) == 2 {
		profileB = args[1]
	} else {
		if paths.ClaudeDirIsSymlink() {
			if target, err := os.Readlink(paths.ClaudeDir); err == nil {
				profileB = filepath.Base(target)
			}
		}
		if profileB == "" {
			return fmt.Errorf("no second profile specified and no active profile found")
		}
	}
	a, err := mgr.Get(profileA)
	if err != nil || a == nil {
		return fmt.Errorf("profile not found: %s", profileA)
	}
	b, err := mgr.Get(profileB)
	if err != nil || b == nil {
		return fmt.Errorf("profile not found: %s", profileB)
	}
	fmt.Printf("Comparing: %s vs %s\n\n", profileA, profileB)
	hasDiff := false
	for _, itemType := range config.AllHubItemTypes() {
		onlyInA, onlyInB := diffSlices(a.Manifest.GetHubItems(itemType), b.Manifest.GetHubItems(itemType))
		if len(onlyInA) > 0 || len(onlyInB) > 0 {
			hasDiff = true
			fmt.Printf("=== %s ===\n", itemType)
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			for _, item := range onlyInA {
				fmt.Fprintf(w, "  - %s\t(only in %s)\n", item, profileA)
			}
			for _, item := range onlyInB {
				fmt.Fprintf(w, "  + %s\t(only in %s)\n", item, profileB)
			}
			w.Flush()
			fmt.Println()
		}
	}
	if !hasDiff {
		fmt.Println("Profiles are identical")
	}
	return nil
}

func diffSlices(a, b []string) (onlyInA, onlyInB []string) {
	setA, setB := make(map[string]bool, len(a)), make(map[string]bool, len(b))
	for _, v := range a {
		setA[v] = true
	}
	for _, v := range b {
		setB[v] = true
	}
	for _, v := range a {
		if !setB[v] {
			onlyInA = append(onlyInA, v)
		}
	}
	for _, v := range b {
		if !setA[v] {
			onlyInB = append(onlyInB, v)
		}
	}
	sort.Strings(onlyInA)
	sort.Strings(onlyInB)
	return onlyInA, onlyInB
}

func runProfileStyle(_ *cobra.Command, args []string) error {
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	var p *profile.Profile
	if styleProfile != "" {
		if p, err = mgr.Get(styleProfile); err != nil || p == nil {
			return fmt.Errorf("profile not found: %s", styleProfile)
		}
	} else if p, err = mgr.GetActive(); err != nil || p == nil {
		return fmt.Errorf("no active profile; pass --profile <name> or run 'ccp use <profile>'")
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
		fmt.Fprintf(os.Stderr, "Warning: settings.json has uncaptured edits (%s); updated outputStyle in place without regenerating\n", strings.Join(uncaptured, ", "))
	}
	if canonical == "" {
		fmt.Printf("Cleared output style for profile '%s' (default)\n", p.Name)
	} else {
		fmt.Printf("Switched profile '%s' output style to '%s'\n", p.Name, canonical)
	}
	followHarnesses(paths, p.Name)
	return nil
}

func completeProfileStyles(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	paths, err := requireInitPaths()
	if err != nil {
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
	return append(out, "none", "default"), cobra.ShellCompDirectiveNoFileComp
}
