package cmd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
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

const protectedFileName = ".protected"

var (
	hubRemoveForce       bool
	hubRemoveInteractive bool
	hubRemoveCopy        bool
	hubUpdateAll         bool
	hubUpdateForce       bool
	hubUpdateDryRun      bool
	protectInteractive   bool
	protectList          bool
	pruneForce           bool
	pruneInteractive     bool
	pruneType            string
)

var hubRemoveCmd = &cobra.Command{
	Use:     "remove [type/name]",
	Aliases: []string{"rm", "delete"},
	Short:   "Remove an item from the hub",
	Long: `Remove a file or directory from the hub.

Examples:
  ccp hub remove skills/my-skill
  ccp hub remove hooks/pre-commit.sh
  ccp hub remove -i                   # Interactive picker
  ccp hub remove skills/foo --copy    # Copy to profiles before removing
  ccp hub remove skills/foo --force   # Skip confirmation`,
	Args: cobra.MaximumNArgs(1),
	RunE: runHubRemove,
}

var hubRenameCmd = &cobra.Command{
	Use:    "rename <type>/<old-name> <new-name>",
	Hidden: true,
	Short:  "Rename a hub item and update all profile symlinks",
	Long: `Rename a hub item and automatically update all profile symlinks.

Examples:
  ccp hub rename skills/old-skill.md new-skill.md
  ccp hub rename agents/old-agent new-agent`,
	Args: cobra.ExactArgs(2),
	RunE: runHubRename,
}

var hubUpdateCmd = &cobra.Command{
	Use:   "update [<type>/<name>]",
	Short: "Update hub items from their source repositories",
	Long: `Update hub items that carry a GitHub source manifest (.ccp-source),
such as items added with 'ccp hub add'. Items installed with 'ccp install' are
shadows of a source clone: 'ccp source update' updates those, and this command
refuses them.

Examples:
  ccp hub update                      # List updateable items
  ccp hub update --all                # Update all tracked items
  ccp hub update skills/my-skill      # Update specific item
  ccp hub update --dry-run            # Preview what would update`,
	Args: cobra.MaximumNArgs(1),
	RunE: runHubUpdate,
}

var hubOutdatedCmd = &cobra.Command{
	Use:    "outdated",
	Hidden: true,
	Short:  "Show hub items with available updates",
	Long: `Check hub items against their source repositories for updates.

Compares the installed commit SHA against the latest commit on the remote branch.

Examples:
  ccp hub outdated                 # Check all items for updates`,
	RunE: runHubOutdated,
}

var hubProtectCmd = &cobra.Command{
	Use:    "protect [type/name...]",
	Hidden: true,
	Short:  "Protect hub items from pruning",
	Long: `Mark hub items as protected so they won't be removed by 'hub prune'.

Protected items are kept even if unused by any profile.
Use 'hub unprotect' to remove protection.

Examples:
  ccp hub protect skills/debugging        # Protect a specific item
  ccp hub protect hooks/pre-commit        # Protect a hook
  ccp hub protect -i                      # Interactive selection`,
	RunE: runHubProtect,
}

var hubUnprotectCmd = &cobra.Command{
	Use:    "unprotect [type/name...]",
	Hidden: true,
	Short:  "Remove protection from hub items",
	Long: `Remove protection from hub items, allowing them to be pruned.

Examples:
  ccp hub unprotect skills/debugging      # Unprotect a specific item
  ccp hub unprotect -i                    # Interactive selection`,
	RunE: runHubUnprotect,
}

var hubPruneCmd = &cobra.Command{
	Use:    "prune",
	Hidden: true,
	Short:  "Remove unused hub items",
	Long: `Remove hub items that are not used by any profile.

By default, shows a list of orphaned items and asks for confirmation.
Use --interactive (-i) to select which items to remove.
Use --force (-f) to remove all orphaned items without confirmation.

Examples:
  ccp hub prune                  # Show orphans, confirm removal
  ccp hub prune -i               # Interactive selection
  ccp hub prune -f               # Remove all orphans without confirmation
  ccp hub prune --type=skills    # Only prune skills`,
	RunE: runHubPrune,
}

