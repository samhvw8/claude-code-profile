package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/source"
)

var (
	bundleCreateDesc     string
	bundleCreateSkills   []string
	bundleCreateAgents   []string
	bundleCreateHooks    []string
	bundleCreateRules    []string
	bundleCreateCommands []string
)

// bundleMemberTypes are the leaf types a bundle may contain.
// settings-templates are referenced by name, not bundled.
var bundleMemberTypes = []config.HubItemType{
	config.HubSkills, config.HubAgents, config.HubHooks, config.HubRules, config.HubCommands,
}

var bundleCmd = &cobra.Command{
	Use:     "bundle",
	Aliases: []string{"bdl"},
	Short:   "Manage bundles (atomic groups of skills, agents, hooks)",
	Long: `Manage bundles — atomic, non-separable groups of hub items.

A bundle packages coupled items (for example a skill, its hook, and its agent)
that must travel together. Members live inside the bundle and cannot be linked
on their own; the bundle is linked, unlinked, and removed as a single unit.`,
}

var bundleCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a bundle from hub items",
	Long: `Create a bundle by choosing which hub items to package together.

With no member flags an interactive multi-select picker lets you choose skills,
agents, hooks, rules and commands across tabs. Selected items are COPIED into the
bundle (the original standalone hub items are left untouched). Link it as a unit:

  ccp bundle create design --desc "Design review bundle"
  ccp link <profile> bundles/design

Members live inside the bundle and cannot be linked individually.`,
	Args: cobra.ExactArgs(1),
	RunE: runBundleCreate,
}

var bundleListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls", "l"},
	Short:   "List bundles in the hub",
	RunE:    runBundleList,
}

var bundleRemoveCmd = &cobra.Command{
	Use:     "remove <name>",
	Aliases: []string{"rm", "delete"},
	Short:   "Remove a bundle from the hub",
	Args:    cobra.ExactArgs(1),
	RunE:    runBundleRemove,
}

var bundleShowCmd = &cobra.Command{
	Use:   "show <name>",
	Short: "Show a bundle's members",
	Args:  cobra.ExactArgs(1),
	RunE:  runBundleShow,
}

func init() {
	f := bundleCreateCmd.Flags()
	f.StringVar(&bundleCreateDesc, "desc", "", "Bundle description")
	f.StringArrayVar(&bundleCreateSkills, "skill", nil, "Skill to include (repeatable)")
	f.StringArrayVar(&bundleCreateAgents, "agent", nil, "Agent to include (repeatable)")
	f.StringArrayVar(&bundleCreateHooks, "hook", nil, "Hook to include (repeatable)")
	f.StringArrayVar(&bundleCreateRules, "rule", nil, "Rule to include (repeatable)")
	f.StringArrayVar(&bundleCreateCommands, "command", nil, "Command to include (repeatable)")
	bundleCmd.AddCommand(bundleCreateCmd, bundleListCmd, bundleRemoveCmd, bundleShowCmd)
	rootCmd.AddCommand(bundleCmd)
}

func runBundleCreate(_ *cobra.Command, args []string) error {
	name := args[0]
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	h, err := hub.NewScanner().Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}
	members := hub.ComponentList{
		Skills:   bundleCreateSkills,
		Agents:   bundleCreateAgents,
		Hooks:    bundleCreateHooks,
		Rules:    bundleCreateRules,
		Commands: bundleCreateCommands,
	}
	if members.Count() == 0 {
		members, err = pickBundleMembers(h, name)
		if err != nil {
			return err
		}
		if members.Count() == 0 {
			fmt.Println("No items selected")
			return nil
		}
	}
	if err := createBundleFromHub(paths, h, name, bundleCreateDesc, members); err != nil {
		return err
	}
	printBundleSummary(name, members)
	return nil
}

func pickBundleMembers(h *hub.Hub, name string) (hub.ComponentList, error) {
	tabs := buildHubTabs(h, bundleMemberTypes, nil, false)
	if len(tabs) == 0 {
		return hub.ComponentList{}, fmt.Errorf("no hub items available to bundle")
	}
	prompt := fmt.Sprintf("Choose items to bundle into '%s' (space to select, tab to switch tabs, enter to confirm)\n\n", name)
	selections, err := pickHubTabs(tabs, prompt, "")
	if err != nil || selections == nil {
		return hub.ComponentList{}, err
	}
	return selectionsToComponentList(selections), nil
}

