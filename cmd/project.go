package cmd

import (
	"context"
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
	"github.com/samhvw8/claude-code-profile/internal/source"
)

const excludeProjectHeader = "# ccp: machine-local project links (ccp project install --link)"

// projectHubItemTypes are the hub types valid for project commands (excludes settings-templates).
var projectHubItemTypes = []config.HubItemType{
	config.HubSkills, config.HubAgents, config.HubHooks, config.HubRules, config.HubCommands,
}

var (
	projectDirFlag            string
	projectAddInteractive     bool
	projectInstallAll         bool
	projectInstallInteractive bool
	projectInstallLink        bool
)

var projectCmd = &cobra.Command{
	Use:     "project",
	Aliases: []string{"proj"},
	Short:   "Copy or link items into the current project's .claude/ directory",
	Long: `Copy hub items into or manage them within the current project's .claude/ directory.

Copies (project add, project install) are local to the project and can be committed.
Links (project install --link) are for this machine only: they point into the source
clones in ~/.ccp/sources, the project's own ccp.toml and ccp.lock record them, and
.git/info/exclude keeps all of it out of git. 'ccp project install' with no
arguments recreates them; 'ccp project update' updates them.`,
}

var projectAddCmd = &cobra.Command{
	Use:   "add [type/name...]",
	Short: "Copy hub items into the project's .claude/ directory",
	Long: `Copy hub items from the ccp hub into the current project's .claude/ directory.

Items are copied (not symlinked), so they become local to the project.

Examples:
  ccp project add skills/coding agents/reviewer   # Copy specific items
  ccp project add -i                               # Interactive picker
  ccp project add --dir /path/to/project skills/x  # Specify project root`,
	Args:              cobra.ArbitraryArgs,
	ValidArgsFunction: completeProjectAddArgs,
	RunE:              runProjectAdd,
}

var projectListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls", "l"},
	Short:   "List items in the project's .claude/ directory",
	Long: `Scan the current project's .claude/ directory and list items by type.
A linked item shows its source, or "broken link" when its clone is gone.

Examples:
  ccp project list
  ccp project list --dir /path/to/project`,
	RunE: runProjectList,
}

var projectRemoveCmd = &cobra.Command{
	Use:     "remove [type/name...]",
	Aliases: []string{"rm"},
	Short:   "Remove hub items from the project's .claude/ directory",
	Long: `Remove items from the current project's .claude/ directory.
A linked item loses only its link (the clone stays) and leaves the project's ccp.toml.

Examples:
  ccp project remove skills/coding
  ccp project remove skills/coding agents/reviewer`,
	Args:              cobra.MinimumNArgs(1),
	ValidArgsFunction: completeProjectRemoveArgs,
	RunE:              runProjectRemove,
}

var projectInstallCmd = &cobra.Command{
	Use:     "install [source] [items...]",
	Aliases: []string{"i"},
	Short:   "Copy or link items from a source into the project",
	Long: `Install items from a source (GitHub repo or skills.sh) into the project's .claude/ directory.

If the source is not already added, it will be added automatically.
If no items are specified, interactive selection is shown.

Items are copied (not symlinked), so they become local to the project.
Settings-templates are excluded from project installs.

With --link, items are linked instead: absolute symlinks into the source clone
in ~/.ccp/sources, so 'ccp project update' (or 'ccp source update') updates them.
The source and items go into the project's own ccp.toml (its commit into
ccp.lock), not into ~/.ccp/ccp.toml, and ccp adds both files and the links to
.git/info/exclude: they are for this machine only. A real file or directory in
the way is never replaced.

With no arguments, it replays the project's ccp.toml: clones missing sources,
moves each clone to the project's locked commit, and recreates missing links.

Examples:
  ccp project install remorses/playwriter              # Interactive selection
  ccp project install owner/repo skills/my-skill       # Specific item
  ccp project install owner/repo --all                 # All items
  ccp project install owner/repo --dir /path/to/proj   # Specify project root
  ccp project install owner/repo skills/x --link       # Link, recorded in the project's ccp.toml
  ccp project install                                  # Recreate the links in the project's ccp.toml`,
	Args:              cobra.ArbitraryArgs,
	ValidArgsFunction: completeProjectInstallArgs,
	RunE:              runProjectInstall,
}