func init() {
	hubRemoveCmd.Flags().BoolVarP(&hubRemoveForce, "force", "f", false, "Remove without prompting")
	hubRemoveCmd.Flags().BoolVarP(&hubRemoveInteractive, "interactive", "i", false, "Interactive picker for hub items to remove")
	hubRemoveCmd.Flags().BoolVar(&hubRemoveCopy, "copy", false, "Copy item to affected profiles before removing")
	hubUpdateCmd.Flags().BoolVarP(&hubUpdateAll, "all", "a", false, "Update all items without prompting")
	hubUpdateCmd.Flags().BoolVarP(&hubUpdateForce, "force", "f", false, "Force update even if local changes detected")
	hubUpdateCmd.Flags().BoolVarP(&hubUpdateDryRun, "dry-run", "n", false, "Show what would be updated without making changes")
	hubProtectCmd.Flags().BoolVarP(&protectInteractive, "interactive", "i", false, "Interactive selection")
	hubProtectCmd.Flags().BoolVarP(&protectList, "list", "l", false, "List protected items")
	hubUnprotectCmd.Flags().BoolVarP(&protectInteractive, "interactive", "i", false, "Interactive selection")
	hubPruneCmd.Flags().BoolVarP(&pruneForce, "force", "f", false, "Remove all orphaned items without confirmation")
	hubPruneCmd.Flags().BoolVarP(&pruneInteractive, "interactive", "i", false, "Interactively select items to remove")
	hubPruneCmd.Flags().StringVar(&pruneType, "type", "", "Only prune specific type (skills, agents, hooks, rules, commands)")
	hubCmd.AddCommand(hubRemoveCmd, hubRenameCmd, hubUpdateCmd, hubOutdatedCmd, hubProtectCmd, hubUnprotectCmd, hubPruneCmd)
	rootCmd.AddCommand(usageCmd)
}

var usageCmd = &cobra.Command{
	Use:    "usage",
	Hidden: true,
	Short:  "Show hub item usage across profiles",
	Long: `Display which hub items are used by which profiles.

Helps identify:
- Orphaned items (not used by any profile)
- Shared items (used by multiple profiles)
- Missing items (referenced but not in hub)`,
	RunE: runUsage,
}

func runHubRemove(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	if hubRemoveInteractive || len(args) == 0 {
		h, err := hub.NewScanner().Scan(paths.HubDir)
		if err != nil {
			return fmt.Errorf("failed to scan hub: %w", err)
		}
		tabs := buildHubTabs(h, config.AllHubItemTypes(), nil, false)
		selections, err := pickHubTabs(tabs, "Select hub items to remove:\n", "No hub items to remove")
		if err != nil || selections == nil {
			return err
		}
		removed := 0
		for _, itemType := range config.AllHubItemTypes() {
			for _, name := range selections[string(itemType)] {
				if err := removeHubItem(paths, itemType, name); err != nil {
					fmt.Printf("  Warning: %v\n", err)
				} else {
					removed++
				}
			}
		}
		if removed == 0 {
			fmt.Println("No items selected for removal")
		}
		return nil
	}
	itemType, itemName, err := parseHubRef(args[0])
	if err != nil {
		return err
	}
	return removeHubItem(paths, itemType, itemName)
}

func removeHubItem(paths *config.Paths, itemType config.HubItemType, itemName string) error {
	itemPath := resolveHubItemPath(paths, itemType, itemName)
	if itemPath == "" {
		return fmt.Errorf("item not found: %s/%s", itemType, itemName)
	}
	if !hubRemoveForce {
		usedBy, err := findProfilesUsingItem(paths, itemType, itemName)
		if err != nil {
			return fmt.Errorf("failed to check usage: %w", err)
		}
		if len(usedBy) > 0 {
			if hubRemoveCopy {
				if err := copyHubItemToProfiles(paths, itemType, itemName, itemPath, usedBy); err != nil {
					return err
				}
			} else {
				fmt.Printf("Warning: %s/%s is used by profiles: %s\n\nChoose an action:\n  [c] Copy to profiles — make local copies, then remove from hub\n  [d] Delete anyway    — remove from hub (profiles will have broken links)\n  [n] Cancel           — abort removal\n\nAction [c/d/N]: ",
					itemType, itemName, strings.Join(usedBy, ", "))
				response, err := bufio.NewReader(os.Stdin).ReadString('\n')
				if err != nil {
					return err
				}
				switch strings.TrimSpace(strings.ToLower(response)) {
				case "c", "copy":
					if err := copyHubItemToProfiles(paths, itemType, itemName, itemPath, usedBy); err != nil {
						return err
					}
				case "d", "delete", "y", "yes":
				default:
					fmt.Println("Cancelled")
					return nil
				}
			}
		}
	}
	if err := os.RemoveAll(itemPath); err != nil {
		return fmt.Errorf("failed to remove: %w", err)
	}
	fmt.Printf("Removed %s/%s\n", itemType, itemName)
	return nil
}

