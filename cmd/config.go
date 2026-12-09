package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Configuration utilities",
	Long:  `Configuration utilities for ccp and Claude Code integration.`,
}

var configInitCmd = &cobra.Command{
	Use:   "init",
	Short: "Generate default ccp.toml configuration",
	Long: `Generate a default ccp.toml configuration file.

The config file controls:
  - GitHub search topics for finding skills
  - skills.sh API settings
  - Default registry for searches

Example ccp.toml:

  default_registry = "skills.sh"

  [github]
  topics = ["agent-skills", "claude-code", "claude-skills"]
  per_page = 10

  [skillssh]
  base_url = "https://skills.sh"
  limit = 10`,
	RunE: runConfigInit,
}

var configShellCmd = &cobra.Command{
	Use:   "shell",
	Short: "Output shell configuration for Claude integration",
	Long: `Output shell aliases and functions for Claude Code integration.

Add the output to your shell configuration file (.bashrc, .zshrc, etc.):

  ccp config shell >> ~/.zshrc
  source ~/.zshrc

This configures:
  - ccp-use function: Quick profile switching with mise env reload

No claude alias is needed: Claude Code loads the profile's CLAUDE.md and
rules from CLAUDE_CONFIG_DIR (or the ~/.claude symlink) on its own.

The output is wrapped in a ccp existence check, making it safe for
synced shell configs across machines where ccp may not be installed.`,
	RunE: runConfigShell,
}

func init() {
	configCmd.AddCommand(configInitCmd, configShellCmd)
	rootCmd.AddCommand(configCmd)
}

func runConfigInit(_ *cobra.Command, _ []string) error {
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	configPath := filepath.Join(paths.CcpDir, "ccp.toml")
	if _, err := os.Stat(configPath); err == nil {
		fmt.Printf("Config already exists: %s\nEdit it directly or delete to regenerate.\n", configPath)
		return nil
	}
	if err := config.DefaultCcpConfig().Save(paths.CcpDir); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	fmt.Printf("Created: %s\n", configPath)
	return nil
}

func runConfigShell(_ *cobra.Command, _ []string) error {
	shell := "sh"
	if s := os.Getenv("SHELL"); s != "" {
		shell = filepath.Base(s)
	}
	fmt.Printf("# ccp shell configuration (%s)\n# Add this to your shell config file\n\n# Only load if ccp is installed\nif command -v ccp &> /dev/null; then\n  # Quick profile switch (optional)\n  ccp-use() {\n    ccp use \"$@\"\n    # Reload mise env if available\n    if command -v mise &> /dev/null && [[ -f mise.toml ]]; then\n      eval \"$(mise env)\"\n    fi\n  }\nfi\n\n", shell)
	return nil
}