var projectUpdateCmd = &cobra.Command{
	Use:   "update [source]",
	Short: "Update the sources in the project's ccp.toml",
	Long: `Update the sources that the project's ccp.toml lists (see 'ccp project install --link')
and move the project's ccp.lock forward. The links in .claude/ follow the clone.

A source that ~/.ccp/ccp.toml also lists is updated with 'ccp source update';
here its project lock only takes the clone's current commit. A clone with local
edits is not updated, as with 'ccp source update'.

Examples:
  ccp project update
  ccp project update owner/repo`,
	Args: cobra.MaximumNArgs(1),
	RunE: runProjectUpdate,
}

func init() {
	projectCmd.PersistentFlags().StringVar(&projectDirFlag, "dir", "", "Project root directory (default: git root or cwd)")
	projectAddCmd.Flags().BoolVarP(&projectAddInteractive, "interactive", "i", false, "Interactive picker for hub items")
	projectInstallCmd.Flags().BoolVarP(&projectInstallAll, "all", "a", false, "Install all available items")
	projectInstallCmd.Flags().BoolVarP(&projectInstallInteractive, "interactive", "i", false, "Interactive item selection")
	projectInstallCmd.Flags().BoolVarP(&projectInstallLink, "link", "l", false, "Link items from the source clone instead of copying, recorded in the project's ccp.toml")
	projectCmd.AddCommand(projectAddCmd, projectListCmd, projectRemoveCmd, projectInstallCmd, projectUpdateCmd)
	rootCmd.AddCommand(projectCmd)
}

func findProjectClaudeDir(dirFlag string) (string, error) {
	if dirFlag != "" {
		return filepath.Join(dirFlag, ".claude"), nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("failed to get working directory: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return filepath.Join(dir, ".claude"), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			cwd, err := os.Getwd()
			if err != nil {
				return "", fmt.Errorf("failed to get working directory: %w", err)
			}
			return filepath.Join(cwd, ".claude"), nil
		}
		dir = parent
	}
}

func findProjectRoot(dirFlag string) (string, error) {
	claudeDir, err := findProjectClaudeDir(dirFlag)
	if err != nil {
		return "", err
	}
	return filepath.Dir(claudeDir), nil
}

func isValidProjectHubType(t config.HubItemType) bool {
	return slices.Contains(projectHubItemTypes, t)
}

func projectAllowedTypes() map[string]bool {
	m := make(map[string]bool, len(projectHubItemTypes))
	for _, t := range projectHubItemTypes {
		m[string(t)] = true
	}
	return m
}

func parseItemRef(ref string) (config.HubItemType, string, error) {
	parts := strings.SplitN(ref, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("invalid item format: %s (expected type/name)", ref)
	}
	itemType := config.HubItemType(parts[0])
	if !isValidProjectHubType(itemType) {
		return "", "", fmt.Errorf("invalid item type: %s (valid: skills, agents, hooks, rules, commands)", parts[0])
	}
	return itemType, parts[1], nil
}

func sortedSources(r *source.Registry) []source.SourceEntry {
	entries := r.ListSources()
	slices.SortFunc(entries, func(a, b source.SourceEntry) int { return strings.Compare(a.ID, b.ID) })
	return entries
}

func runProjectAdd(_ *cobra.Command, args []string) error {
	if !projectAddInteractive && len(args) == 0 {
		return fmt.Errorf("specify items to add (type/name) or use -i for interactive mode")
	}
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	claudeDir, err := findProjectClaudeDir(projectDirFlag)
	if err != nil {
		return err
	}
	if projectAddInteractive {
		return runProjectAddInteractive(paths, claudeDir)
	}
	return runProjectAddDirect(paths, claudeDir, args)
}

