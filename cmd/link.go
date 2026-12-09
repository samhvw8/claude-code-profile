package cmd

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var linkCmd = &cobra.Command{
	Use:     "link [profile] [path]",
	Aliases: []string{"l", "ln"},
	Short:   "Add hub items to a profile",
	Long: `Add hub items to a profile by creating symlinks.

With no arguments: Interactive selection for current active profile
With profile only: Interactive selection for specified profile
With profile and path: Link specific item (path format: type/name)

Output styles (output-styles/<name>.md) become selectable in Claude Code; the
profile's outputStyle setting picks one. omp, pi, opencode and agy get the
selected style through 'ccp omp sync', 'ccp pi sync', 'ccp opencode sync' and
'ccp agy sync', and follow later changes from then on. A project's /output-style choice is not carried.

Examples:
  ccp link                                    # Interactive for active profile
  ccp link quickfix                           # Interactive for 'quickfix' profile
  ccp link quickfix skills/debugging-core     # Link specific item`,
	Args:              cobra.RangeArgs(0, 2),
	ValidArgsFunction: completeLinkArgs,
	RunE:              runLink,
}

var unlinkCmd = &cobra.Command{
	Use:     "unlink <profile> <path>",
	Aliases: []string{"ul"},
	Short:   "Remove a hub item from a profile",
	Long: `Remove a hub item from a profile by deleting its symlink.

The path should be in format: type/name
Examples:
  ccp unlink quickfix skills/debugging-core
  ccp unlink dev-fullstack hooks/pre-commit-lint`,
	Args:              cobra.ExactArgs(2),
	ValidArgsFunction: completeLinkArgs,
	RunE:              runUnlink,
}

func init() {
	rootCmd.AddCommand(linkCmd, unlinkCmd)
}

func parseLinkItemPath(itemPath string) (config.HubItemType, string, error) {
	itemType, itemName, ok := strings.Cut(itemPath, "/")
	if !ok {
		return "", "", fmt.Errorf("invalid path format: %s (expected type/name)", itemPath)
	}
	return config.HubItemType(itemType), itemName, nil
}

func runLink(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	mgr := profile.NewManager(paths)
	var profileName, itemPath string
	switch len(args) {
	case 0:
		active, err := mgr.GetActive()
		if err != nil {
			return fmt.Errorf("failed to get active profile: %w", err)
		}
		if active == nil {
			return fmt.Errorf("no active profile: specify a profile name or run 'ccp use <profile>'")
		}
		profileName = active.Name
	case 1:
		profileName = args[0]
	case 2:
		profileName, itemPath = args[0], args[1]
	}

	p, err := mgr.Get(profileName)
	if err != nil {
		return fmt.Errorf("failed to get profile: %w", err)
	}
	if p == nil {
		return fmt.Errorf("profile not found: %s", profileName)
	}
	if itemPath == "" {
		return runInteractiveLink(paths, p)
	}

	itemType, itemName, err := parseLinkItemPath(itemPath)
	if err != nil {
		return err
	}
	if itemType != config.HubBundles && !slices.Contains(config.AllHubItemTypes(), itemType) {
		return fmt.Errorf("invalid item type: %s (valid: skills, agents, hooks, rules, commands)", itemType)
	}
	h, err := hub.NewScanner().Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}
	if itemType == config.HubBundles {
		if h.GetBundle(itemName) == nil {
			return fmt.Errorf("bundle not found: %s", itemName)
		}
		if err := mgr.LinkHubBundle(profileName, itemName); err != nil {
			return fmt.Errorf("failed to link bundle: %w", err)
		}
		fmt.Printf("Linked bundle %s to profile %s\n", itemName, profileName)
		followHarnesses(paths, profileName)
		return nil
	}
	if !h.HasItem(itemType, itemName) {
		return fmt.Errorf("hub item not found: %s/%s", itemType, itemName)
	}
	if err := mgr.LinkHubItem(profileName, itemType, itemName); err != nil {
		return fmt.Errorf("failed to link: %w", err)
	}
	fmt.Printf("Linked %s/%s to profile %s\n", itemType, itemName, profileName)
	followHarnesses(paths, profileName)
	return nil
}

func runUnlink(_ *cobra.Command, args []string) error {
	profileName := args[0]
	itemType, itemName, err := parseLinkItemPath(args[1])
	if err != nil {
		return err
	}
	if itemType != config.HubBundles && !slices.Contains(config.AllHubItemTypes(), itemType) {
		return fmt.Errorf("invalid item type: %s (valid: skills, agents, hooks, rules, commands)", itemType)
	}
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	mgr := profile.NewManager(paths)
	if itemType == config.HubBundles {
		if err := mgr.UnlinkHubBundle(profileName, itemName); err != nil {
			return fmt.Errorf("failed to unlink bundle: %w", err)
		}
		fmt.Printf("Unlinked bundle %s from profile %s\n", itemName, profileName)
		followHarnesses(paths, profileName)
		return nil
	}
	if err := mgr.UnlinkHubItem(profileName, itemType, itemName); err != nil {
		return fmt.Errorf("failed to unlink: %w", err)
	}
	fmt.Printf("Unlinked %s/%s from profile %s\n", itemType, itemName, profileName)
	followHarnesses(paths, profileName)
	return nil
}

func runInteractiveLink(paths *config.Paths, p *profile.Profile) error {
	// Scan hub for available items
	scanner := hub.NewScanner()
	h, err := scanner.Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}

	tabs := buildHubTabs(h, config.AllHubItemTypes(), p.Manifest, false)
	selections, err := pickHubTabs(tabs, fmt.Sprintf("Editing hub items for profile '%s'\n\n", p.Name), "No hub items available to link")
	if err != nil || selections == nil {
		return err
	}

	// Apply selections to manifest
	for _, itemType := range config.AllHubItemTypes() {
		if items, ok := selections[string(itemType)]; ok {
			p.Manifest.SetHubItems(itemType, items)
		}
	}

	// Save manifest
	manifestPath := profile.ManifestPath(p.Path)
	if err := p.Manifest.Save(manifestPath); err != nil {
		return fmt.Errorf("failed to save manifest: %w", err)
	}

	// Sync symlinks
	fmt.Println("\nSyncing profile...")
	if err := syncLinkChanges(paths, p); err != nil {
		return fmt.Errorf("failed to sync profile: %w", err)
	}

	fmt.Printf("Profile '%s' updated successfully\n", p.Name)
	followHarnesses(paths, p.Name)
	return nil
}

func syncLinkChanges(paths *config.Paths, p *profile.Profile) error {
	if err := profile.SyncLinks(paths, p, nil); err != nil {
		return err
	}

	// Hooks may have been added or removed: refresh settings.json's hooks only
	if err := profile.SyncHooks(paths, p.Path, p.Manifest); err != nil {
		return fmt.Errorf("failed to update settings.json hooks: %w", err)
	}

	return nil
}
