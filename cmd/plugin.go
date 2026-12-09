package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/picker"
	srcpkg "github.com/samhvw8/claude-code-profile/internal/source"
)

type pluginJSON struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Keywords    []string `json:"keywords"`
}

type marketplace struct {
	Name  string `json:"name"`
	Owner struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	} `json:"owner"`
	Metadata struct {
		Description string `json:"description"`
		Version     string `json:"version"`
	} `json:"metadata"`
	Plugins []struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Version     string   `json:"version"`
		Source      string   `json:"source"`
		Tags        []string `json:"tags"`
	} `json:"plugins"`
}

var (
	pluginAddSelect    bool
	pluginUpdateAll    bool
	pluginUpdateForce  bool
	pluginUpdateDryRun bool
)

var pluginCmd = &cobra.Command{
	Use:   "plugin",
	Short: "Manage plugins (deprecated: use 'source')",
	Long: `DEPRECATED: Use 'ccp source' instead.

  ccp plugin add    →  ccp source add
  ccp plugin list   →  ccp source list
  ccp plugin update →  ccp source update`,
	PersistentPreRun: func(*cobra.Command, []string) {
		printDeprecationNotice("plugin", "source")
	},
}

var pluginAddCmd = &cobra.Command{
	Use:   "add <owner/repo@plugin>",
	Short: "Install a plugin from a marketplace",
	Long: `Install a plugin from a Claude Code marketplace repository.

The plugin's agents, commands, skills, and rules are copied to your hub.

Use --select to interactively choose which components to install.

Examples:
  ccp plugin add EveryInc/compound-engineering-plugin@compound-engineering
  ccp plugin add EveryInc/compound-engineering-plugin@coding-tutor --select

After installing, link the components to your profile:
  ccp link <profile> skills/<skill-name>
  ccp link <profile> agents/<agent-name>`,
	Args: cobra.ExactArgs(1),
	RunE: runPluginAdd,
}

var pluginListCmd = &cobra.Command{
	Use:   "list <owner/repo>",
	Short: "List plugins from a marketplace",
	Long: `List available plugins from a Claude Code marketplace repository.

Examples:
  ccp plugin list EveryInc/compound-engineering-plugin
  ccp plugin list https://github.com/EveryInc/compound-engineering-plugin`,
	Args: cobra.ExactArgs(1),
	RunE: runPluginList,
}

