package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/picker"
)

var (
	templateListJSON       bool
	templateCreateFromFile string
	templateExtractFrom    string
	templateExtractKeys    []string
	templateExtractPick    bool
)

var templateCmd = &cobra.Command{
	Use:     "template",
	Aliases: []string{"tmpl", "t"},
	Short:   "Manage settings templates",
	Long:    `Manage settings.json templates that can be applied to profiles and engines.`,
}

var templateListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls", "l"},
	Short:   "List available settings templates",
	RunE:    runTemplateList,
}

var templateShowCmd = &cobra.Command{
	Use:               "show <name>",
	Short:             "Show a settings template",
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: completeTemplateNames,
	RunE:              runTemplateShow,
}

var templateEditCmd = &cobra.Command{
	Use:               "edit <name>",
	Short:             "Edit a settings template in $EDITOR",
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: completeTemplateNames,
	RunE:              runTemplateEdit,
}

var templateDeleteCmd = &cobra.Command{
	Use:               "delete <name>",
	Aliases:           []string{"rm", "remove"},
	Short:             "Delete a settings template",
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: completeTemplateNames,
	RunE:              runTemplateDelete,
}

var templateCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a new settings template",
	Long: `Create a new settings.json template.

If --from-file is specified, reads the JSON from that file.
Otherwise, opens $EDITOR to write the template.

Examples:
  ccp template create opus-full --from-file=my-settings.json
  ccp template create minimal                                  # Opens $EDITOR`,
	Args: cobra.ExactArgs(1),
	RunE: runTemplateCreate,
}

var templateExtractCmd = &cobra.Command{
	Use:   "extract <name>",
	Short: "Extract a settings template from a profile",
	Long: `Extract a settings.json template from an existing profile's settings.

Hooks are excluded from the template (they are managed separately).

By default all top-level keys are included. Use --keys to cherry-pick
specific keys, or --pick to select interactively.

Examples:
  ccp template extract my-template                               # All keys from active profile
  ccp template extract my-template --from=default               # From specific profile
  ccp template extract base --keys=model,env,permissions         # Only listed keys
  ccp template extract base --pick                               # Interactive picker`,
	Args: cobra.ExactArgs(1),
	RunE: runTemplateExtract,
}

func init() {
	templateListCmd.Flags().BoolVar(&templateListJSON, "json", false, "Output as JSON")
	templateCreateCmd.Flags().StringVar(&templateCreateFromFile, "from-file", "", "Read settings from JSON file")
	templateExtractCmd.Flags().StringVar(&templateExtractFrom, "from", "", "Profile to extract from (default: active profile)")
	templateExtractCmd.Flags().StringSliceVar(&templateExtractKeys, "keys", nil, "Comma-separated top-level keys to include (default: all except hooks)")
	templateExtractCmd.Flags().BoolVar(&templateExtractPick, "pick", false, "Interactively pick which keys to include")
	templateCmd.AddCommand(templateListCmd, templateShowCmd, templateEditCmd, templateDeleteCmd, templateCreateCmd, templateExtractCmd)
	rootCmd.AddCommand(templateCmd)
}

