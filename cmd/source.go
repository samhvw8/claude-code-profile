package cmd

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/picker"
	"github.com/samhvw8/claude-code-profile/internal/profile"
	"github.com/samhvw8/claude-code-profile/internal/source"
)

const activeProfileMarker = "."

var (
	sourceAddRef             string
	sourceAddProvider        string
	sourceAddInstall         bool
	sourceFindRegistry       string
	sourceFindLimit          int
	sourceInstallAll         bool
	sourceInstallInteractive bool
	sourceInstallLink        string
	sourceInstallClone       bool
	sourceListJSON           bool
	sourceRemoveForce        bool
)

var sourceCmd = &cobra.Command{
	Use:     "source",
	Aliases: []string{"s", "src"},
	Short:   "Manage sources (skills, plugins, tools)",
	Long: `Manage external sources for skills, agents, commands, and other components.

Sources can be added from:
  - skills.sh registry (default)
  - GitHub repositories
  - Direct URLs (tar.gz, zip)

Examples:
  ccp source find debugging          # Search skills.sh
  ccp source add samhoang/skills     # Add from GitHub
  ccp source install samhoang/skills skills/debugging
  ccp source list                    # Show all sources
  ccp source update                  # Update all sources`,
}

var sourceAddCmd = &cobra.Command{
	Use:   "add <source>",
	Short: "Add a source from registry or URL",
	Long: `Add a source by downloading/cloning it to the sources directory.

The source can be:
  - A package ID (owner/repo) - looks up skills.sh, falls back to GitHub
  - A GitHub URL (github.com/user/repo)
  - A direct download URL (https://example.com/package.tar.gz)

When using owner/repo format without @ref:
  - First tries skills.sh registry
  - Falls back to GitHub with default branch if not found

Examples:
  ccp source add remorses/playwriter          # Auto-fallback to GitHub
  ccp source add owner/repo --ref=v1.0
  ccp source add https://example.com/tool.tar.gz
  ccp source add owner/repo --install         # Add and install all items`,
	Args: cobra.ExactArgs(1),
	RunE: runSourceAdd,
}

var sourceFindCmd = &cobra.Command{
	Use:     "find <query>",
	Aliases: []string{"f", "search"},
	Short:   "Search for packages in registries",
	Long: `Search skills.sh and other registries for packages.

Examples:
  ccp source find debugging
  ccp source find --registry=github debugging
  ccp source find --limit=5 react`,
	Args: cobra.MinimumNArgs(1),
	RunE: runSourceFind,
}

var sourceInstallCmd = &cobra.Command{
	Use:     "install [source] [items...]",
	Aliases: []string{"i", "add"},
	Short:   "Install items from a source or sync all from registry",
	Long: `Install specific items from a source to the hub.

If the source is not already added, it will be added automatically.
If no items are specified, interactive selection is shown.

An installed item is a shadow: a symlink into the source's clone, so
'ccp source update' updates it in place. To edit an item, install it with
--clone: ccp copies it into the hub as a local item and stops tracking it.

When called without arguments, syncs all sources from ccp.toml:
- Clones missing sources at the commit ccp.toml records
- Recreates missing shadow links

Examples:
  ccp source install                                  # Sync all from ccp.toml
  ccp source install remorses/playwriter              # Auto-add, interactive selection
  ccp source install owner/repo skills/my-skill
  ccp source install owner/repo --all
  ccp source install owner/repo skills/my-skill --link .        # ...and link to the active profile
  ccp source install owner/repo skills/my-skill --link work     # ...and link to 'work'
  ccp source install owner/repo skills/my-skill --clone         # local copy to edit`,
	Args: cobra.MinimumNArgs(0),
	RunE: runSourceInstall,
}

var sourceListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all sources",
	RunE:  runSourceList,
}

var sourceRemoveCmd = &cobra.Command{
	Use:   "remove <source>",
	Short: "Remove a source",
	Long: `Remove a source and optionally its installed items.

Examples:
  ccp source remove samhoang/skills
  ccp source remove samhoang/skills --force  # Also remove installed items`,
	Args: cobra.ExactArgs(1),
	RunE: runSourceRemove,
}

