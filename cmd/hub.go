package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/picker"
	"github.com/samhvw8/claude-code-profile/internal/profile"
	"github.com/samhvw8/claude-code-profile/internal/source"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

var (
	hubListJSON        bool
	hubAddFromProfile  string
	hubAddReplace      bool
	hubShowInteractive bool
)

var hubCmd = &cobra.Command{
	Use:     "hub",
	Aliases: []string{"h"},
	Short:   "Manage the hub of reusable components",
	Long:    `The hub contains all reusable skills, agents, hooks, rules, and commands.`,
}

var hubListCmd = &cobra.Command{
	Use:     "list [type]",
	Aliases: []string{"ls", "l"},
	Short:   "List hub contents",
	Long: `List all items in the hub, optionally filtered by type.

Types: skills, agents, hooks, rules, commands, output-styles, settings-templates
Bundles have their own listing: ccp bundle list`,
	Args: cobra.MaximumNArgs(1),
	RunE: runHubList,
}

var hubAddCmd = &cobra.Command{
	Use:   "add [profile] | [type] <name-or-path>",
	Short: "Add an item to the hub",
	Long: `Add a file/directory to the hub, or promote items from a profile.

With no arguments: Interactive selection for current active profile
With one argument: Interactive selection for specified profile
With two arguments: Add file/directory directly, or promote with --from-profile

Types: skills, agents, hooks, rules, commands, output-styles, settings-templates

Examples:
  ccp hub add                                      # Interactive: promote from active profile
  ccp hub add dev                                  # Interactive: promote from 'dev' profile
  ccp hub add skills ./my-skill                    # Add directory to hub
  ccp hub add hooks ./pre-commit.sh                # Add file to hub
  ccp hub add skills my-skill --from-profile=dev   # Promote specific item from 'dev'
  ccp hub add skills ./my-skill --replace          # Overwrite existing`,
	Args:              cobra.MaximumNArgs(2),
	ValidArgsFunction: completeHubAddArgs,
	RunE:              runHubAdd,
}

var hubLinkCmd = &cobra.Command{
	Use:     "link [profile]",
	Aliases: []string{"ln"},
	Short:   "Add hub items to a profile",
	Long: `Add hub items to a profile by selecting from non-linked components.

With no arguments: Interactive selection for current active profile
With profile: Interactive selection for specified profile

Examples:
  ccp hub link         # Interactive: add hub items to active profile
  ccp hub link dev     # Interactive: add hub items to 'dev' profile`,
	Args:              cobra.MaximumNArgs(1),
	ValidArgsFunction: completeHubLinkArgs,
	RunE:              runHubLink,
}

var hubShowCmd = &cobra.Command{
	Use:   "show [type/name]",
	Short: "Show hub item contents and usage",
	Long: `Display the contents of a hub item and which profiles use it.

Examples:
  ccp hub show skills/my-skill
  ccp hub show agents/my-agent
  ccp hub show -i                   # Interactive picker`,
	Args: cobra.MaximumNArgs(1),
	RunE: runHubShow,
}

var hubEditCmd = &cobra.Command{
	Use:   "edit <type>/<name>",
	Short: "Edit a hub item in $EDITOR",
	Long: `Open a hub item in your default editor.

Uses $EDITOR environment variable (falls back to vim).

Examples:
  ccp hub edit skills/my-skill.md
  ccp hub edit hooks/pre-commit.sh`,
	Args: cobra.ExactArgs(1),
	RunE: runHubEdit,
}

func init() {
	rootCmd.AddCommand(hubCmd)
	hubListCmd.Flags().BoolVarP(&hubListJSON, "json", "j", false, "Output as JSON")
	hubAddCmd.Flags().StringVar(&hubAddFromProfile, "from-profile", "", "Promote item from specified profile to hub")
	hubAddCmd.Flags().BoolVar(&hubAddReplace, "replace", false, "Overwrite existing hub item")
	hubShowCmd.Flags().BoolVarP(&hubShowInteractive, "interactive", "i", false, "Interactive picker for hub items to show")
	hubCmd.AddCommand(hubListCmd, hubAddCmd, hubLinkCmd, hubShowCmd, hubEditCmd)
}

func isValidHubType(t config.HubItemType) bool {
	return slices.Contains(config.AllHubItemTypes(), t)
}