func runProjectAddDirect(paths *config.Paths, claudeDir string, args []string) error {
	for _, ref := range args {
		itemType, itemName, err := parseItemRef(ref)
		if err != nil {
			return err
		}
		srcPath := filepath.Join(paths.HubDir, string(itemType), itemName)
		if _, err := os.Stat(srcPath); err != nil {
			return fmt.Errorf("hub item not found: %s/%s", itemType, itemName)
		}
		dstPath := filepath.Join(claudeDir, string(itemType), itemName)
		if _, err := os.Stat(dstPath); err == nil {
			fmt.Printf("Warning: overwriting existing %s/%s\n", itemType, itemName)
			if err := os.RemoveAll(dstPath); err != nil {
				return fmt.Errorf("failed to remove existing item: %w", err)
			}
		}
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			return fmt.Errorf("failed to create directory: %w", err)
		}
		if err := source.CopyTree(srcPath, dstPath); err != nil {
			return fmt.Errorf("failed to copy %s/%s: %w", itemType, itemName, err)
		}
		fmt.Printf("Added %s/%s to %s\n", itemType, itemName, claudeDir)
	}
	return nil
}

func runProjectAddInteractive(paths *config.Paths, claudeDir string) error {
	h, err := hub.NewScanner().Scan(paths.HubDir)
	if err != nil {
		return fmt.Errorf("failed to scan hub: %w", err)
	}
	tabs := buildHubTabs(h, projectHubItemTypes, nil, false)
	selections, err := pickHubTabs(tabs, fmt.Sprintf("Select hub items to copy into %s\n\n", claudeDir), "No hub items available to add")
	if err != nil || selections == nil {
		return err
	}
	copied := 0
	for _, itemType := range projectHubItemTypes {
		for _, name := range selections[string(itemType)] {
			srcPath := filepath.Join(paths.HubDir, string(itemType), name)
			dstPath := filepath.Join(claudeDir, string(itemType), name)
			if _, err := os.Stat(dstPath); err == nil {
				fmt.Printf("Warning: overwriting existing %s/%s\n", itemType, name)
				if err := os.RemoveAll(dstPath); err != nil {
					return fmt.Errorf("failed to remove existing item: %w", err)
				}
			}
			if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
				return fmt.Errorf("failed to create directory: %w", err)
			}
			if err := source.CopyTree(srcPath, dstPath); err != nil {
				return fmt.Errorf("failed to copy %s/%s: %w", itemType, name, err)
			}
			fmt.Printf("Added %s/%s to %s\n", itemType, name, claudeDir)
			copied++
		}
	}
	if copied == 0 {
		fmt.Println("No items selected")
	}
	return nil
}