var sourceUpdateCmd = &cobra.Command{
	Use:   "update [source]",
	Short: "Update sources",
	Long: `Update one or all sources to latest version.

Installed items are shadows (symlinks into the clone), so they update in
place. A clone with local edits (any change to a tracked file, or a new file
inside an installed item) is not updated, because the update would discard
them: keep an edit with 'ccp install <source> <item> --clone', or discard it
in the clone with git. These guards need a git source.

After each update, a shadow whose item moved upstream is relinked, and every
installed item the update does not reach (a hub copy, your own link, an item
missing from the hub or gone upstream) is listed with the command to fix it.

Examples:
  ccp source update                  # Update all sources
  ccp source update samhoang/skills  # Update specific source`,
	RunE: runSourceUpdate,
}

var findCmd = &cobra.Command{
	Use:     "find <query>",
	Aliases: []string{"search"},
	Short:   "Search for packages in registries",
	Long: `Search skills.sh and other registries for packages.

Examples:
  ccp find debugging
  ccp find --registry=github debugging
  ccp find --limit=5 react`,
	Args: cobra.MinimumNArgs(1),
	RunE: runSourceFind,
}

var installCmd = &cobra.Command{
	Use:     "install [package] [items...]",
	Aliases: []string{"i"},
	Short:   "Install skills, agents, and more from packages",
	Long: `Install items from a package (GitHub repo or skills.sh).

If the package is not already added, it will be added automatically.
If no items are specified, interactive selection is shown.

An installed item is a shadow: a symlink into the package's clone, so
'ccp source update' updates it in place. To edit an item, install it with
--clone: ccp copies it into the hub as a local item and stops tracking it.

When called without arguments, syncs all sources from ccp.toml:
- Clones missing sources at the commit ccp.toml records
- Recreates missing shadow links

Examples:
  ccp install                           # Sync all from ccp.toml
  ccp install remorses/playwriter       # Auto-add, interactive selection
  ccp install owner/repo skills/my-skill
  ccp install owner/repo --all
  ccp install owner/repo skills/my-skill --link .        # ...and link to the active profile
  ccp install owner/repo skills/my-skill --link work     # ...and link to 'work'
  ccp install owner/repo skills/my-skill --clone         # local copy to edit`,
	Args: cobra.MinimumNArgs(0),
	RunE: runSourceInstall,
}

func addFindFlags(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&sourceFindRegistry, "registry", "r", "", "Registry to search (skills.sh, github)")
	cmd.Flags().IntVarP(&sourceFindLimit, "limit", "l", 10, "Maximum results")
}

func addInstallFlags(cmd *cobra.Command) {
	cmd.Flags().BoolVarP(&sourceInstallAll, "all", "a", false, "Install all available items")
	cmd.Flags().BoolVarP(&sourceInstallInteractive, "interactive", "i", false, "Interactive item selection")
	cmd.Flags().StringVarP(&sourceInstallLink, "link", "l", "", "Also link installed items to this profile ('.' for the active profile)")
	cmd.Flags().BoolVar(&sourceInstallClone, "clone", false, "Copy items into the hub as local items you can edit (converts an existing shadow)")
}

func init() {
	sourceAddCmd.Flags().StringVar(&sourceAddRef, "ref", "", "Git branch/tag or version")
	sourceAddCmd.Flags().StringVar(&sourceAddProvider, "provider", "", "Force provider (git, http)")
	sourceAddCmd.Flags().BoolVarP(&sourceAddInstall, "install", "i", false, "Install all items after adding")
	addFindFlags(sourceFindCmd)
	addFindFlags(findCmd)
	addInstallFlags(sourceInstallCmd)
	addInstallFlags(installCmd)
	sourceListCmd.Flags().BoolVarP(&sourceListJSON, "json", "j", false, "Output as JSON")
	sourceRemoveCmd.Flags().BoolVarP(&sourceRemoveForce, "force", "f", false, "Also remove installed items from hub")
	sourceCmd.AddCommand(sourceAddCmd, sourceFindCmd, sourceInstallCmd, sourceListCmd, sourceRemoveCmd, sourceUpdateCmd)
	rootCmd.AddCommand(sourceCmd, findCmd, installCmd)
}