func parseHubRef(raw string) (config.HubItemType, string, error) {
	parts := strings.SplitN(raw, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("invalid format: use <type>/<name>")
	}
	itemType := config.HubItemType(parts[0])
	if !isValidHubType(itemType) {
		return "", "", fmt.Errorf("invalid type: %s", parts[0])
	}
	return itemType, parts[1], nil
}

func hubTypeNames() string {
	names := make([]string, 0, len(config.AllHubItemTypes()))
	for _, t := range config.AllHubItemTypes() {
		names = append(names, string(t))
	}
	return strings.Join(names, ", ")
}

func resolveHubItemPath(paths *config.Paths, itemType config.HubItemType, name string) string {
	exact := paths.HubItemPath(itemType, name)
	if _, err := os.Stat(exact); err == nil {
		return exact
	}
	dir := paths.HubItemDir(itemType)
	for _, ext := range []string{".md", ".yaml", ".yml", ".sh", ".json"} {
		if candidate := filepath.Join(dir, name+ext); fileExists(candidate) {
			return candidate
		}
	}
	return ""
}

func runHubList(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	h, err := hub.NewScanner().Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}
	typesToShow := config.AllHubItemTypes()
	if len(args) > 0 {
		itemType := config.HubItemType(args[0])
		if !isValidHubType(itemType) {
			return fmt.Errorf("invalid type: %s (valid: %s)", args[0], hubTypeNames())
		}
		typesToShow = []config.HubItemType{itemType}
	}
	if hubListJSON {
		type hubItemJSON struct {
			Type  string `json:"type"`
			Name  string `json:"name"`
			IsDir bool   `json:"is_dir"`
		}
		var output []hubItemJSON
		for _, itemType := range typesToShow {
			for _, item := range h.GetItems(itemType) {
				output = append(output, hubItemJSON{Type: string(itemType), Name: item.Name, IsDir: item.IsDir})
			}
		}
		return encodeJSONStdout(output)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, itemType := range typesToShow {
		items := h.GetItems(itemType)
		if len(items) == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s:\n", itemType)
		for _, item := range items {
			kind := "file"
			if item.IsDir {
				kind = "dir"
			}
			fmt.Fprintf(w, "  %s\t(%s)\n", item.Name, kind)
		}
	}
	w.Flush()
	if h.ItemCount() == 0 {
		fmt.Println("Hub is empty")
	}
	return nil
}

func runHubAdd(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	switch len(args) {
	case 0:
		return runInteractiveHubAdd(paths, "")
	case 1:
		if isValidHubType(config.HubItemType(args[0])) {
			return fmt.Errorf("missing name-or-path for type '%s'", args[0])
		}
		return runInteractiveHubAdd(paths, args[0])
	case 2:
		itemType := config.HubItemType(args[0])
		if !isValidHubType(itemType) {
			return fmt.Errorf("invalid type: %s (valid: skills, agents, hooks, rules, commands)", args[0])
		}
		if hubAddFromProfile != "" {
			return runHubAddFromProfile(paths, itemType, args[1])
		}
		return runHubAddFromPath(paths, itemType, args[1])
	}
	return nil
}

func runHubAddFromProfile(paths *config.Paths, itemType config.HubItemType, itemName string) error {
	p, err := profile.NewManager(paths).Get(hubAddFromProfile)
	if err != nil {
		return fmt.Errorf("failed to get profile: %w", err)
	}
	if p == nil {
		return fmt.Errorf("profile not found: %s", hubAddFromProfile)
	}
	if _, err := os.Stat(filepath.Join(p.Path, string(itemType), itemName)); err != nil {
		return fmt.Errorf("item not found in profile: %s/%s", itemType, itemName)
	}
	if err := promoteToHub(paths, p, itemType, itemName); err != nil {
		return err
	}
	if err := p.Manifest.Save(profile.ManifestPath(p.Path)); err != nil {
		return fmt.Errorf("failed to save manifest: %w", err)
	}
	if itemType == config.HubHooks {
		if err := profile.SyncHooks(paths, p.Path, p.Manifest); err != nil {
			return fmt.Errorf("failed to update settings.json hooks: %w", err)
		}
	}
	fmt.Printf("Added %s/%s to hub from profile '%s' and linked it back\n", itemType, itemName, hubAddFromProfile)
	return nil
}