func runProjectList(_ *cobra.Command, _ []string) error {
	claudeDir, err := findProjectClaudeDir(projectDirFlag)
	if err != nil {
		return err
	}
	if _, err := os.Stat(claudeDir); err != nil {
		fmt.Printf("No .claude/ directory found at %s\n", claudeDir)
		return nil
	}
	h, err := hub.NewScanner().ScanSource(claudeDir)
	if err != nil {
		return fmt.Errorf("failed to scan %s: %w", claudeDir, err)
	}
	links := map[string]string{}
	if paths, err := config.ResolvePaths(); err == nil {
		project, err := source.LoadProjectRegistry(filepath.Dir(claudeDir), paths)
		if err != nil {
			fmt.Printf("WARN: links not marked: %v\n", err)
			project = source.NewRegistry(paths.CcpDir)
		}
		for _, entry := range project.ListSources() {
			for _, item := range entry.Source.Installed {
				links[item] = entry.ID
			}
		}
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, itemType := range projectHubItemTypes {
		items := h.GetItems(itemType)
		if len(items) == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s:\n", itemType)
		for _, item := range items {
			typeIndicator := "file"
			if item.IsDir {
				typeIndicator = "dir"
			}
			name := item.Name
			id, ok := links[string(itemType)+"/"+name]
			if !ok {
				if dir, _, cut := strings.Cut(name, "/"); cut {
					name = dir
					id, ok = links[string(itemType)+"/"+name]
				}
			}
			if ok {
				if _, err := os.Stat(filepath.Join(claudeDir, string(itemType), name)); err != nil {
					typeIndicator = "broken link: " + id + ", run: ccp project install"
				} else {
					typeIndicator += ", link: " + id
				}
			}
			fmt.Fprintf(w, "  %s\t(%s)\n", item.Name, typeIndicator)
		}
	}
	w.Flush()
	if h.ItemCount() == 0 {
		fmt.Printf("No hub items in %s\n", claudeDir)
	}
	return nil
}

func runProjectRemove(_ *cobra.Command, args []string) error {
	claudeDir, err := findProjectClaudeDir(projectDirFlag)
	if err != nil {
		return err
	}
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	project, err := source.LoadProjectRegistry(filepath.Dir(claudeDir), paths)
	if err != nil {
		return err
	}
	forgot := false
	defer func() {
		if forgot {
			if err := project.Save(); err != nil {
				fmt.Printf("WARN: could not update %s: %v\n", filepath.Join(filepath.Dir(claudeDir), source.ProjectFile), err)
			}
		}
	}()
	for _, ref := range args {
		itemType, itemName, err := parseItemRef(ref)
		if err != nil {
			return err
		}
		itemPath := filepath.Join(claudeDir, string(itemType), itemName)
		if _, err := os.Lstat(itemPath); err != nil {
			return fmt.Errorf("item not found: %s/%s in %s", itemType, itemName, claudeDir)
		}
		if err := os.RemoveAll(itemPath); err != nil {
			return fmt.Errorf("failed to remove %s/%s: %w", itemType, itemName, err)
		}
		fmt.Printf("Removed %s/%s from %s\n", itemType, itemName, claudeDir)
		item := string(itemType) + "/" + itemName
		if entry := project.FindSourceByItem(item); entry != nil {
			if err := project.RemoveInstalled(entry.ID, item); err != nil {
				return err
			}
			forgot = true
		}
	}
	return nil
}

func runProjectInstall(_ *cobra.Command, args []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	claudeDir, err := findProjectClaudeDir(projectDirFlag)
	if err != nil {
		return err
	}
	root := filepath.Dir(claudeDir)
	if len(args) == 0 {
		return runProjectSync(paths, root)
	}

	sourceID, items := args[0], args[1:]
	registry, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		return err
	}
	var project *source.Registry
	if projectInstallLink {
		project, err = source.LoadProjectRegistry(root, paths)
		if err != nil {
			return err
		}
		if project.ProjectFileForeign() {
			return fmt.Errorf("%s was not written by ccp: --link keeps its sources in that file, so move it away first", filepath.Join(root, source.ProjectFile))
		}
		if !project.HasSource(sourceID) {
			if sourceID, err = addProjectSource(sourceID, paths, project, registry); err != nil {
				return err
			}
			if err := excludeProjectLinks(root, project); err != nil {
				fmt.Printf("WARN: could not update .git/info/exclude: %v\n", err)
			}
		}
		registry = project
	} else if !registry.HasSource(sourceID) {
		fmt.Printf("Source not found, adding: %s\n", sourceID)
		if addErr := addSourceForInstall(sourceID, "", paths, registry); addErr != nil {
			return fmt.Errorf("failed to add source: %w", addErr)
		}
		resolvedID := generateSourceID(sourceID, sourceID)
		if !registry.HasSource(resolvedID) {
			return fmt.Errorf("source not found after add: %s", sourceID)
		}
		sourceID = resolvedID
	}

	installer := source.NewInstaller(paths, registry)
	allowed := projectAllowedTypes()
	var available []string
	for _, item := range installer.DiscoverItems(paths.SourceDir(sourceID)) {
		if parts := strings.SplitN(item, "/", 2); len(parts) == 2 && allowed[parts[0]] {
			available = append(available, item)
		}
	}
	if projectInstallAll {
		items = available
	}
	if len(items) == 0 && !projectInstallAll {
		projectInstallInteractive = true
	}
	if projectInstallInteractive && len(items) == 0 {
		selected, cancelled, err := pickSourceItems("Select items to install into project", available)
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
		fmt.Printf("\nInstall with: ccp project install %s <item>\nOr use: ccp project install %s -i (interactive)\n", sourceID, sourceID)
		return nil
	}
	if project != nil {
		return linkProjectItems(paths, root, project, sourceID, items)
	}
	installed, err := installer.InstallToDir(sourceID, items, claudeDir, allowed)
	if err != nil {
		return err
	}
	fmt.Printf("Installed %d item(s) into %s:\n", len(installed), claudeDir)
	for _, item := range installed {
		fmt.Printf("  - %s\n", item)
	}
	return nil
}