func copyHubItemToProfiles(paths *config.Paths, itemType config.HubItemType, itemName, hubItemPath string, profileNames []string) error {
	if _, err := os.Stat(hubItemPath); err != nil {
		return fmt.Errorf("failed to stat hub item: %w", err)
	}
	for _, profileName := range profileNames {
		profileDir := filepath.Join(paths.ProfilesDir, profileName)
		profileItemPath := filepath.Join(profileDir, string(itemType), itemName)
		if linkInfo, err := os.Lstat(profileItemPath); err == nil {
			if linkInfo.Mode()&os.ModeSymlink != 0 {
				if err := os.Remove(profileItemPath); err != nil {
					return fmt.Errorf("failed to remove symlink in profile %s: %w", profileName, err)
				}
			} else {
				fmt.Printf("  Skipped profile '%s' — already has local %s/%s\n", profileName, itemType, itemName)
				continue
			}
		}
		if err := source.CopyTree(hubItemPath, profileItemPath); err != nil {
			return fmt.Errorf("failed to copy to profile %s: %w", profileName, err)
		}
		manifestPath := profile.ManifestPath(profileDir)
		manifest, err := profile.LoadManifest(manifestPath)
		if err != nil {
			return fmt.Errorf("failed to load manifest for profile %s: %w", profileName, err)
		}
		manifest.RemoveHubItem(itemType, itemName)
		profile.RefreshAccounts(paths, profileName)
		if err := manifest.Save(manifestPath); err != nil {
			return fmt.Errorf("failed to save manifest for profile %s: %w", profileName, err)
		}
		if itemType == config.HubHooks {
			if err := profile.SyncHooks(paths, profileDir, manifest); err != nil {
				fmt.Printf("  Warning: failed to update settings.json hooks for profile %s: %v\n", profileName, err)
			}
		}
		fmt.Printf("  Copied %s/%s → profile '%s' (now local)\n", itemType, itemName, profileName)
	}
	return nil
}

func runHubRename(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	itemType, oldName, err := parseHubRef(args[0])
	if err != nil {
		return err
	}
	newName := args[1]
	oldPath, newPath := paths.HubItemPath(itemType, oldName), paths.HubItemPath(itemType, newName)
	if _, err := os.Stat(oldPath); os.IsNotExist(err) {
		return fmt.Errorf("item not found: %s/%s", itemType, oldName)
	}
	if _, err := os.Stat(newPath); err == nil {
		return fmt.Errorf("item already exists: %s/%s", itemType, newName)
	}
	profilesToUpdate, err := findProfilesUsingItem(paths, itemType, oldName)
	if err != nil {
		return fmt.Errorf("failed to find profiles: %w", err)
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return fmt.Errorf("failed to rename: %w", err)
	}
	symMgr := symlink.New()
	for _, profileName := range profilesToUpdate {
		profileDir := paths.ProfileDir(profileName)
		manifestPath := profile.ManifestPath(profileDir)
		oldLink := filepath.Join(profileDir, string(itemType), oldName)
		newLink := filepath.Join(profileDir, string(itemType), newName)
		os.Remove(oldLink)
		if err := symMgr.Create(newLink, newPath); err != nil {
			fmt.Printf("Warning: failed to update symlink in profile %s: %v\n", profileName, err)
			continue
		}
		manifest, err := profile.LoadManifest(manifestPath)
		if err != nil {
			continue
		}
		items := manifest.GetHubItems(itemType)
		for i, item := range items {
			if item == oldName {
				items[i] = newName
			}
		}
		manifest.SetHubItems(itemType, items)
		if err := manifest.Save(manifestPath); err != nil {
			fmt.Printf("Warning: failed to update manifest in profile %s: %v\n", profileName, err)
		}
	}
	fmt.Printf("Renamed %s/%s -> %s/%s\n", itemType, oldName, itemType, newName)
	if len(profilesToUpdate) > 0 {
		fmt.Printf("Updated profiles: %s\n", strings.Join(profilesToUpdate, ", "))
	}
	return nil
}

