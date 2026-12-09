package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var (
	envFormat  string
	envAccount string
	envRelink  bool
)

var envCmd = &cobra.Command{
	Use:    "env [<profile>]",
	Hidden: true,
	Short:  "Configure project environment to use a profile",
	Long: `Update project configuration files to use a specific profile.

Supported formats:
  mise    - Update mise.toml with CLAUDE_CONFIG_DIR
  direnv  - Update .envrc with export CLAUDE_CONFIG_DIR
  shell   - Print shell export command (default)

With --account, CLAUDE_CONFIG_DIR is the account folder ~/.ccp/accounts/<name>,
which keeps its own Claude login and links everything else to the profile.

Examples:
  ccp env dev                    # Print shell export
  ccp env dev --format=mise      # Update mise.toml
  ccp env dev --format=direnv    # Update .envrc
  ccp env default --account work1 --format=mise
  eval "$(ccp env --account auto)"   # this terminal: the freest account

With a named account the profile may be left out. --account auto (shell
format only) picks the account with the most plan limit left once, now.
--account auto:<pool> picks among the pool's accounts already linked to the
profile; env never relinks across profiles (ccp run does).
  eval "$(ccp env companyA --account auto:company)"`,
	Args: cobra.RangeArgs(0, 1),
	RunE: runEnv,
}

func init() {
	envCmd.Flags().StringVarP(&envFormat, "format", "f", "shell", "Output format: shell, mise, direnv")
	addAccountFlags(envCmd, &envAccount, &envRelink)
	rootCmd.AddCommand(envCmd)
}

func runEnv(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	profileName := ""
	if len(args) > 0 {
		profileName = args[0]
	}

	paths, err := requireInitPaths()
	if err != nil {
		return err
	}

	switch envFormat {
	case "shell", "mise", "direnv":
	default:
		return fmt.Errorf("unknown format: %s (valid: shell, mise, direnv)", envFormat)
	}
	accountSet := cmd.Flags().Changed("account")
	if accountSet && envAccount == "" {
		return profile.ValidateAccountName("")
	}
	isAuto, _, err := profile.ParseAutoAccount(envAccount)
	if err != nil {
		return err
	}
	if isAuto && envFormat != "shell" {
		return fmt.Errorf("--account %s picks once, so it cannot go into %s; use 'ccp run --account %s' to pick at each start", envAccount, envFormat, envAccount)
	}
	if err := refuseAgyAccountForEnvOrSession(paths, envAccount); err != nil {
		return err
	}
	profileName, err = activationProfile(paths, profileName, envAccount)
	if err != nil {
		return err
	}
	account, err := chooseAccount(paths, profileName, envAccount, envRelink, profile.HarnessClaude)
	if err != nil {
		return err
	}
	profilePath, release, err := lockedActivationDir(paths, profileName, account, accountSet, envRelink)
	if err != nil {
		return err
	}
	release()
	if account != "" && envFormat == "shell" {
		markAccountUsed(profilePath)
	}

	switch envFormat {
	case "shell":
		fmt.Printf("export CLAUDE_CONFIG_DIR=\"%s\"\n", profilePath)
	case "mise":
		if err := updateMiseTomlFile("mise.toml", map[string]string{"CLAUDE_CONFIG_DIR": profilePath}); err != nil {
			return err
		}
		fmt.Printf("Updated mise.toml with CLAUDE_CONFIG_DIR = \"%s\"\n", profilePath)
	case "direnv":
		if err := updateEnvrcFile(".envrc", map[string]string{"CLAUDE_CONFIG_DIR": profilePath}); err != nil {
			return err
		}
		fmt.Printf("Updated .envrc with CLAUDE_CONFIG_DIR\n")
		fmt.Println("Run 'direnv allow' to apply changes")
	default:
		return fmt.Errorf("unknown format: %s (valid: shell, mise, direnv)", envFormat)
	}
	return nil
}