func resolveAndAddSource(ctx context.Context, identifier, refOverride, providerOverride string, paths *config.Paths, registry *source.Registry) (string, bool, error) {
	var details *source.PackageDetails
	var provider source.Provider
	var url, ref string

	if isDirectURL(identifier) {
		url = identifier
		if providerOverride != "" {
			provider = source.GetProvider(providerOverride)
		} else {
			provider = source.DetectProvider(url)
		}
		if provider == nil {
			return "", false, fmt.Errorf("cannot determine provider for: %s", url)
		}
		ref = refOverride
	} else {
		reg := source.DetectRegistry(identifier)
		if reg == nil {
			reg = source.DefaultRegistry()
		}
		fmt.Printf("Looking up %s in %s...\n", identifier, reg.Name())
		var err error
		details, err = reg.Get(ctx, identifier)
		if err != nil {
			if reg.Name() == "skills.sh" && strings.Contains(identifier, "/") && !strings.Contains(identifier, "@") {
				if githubReg := source.GetRegistryProvider("github"); githubReg != nil {
					fmt.Println("Not found in skills.sh, trying GitHub...")
					details, err = githubReg.Get(ctx, identifier)
					if err != nil {
						return "", false, fmt.Errorf("package not found in skills.sh or GitHub: %s", identifier)
					}
				}
			}
			if details == nil {
				return "", false, fmt.Errorf("package not found: %w", err)
			}
		}
		url = details.DownloadURL
		provider = source.GetProvider(details.ProviderType)
		ref = details.Ref
		if refOverride != "" {
			ref = refOverride
		}
	}

	sourceID := generateSourceID(identifier, url)
	if registry.HasSource(sourceID) {
		return sourceID, true, nil
	}

	sourceDir := paths.SourceDir(sourceID)
	fmt.Printf("Adding source: %s\n  Provider: %s\n  URL: %s\n", sourceID, provider.Type(), url)
	if ref != "" {
		fmt.Printf("  Ref: %s\n", ref)
	}

	reuse := false
	if registry.IsProject() {
		var err error
		if reuse, err = reusableClone(sourceDir, url, provider.Type()); err != nil {
			return "", false, err
		}
	}
	if reuse {
		fmt.Printf("  Using the existing clone: %s\n", sourceDir)
	} else if err := provider.Fetch(ctx, url, sourceDir, source.FetchOptions{Ref: ref, Progress: true}); err != nil {
		return "", false, err
	}

	commit := ""
	if gitProvider, ok := provider.(*source.GitProvider); ok {
		commit = gitProvider.GetCommit(sourceDir)
	}
	registryName := "manual"
	if details != nil {
		registryName = details.Registry
	}
	src := source.Source{Registry: registryName, Provider: provider.Type(), URL: url, Path: sourceDir, Ref: ref, Commit: commit}
	if err := registry.AddSource(sourceID, src); err != nil {
		return "", false, err
	}
	if err := registry.Save(); err != nil {
		return "", false, err
	}
	return sourceID, false, nil
}

func runSourceAdd(_ *cobra.Command, args []string) error {
	identifier := args[0]
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	registry, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		return err
	}
	sourceID, existed, err := resolveAndAddSource(context.Background(), identifier, sourceAddRef, sourceAddProvider, paths, registry)
	if err != nil {
		return err
	}
	if existed {
		fmt.Printf("Source already added: %s\nUse 'ccp source update' to update or 'ccp source install' to install items\n", sourceID)
		return nil
	}
	installer := source.NewInstaller(paths, registry)
	available := installer.DiscoverItems(paths.SourceDir(sourceID))
	fmt.Printf("\nAdded source: %s\nAvailable items: %d\n", sourceID, len(available))
	for _, item := range available {
		fmt.Printf("  - %s\n", item)
	}
	if sourceAddInstall && len(available) > 0 {
		fmt.Println("\nInstalling all items...")
		installed, err := installer.Install(sourceID, available, source.Shadow)
		if err != nil {
			return err
		}
		if err := registry.Save(); err != nil {
			return err
		}
		fmt.Printf("Installed %d items\n", len(installed))
	} else if len(available) > 0 {
		fmt.Printf("\nInstall items with:\n  ccp source install %s <item>\n  ccp source install %s --all\n", sourceID, sourceID)
	}
	return nil
}

func isDirectURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "git@")
}

func generateSourceID(identifier, url string) string {
	if strings.Contains(identifier, "/") && !strings.Contains(identifier, "://") {
		return strings.TrimPrefix(identifier, "skills.sh/")
	}
	for _, p := range []string{"https://", "http://", "github.com/", "gitlab.com/"} {
		url = strings.TrimPrefix(url, p)
	}
	for _, s := range []string{".git", ".tar.gz", ".zip"} {
		url = strings.TrimSuffix(url, s)
	}
	return url
}

func runSourceFind(_ *cobra.Command, args []string) error {
	reg := source.DefaultRegistry()
	if sourceFindRegistry != "" {
		if reg = source.GetRegistryProvider(sourceFindRegistry); reg == nil {
			return fmt.Errorf("unknown registry: %s", sourceFindRegistry)
		}
	}
	packages, err := reg.Search(context.Background(), args[0], source.SearchOptions{Limit: sourceFindLimit})
	if err != nil {
		return err
	}
	if len(packages) == 0 {
		fmt.Println("No packages found")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	hasSkillName := false
	for _, pkg := range packages {
		if pkg.Name != "" && pkg.Name != pkg.ID {
			hasSkillName = true
			break
		}
	}
	if hasSkillName {
		fmt.Fprintln(w, "PACKAGE\tSKILL\tDESCRIPTION")
		for _, pkg := range packages {
			fmt.Fprintf(w, "%s\t%s\t%s\n", pkg.ID, pkg.Name, truncateDesc(pkg.Description, 40))
		}
	} else {
		fmt.Fprintln(w, "PACKAGE\tDESCRIPTION\tVERSION")
		for _, pkg := range packages {
			fmt.Fprintf(w, "%s\t%s\t%s\n", pkg.ID, truncateDesc(pkg.Description, 50), pkg.Version)
		}
	}
	w.Flush()
	fmt.Println("\nInstall with:\n  ccp install <package>                      # Interactive selection\n  ccp install <package> skills/<skill-name>  # Install specific skill")
	return nil
}

func truncateDesc(s string, maxLen int) string {
	if len(s) > maxLen {
		return s[:maxLen-3] + "..."
	}
	return s
}

func runSourceInstall(_ *cobra.Command, args []string) error {
	if len(args) == 0 {
		if sourceInstallLink != "" {
			return fmt.Errorf("--link needs a package to install; it does not apply to syncing ccp.toml")
		}
		if sourceInstallClone {
			return fmt.Errorf("--clone needs a package and items; it does not apply to syncing ccp.toml")
		}
		return runSourceSync()
	}

	sourceID, items := args[0], args[1:]
	addIdentifier, urlRef, skillPath := sourceID, "", ""
	if repoURL, ref, sub := source.ParseGitWebURL(sourceID); sub != "" {
		addIdentifier, urlRef, skillPath = repoURL, ref, sub
		sourceID = generateSourceID(repoURL, repoURL)
	}

	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	linkProfile, err := resolveLinkProfile(paths)
	if err != nil {
		return err
	}
	registry, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		return err
	}

	src, err := registry.GetSource(sourceID)
	if err != nil {
		fmt.Printf("Source not found, adding: %s\n", addIdentifier)
		if addErr := addSourceForInstall(addIdentifier, urlRef, paths, registry); addErr != nil {
			return fmt.Errorf("failed to add source: %w", addErr)
		}
		resolvedID := generateSourceID(addIdentifier, addIdentifier)
		if src, err = registry.GetSource(resolvedID); err != nil {
			return fmt.Errorf("source not found after add: %s", addIdentifier)
		}
		sourceID = resolvedID
	}

	installer := source.NewInstaller(paths, registry)
	mode := source.Shadow
	if sourceInstallClone {
		mode = source.Clone
	}

	if skillPath != "" {
		relDir := skillPath
		if strings.EqualFold(path.Base(relDir), "SKILL.md") {
			relDir = path.Dir(relDir)
		}
		item, instErr := installer.InstallPath(sourceID, relDir, mode)
		if instErr != nil {
			return instErr
		}
		if err := registry.Save(); err != nil {
			return err
		}
		fmt.Printf("Installed %s from %s%s\n", item, sourceID, cloneNote())
		return linkInstalled(paths, linkProfile, []string{item})
	}

	available := installer.DiscoverItems(src.Path)
	if sourceInstallAll {
		items = available
	}
	if len(items) == 0 && !sourceInstallAll {
		sourceInstallInteractive = true
	}
	if sourceInstallInteractive && len(items) == 0 {
		selected, cancelled, err := pickSourceItems("Select items to install", available)
		if err != nil || cancelled {
			return err
		}
		items = selected
	}
	if len(items) == 0 {
		if len(available) == 0 {
			return fmt.Errorf("no items found in source")
		}
		fmt.Println("Available items:")
		for _, item := range available {
			fmt.Printf("  - %s\n", item)
		}
		fmt.Printf("\nInstall with: ccp install %s <item>\nOr use: ccp install %s -i (interactive)\n", sourceID, sourceID)
		return nil
	}

	installed, err := installer.Install(sourceID, items, mode)
	if saveErr := registry.Save(); saveErr != nil {
		return saveErr
	}
	if err != nil {
		if len(installed) > 0 {
			fmt.Printf("Installed %d items before the failure: %s\n", len(installed), strings.Join(installed, ", "))
		}
		return err
	}
	fmt.Printf("Installed %d items from %s%s:\n", len(installed), sourceID, cloneNote())
	for _, item := range installed {
		fmt.Printf("  - %s\n", item)
	}
	return linkInstalled(paths, linkProfile, installed)
}