func runHubUpdate(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	h, err := hub.NewScanner().Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}
	if len(args) > 0 {
		itemType, itemName, err := parseHubRef(args[0])
		if err != nil {
			return fmt.Errorf("invalid item path: %s (expected type/name)", args[0])
		}
		item := h.GetItem(itemType, itemName)
		if item == nil {
			return fmt.Errorf("item not found: %s", args[0])
		}
		if item.Source == nil || !item.Source.CanUpdate() {
			return fmt.Errorf("item has no source tracking (manually added)")
		}
		if hubUpdateDryRun {
			fmt.Printf("Would update %s/%s from %s\n", item.Type, item.Name, item.Source.SourceInfo())
			return nil
		}
		fmt.Printf("Updating %s/%s from %s...\n", item.Type, item.Name, item.Source.SourceInfo())
		if err := updateHubItem(*item); err != nil {
			return err
		}
		fmt.Println("Updated successfully")
		return nil
	}

	var updateable, manual []hub.Item
	for _, item := range h.AllItems() {
		if item.Source != nil && item.Source.CanUpdate() {
			updateable = append(updateable, item)
		} else if item.IsDir {
			manual = append(manual, item)
		}
	}
	if len(updateable) == 0 {
		fmt.Println("No updateable items found in hub")
		if len(manual) > 0 {
			fmt.Printf("  %d items without source tracking (manually added)\n", len(manual))
		}
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "TYPE\tNAME\tSOURCE\n----\t----\t------")
	for _, item := range updateable {
		fmt.Fprintf(w, "%s\t%s\t%s\n", item.Type, item.Name, item.Source.SourceInfo())
	}
	w.Flush()
	fmt.Println()
	if hubUpdateDryRun {
		fmt.Printf("Would update %d items\n", len(updateable))
		return nil
	}
	if !hubUpdateAll {
		fmt.Printf("Found %d updateable items. Use --all to update all.\n", len(updateable))
		return nil
	}
	updated, failed := 0, 0
	for _, item := range updateable {
		fmt.Printf("Updating %s/%s...\n", item.Type, item.Name)
		if err := updateHubItem(item); err != nil {
			fmt.Printf("  Error: %v\n", err)
			failed++
		} else {
			fmt.Println("  Updated")
			updated++
		}
	}
	fmt.Printf("\nUpdated %d items", updated)
	if failed > 0 {
		fmt.Printf(", %d failed", failed)
	}
	fmt.Println()
	return nil
}

func updateHubItem(item hub.Item) error {
	if item.Source == nil {
		return fmt.Errorf("no source information")
	}
	switch item.Source.Type {
	case hub.SourceTypeGitHub:
		src := item.Source.GitHub
		if src == nil {
			return fmt.Errorf("missing GitHub source information")
		}
		if info, err := os.Lstat(item.Path); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s/%s is a shadow of a source: use 'ccp source update'", item.Type, item.Name)
		}
		tempDir, newCommit, err := cloneGitHubTemp(src.Owner, src.Repo, "ccp-update-*", io.Discard)
		if err != nil {
			return err
		}
		defer os.RemoveAll(tempDir)
		if src.Commit != "" && src.Commit == newCommit {
			return fmt.Errorf("already up to date")
		}
		sourceDir := tempDir
		if src.Path != "" && src.Path != "." {
			sourceDir = filepath.Join(tempDir, src.Path)
		}
		if _, err := os.Stat(sourceDir); err != nil {
			return fmt.Errorf("source path not found in repo: %s", src.Path)
		}
		if err := os.RemoveAll(item.Path); err != nil {
			return fmt.Errorf("failed to remove old item: %w", err)
		}
		if err := source.CopyDir(sourceDir, item.Path); err != nil {
			return fmt.Errorf("failed to copy updated content: %w", err)
		}
		newSource := hub.NewGitHubSource(src.Owner, src.Repo, src.Ref, newCommit, src.Path)
		newSource.InstalledAt = item.Source.InstalledAt
		if err := newSource.Save(item.Path); err != nil {
			return fmt.Errorf("failed to update source tracking: %w", err)
		}
		return nil
	case hub.SourceTypePlugin:
		return fmt.Errorf("use 'ccp plugin update %s' to update plugin components", item.Source.Plugin.Name)
	default:
		return fmt.Errorf("unsupported source type: %s", item.Source.Type)
	}
}