func runHubAddFromPath(paths *config.Paths, itemType config.HubItemType, srcPath string) error {
	srcPath, err := filepath.Abs(srcPath)
	if err != nil {
		return fmt.Errorf("failed to resolve path: %w", err)
	}
	if _, err := os.Stat(srcPath); err != nil {
		return fmt.Errorf("source not found: %w", err)
	}
	itemName := filepath.Base(srcPath)
	dstPath := paths.HubItemPath(itemType, itemName)
	if _, err := os.Stat(dstPath); err == nil {
		if !hubAddReplace {
			return fmt.Errorf("item already exists: %s/%s (use --replace to overwrite)", itemType, itemName)
		}
		if err := os.RemoveAll(dstPath); err != nil {
			return fmt.Errorf("failed to remove existing hub item: %w", err)
		}
		fmt.Printf("Replacing existing hub item: %s/%s\n", itemType, itemName)
	}
	if err := source.CopyTree(srcPath, dstPath); err != nil {
		return fmt.Errorf("failed to copy item: %w", err)
	}
	fmt.Printf("Added %s/%s\n", itemType, itemName)
	return nil
}

func completeHubAddArgs(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 0 {
		paths, err := config.ResolvePaths()
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		profiles, err := profile.NewManager(paths).List()
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		var completions []string
		for _, p := range profiles {
			if strings.HasPrefix(p.Name, toComplete) {
				completions = append(completions, p.Name)
			}
		}
		for _, t := range config.AllHubItemTypes() {
			if strings.HasPrefix(string(t), toComplete) {
				completions = append(completions, string(t))
			}
		}
		return completions, cobra.ShellCompDirectiveNoFileComp
	}
	if len(args) == 1 && isValidHubType(config.HubItemType(args[0])) {
		return nil, cobra.ShellCompDirectiveDefault
	}
	return nil, cobra.ShellCompDirectiveNoFileComp
}

type NonHubItem struct {
	Name       string
	Path       string
	IsDir      bool
	IsExternal bool
}

func runInteractiveHubAdd(paths *config.Paths, profileName string) error {
	var args []string
	if profileName != "" {
		args = []string{profileName}
	}
	p, err := resolveTargetProfile(profile.NewManager(paths), args)
	if err != nil {
		return err
	}
	nonHubItems, err := scanNonHubItems(paths, p)
	if err != nil {
		return fmt.Errorf("failed to scan profile: %w", err)
	}
	var tabs []picker.Tab
	for _, itemType := range config.AllHubItemTypes() {
		items := nonHubItems[itemType]
		if len(items) == 0 {
			continue
		}
		pickerItems := make([]picker.Item, 0, len(items))
		for _, item := range items {
			pickerItems = append(pickerItems, picker.Item{ID: item.Name, Label: item.Name})
		}
		tabs = append(tabs, picker.Tab{Name: string(itemType), Items: pickerItems})
	}
	if len(tabs) == 0 {
		fmt.Println("No local items found in profile to promote to hub\nAll items are either already in hub or linked from hub")
		return nil
	}
	selections, err := pickHubTabs(tabs, fmt.Sprintf("Promote local items from profile '%s' to hub\n\n", p.Name), "")
	if err != nil || selections == nil {
		return err
	}
	totalAdded := 0
	for _, items := range selections {
		totalAdded += len(items)
	}
	if totalAdded == 0 {
		fmt.Println("No items selected")
		return nil
	}
	needsSettingsRegen := false
	for _, itemType := range config.AllHubItemTypes() {
		items := selections[string(itemType)]
		for _, itemName := range items {
			if err := promoteToHub(paths, p, itemType, itemName); err != nil {
				fmt.Printf("Warning: failed to promote %s/%s: %v\n", itemType, itemName, err)
				continue
			}
			fmt.Printf("Promoted %s/%s to hub\n", itemType, itemName)
		}
		if itemType == config.HubHooks && len(items) > 0 {
			needsSettingsRegen = true
		}
	}
	if err := p.Manifest.Save(profile.ManifestPath(p.Path)); err != nil {
		return fmt.Errorf("failed to save manifest: %w", err)
	}
	if needsSettingsRegen {
		if err := profile.SyncHooks(paths, p.Path, p.Manifest); err != nil {
			fmt.Printf("Warning: failed to update settings.json hooks: %v\n", err)
		}
	}
	fmt.Printf("\nPromoted %d item(s) to hub from profile '%s'\n", totalAdded, p.Name)
	return nil
}

