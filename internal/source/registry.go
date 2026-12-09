package source

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/samhvw8/claude-code-profile/internal/config"
)

const RegistryVersion = 1

type Registry struct {
	Sources        map[string]Source `toml:"sources"`
	ccpDir         string            `toml:"-"`
	projectRoot    string            `toml:"-"`
	projectForeign bool              `toml:"-"`
}

type SourceEntry struct {
	ID     string
	Source Source
}

func NewRegistry(ccpDir string) *Registry {
	return &Registry{Sources: make(map[string]Source), ccpDir: ccpDir}
}

func (r *Registry) expandPath(path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(r.ccpDir, path)
}

func (r *Registry) relativePath(path string) string {
	if path != "" && strings.HasPrefix(path, r.ccpDir) {
		if rel, err := filepath.Rel(r.ccpDir, path); err == nil {
			return rel
		}
	}
	return path
}

func LoadRegistry(path string) (*Registry, error) {
	ccpDir := filepath.Dir(path)
	ccpConfig, err := config.LoadCcpConfig(ccpDir)
	if err != nil {
		return nil, fmt.Errorf("load ccp.toml: %w", err)
	}
	if len(ccpConfig.Sources) > 0 {
		lock, err := config.LoadCcpLock(ccpDir)
		if err != nil {
			return nil, fmt.Errorf("load ccp.lock: %w", err)
		}
		r := NewRegistry(ccpDir)
		for id, src := range ccpConfig.Sources {
			locked, ok := lock.Sources[id]
			if !ok {
				locked = config.LockedSource{Commit: src.Commit, Checksum: src.Checksum}
			}
			r.Sources[id] = Source{
				Registry: src.Registry, Provider: src.Provider, URL: src.URL,
				Path: r.expandPath(src.Path), Ref: src.Ref,
				Commit: locked.Commit, Checksum: locked.Checksum, Installed: src.Installed,
			}
		}
		return r, nil
	}

	data, err := os.ReadFile(filepath.Join(ccpDir, "registry.toml"))
	if err != nil {
		if os.IsNotExist(err) {
			return NewRegistry(ccpDir), nil
		}
		return nil, err
	}
	var legacy struct {
		Version int               `toml:"version"`
		Sources map[string]Source `toml:"sources"`
	}
	if err := toml.Unmarshal(data, &legacy); err != nil {
		return nil, fmt.Errorf("parse registry.toml: %w", err)
	}
	r := &Registry{Sources: legacy.Sources, ccpDir: ccpDir}
	if r.Sources == nil {
		r.Sources = make(map[string]Source)
	}
	return r, nil
}

func (r *Registry) Save() error {
	if r.projectRoot != "" {
		return r.saveProject()
	}
	if err := os.MkdirAll(r.ccpDir, 0755); err != nil {
		return err
	}
	ccpConfig, err := config.LoadCcpConfig(r.ccpDir)
	if err != nil {
		ccpConfig = config.DefaultCcpConfig()
	}
	ccpConfig.Sources = make(map[string]config.SourceConfig)
	lock := &config.CcpLock{Sources: make(map[string]config.LockedSource)}
	for id, src := range r.Sources {
		ccpConfig.Sources[id] = config.SourceConfig{
			Registry: src.Registry, Provider: src.Provider, URL: src.URL,
			Path: r.relativePath(src.Path), Ref: src.Ref, Installed: src.Installed,
		}
		if src.Commit != "" || src.Checksum != "" {
			lock.Sources[id] = config.LockedSource{Commit: src.Commit, Checksum: src.Checksum}
		}
	}
	if err := lock.Save(r.ccpDir); err != nil {
		return err
	}
	if err := ccpConfig.Save(r.ccpDir); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(r.ccpDir, "registry.toml"))
	return nil
}

func (r *Registry) AddSource(id string, source Source) error {
	if _, exists := r.Sources[id]; exists {
		return &SourceError{Op: "add source", Source: id, Err: ErrSourceExists}
	}
	r.Sources[id] = source
	return nil
}

func (r *Registry) UpdateSource(id string, source Source) error {
	if _, exists := r.Sources[id]; !exists {
		return &SourceError{Op: "update source", Source: id, Err: ErrSourceNotFound}
	}
	r.Sources[id] = source
	return nil
}

func (r *Registry) RemoveSource(id string) error {
	if _, exists := r.Sources[id]; !exists {
		return &SourceError{Op: "remove source", Source: id, Err: ErrSourceNotFound}
	}
	delete(r.Sources, id)
	return nil
}

func (r *Registry) GetSource(id string) (*Source, error) {
	source, exists := r.Sources[id]
	if !exists {
		return nil, &SourceError{Op: "get source", Source: id, Err: ErrSourceNotFound}
	}
	return &source, nil
}

func (r *Registry) ListSources() []SourceEntry {
	entries := make([]SourceEntry, 0, len(r.Sources))
	for id, source := range r.Sources {
		entries = append(entries, SourceEntry{ID: id, Source: source})
	}
	return entries
}

func (r *Registry) AddInstalled(sourceID, item string) error {
	source, err := r.GetSource(sourceID)
	if err != nil {
		return &SourceError{Op: "add installed", Source: sourceID, Err: ErrSourceNotFound}
	}
	if !slices.Contains(source.Installed, item) {
		source.Installed = append(source.Installed, item)
		r.Sources[sourceID] = *source
	}
	return nil
}

func (r *Registry) RemoveInstalled(sourceID, item string) error {
	source, err := r.GetSource(sourceID)
	if err != nil {
		return &SourceError{Op: "remove installed", Source: sourceID, Err: ErrSourceNotFound}
	}
	for i, inst := range source.Installed {
		if inst == item {
			source.Installed = append(source.Installed[:i], source.Installed[i+1:]...)
			r.Sources[sourceID] = *source
			return nil
		}
	}
	return &SourceError{Op: "remove installed", Source: sourceID, Err: ErrItemNotFound}
}

func (r *Registry) FindSourceByItem(item string) *SourceEntry {
	for id, source := range r.Sources {
		if slices.Contains(source.Installed, item) {
			return &SourceEntry{ID: id, Source: source}
		}
	}
	return nil
}

func (r *Registry) HasSource(id string) bool { _, ok := r.Sources[id]; return ok }
func (r *Registry) SourceCount() int         { return len(r.Sources) }