func pickSourceItems(title string, available []string) ([]string, bool, error) {
	if len(available) == 0 {
		return nil, false, fmt.Errorf("no items found in source")
	}
	pickerItems := make([]picker.Item, len(available))
	for i, item := range available {
		pickerItems[i] = picker.Item{ID: item, Label: item}
	}
	selected, err := picker.Run(title, pickerItems)
	if err != nil {
		return nil, false, fmt.Errorf("selection failed: %w", err)
	}
	if len(selected) == 0 {
		fmt.Println("Cancelled")
		return nil, true, nil
	}
	return selected, false, nil
}

func cloneNote() string {
	if sourceInstallClone {
		return " as local items"
	}
	return ""
}

func resolveLinkProfile(paths *config.Paths) (string, error) {
	if sourceInstallLink == "" {
		return "", nil
	}
	mgr := profile.NewManager(paths)
	if sourceInstallLink == activeProfileMarker {
		active, err := mgr.GetActive()
		if err != nil {
			return "", fmt.Errorf("failed to get active profile: %w", err)
		}
		if active == nil {
			return "", fmt.Errorf("no active profile: use --link <profile>")
		}
		return active.Name, nil
	}
	if !mgr.Exists(sourceInstallLink) {
		return "", fmt.Errorf("--link: profile not found: %s", sourceInstallLink)
	}
	return sourceInstallLink, nil
}

func linkInstalled(paths *config.Paths, profileName string, items []string) error {
	if profileName == "" {
		fmt.Println("\nLink to profile with:")
		for _, item := range items {
			fmt.Printf("  ccp link <profile> %s\n", item)
		}
		fmt.Println("(or pass --link <profile> to install and link in one step; '.' is the active profile)")
		return nil
	}
	mgr := profile.NewManager(paths)
	for _, item := range items {
		itemType, itemName, ok := strings.Cut(item, "/")
		if !ok {
			return fmt.Errorf("cannot link %s: expected type/name", item)
		}
		if err := mgr.LinkHubItem(profileName, config.HubItemType(itemType), itemName); err != nil {
			return fmt.Errorf("failed to link %s to profile %s: %w", item, profileName, err)
		}
		fmt.Printf("Linked %s to profile %s\n", item, profileName)
	}
	return nil
}