func runHubOutdated(_ *cobra.Command, _ []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	h, err := hub.NewScanner().Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}
	var checkable, local []hub.Item
	shadows := 0
	installer := source.NewInstaller(paths, nil)
	for _, item := range h.AllItems() {
		if installer.IsShadow(item.Path) {
			shadows++
			continue
		}
		if item.Source != nil && item.Source.Type == hub.SourceTypeGitHub && item.Source.GitHub != nil {
			checkable = append(checkable, item)
		} else if item.IsDir {
			local = append(local, item)
		}
	}
	if shadows > 0 {
		fmt.Printf("%d items follow their source clone: update them with 'ccp source update'\n\n", shadows)
	}
	if len(checkable) == 0 {
		fmt.Println("No items with GitHub source tracking found")
		if len(local) > 0 {
			fmt.Printf("  %d items without source tracking (manually added)\n", len(local))
		}
		return nil
	}
	fmt.Printf("Checking %d items for updates...\n\n", len(checkable))
	type outdatedItem struct {
		item      hub.Item
		localSHA  string
		remoteSHA string
	}
	var outdated []outdatedItem
	var upToDate []hub.Item
	var errs []string
	for _, item := range checkable {
		src := item.Source.GitHub
		remoteSHA, err := getRemoteCommit(src.Owner, src.Repo, src.Ref)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s/%s: %v", item.Type, item.Name, err))
			continue
		}
		localSHA := src.Commit
		if localSHA == "" {
			outdated = append(outdated, outdatedItem{item: item, localSHA: "(unknown)", remoteSHA: remoteSHA})
		} else if !strings.HasPrefix(remoteSHA, localSHA) && !strings.HasPrefix(localSHA, remoteSHA) {
			outdated = append(outdated, outdatedItem{item: item, localSHA: localSHA, remoteSHA: remoteSHA})
		} else {
			upToDate = append(upToDate, item)
		}
	}
	if len(outdated) > 0 {
		fmt.Println("Outdated items:")
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "TYPE\tNAME\tSOURCE\tLOCAL\tREMOTE\n----\t----\t------\t-----\t------")
		for _, o := range outdated {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", o.item.Type, o.item.Name, o.item.Source.SourceInfo(), shortenSHA(o.localSHA), shortenSHA(o.remoteSHA))
		}
		w.Flush()
		fmt.Println("\nRun 'ccp hub update --all' to update all items")
	} else {
		fmt.Println("All items are up to date")
	}
	if len(upToDate) > 0 && len(outdated) > 0 {
		fmt.Printf("\n%d items up to date\n", len(upToDate))
	}
	if len(errs) > 0 {
		fmt.Printf("\n%d items could not be checked:\n", len(errs))
		for _, e := range errs {
			fmt.Printf("  - %s\n", e)
		}
	}
	return nil
}

func getRemoteCommit(owner, repo, ref string) (string, error) {
	if ref == "" {
		ref = "HEAD"
	}
	cmd := exec.Command("git", "ls-remote", fmt.Sprintf("https://github.com/%s/%s.git", owner, repo), ref)
	cmd.Stderr = io.Discard
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("failed to fetch remote: %w", err)
	}
	parts := strings.Fields(string(output))
	if len(parts) < 1 {
		return "", fmt.Errorf("no commit found for ref: %s", ref)
	}
	return parts[0], nil
}

func shortenSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func loadProtectedItems(paths *config.Paths) (map[string]bool, error) {
	protected := make(map[string]bool)
	data, err := os.ReadFile(filepath.Join(paths.HubDir, protectedFileName))
	if os.IsNotExist(err) {
		return protected, nil
	}
	if err != nil {
		return nil, err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			protected[line] = true
		}
	}
	return protected, nil
}

func saveProtectedItems(paths *config.Paths, protected map[string]bool) error {
	lines := append([]string{"# Protected hub items (won't be removed by 'hub prune')"}, sortedKeys(protected)...)
	return writeLines(filepath.Join(paths.HubDir, protectedFileName), lines)
}