func selectionsToComponentList(sel map[string][]string) hub.ComponentList {
	return hub.ComponentList{
		Skills:   sel[string(config.HubSkills)],
		Agents:   sel[string(config.HubAgents)],
		Hooks:    sel[string(config.HubHooks)],
		Rules:    sel[string(config.HubRules)],
		Commands: sel[string(config.HubCommands)],
	}
}

// createBundleFromHub copies each selected hub item into a new bundle directory
// and writes its manifest. Copying (not moving) keeps the bundle self-contained
// while leaving the original standalone hub items untouched.
func createBundleFromHub(paths *config.Paths, h *hub.Hub, name, desc string, members hub.ComponentList) error {
	if name == "" {
		return fmt.Errorf("bundle name is required")
	}
	if members.Count() == 0 {
		return fmt.Errorf("a bundle needs at least one member")
	}
	if h.GetBundle(name) != nil {
		return fmt.Errorf("bundle already exists: %s", name)
	}
	bundleDir := paths.BundleDir(name)
	if _, err := os.Stat(bundleDir); err == nil {
		return fmt.Errorf("bundle directory already exists: %s", bundleDir)
	}
	for _, m := range members.AllComponents() {
		itemType := config.HubItemType(m.Type)
		if !h.HasItem(itemType, m.Name) {
			os.RemoveAll(bundleDir)
			return fmt.Errorf("hub item not found: %s/%s", m.Type, m.Name)
		}
		src := paths.HubItemPath(itemType, m.Name)
		dst := filepath.Join(bundleDir, m.Type, m.Name)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			os.RemoveAll(bundleDir)
			return err
		}
		if err := source.CopyTree(src, dst); err != nil {
			os.RemoveAll(bundleDir)
			return fmt.Errorf("failed to copy %s/%s: %w", m.Type, m.Name, err)
		}
	}
	bundle := &hub.Bundle{Name: name, Description: desc, Version: "1.0.0", Members: members}
	if err := bundle.Save(paths.BundlesDir()); err != nil {
		os.RemoveAll(bundleDir)
		return fmt.Errorf("failed to write bundle manifest: %w", err)
	}
	return nil
}

func printBundleSummary(name string, members hub.ComponentList) {
	fmt.Printf("Created bundle '%s' with %d member(s):\n\n", name, members.Count())
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, m := range members.AllComponents() {
		fmt.Fprintf(w, "  %s\t%s\n", m.Type, m.Name)
	}
	w.Flush()
	fmt.Printf("\nLink it to a profile with:\n  ccp link <profile> bundles/%s\n", name)
}

func runBundleList(_ *cobra.Command, _ []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	bundles, err := hub.ListBundles(paths.BundlesDir())
	if err != nil {
		return fmt.Errorf("failed to list bundles: %w", err)
	}
	if len(bundles) == 0 {
		fmt.Println("No bundles found\n\nCreate one with:\n  ccp bundle create <name>")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tVERSION\tMEMBERS\tDESCRIPTION")
	for _, b := range bundles {
		version := b.Version
		if version == "" {
			version = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", b.Name, version, b.Members.Count(), b.Description)
	}
	w.Flush()
	return nil
}

func runBundleRemove(_ *cobra.Command, args []string) error {
	name := args[0]
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	bundleDir := paths.BundleDir(name)
	if _, err := os.Stat(bundleDir); os.IsNotExist(err) {
		return fmt.Errorf("bundle not found: %s", name)
	}
	if err := os.RemoveAll(bundleDir); err != nil {
		return fmt.Errorf("failed to remove bundle: %w", err)
	}
	fmt.Printf("Removed bundle '%s'\nNote: profiles that linked this bundle will now show drift (run 'ccp doctor').\n", name)
	return nil
}

func runBundleShow(_ *cobra.Command, args []string) error {
	name := args[0]
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	bundle, err := hub.LoadBundle(paths.BundlesDir(), name)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("bundle not found: %s", name)
		}
		return fmt.Errorf("cannot load bundle %s: %w", name, err)
	}
	fmt.Printf("Bundle: %s\n", bundle.Name)
	if bundle.Version != "" {
		fmt.Printf("Version: %s\n", bundle.Version)
	}
	if bundle.Description != "" {
		fmt.Printf("Description: %s\n", bundle.Description)
	}
	fmt.Printf("\nMembers (%d):\n", bundle.Members.Count())
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, m := range bundle.Members.AllComponents() {
		fmt.Fprintf(w, "  %s\t%s\n", m.Type, m.Name)
	}
	w.Flush()
	return nil
}