func addSourceForInstall(identifier, refOverride string, paths *config.Paths, registry *source.Registry) error {
	sourceID, existed, err := resolveAndAddSource(context.Background(), identifier, refOverride, "", paths, registry)
	if err != nil {
		return err
	}
	if !existed {
		fmt.Printf("Added source: %s\n", sourceID)
	}
	return nil
}

func runSourceSync() error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	registry, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		return err
	}
	sources := registry.ListSources()
	if len(sources) == 0 {
		fmt.Println("No sources in registry. Add sources with: ccp install <owner/repo>")
		return nil
	}
	fmt.Printf("Syncing %d sources from registry...\n\n", len(sources))
	installer := source.NewInstaller(paths, registry)
	ctx := context.Background()
	totalCloned, totalInstalled := 0, 0
	for _, entry := range sources {
		fmt.Printf("Source: %s\n", entry.ID)
		sourceDir := paths.SourceDir(entry.ID)
		if _, err := os.Stat(sourceDir); os.IsNotExist(err) {
			provider := source.GetProvider(entry.Source.Provider)
			if provider == nil {
				fmt.Printf("  ⚠ Unknown provider: %s, skipping\n", entry.Source.Provider)
				continue
			}
			fmt.Printf("  Cloning from %s...\n", entry.Source.URL)
			if err := provider.Fetch(ctx, entry.Source.URL, sourceDir, source.FetchOptions{Ref: entry.Source.Ref}); err != nil {
				fmt.Printf("  ⚠ Clone failed: %v\n", err)
				continue
			}
			src := entry.Source
			src.Path = sourceDir
			registry.UpdateSource(entry.ID, src)
			totalCloned++
			fmt.Println("  ✓ Cloned")
		} else {
			fmt.Println("  ✓ Source exists")
		}
		if err := checkoutLockedCommit(ctx, installer, entry, sourceDir); err != nil {
			fmt.Printf("  ⚠ %v\n", err)
		}
		if len(entry.Source.Installed) > 0 {
			var missing []string
			for _, item := range entry.Source.Installed {
				if !strings.Contains(item, "/") {
					continue
				}
				if _, err := os.Stat(paths.HubDir + "/" + item); os.IsNotExist(err) {
					missing = append(missing, item)
				}
			}
			if len(missing) > 0 {
				fmt.Printf("  Installing %d missing items...\n", len(missing))
				for _, item := range missing {
					if _, err := installer.Install(entry.ID, []string{item}, source.Shadow); err != nil {
						fmt.Printf("    ⚠ %s: %v\n", item, err)
						continue
					}
					fmt.Printf("    + %s\n", item)
					totalInstalled++
				}
			} else {
				fmt.Printf("  ✓ All %d items present\n", len(entry.Source.Installed))
			}
		}
		fmt.Println()
	}
	if err := registry.Save(); err != nil {
		return err
	}
	fmt.Printf("Sync complete: %d sources cloned, %d items installed\n", totalCloned, totalInstalled)
	return nil
}

func checkoutLockedCommit(ctx context.Context, installer *source.Installer, entry source.SourceEntry, sourceDir string) error {
	git, ok := source.GetProvider(entry.Source.Provider).(*source.GitProvider)
	if !ok || entry.Source.Commit == "" {
		return nil
	}
	if !source.ValidCommit(entry.Source.Commit) {
		return fmt.Errorf("ccp.toml commit %q is not a full commit id: ignored", entry.Source.Commit)
	}
	head := git.GetCommit(sourceDir)
	if head == "" || head == entry.Source.Commit {
		return nil
	}
	edits, err := installer.LocalEdits(entry.ID)
	if err != nil {
		return err
	}
	if len(edits) > 0 {
		return fmt.Errorf("not moved to locked commit %s: local edits in %s", shortenSHA(entry.Source.Commit), strings.Join(edits, ", "))
	}
	if err := git.CheckoutCommit(ctx, sourceDir, entry.Source.Commit); err != nil {
		return fmt.Errorf("could not move to locked commit %s, still at %s: %v", shortenSHA(entry.Source.Commit), shortenSHA(head), err)
	}
	fmt.Printf("  ✓ At locked commit %s\n", shortenSHA(entry.Source.Commit))
	return nil
}

