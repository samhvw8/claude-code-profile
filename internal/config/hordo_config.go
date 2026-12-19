package config

import (
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"

	"github.com/samhvw8/harness-ordo/internal/store"
)

type HordoConfig struct {
	GitHub          GitHubConfig            `toml:"github"`
	SkillsSh        SkillsShConfig          `toml:"skillssh"`
	DefaultRegistry string                  `toml:"default_registry"`
	AccountRules    map[string]string       `toml:"account_rules,omitempty"`
	Sources         map[string]SourceConfig `toml:"sources,omitempty"`
}

// GlobalAccountRule returns the global default account rule for harness, or "".
func (c *HordoConfig) GlobalAccountRule(harness string) string {
	if c == nil {
		return ""
	}
	if harness == "" {
		harness = "claude"
	}
	return c.AccountRules[harness]
}

// SetGlobalAccountRule sets or clears the global default account rule for harness.
func (c *HordoConfig) SetGlobalAccountRule(harness, rule string) {
	if c == nil {
		return
	}
	if harness == "" {
		harness = "claude"
	}
	if rule == "" {
		delete(c.AccountRules, harness)
		if len(c.AccountRules) == 0 {
			c.AccountRules = nil
		}
		return
	}
	if c.AccountRules == nil {
		c.AccountRules = make(map[string]string)
	}
	c.AccountRules[harness] = rule
}

type SourceConfig struct {
	Registry  string   `toml:"registry"`
	Provider  string   `toml:"provider"`
	URL       string   `toml:"url"`
	Path      string   `toml:"path"`
	Ref       string   `toml:"ref,omitempty"`
	Installed []string `toml:"installed,omitempty"`
	Commit    string   `toml:"commit,omitempty"`
	Checksum  string   `toml:"checksum,omitempty"`
}

type GitHubConfig struct {
	Topics   []string `toml:"topics"`
	Keywords []string `toml:"keywords"`
	PerPage  int      `toml:"per_page"`
}

type SkillsShConfig struct {
	BaseURL string `toml:"base_url"`
	Limit   int    `toml:"limit"`
}

func DefaultHordoConfig() *HordoConfig {
	return &HordoConfig{
		DefaultRegistry: "skills.sh",
		GitHub: GitHubConfig{
			Topics:  []string{"agent-skills", "claude-code", "claude-skills", "awesome-skills", "claude-plugin"},
			PerPage: 10,
		},
		SkillsSh: SkillsShConfig{BaseURL: "https://skills.sh", Limit: 10},
	}
}

func LoadHordoConfig(hordoDir string) (*HordoConfig, error) {
	data, err := os.ReadFile(filepath.Join(hordoDir, "hordo.toml"))
	if os.IsNotExist(err) {
		data, err = os.ReadFile(filepath.Join(hordoDir, "ccp.toml"))
	}
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultHordoConfig(), nil
		}
		return nil, err
	}
	cfg := DefaultHordoConfig()
	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *HordoConfig) Save(hordoDir string) error {
	out := *c
	if len(c.AccountRules) > 0 {
		out.AccountRules = make(map[string]string, len(c.AccountRules))
		for h, rule := range c.AccountRules {
			if rule != "" {
				out.AccountRules[h] = rule
			}
		}
		if len(out.AccountRules) == 0 {
			out.AccountRules = nil
		}
	} else {
		out.AccountRules = nil
	}
	out.Sources = make(map[string]SourceConfig, len(c.Sources))
	for id, src := range c.Sources {
		src.Commit, src.Checksum = "", ""
		out.Sources[id] = src
	}
	data, err := toml.Marshal(&out)
	if err != nil {
		return err
	}
	return store.WriteAtomic(filepath.Join(hordoDir, "hordo.toml"), data, 0644)
}

var globalConfig *HordoConfig

func GetConfig() *HordoConfig {
	if globalConfig != nil {
		return globalConfig
	}
	paths, err := ResolvePaths()
	if err != nil {
		return DefaultHordoConfig()
	}
	cfg, err := LoadHordoConfig(paths.HordoDir)
	if err != nil {
		return DefaultHordoConfig()
	}
	globalConfig = cfg
	return globalConfig
}
