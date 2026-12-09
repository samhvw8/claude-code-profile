package hub

import (
	"path/filepath"
	"time"
)

type SourceType string

const (
	SourceTypeGitHub SourceType = "github"
	SourceTypeLocal  SourceType = "local"
	SourceTypePlugin SourceType = "plugin"
)

type GitHubSource struct {
	Owner  string `yaml:"owner"`
	Repo   string `yaml:"repo"`
	Ref    string `yaml:"ref,omitempty"`
	Commit string `yaml:"commit,omitempty"`
	Path   string `yaml:"path,omitempty"`
}

func (g *GitHubSource) RepoURL() string {
	return "https://github.com/" + g.Owner + "/" + g.Repo
}

type PluginSource struct {
	Name    string `yaml:"name"`
	Owner   string `yaml:"owner"`
	Repo    string `yaml:"repo"`
	Version string `yaml:"version"`
}

type SourceManifest struct {
	Type        SourceType    `yaml:"type"`
	GitHub      *GitHubSource `yaml:"github,omitempty"`
	Plugin      *PluginSource `yaml:"plugin,omitempty"`
	InstalledAt time.Time     `yaml:"installed_at"`
	UpdatedAt   time.Time     `yaml:"updated_at"`
}

func LoadSourceManifest(itemPath string) (*SourceManifest, error) {
	var m SourceManifest
	if err := loadYAMLFile(filepath.Join(itemPath, "source.yaml"), &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func (m *SourceManifest) Save(itemPath string) error {
	m.UpdatedAt = time.Now()
	return saveYAMLFile(itemPath, "source.yaml", m)
}

func (m *SourceManifest) CanUpdate() bool {
	return m.Type == SourceTypeGitHub || m.Type == SourceTypePlugin
}

func (m *SourceManifest) SourceInfo() string {
	switch m.Type {
	case SourceTypeGitHub:
		if m.GitHub != nil {
			return m.GitHub.Owner + "/" + m.GitHub.Repo
		}
	case SourceTypePlugin:
		if m.Plugin != nil {
			return "plugin:" + m.Plugin.Name
		}
	case SourceTypeLocal:
		return "local"
	}
	return string(m.Type)
}

func NewGitHubSource(owner, repo, ref, commit, path string) *SourceManifest {
	now := time.Now()
	return &SourceManifest{
		Type:        SourceTypeGitHub,
		GitHub:      &GitHubSource{Owner: owner, Repo: repo, Ref: ref, Commit: commit, Path: path},
		InstalledAt: now, UpdatedAt: now,
	}
}

func NewPluginSource(pluginName, owner, repo, version string) *SourceManifest {
	now := time.Now()
	return &SourceManifest{
		Type:        SourceTypePlugin,
		Plugin:      &PluginSource{Name: pluginName, Owner: owner, Repo: repo, Version: version},
		InstalledAt: now, UpdatedAt: now,
	}
}