var pluginUpdateCmd = &cobra.Command{
	Use:   "update [name]",
	Short: "Update installed plugins and their components",
	Long: `Update plugins that were installed from a marketplace.

This will update all components (skills, agents, commands, rules) that
were installed as part of the plugin.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runPluginUpdate,
}

func init() {
	pluginAddCmd.Flags().BoolVarP(&pluginAddSelect, "select", "s", false, "Interactively select which components to install")
	pluginUpdateCmd.Flags().BoolVarP(&pluginUpdateAll, "all", "a", false, "Update all plugins without prompting")
	pluginUpdateCmd.Flags().BoolVarP(&pluginUpdateForce, "force", "f", false, "Force update even if local changes detected")
	pluginUpdateCmd.Flags().BoolVarP(&pluginUpdateDryRun, "dry-run", "n", false, "Show what would be updated")
	pluginCmd.AddCommand(pluginAddCmd, pluginListCmd, pluginUpdateCmd)
	rootCmd.AddCommand(pluginCmd)
}

func printDeprecationNotice(old, replacement string) {
	fmt.Printf("Warning: 'ccp %s' is deprecated. Use 'ccp %s' instead.\n\n", old, replacement)
}

func runPluginAdd(_ *cobra.Command, args []string) error {
	spec := args[0]
	fmt.Printf("Hint: ccp source add %s\n\n", spec)
	owner, repo, pluginName, err := parsePluginSource(spec)
	if err != nil {
		return err
	}
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}

	fmt.Printf("Installing plugin '%s' from %s/%s...\n", pluginName, owner, repo)
	mp, err := fetchMarketplace(owner, repo)
	if err != nil {
		return err
	}
	pluginSource, pluginVersion := "", ""
	availableNames := make([]string, len(mp.Plugins))
	for i, p := range mp.Plugins {
		availableNames[i] = p.Name
		if p.Name == pluginName {
			pluginSource, pluginVersion = p.Source, p.Version
		}
	}
	if pluginSource == "" && pluginVersion == "" {
		found := false
		for _, p := range mp.Plugins {
			if p.Name == pluginName {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("plugin '%s' not found in marketplace\n  Available: %s", pluginName, strings.Join(availableNames, ", "))
		}
	}

	tempDir, commit, err := cloneGitHubTemp(owner, repo, "ccp-plugin-*", os.Stderr)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)

	pluginDir := filepath.Join(tempDir, strings.TrimPrefix(pluginSource, "./"))
	if _, err := os.Stat(pluginDir); err != nil {
		return fmt.Errorf("plugin directory not found: %s", pluginSource)
	}

	var pj pluginJSON
	if data, err := os.ReadFile(filepath.Join(pluginDir, ".claude-plugin", "plugin.json")); err == nil {
		json.Unmarshal(data, &pj)
	}

	available := discoverPluginComponents(pluginDir)
	if len(available) == 0 {
		return fmt.Errorf("no components found in plugin")
	}

	toInstall := available
	if pluginAddSelect {
		var items []picker.Item
		for _, comp := range available {
			items = append(items, picker.Item{ID: comp.Type + "/" + comp.Name, Label: fmt.Sprintf("[%s] %s", comp.Type, comp.Name), Selected: true})
		}
		fmt.Printf("\nFound %d components in plugin '%s':\n", len(items), pluginName)
		selected, err := picker.Run("Select components to install", items)
		if err != nil {
			return fmt.Errorf("picker error: %w", err)
		}
		if selected == nil {
			fmt.Println("Installation cancelled")
			return nil
		}
		selectedSet := make(map[string]bool, len(selected))
		for _, s := range selected {
			selectedSet[s] = true
		}
		toInstall = nil
		for _, comp := range available {
			if selectedSet[comp.Type+"/"+comp.Name] {
				toInstall = append(toInstall, comp)
			}
		}
	}

	installed := make(map[string][]string)
	for _, comp := range toInstall {
		srcName, installName := comp.Name, comp.Name
		if comp.IsHook {
			srcName, installName = "", pluginName+"-hooks"
		}
		src := filepath.Join(pluginDir, comp.Type)
		if srcName != "" {
			src = filepath.Join(src, srcName)
		}
		dst := filepath.Join(paths.HubDir, comp.Type, installName)
		if _, err := os.Stat(dst); err == nil {
			fmt.Printf("  Warning: failed to copy %s %s: already exists\n", comp.Type, comp.Name)
		} else if err := srcpkg.CopyDir(src, dst); err != nil {
			fmt.Printf("  Warning: failed to copy %s %s: %v\n", comp.Type, comp.Name, err)
		} else {
			installed[comp.Type] = append(installed[comp.Type], installName)
		}
	}

	pluginManifest := hub.NewPluginManifest(pluginName, pj.Description, pluginVersion,
		hub.GitHubSource{Owner: owner, Repo: repo, Commit: commit, Path: pluginSource},
		hub.ComponentList{Skills: installed["skills"], Agents: installed["agents"], Commands: installed["commands"], Rules: installed["rules"], Hooks: installed["hooks"]},
	)
	if err := pluginManifest.Save(paths.PluginsDir()); err != nil {
		fmt.Printf("Warning: failed to save plugin manifest: %v\n", err)
	}
	for compType, names := range installed {
		for _, name := range names {
			if err := hub.NewPluginSource(pluginName, owner, repo, pluginVersion).Save(filepath.Join(paths.HubDir, compType, name)); err != nil {
				fmt.Printf("Warning: failed to save source for %s/%s: %v\n", compType, name, err)
			}
		}
	}

	fmt.Printf("\nInstalled plugin: %s (v%s)\n", pluginName, pluginVersion)
	total := 0
	for itemType, items := range installed {
		if len(items) > 0 {
			fmt.Printf("  %s: %d items\n", itemType, len(items))
			total += len(items)
		}
	}
	if total == 0 {
		fmt.Println("  No components found in plugin")
	}
	fmt.Println("\nTo use these components, link them to your profile:")
	for itemType, items := range installed {
		if len(items) > 0 {
			fmt.Printf("  ccp link <profile> %s/%s\n", itemType, items[0])
		}
	}
	return nil
}

func runPluginList(_ *cobra.Command, args []string) error {
	fmt.Print("Hint: ccp source list\n\n")
	owner, repo, err := parseMarketplaceSource(args[0])
	if err != nil {
		return err
	}
	mp, err := fetchMarketplace(owner, repo)
	if err != nil {
		return fmt.Errorf("failed to fetch marketplace: %w", err)
	}
	fmt.Printf("Marketplace: %s\n", mp.Name)
	if mp.Metadata.Description != "" {
		fmt.Printf("Description: %s\n", mp.Metadata.Description)
	}
	fmt.Printf("Owner: %s\n\n", mp.Owner.Name)
	if len(mp.Plugins) == 0 {
		fmt.Println("No plugins found in this marketplace")
		return nil
	}
	fmt.Printf("Available plugins (%d):\n\n", len(mp.Plugins))
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tVERSION\tDESCRIPTION\n----\t-------\t-----------")
	for _, p := range mp.Plugins {
		desc := p.Description
		if len(desc) > 60 {
			desc = desc[:57] + "..."
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", p.Name, p.Version, desc)
	}
	w.Flush()
	fmt.Printf("\nInstall with:\n  ccp plugin add %s/%s@<plugin-name>\n", owner, repo)
	return nil
}

func runPluginUpdate(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		fmt.Printf("Hint: ccp source update %s\n\n", args[0])
	} else {
		fmt.Print("Hint: ccp source update\n\n")
	}
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	plugins, err := hub.ListPlugins(paths.PluginsDir())
	if err != nil {
		return fmt.Errorf("failed to list plugins: %w", err)
	}
	if len(plugins) == 0 {
		fmt.Println("No plugins installed\n\nInstall a plugin with:\n  ccp plugin add <owner/repo@plugin>")
		return nil
	}
	if len(args) > 0 {
		for _, p := range plugins {
			if p.Name == args[0] {
				if pluginUpdateDryRun {
					fmt.Printf("Would update plugin %s (%d components)\n", p.Name, p.Components.Count())
					return nil
				}
				fmt.Printf("Updating plugin %s from %s/%s...\n", p.Name, p.GitHub.Owner, p.GitHub.Repo)
				if err := updatePluginFromGitHub(paths, p); err != nil {
					return err
				}
				fmt.Println("Updated successfully")
				return nil
			}
		}
		return fmt.Errorf("plugin not found: %s", args[0])
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tVERSION\tSOURCE\tCOMPONENTS\n----\t-------\t------\t----------")
	for _, p := range plugins {
		fmt.Fprintf(w, "%s\t%s\t%s/%s\t%d\n", p.Name, p.Version, p.GitHub.Owner, p.GitHub.Repo, p.Components.Count())
	}
	w.Flush()
	fmt.Println()
	if pluginUpdateDryRun {
		fmt.Printf("Would update %d plugins\n", len(plugins))
		return nil
	}
	if !pluginUpdateAll {
		fmt.Printf("Found %d plugins. Use --all to update all.\n", len(plugins))
		return nil
	}
	updated, failed := 0, 0
	for _, p := range plugins {
		fmt.Printf("Updating plugin %s...\n", p.Name)
		if err := updatePluginFromGitHub(paths, p); err != nil {
			fmt.Printf("  Error: %v\n", err)
			failed++
		} else {
			fmt.Println("  Updated")
			updated++
		}
	}
	fmt.Printf("\nUpdated %d plugins", updated)
	if failed > 0 {
		fmt.Printf(", %d failed", failed)
	}
	fmt.Println()
	return nil
}

func updatePluginFromGitHub(paths *config.Paths, pm *hub.PluginManifest) error {
	tempDir, newCommit, err := cloneGitHubTemp(pm.GitHub.Owner, pm.GitHub.Repo, "ccp-plugin-update-*", io.Discard)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)
	if pm.GitHub.Commit != "" && pm.GitHub.Commit == newCommit {
		return fmt.Errorf("already up to date")
	}
	pluginDir := tempDir
	if pm.GitHub.Path != "" && pm.GitHub.Path != "." {
		pluginDir = filepath.Join(tempDir, strings.TrimPrefix(pm.GitHub.Path, "./"))
	}
	if _, err := os.Stat(pluginDir); err != nil {
		return fmt.Errorf("plugin path not found in repo: %s", pm.GitHub.Path)
	}

	replaceComponent := func(src, dst, label string) {
		if _, err := os.Stat(src); err != nil {
			fmt.Printf("  Warning: %s not found in updated repo\n", label)
			return
		}
		if err := os.RemoveAll(dst); err != nil {
			fmt.Printf("  Warning: failed to remove %s: %v\n", label, err)
			return
		}
		if err := srcpkg.CopyDir(src, dst); err != nil {
			fmt.Printf("  Warning: failed to copy %s: %v\n", label, err)
			return
		}
		if err := hub.NewPluginSource(pm.Name, pm.GitHub.Owner, pm.GitHub.Repo, pm.Version).Save(dst); err != nil {
			fmt.Printf("  Warning: failed to update source for %s: %v\n", label, err)
		}
	}

	for compType, names := range map[string][]string{
		"skills": pm.Components.Skills, "agents": pm.Components.Agents,
		"commands": pm.Components.Commands, "rules": pm.Components.Rules,
	} {
		for _, name := range names {
			replaceComponent(filepath.Join(pluginDir, compType, name), filepath.Join(paths.HubDir, compType, name), compType+"/"+name)
		}
	}
	for _, hookName := range pm.Components.Hooks {
		replaceComponent(filepath.Join(pluginDir, "hooks"), filepath.Join(paths.HubDir, "hooks", hookName), "hooks/"+hookName)
	}

	pm.GitHub.Commit = newCommit
	if err := pm.Save(paths.PluginsDir()); err != nil {
		return fmt.Errorf("failed to update plugin manifest: %w", err)
	}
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

func stripGitHubOwnerRepo(raw string) string {
	s := strings.TrimPrefix(raw, "https://github.com/")
	s = strings.TrimPrefix(s, "github.com/")
	return strings.TrimSuffix(s, ".git")
}

func parseMarketplaceSource(raw string) (owner, repo string, err error) {
	s := stripGitHubOwnerRepo(raw)
	if atIdx := strings.LastIndex(s, "@"); atIdx > 0 {
		s = s[:atIdx]
	}
	parts := strings.SplitN(s, "/", 2)
	if len(parts) != 2 {
		return "", "", fmt.Errorf("invalid source format: %s\n  Expected: owner/repo", s)
	}
	return parts[0], parts[1], nil
}

func parsePluginSource(raw string) (owner, repo, plugin string, err error) {
	s := stripGitHubOwnerRepo(raw)
	atIdx := strings.LastIndex(s, "@")
	if atIdx <= 0 {
		return "", "", "", fmt.Errorf("missing plugin name: %s\n  Expected format: owner/repo@plugin-name", s)
	}
	parts := strings.SplitN(s[:atIdx], "/", 2)
	if len(parts) != 2 {
		return "", "", "", fmt.Errorf("invalid source format: %s\n  Expected: owner/repo@plugin-name", s)
	}
	return parts[0], parts[1], s[atIdx+1:], nil
}

func fetchMarketplace(owner, repo string) (*marketplace, error) {
	url := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/main/.claude-plugin/marketplace.json", owner, repo)
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("marketplace.json not found in %s/%s\n  Make sure the repo has .claude-plugin/marketplace.json", owner, repo)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to fetch marketplace.json: HTTP %d", resp.StatusCode)
	}
	var mp marketplace
	if err := json.NewDecoder(resp.Body).Decode(&mp); err != nil {
		return nil, fmt.Errorf("failed to parse marketplace.json: %w", err)
	}
	return &mp, nil
}

type pluginComponent struct {
	Type   string
	Name   string
	IsHook bool
}

func discoverPluginComponents(pluginDir string) []pluginComponent {
	var components []pluginComponent
	for _, compType := range []string{"skills", "agents", "commands", "rules"} {
		entries, err := os.ReadDir(filepath.Join(pluginDir, compType))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				components = append(components, pluginComponent{Type: compType, Name: e.Name()})
			}
		}
	}
	if _, err := os.Stat(filepath.Join(pluginDir, "hooks", "hooks.json")); err == nil {
		components = append(components, pluginComponent{Type: "hooks", Name: "hooks", IsHook: true})
	}
	return components
}