func runSourceList(_ *cobra.Command, _ []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	registry, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		return err
	}
	entries := registry.ListSources()
	if len(entries) == 0 {
		if sourceListJSON {
			fmt.Println("[]")
			return nil
		}
		fmt.Println("No sources installed\n\nAdd a source with:\n  ccp source add <package>\n  ccp source find <query>")
		return nil
	}
	if sourceListJSON {
		type sourceJSON struct {
			ID           string   `json:"id"`
			Provider     string   `json:"provider"`
			URL          string   `json:"url"`
			Ref          string   `json:"ref,omitempty"`
			Commit       string   `json:"commit,omitempty"`
			Installed    []string `json:"installed"`
			InstalledCnt int      `json:"installed_count"`
		}
		var output []sourceJSON
		for _, entry := range entries {
			output = append(output, sourceJSON{
				ID: entry.ID, Provider: entry.Source.Provider, URL: entry.Source.URL,
				Ref: entry.Source.Ref, Commit: entry.Source.Commit,
				Installed: entry.Source.Installed, InstalledCnt: len(entry.Source.Installed),
			})
		}
		return encodeJSONStdout(output)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SOURCE\tPROVIDER\tINSTALLED\tCOMMIT")
	for _, entry := range entries {
		fmt.Fprintf(w, "%s\t%s\t%d items\t%s\n", entry.ID, entry.Source.Provider, len(entry.Source.Installed), shortenSHA(entry.Source.Commit))
	}
	w.Flush()
	return nil
}

func runSourceRemove(_ *cobra.Command, args []string) error {
	sourceID := args[0]
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	registry, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		return err
	}
	using, err := source.ProjectsUsing(paths, sourceID)
	if err != nil {
		return err
	}
	if len(using) > 0 {
		fmt.Printf("The clone of %s is linked by %d project(s):\n", sourceID, len(using))
		for _, root := range using {
			fmt.Printf("  - %s\n", root)
		}
		return fmt.Errorf("not removed: run 'ccp project remove <items>' in each project first")
	}
	src, err := registry.GetSource(sourceID)
	if err != nil {
		return err
	}
	if len(src.Installed) > 0 && !sourceRemoveForce {
		fmt.Printf("Source has %d installed items:\n", len(src.Installed))
		for _, item := range src.Installed {
			fmt.Printf("  - %s\n", item)
		}
		fmt.Println("\nUse --force to also remove installed items, or uninstall them first")
		return nil
	}
	if sourceRemoveForce && len(src.Installed) > 0 {
		if err := source.NewInstaller(paths, registry).Uninstall(src.Installed); err != nil {
			return err
		}
		fmt.Printf("Removed %d installed items\n", len(src.Installed))
	}
	if err := os.RemoveAll(src.Path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove source directory: %w", err)
	}
	if err := registry.RemoveSource(sourceID); err != nil {
		return err
	}
	if err := registry.Save(); err != nil {
		return err
	}
	fmt.Printf("Removed source: %s\n", sourceID)
	return nil
}