func completeProjectInstallArgs(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	paths, err := config.ResolvePaths()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	registry, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	if len(args) == 0 {
		var ids []string
		for _, entry := range registry.ListSources() {
			if strings.HasPrefix(entry.ID, toComplete) {
				ids = append(ids, entry.ID)
			}
		}
		return ids, cobra.ShellCompDirectiveNoFileComp
	}
	if len(args) == 1 {
		if _, err = registry.GetSource(args[0]); err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		allowed := projectAllowedTypes()
		var items []string
		for _, item := range source.NewInstaller(paths, registry).DiscoverItems(paths.SourceDir(args[0])) {
			if parts := strings.SplitN(item, "/", 2); len(parts) == 2 && allowed[parts[0]] && strings.HasPrefix(item, toComplete) {
				items = append(items, item)
			}
		}
		return items, cobra.ShellCompDirectiveNoFileComp
	}
	return nil, cobra.ShellCompDirectiveNoFileComp
}

func addProjectSource(sourceID string, paths *config.Paths, project, global *source.Registry) (string, error) {
	if g, err := global.GetSource(sourceID); err == nil {
		src := *g
		src.Path = paths.SourceDir(sourceID)
		src.Installed = nil
		if err := project.AddSource(sourceID, src); err != nil {
			return "", err
		}
		return sourceID, nil
	}
	fmt.Printf("Source not in the project, adding: %s\n", sourceID)
	if err := addSourceForInstall(sourceID, "", paths, project); err != nil {
		return "", fmt.Errorf("failed to add source: %w", err)
	}
	resolvedID := generateSourceID(sourceID, sourceID)
	if !project.HasSource(resolvedID) {
		return "", fmt.Errorf("source not found after add: %s", sourceID)
	}
	return resolvedID, nil
}

func reusableClone(sourceDir, url, providerType string) (bool, error) {
	if _, err := os.Stat(sourceDir); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if providerType != "git" {
		return true, nil
	}
	if _, err := os.Stat(filepath.Join(sourceDir, ".git")); err != nil {
		return false, fmt.Errorf("%s exists but is not a git clone of %s: move it away first", sourceDir, url)
	}
	out, err := exec.Command("git", "-C", sourceDir, "remote", "get-url", "origin").Output()
	if err != nil {
		return false, fmt.Errorf("%s is a git clone without an origin: move it away first", sourceDir)
	}
	if normalizeOrigin(string(out)) != normalizeOrigin(url) {
		return false, fmt.Errorf("%s is a clone of %s, not %s: move it away first", sourceDir, strings.TrimSpace(string(out)), url)
	}
	return true, nil
}

func normalizeOrigin(u string) string {
	u = strings.ToLower(strings.TrimSpace(u))
	for _, scheme := range []string{"https://", "http://", "ssh://", "git://"} {
		u = strings.TrimPrefix(u, scheme)
	}
	if at := strings.Index(u, "@"); at >= 0 && at < strings.IndexAny(u+"/", "/:") {
		u = u[at+1:]
	}
	if host, path, ok := strings.Cut(u, ":"); ok && !strings.Contains(host, "/") {
		u = host + "/" + path
	}
	return strings.TrimSuffix(strings.TrimSuffix(u, "/"), ".git")
}