func pickProtectedList(title string, labels []string) ([]string, error) {
	items := make([]picker.Item, len(labels))
	for i, l := range labels {
		items[i] = picker.Item{ID: strings.TrimSuffix(l, " (protected)"), Label: l}
	}
	selected, err := picker.Run(title, items)
	if err != nil {
		return nil, fmt.Errorf("picker error: %w", err)
	}
	if len(selected) == 0 {
		fmt.Println("No items selected")
		return nil, nil
	}
	return selected, nil
}

func runHubProtect(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	protected, err := loadProtectedItems(paths)
	if err != nil {
		return fmt.Errorf("failed to load protected items: %w", err)
	}
	if protectList {
		items := sortedKeys(protected)
		if len(items) == 0 {
			fmt.Println("No protected items")
			return nil
		}
		fmt.Printf("Protected items (%d):\n", len(items))
		for _, item := range items {
			fmt.Printf("  %s\n", item)
		}
		return nil
	}
	toProtect := args
	if protectInteractive || len(args) == 0 {
		h, err := hub.NewScanner().Scan(paths.HubDir)
		if err != nil {
			return fmt.Errorf("failed to scan hub: %w", err)
		}
		allItems := h.AllItems()
		if len(allItems) == 0 {
			fmt.Println("Hub is empty")
			return nil
		}
		labels := make([]string, len(allItems))
		for i, item := range allItems {
			key := fmt.Sprintf("%s/%s", item.Type, item.Name)
			if protected[key] {
				key += " (protected)"
			}
			labels[i] = key
		}
		toProtect, err = pickProtectedList("Select items to protect:", labels)
		if err != nil || toProtect == nil {
			return err
		}
	}
	added := 0
	for _, item := range toProtect {
		if !strings.Contains(item, "/") {
			fmt.Printf("  Skipped: %s (invalid format, use type/name)\n", item)
			continue
		}
		if protected[item] {
			fmt.Printf("  Already protected: %s\n", item)
			continue
		}
		protected[item] = true
		fmt.Printf("  Protected: %s\n", item)
		added++
	}
	if added > 0 {
		if err := saveProtectedItems(paths, protected); err != nil {
			return fmt.Errorf("failed to save protected items: %w", err)
		}
		fmt.Printf("\nAdded %d protected items\n", added)
	}
	return nil
}

func runHubUnprotect(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	protected, err := loadProtectedItems(paths)
	if err != nil {
		return fmt.Errorf("failed to load protected items: %w", err)
	}
	if len(protected) == 0 {
		fmt.Println("No protected items")
		return nil
	}
	toUnprotect := args
	if protectInteractive || len(args) == 0 {
		toUnprotect, err = pickProtectedList("Select items to unprotect:", sortedKeys(protected))
		if err != nil || toUnprotect == nil {
			return err
		}
	}
	removed := 0
	for _, item := range toUnprotect {
		if !protected[item] {
			fmt.Printf("  Not protected: %s\n", item)
			continue
		}
		delete(protected, item)
		fmt.Printf("  Unprotected: %s\n", item)
		removed++
	}
	if removed > 0 {
		if err := saveProtectedItems(paths, protected); err != nil {
			return fmt.Errorf("failed to save protected items: %w", err)
		}
		fmt.Printf("\nRemoved protection from %d items\n", removed)
	}
	return nil
}

func scanHubUsage(paths *config.Paths, h *hub.Hub) (usage, missing map[string][]string, err error) {
	usage = make(map[string][]string)
	missing = make(map[string][]string)
	for _, item := range h.AllItems() {
		usage[fmt.Sprintf("%s/%s", item.Type, item.Name)] = nil
	}
	entries, err := os.ReadDir(paths.ProfilesDir)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read profiles: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "shared" {
			continue
		}
		manifest, err := profile.LoadManifest(profile.ManifestPath(filepath.Join(paths.ProfilesDir, entry.Name())))
		if err != nil {
			continue
		}
		for _, itemType := range config.AllHubItemTypes() {
			for _, itemName := range manifest.GetHubItems(itemType) {
				key := fmt.Sprintf("%s/%s", itemType, itemName)
				if _, exists := usage[key]; exists {
					usage[key] = append(usage[key], entry.Name())
				} else {
					missing[key] = append(missing[key], entry.Name())
				}
			}
		}
	}
	return usage, missing, nil
}