func runSourceUpdate(_ *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	registry, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		return err
	}
	ctx := context.Background()
	toUpdate := registry.ListSources()
	if len(args) > 0 {
		src, err := registry.GetSource(args[0])
		if err != nil {
			return err
		}
		toUpdate = []source.SourceEntry{{ID: args[0], Source: *src}}
	}
	if len(toUpdate) == 0 {
		fmt.Println("No sources to update")
		return nil
	}

	installer := source.NewInstaller(paths, registry)
	updated, blocked, behindCount := 0, 0, 0
	for _, entry := range toUpdate {
		provider := source.GetProvider(entry.Source.Provider)
		if provider == nil {
			fmt.Printf("  %s: unknown provider %s\n", entry.ID, entry.Source.Provider)
			continue
		}
		fmt.Printf("Updating %s...\n", entry.ID)
		dirty, err := installer.LocalEdits(entry.ID)
		if err != nil {
			fmt.Printf("  %s: %v\n", entry.ID, err)
			blocked++
			continue
		}
		if len(dirty) > 0 {
			printDirtySource(entry.ID, entry.Source.Path, dirty, true)
			blocked++
			continue
		}
		result, err := provider.Update(ctx, entry.Source.Path, source.UpdateOptions{Ref: entry.Source.Ref, URL: entry.Source.URL})
		if err != nil {
			fmt.Printf("  %s: %v\n", entry.ID, err)
			continue
		}
		if result.Updated {
			src := entry.Source
			src.Commit = result.NewCommit
			registry.UpdateSource(entry.ID, src)
			fmt.Printf("  %s: updated %s -> %s\n", entry.ID, shortenSHA(result.OldCommit), shortenSHA(result.NewCommit))
			updated++
		} else {
			fmt.Printf("  %s: already up to date\n", entry.ID)
		}
		relinked, behind, err := installer.FollowUpdate(entry.ID)
		for _, item := range relinked {
			fmt.Printf("  %s: relinked %s (moved in the source)\n", entry.ID, item)
		}
		if err != nil {
			fmt.Printf("  %s: %v\n", entry.ID, err)
		}
		if len(behind) > 0 {
			printBehind(entry.ID, behind)
			behindCount += len(behind)
		}
	}

	if updated > 0 {
		if err := registry.Save(); err != nil {
			return err
		}
		fmt.Printf("\n%d of %d sources had updates\n", updated, len(toUpdate))
	} else if blocked == 0 {
		fmt.Printf("\nAll %d sources up to date\n", len(toUpdate))
	}
	if behindCount > 0 {
		fmt.Printf("WARN: %d installed item(s) do not follow their source (listed above)\n", behindCount)
	}
	if blocked > 0 {
		return fmt.Errorf("%d source(s) not updated", blocked)
	}
	return nil
}

func printDirtySource(id, repoPath string, dirty []string, showCloneHint bool) {
	fmt.Printf("  %s: not updated, local edits would be lost:\n", id)
	for _, f := range dirty {
		fmt.Printf("    %s\n", f)
	}
	if showCloneHint {
		fmt.Printf("  → keep them: ccp install %s <item> --clone\n", id)
	}
	fmt.Printf("  → discard them: git -C %s checkout . && git -C %s clean -fd\n", repoPath, repoPath)
}

func printBehind(sourceID string, behind []source.Behind) {
	fmt.Printf("  %s: not reached by the update:\n", sourceID)
	for _, b := range behind {
		switch {
		case b.Gone:
			fmt.Printf("    %s: gone from the source (its shadow is broken)\n      → install it again by its new path, or drop it from installed in ccp.toml and run: ccp hub remove %s\n", b.Item, b.Item)
		case b.State == source.ItemMissing:
			fmt.Printf("    %s: not in the hub\n      → recreate it as a shadow: ccp install\n", b.Item)
		case b.State == source.ItemCopySame:
			fmt.Printf("    %s: a copy, not a shadow (same as the source)\n      → make it a shadow: ccp doctor --fix\n", b.Item)
		case b.State == source.ItemCopyDiffers:
			fmt.Printf("    %s: a copy, not a shadow (a local edit or an older version)\n      → take the source: ccp hub remove %s && ccp install\n      → keep it as yours: ccp install %s %s --clone\n", b.Item, b.Item, sourceID, b.Item)
		case b.State == source.ItemUnresolved:
			fmt.Printf("    %s: a copy whose path is gone from the source\n      → keep it as yours: ccp install %s %s --clone\n", b.Item, sourceID, b.Item)
		case b.State == source.ItemForeignLink:
			fmt.Printf("    %s: a link outside sources/ (yours)\n      → keep it as yours: ccp install %s %s --clone\n", b.Item, sourceID, b.Item)
		}
	}
}