func linkProjectItems(paths *config.Paths, root string, project *source.Registry, sourceID string, items []string) error {
	installer := source.NewInstaller(paths, project)
	claudeDir := filepath.Join(root, ".claude")
	linked, linkErr := installer.LinkToDir(sourceID, items, claudeDir, projectAllowedTypes())
	for _, item := range linked {
		project.AddInstalled(sourceID, item)
	}
	if len(linked) > 0 || project.HasSource(sourceID) {
		if err := project.Save(); err != nil {
			return err
		}
		if err := excludeProjectLinks(root, project); err != nil {
			fmt.Printf("WARN: could not update .git/info/exclude: %v\n", err)
		}
		if err := source.RecordProject(paths, root); err != nil {
			fmt.Printf("WARN: could not record the project in ~/.ccp/state: %v\n", err)
		}
	}
	if len(linked) > 0 {
		fmt.Printf("Linked %d item(s) into %s:\n", len(linked), claudeDir)
		for _, item := range linked {
			fmt.Printf("  - %s → %s\n", item, sourceID)
		}
		fmt.Printf("Recorded in %s\n", filepath.Join(root, source.ProjectFile))
	}
	return linkErr
}

func runProjectSync(paths *config.Paths, root string) error {
	project, err := source.LoadProjectRegistry(root, paths)
	if err != nil {
		return err
	}
	if project.SourceCount() == 0 {
		fmt.Printf("No sources in %s.\nLink one with: ccp project install <owner/repo> <type/name> --link\n", filepath.Join(root, source.ProjectFile))
		return nil
	}
	global, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		return err
	}
	installer := source.NewInstaller(paths, project)
	claudeDir := filepath.Join(root, ".claude")
	ctx := context.Background()
	failed := 0
	for _, entry := range sortedSources(project) {
		fmt.Printf("Source: %s\n", entry.ID)
		src := entry.Source
		provider := source.GetProvider(src.Provider)
		if provider == nil {
			fmt.Printf("  ⚠ Unknown provider: %s, skipping\n", src.Provider)
			failed++
			continue
		}
		if _, err := os.Stat(src.Path); os.IsNotExist(err) {
			fmt.Printf("  Cloning from %s...\n", src.URL)
			if err := provider.Fetch(ctx, src.URL, src.Path, source.FetchOptions{Ref: src.Ref}); err != nil {
				fmt.Printf("  ⚠ Clone failed: %v\n", err)
				failed++
				continue
			}
		}
		git, isGit := provider.(*source.GitProvider)
		if g, err := global.GetSource(entry.ID); err == nil {
			if isGit && src.Commit != "" && g.Commit != "" && g.Commit != src.Commit {
				fmt.Printf("  ⚠ ~/.ccp/ccp.toml also lists this source; its lock (%s) wins over this project's (%s)\n",
					shortenSHA(g.Commit), shortenSHA(src.Commit))
			}
		} else if isGit && src.Commit != "" {
			head := git.GetCommit(src.Path)
			if err := checkoutLockedCommit(ctx, installer, entry, src.Path); err != nil {
				fmt.Printf("  ⚠ %v\n", err)
			} else if head != "" && head != src.Commit {
				fmt.Printf("  Moved the shared clone from %s: other projects linked to it see %s too\n",
					shortenSHA(head), shortenSHA(src.Commit))
			}
		}
		if isGit && src.Commit == "" {
			src.Commit = git.GetCommit(src.Path)
			project.UpdateSource(entry.ID, src)
		}
		ok := 0
		for _, item := range src.Installed {
			dst := filepath.Join(claudeDir, filepath.FromSlash(item))
			if _, err := os.Stat(dst); err == nil {
				if installer.IsShadow(dst) {
					ok++
					continue
				}
				fmt.Printf("  ⚠ %s: %s is not a ccp link, left as it is\n", item, dst)
				failed++
				continue
			}
			if err := installer.LinkInstalled(entry.ID, item, claudeDir); err != nil {
				fmt.Printf("  ⚠ %s: %v\n", item, err)
				failed++
				continue
			}
			fmt.Printf("  + %s\n", item)
			ok++
		}
		fmt.Printf("  ✓ %d of %d item(s) linked\n", ok, len(src.Installed))
	}
	if err := project.Save(); err != nil {
		return err
	}
	if err := excludeProjectLinks(root, project); err != nil {
		fmt.Printf("WARN: could not update .git/info/exclude: %v\n", err)
	}
	if err := source.RecordProject(paths, root); err != nil {
		fmt.Printf("WARN: could not record the project in ~/.ccp/state: %v\n", err)
	}
	if failed > 0 {
		return fmt.Errorf("%d project source(s) or link(s) failed (listed above)", failed)
	}
	return nil
}