func runTemplateList(_ *cobra.Command, _ []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	mgr := hub.NewTemplateManager(paths.HubDir)
	templates, err := mgr.List()
	if err != nil {
		return fmt.Errorf("failed to list templates: %w", err)
	}
	if len(templates) == 0 {
		fmt.Println("No settings templates found\n\nCreate one with:\n  ccp template create <name>\n  ccp template extract <name> --from <profile>")
		return nil
	}
	if templateListJSON {
		type jsonTemplate struct {
			Name string   `json:"name"`
			Keys []string `json:"keys"`
		}
		var output []jsonTemplate
		for _, t := range templates {
			keys := make([]string, 0, len(t.Settings))
			for k := range t.Settings {
				keys = append(keys, k)
			}
			output = append(output, jsonTemplate{Name: t.Name, Keys: keys})
		}
		data, _ := json.MarshalIndent(output, "", "  ")
		fmt.Println(string(data))
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tKEYS")
	for _, t := range templates {
		fmt.Fprintf(w, "%s\t%d\n", t.Name, len(t.Settings))
	}
	w.Flush()
	return nil
}

func runTemplateShow(_ *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	t, err := hub.NewTemplateManager(paths.HubDir).Load(args[0])
	if err != nil {
		return fmt.Errorf("template not found: %s", args[0])
	}
	data, err := json.MarshalIndent(t.Settings, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	return nil
}

func runTemplateEdit(_ *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	mgr := hub.NewTemplateManager(paths.HubDir)
	t, err := mgr.Load(args[0])
	if err != nil {
		return fmt.Errorf("template not found: %s", args[0])
	}
	settings, err := editSettingsInEditor(t.Settings)
	if err != nil {
		return err
	}
	delete(settings, "hooks")
	t.Settings = settings
	if err := mgr.Save(t); err != nil {
		return fmt.Errorf("failed to save template: %w", err)
	}
	fmt.Printf("Updated template: %s (%d settings keys)\n", args[0], len(settings))
	return nil
}

func runTemplateDelete(_ *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	mgr := hub.NewTemplateManager(paths.HubDir)
	if !mgr.Exists(args[0]) {
		return fmt.Errorf("template not found: %s", args[0])
	}
	if err := mgr.Delete(args[0]); err != nil {
		return fmt.Errorf("failed to delete template: %w", err)
	}
	fmt.Printf("Deleted template: %s\n", args[0])
	return nil
}

func runTemplateCreate(_ *cobra.Command, args []string) error {
	name := args[0]
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	mgr := hub.NewTemplateManager(paths.HubDir)
	if mgr.Exists(name) {
		return fmt.Errorf("template already exists: %s (use 'ccp template edit %s' to modify)", name, name)
	}
	var settings map[string]any
	if templateCreateFromFile != "" {
		data, err := os.ReadFile(templateCreateFromFile)
		if err != nil {
			return fmt.Errorf("failed to read file: %w", err)
		}
		if err := json.Unmarshal(data, &settings); err != nil {
			return fmt.Errorf("invalid JSON: %w", err)
		}
	} else if settings, err = editSettingsInEditor(nil); err != nil {
		return err
	}
	delete(settings, "hooks")
	if err := mgr.Save(&hub.Template{Name: name, Settings: settings}); err != nil {
		return fmt.Errorf("failed to save template: %w", err)
	}
	fmt.Printf("Created template: %s (%d settings keys)\n", name, len(settings))
	return nil
}

func runTemplateExtract(_ *cobra.Command, args []string) error {
	name := args[0]
	if templateExtractPick && len(templateExtractKeys) > 0 {
		return fmt.Errorf("--pick and --keys are mutually exclusive")
	}
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	tmplMgr := hub.NewTemplateManager(paths.HubDir)
	if tmplMgr.Exists(name) {
		return fmt.Errorf("template already exists: %s", name)
	}

	profileName := templateExtractFrom
	if profileName == "" {
		active, err := mgr.GetActive()
		if err != nil {
			return fmt.Errorf("failed to get active profile: %w", err)
		}
		if active == nil {
			return fmt.Errorf("no active profile and no --from specified")
		}
		profileName = active.Name
	}
	p, err := mgr.Get(profileName)
	if err != nil {
		return fmt.Errorf("failed to get profile: %w", err)
	}
	if p == nil {
		return fmt.Errorf("profile not found: %s", profileName)
	}

	settingsPath := filepath.Join(p.Path, "settings.json")
	keys := templateExtractKeys
	if templateExtractPick {
		all, err := hub.ExtractFromSettings(settingsPath)
		if err != nil {
			return fmt.Errorf("failed to read settings: %w", err)
		}
		if len(all) == 0 {
			fmt.Println("No settings found (or only hooks, which are managed separately)")
			return nil
		}
		items := make([]picker.Item, 0, len(all))
		for k := range all {
			items = append(items, picker.Item{ID: k, Label: k, Selected: true})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		picked, err := picker.Run(fmt.Sprintf("Select keys for template '%s'", name), items)
		if err != nil {
			return fmt.Errorf("picker failed: %w", err)
		}
		if picked == nil {
			return fmt.Errorf("cancelled")
		}
		if len(picked) == 0 {
			return fmt.Errorf("no keys selected")
		}
		keys = picked
	}

	settings, err := hub.ExtractFromSettings(settingsPath, keys...)
	if err != nil {
		return fmt.Errorf("failed to extract settings: %w", err)
	}
	if len(settings) == 0 {
		fmt.Println("No settings found (or only hooks, which are managed separately)")
		return nil
	}
	if err := tmplMgr.Save(&hub.Template{Name: name, Settings: settings}); err != nil {
		return fmt.Errorf("failed to save template: %w", err)
	}
	fmt.Printf("Extracted template '%s' from profile '%s' (%d settings keys)\n", name, profileName, len(settings))
	return nil
}

func editSettingsInEditor(initial map[string]any) (map[string]any, error) {
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vi"
	}
	tmpFile, err := os.CreateTemp("", "ccp-template-*.json")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp file: %w", err)
	}
	defer os.Remove(tmpFile.Name())

	data := []byte("{\n  \n}\n")
	if initial != nil {
		data, _ = json.MarshalIndent(initial, "", "  ")
	}
	if err := os.WriteFile(tmpFile.Name(), data, 0o644); err != nil {
		return nil, err
	}
	editorCmd := exec.Command(editor, tmpFile.Name())
	editorCmd.Stdin, editorCmd.Stdout, editorCmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := editorCmd.Run(); err != nil {
		return nil, fmt.Errorf("editor failed: %w", err)
	}
	edited, err := os.ReadFile(tmpFile.Name())
	if err != nil {
		return nil, err
	}
	var settings map[string]any
	if err := json.Unmarshal(edited, &settings); err != nil {
		return nil, fmt.Errorf("invalid JSON after editing: %w", err)
	}
	return settings, nil
}

func completeTemplateNames(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	paths, err := config.ResolvePaths()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	templates, err := hub.NewTemplateManager(paths.HubDir).List()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	names := make([]string, 0, len(templates))
	for _, t := range templates {
		names = append(names, t.Name)
	}
	return names, cobra.ShellCompDirectiveNoFileComp
}