func scanNonHubItems(paths *config.Paths, p *profile.Profile) (map[config.HubItemType][]NonHubItem, error) {
	result := make(map[config.HubItemType][]NonHubItem)
	symMgr := symlink.New()
	absHubDir, _ := filepath.Abs(paths.HubDir)
	for _, itemType := range config.AllHubItemTypes() {
		itemDir := filepath.Join(p.Path, string(itemType))
		entries, err := os.ReadDir(itemDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		var items []NonHubItem
		for _, entry := range entries {
			itemPath := filepath.Join(itemDir, entry.Name())
			isLink, err := symMgr.IsSymlink(itemPath)
			if err != nil {
				continue
			}
			if isLink {
				target, err := symMgr.ReadLink(itemPath)
				if err != nil {
					continue
				}
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(itemPath), target)
				}
				absTarget, _ := filepath.Abs(target)
				if strings.HasPrefix(absTarget, absHubDir+string(os.PathSeparator)) {
					continue
				}
				items = append(items, NonHubItem{Name: entry.Name(), Path: itemPath, IsExternal: true})
			} else {
				items = append(items, NonHubItem{Name: entry.Name(), Path: itemPath, IsDir: entry.IsDir()})
			}
		}
		if len(items) > 0 {
			result[itemType] = items
		}
	}
	return result, nil
}

func promoteToHub(paths *config.Paths, p *profile.Profile, itemType config.HubItemType, itemName string) error {
	symMgr := symlink.New()
	profileItemPath := filepath.Join(p.Path, string(itemType), itemName)
	hubItemPath := paths.HubItemPath(itemType, itemName)
	if sameItem(profileItemPath, hubItemPath) {
		return fmt.Errorf("%s/%s in the profile is already the hub item", itemType, itemName)
	}
	isLink, _ := symMgr.IsSymlink(profileItemPath)
	srcPath := profileItemPath
	if isLink {
		target, err := symMgr.ReadLink(profileItemPath)
		if err != nil {
			return fmt.Errorf("failed to read symlink: %w", err)
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(profileItemPath), target)
		}
		srcPath = target
	}
	if _, err := os.Stat(srcPath); err != nil {
		return fmt.Errorf("source not found: %w", err)
	}
	if _, err := os.Stat(hubItemPath); err == nil {
		if !hubAddReplace {
			return fmt.Errorf("item already exists in hub: %s/%s (use --replace to overwrite)", itemType, itemName)
		}
		if err := os.RemoveAll(hubItemPath); err != nil {
			return fmt.Errorf("failed to remove existing hub item: %w", err)
		}
	}
	if err := source.CopyTree(srcPath, hubItemPath); err != nil {
		return fmt.Errorf("failed to copy item to hub: %w", err)
	}
	if err := os.RemoveAll(profileItemPath); err != nil {
		return fmt.Errorf("failed to remove original item: %w", err)
	}
	if err := symMgr.Create(profileItemPath, hubItemPath); err != nil {
		return fmt.Errorf("failed to create symlink: %w", err)
	}
	p.Manifest.AddHubItem(itemType, itemName)
	return nil
}

func sameItem(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

func completeHubLinkArgs(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	paths, err := config.ResolvePaths()
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	profiles, err := profile.NewManager(paths).List()
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	var names []string
	for _, p := range profiles {
		if strings.HasPrefix(p.Name, toComplete) {
			names = append(names, p.Name)
		}
	}
	return names, cobra.ShellCompDirectiveNoFileComp
}

func runHubLink(_ *cobra.Command, args []string) error {
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	p, err := resolveTargetProfile(mgr, args)
	if err != nil {
		return err
	}
	h, err := hub.NewScanner().Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}
	tabs := buildHubTabs(h, config.AllHubItemTypes(), p.Manifest, true)
	selections, err := pickHubTabs(tabs, fmt.Sprintf("Add hub items to profile '%s'\n\n", p.Name), "All hub items are already linked to this profile")
	if err != nil || selections == nil {
		return err
	}
	totalAdded := 0
	for _, items := range selections {
		totalAdded += len(items)
	}
	if totalAdded == 0 {
		fmt.Println("No items selected")
		return nil
	}
	for _, itemType := range config.AllHubItemTypes() {
		for _, itemName := range selections[string(itemType)] {
			p.Manifest.AddHubItem(itemType, itemName)
		}
	}
	if err := p.Manifest.Save(profile.ManifestPath(p.Path)); err != nil {
		return fmt.Errorf("failed to save manifest: %w", err)
	}
	fmt.Println("\nSyncing profile...")
	if err := syncAddedLinks(paths, p, selections); err != nil {
		return fmt.Errorf("failed to sync profile: %w", err)
	}
	fmt.Printf("Added %d item(s) to profile '%s'\n", totalAdded, p.Name)
	return nil
}

