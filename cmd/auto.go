package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var autoCmd = &cobra.Command{
	Use:    "auto",
	Hidden: true,
	Short:  "Auto-select profile based on project config",
	Long: `Detect and display the profile for the current project.

Looks for .ccp.yaml in the current directory or parent directories.

Example .ccp.yaml:
  profile: dev

Use with shell integration:
  export CLAUDE_CONFIG_DIR=$(ccp auto --path)`,
	RunE: runAuto,
}

var (
	autoPath bool
)

func init() {
	autoCmd.Flags().BoolVar(&autoPath, "path", false, "Output profile path instead of name")
	rootCmd.AddCommand(autoCmd)
}

type projectConfig struct {
	Profile string `yaml:"profile"`
}

func runAuto(_ *cobra.Command, _ []string) error {
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	configPath, err := findProjectConfig()
	if err != nil {
		return fmt.Errorf("no .ccp.yaml found in current directory or parents")
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", configPath, err)
	}
	var cfg projectConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("failed to parse %s: %w", configPath, err)
	}
	if cfg.Profile == "" {
		return fmt.Errorf("no profile specified in %s", configPath)
	}
	if !profile.NewManager(paths).Exists(cfg.Profile) {
		return fmt.Errorf("profile not found: %s (from %s)", cfg.Profile, configPath)
	}
	if autoPath {
		fmt.Println(paths.ProfileDir(cfg.Profile))
	} else {
		fmt.Println(cfg.Profile)
	}
	return nil
}

func findProjectConfig() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		for _, name := range []string{".ccp.yaml", ".ccp.yml"} {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("not found")
		}
		dir = parent
	}
}