func runUsage(_ *cobra.Command, _ []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	h, err := hub.NewScanner().Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}
	usage, missing, err := scanHubUsage(paths, h)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(usage))
	for k := range usage {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var orphans, shared []string
	for _, key := range keys {
		switch len(usage[key]) {
		case 0:
			orphans = append(orphans, key)
		default:
			if len(usage[key]) > 1 {
				shared = append(shared, key)
			}
		}
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	if len(orphans) > 0 {
		fmt.Println("=== Orphaned Items (not used by any profile) ===")
		for _, item := range orphans {
			fmt.Printf("  %s\n", item)
		}
		fmt.Println()
	}
	if len(missing) > 0 {
		fmt.Println("=== Missing Items (referenced but not in hub) ===")
		for item, profiles := range missing {
			fmt.Printf("  %s (in: %s)\n", item, strings.Join(profiles, ", "))
		}
		fmt.Println()
	}
	if len(shared) > 0 {
		fmt.Println("=== Shared Items (used by multiple profiles) ===")
		for _, item := range shared {
			fmt.Fprintf(w, "  %s\t(%s)\n", item, strings.Join(usage[item], ", "))
		}
		w.Flush()
		fmt.Println()
	}
	fmt.Println("=== Summary ===")
	fmt.Printf("  Hub items: %d\n", h.ItemCount())
	fmt.Printf("  Orphaned:  %d\n", len(orphans))
	fmt.Printf("  Missing:   %d\n", len(missing))
	fmt.Printf("  Shared:    %d\n", len(shared))
	return nil
}

func runHubPrune(_ *cobra.Command, _ []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	h, err := hub.NewScanner().Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}
	usage, _, err := scanHubUsage(paths, h)
	if err != nil {
		return err
	}
	protected, _ := loadProtectedItems(paths)
	var orphans []string
	protectedCount := 0
	for key, profiles := range usage {
		if len(profiles) > 0 {
			continue
		}
		if protected[key] {
			protectedCount++
			continue
		}
		if pruneType != "" {
			if typ, _, ok := strings.Cut(key, "/"); ok && typ != pruneType {
				continue
			}
		}
		orphans = append(orphans, key)
	}
	sort.Strings(orphans)
	if len(orphans) == 0 {
		if protectedCount > 0 {
			fmt.Printf("No orphaned hub items found (%d protected items skipped)\n", protectedCount)
		} else {
			fmt.Println("No orphaned hub items found - nothing to prune")
		}
		return nil
	}
	fmt.Printf("Found %d orphaned hub items", len(orphans))
	if protectedCount > 0 {
		fmt.Printf(" (%d protected items skipped)", protectedCount)
	}
	fmt.Print(":\n\n")
	var toRemove []string
	switch {
	case pruneInteractive:
		pickerItems := make([]picker.Item, 0, len(orphans))
		for _, orphan := range orphans {
			pickerItems = append(pickerItems, picker.Item{ID: orphan, Label: orphan})
		}
		selected, err := picker.Run("Select items to remove:", pickerItems)
		if err != nil {
			return fmt.Errorf("picker error: %w", err)
		}
		if len(selected) == 0 {
			fmt.Println("No items selected - nothing removed")
			return nil
		}
		toRemove = selected
	case pruneForce:
		toRemove = orphans
	default:
		for _, orphan := range orphans {
			fmt.Printf("  - %s\n", orphan)
		}
		ok, err := confirmPrompt("\nRemove all orphaned items? [y/N]: ")
		if err != nil {
			return err
		}
		if !ok {
			fmt.Println("Cancelled")
			return nil
		}
		toRemove = orphans
	}
	removed := 0
	for _, item := range toRemove {
		itemType, itemName, ok := strings.Cut(item, "/")
		if !ok {
			continue
		}
		if err := os.RemoveAll(filepath.Join(paths.HubDir, itemType, itemName)); err != nil {
			fmt.Printf("  Warning: failed to remove %s: %v\n", item, err)
		} else {
			fmt.Printf("  Removed: %s\n", item)
			removed++
		}
	}
	fmt.Printf("\nRemoved %d items\n", removed)
	return nil
}