func syncAddedLinks(paths *config.Paths, p *profile.Profile, selections map[string][]string) error {
	symMgr := symlink.New()
	for _, itemType := range config.AllHubItemTypes() {
		items := selections[string(itemType)]
		if len(items) == 0 {
			continue
		}
		itemDir := filepath.Join(p.Path, string(itemType))
		if err := os.MkdirAll(itemDir, 0o755); err != nil {
			return fmt.Errorf("failed to create %s directory: %w", itemType, err)
		}
		for _, itemName := range items {
			hubItemPath := paths.HubItemPath(itemType, itemName)
			if _, err := os.Stat(hubItemPath); err != nil {
				fmt.Printf("Warning: hub item not found: %s/%s\n", itemType, itemName)
				continue
			}
			if err := symMgr.Create(filepath.Join(itemDir, itemName), hubItemPath); err != nil {
				fmt.Printf("Warning: failed to create symlink for %s/%s: %v\n", itemType, itemName, err)
			}
		}
	}
	if len(selections["hooks"]) > 0 {
		if err := profile.SyncHooks(paths, p.Path, p.Manifest); err != nil {
			return fmt.Errorf("failed to update settings.json hooks: %w", err)
		}
	}
	return nil
}

func runHubShow(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	if hubShowInteractive || len(args) == 0 {
		h, err := hub.NewScanner().Scan(paths.HubDir)
		if err != nil {
			return fmt.Errorf("failed to scan hub: %w", err)
		}
		var items []picker.Item
		for _, itemType := range config.AllHubItemTypes() {
			for _, item := range h.GetItems(itemType) {
				ref := fmt.Sprintf("%s/%s", itemType, item.Name)
				items = append(items, picker.Item{ID: ref, Label: ref})
			}
		}
		if len(items) == 0 {
			fmt.Println("No hub items available")
			return nil
		}
		selected, err := picker.RunSingle("Select a hub item to show", items)
		if err != nil {
			return fmt.Errorf("picker error: %w", err)
		}
		if selected == "" {
			fmt.Println("Cancelled")
			return nil
		}
		parts := strings.SplitN(selected, "/", 2)
		return showHubItem(paths, config.HubItemType(parts[0]), parts[1])
	}
	itemType, itemName, err := parseHubRef(args[0])
	if err != nil {
		return err
	}
	return showHubItem(paths, itemType, itemName)
}

func showHubItem(paths *config.Paths, itemType config.HubItemType, itemName string) error {
	itemPath := resolveHubItemPath(paths, itemType, itemName)
	if itemPath == "" {
		return fmt.Errorf("item not found: %s/%s", itemType, itemName)
	}
	info, err := os.Stat(itemPath)
	if err != nil {
		return err
	}
	fmt.Printf("Item: %s/%s\nPath: %s\n", itemType, itemName, itemPath)
	if info.IsDir() {
		fmt.Println("Type: directory")
		if entries, err := os.ReadDir(itemPath); err == nil {
			fmt.Printf("Contents: %d items\n", len(entries))
			for _, e := range entries {
				ind := ""
				if e.IsDir() {
					ind = "/"
				}
				fmt.Printf("  - %s%s\n", e.Name(), ind)
			}
		}
	} else {
		fmt.Printf("Type: file\nSize: %d bytes\n\n--- Contents ---\n", info.Size())
		content, err := os.ReadFile(itemPath)
		if err != nil {
			return fmt.Errorf("failed to read file: %w", err)
		}
		fmt.Printf("%s\n--- End ---\n", string(content))
	}
	if usedBy, err := findProfilesUsingItem(paths, itemType, itemName); err == nil && len(usedBy) > 0 {
		fmt.Printf("\nUsed by profiles: %s\n", strings.Join(usedBy, ", "))
	}
	return nil
}

func runHubEdit(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	itemType, itemName, err := parseHubRef(args[0])
	if err != nil {
		return err
	}
	itemPath := paths.HubItemPath(itemType, itemName)
	info, err := os.Stat(itemPath)
	if os.IsNotExist(err) {
		return fmt.Errorf("item not found: %s/%s", itemType, itemName)
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%s/%s is a directory - specify a file inside it", itemType, itemName)
	}
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vim"
	}
	editorCmd := exec.Command(editor, itemPath)
	editorCmd.Stdin, editorCmd.Stdout, editorCmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return editorCmd.Run()
}