func runProjectUpdate(_ *cobra.Command, args []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	root, err := findProjectRoot(projectDirFlag)
	if err != nil {
		return err
	}
	project, err := source.LoadProjectRegistry(root, paths)
	if err != nil {
		return err
	}
	global, err := source.LoadRegistry(paths.RegistryPath())
	if err != nil {
		return err
	}
	toUpdate := sortedSources(project)
	if len(args) > 0 {
		src, err := project.GetSource(args[0])
		if err != nil {
			return fmt.Errorf("%s is not in %s", args[0], filepath.Join(root, source.ProjectFile))
		}
		toUpdate = []source.SourceEntry{{ID: args[0], Source: *src}}
	}
	if len(toUpdate) == 0 {
		fmt.Printf("No sources in %s\n", filepath.Join(root, source.ProjectFile))
		return nil
	}

	installer := source.NewInstaller(paths, project)
	ctx := context.Background()
	blocked := 0
	for _, entry := range toUpdate {
		src := entry.Source
		provider := source.GetProvider(src.Provider)
		if provider == nil {
			fmt.Printf("  %s: unknown provider %s\n", entry.ID, src.Provider)
			blocked++
			continue
		}
		git, isGit := provider.(*source.GitProvider)
		if global.HasSource(entry.ID) {
			fmt.Printf("  %s: ~/.ccp/ccp.toml also lists it; update it with: ccp source update %s\n", entry.ID, entry.ID)
			if isGit {
				if head := git.GetCommit(src.Path); head != "" && head != src.Commit {
					src.Commit = head
					project.UpdateSource(entry.ID, src)
					fmt.Printf("  %s: project lock set to the clone's commit %s\n", entry.ID, shortenSHA(head))
				}
			}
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
			printDirtySource(entry.ID, src.Path, dirty, false)
			blocked++
			continue
		}
		result, err := provider.Update(ctx, src.Path, source.UpdateOptions{Ref: src.Ref, URL: src.URL})
		if err != nil {
			fmt.Printf("  %s: %v\n", entry.ID, err)
			blocked++
			continue
		}
		if result.Updated {
			src.Commit = result.NewCommit
			project.UpdateSource(entry.ID, src)
			fmt.Printf("  %s: updated %s -> %s\n", entry.ID, shortenSHA(result.OldCommit), shortenSHA(result.NewCommit))
		} else {
			fmt.Printf("  %s: already up to date\n", entry.ID)
		}
	}
	if err := project.Save(); err != nil {
		return err
	}
	if blocked > 0 {
		return fmt.Errorf("%d source(s) not updated", blocked)
	}
	return nil
}

func excludeProjectLinks(root string, project *source.Registry) error {
	prefixOut, err := exec.Command("git", "-C", root, "rev-parse", "--show-prefix").Output()
	if err != nil {
		return nil
	}
	prefix := "/" + strings.TrimSpace(string(prefixOut))
	want := []string{prefix + source.ProjectFile, prefix + "ccp.lock"}
	for _, entry := range sortedSources(project) {
		for _, item := range entry.Source.Installed {
			want = append(want, prefix+".claude/"+item)
		}
	}
	return appendGitExcludeLines(root, want, excludeProjectHeader, source.ProjectFile)
}
