package cmd

import (
	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var projectItemTypes = []config.HubItemType{
	config.HubSkills, config.HubAgents, config.HubHooks,
	config.HubRules, config.HubCommands, config.HubOutputStyles,
}

func completeProfileNames(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	paths, err := requireInitPaths()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	profiles, err := profile.NewManager(paths).List()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	names := make([]string, 0, len(profiles))
	for _, p := range profiles {
		names = append(names, p.Name)
	}
	return names, cobra.ShellCompDirectiveNoFileComp
}

func completeHubTypes(types []config.HubItemType) ([]string, cobra.ShellCompDirective) {
	paths, err := requireInitPaths()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	h, err := hub.NewScanner().Scan(paths.HubDir)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return collectHubRefs(h, types), cobra.ShellCompDirectiveNoFileComp
}

func collectHubRefs(h *hub.Hub, types []config.HubItemType) []string {
	var items []string
	if types == nil {
		for itemType, hubItems := range h.Items {
			for _, item := range hubItems {
				items = append(items, string(itemType)+"/"+item.Name)
			}
		}
		return items
	}
	for _, itemType := range types {
		for _, item := range h.GetItems(itemType) {
			items = append(items, string(itemType)+"/"+item.Name)
		}
	}
	return items
}

func completeHubItems(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	return completeHubTypes(nil)
}

func completeLinkArgs(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	switch len(args) {
	case 0:
		return completeProfileNames(cmd, args, toComplete)
	case 1:
		return completeHubItems(cmd, args, toComplete)
	default:
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeProjectAddArgs(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	return completeHubTypes(projectItemTypes)
}

func completeProjectRemoveArgs(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	dirFlag, _ := cmd.Flags().GetString("dir")
	claudeDir, err := findProjectClaudeDir(dirFlag)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	h, err := hub.NewScanner().ScanSource(claudeDir)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return collectHubRefs(h, projectItemTypes), cobra.ShellCompDirectiveNoFileComp
}

func completeOmpArgs(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	return completeHubTypes(profile.OmpLinkTypes)
}
