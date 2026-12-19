package cmd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/hub"
	"github.com/samhvw8/harness-ordo/internal/profile"
	"github.com/samhvw8/harness-ordo/internal/source"
)

var (
	hubRemoveForce  bool
	hubRemoveCopy   bool
	hubUpdateAll    bool
	hubUpdateForce  bool
	hubUpdateDryRun bool
)

var hubRemoveCmd = &cobra.Command{
	Use:     "remove <type/name>",
	Aliases: []string{"rm", "delete"},
	Short:   "Remove an item from the hub",
	Long: `Remove a file or directory from the hub.

Examples:
  hordo hub remove skills/my-skill
  hordo hub remove hooks/pre-commit.sh
  hordo hub remove skills/foo --copy    # Copy to profiles before removing
  hordo hub remove skills/foo --force   # Skip confirmation`,
	Args: cobra.ExactArgs(1),
	RunE: runHubRemove,
}

var hubUpdateCmd = &cobra.Command{
	Use:   "update [<type>/<name>]",
	Short: "Update hub items from their source repositories",
	Long: `Update hub items that carry a GitHub source manifest (.ccp-source),
such as items added with 'hordo hub add'. Items installed with 'hordo install' are
shadows of a source clone: 'hordo source update' updates those, and this command
refuses them.

Examples:
  hordo hub update                      # List updateable items
  hordo hub update --all                # Update all tracked items
  hordo hub update skills/my-skill      # Update specific item
  hordo hub update --dry-run            # Preview what would update`,
	Args: cobra.MaximumNArgs(1),
	RunE: runHubUpdate,
}

func init() {
	hubRemoveCmd.Flags().BoolVarP(&hubRemoveForce, "force", "f", false, "Remove without prompting")
	hubRemoveCmd.Flags().BoolVar(&hubRemoveCopy, "copy", false, "Copy item to affected profiles before removing")
	hubUpdateCmd.Flags().BoolVarP(&hubUpdateAll, "all", "a", false, "Update all items without prompting")
	hubUpdateCmd.Flags().BoolVarP(&hubUpdateForce, "force", "f", false, "Force update even if local changes detected")
	hubUpdateCmd.Flags().BoolVarP(&hubUpdateDryRun, "dry-run", "n", false, "Show what would be updated without making changes")
	hubCmd.AddCommand(hubRemoveCmd, hubUpdateCmd)
}

func runHubRemove(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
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

func cloneGitHubTemp(owner, repo, pattern string, stderr io.Writer) (tempDir, commit string, err error) {
	tempDir, err = os.MkdirTemp("", pattern)
	if err != nil {
		return "", "", fmt.Errorf("failed to create temp dir: %w", err)
	}
	gitCmd := exec.Command("git", "clone", "--depth", "1", fmt.Sprintf("https://github.com/%s/%s.git", owner, repo), tempDir)
	gitCmd.Stdout = io.Discard
	gitCmd.Stderr = stderr
	if err := gitCmd.Run(); err != nil {
		os.RemoveAll(tempDir)
		return "", "", fmt.Errorf("failed to clone repo: %w", err)
	}
	return tempDir, gitHeadCommit(tempDir), nil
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
			return fmt.Errorf("%s/%s is a shadow of a source: use 'hordo source update'", item.Type, item.Name)
		}
		tempDir, newCommit, err := cloneGitHubTemp(src.Owner, src.Repo, "hordo-update-*", io.Discard)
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
		return fmt.Errorf("use 'hordo plugin update %s' to update plugin components", item.Source.Plugin.Name)
	default:
		return fmt.Errorf("unsupported source type: %s", item.Source.Type)
	}
}
