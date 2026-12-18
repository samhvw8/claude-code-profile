package hub

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

const BundleManifestFile = "bundle.yaml"

type ComponentRef struct {
	Type string
	Name string
}

type ComponentList struct {
	Skills            []string `yaml:"skills,omitempty"`
	Agents            []string `yaml:"agents,omitempty"`
	Hooks             []string `yaml:"hooks,omitempty"`
	Rules             []string `yaml:"rules,omitempty"`
	Commands          []string `yaml:"commands,omitempty"`
	OutputStyles      []string `yaml:"output-styles,omitempty"`
	SettingsTemplates []string `yaml:"settings-templates,omitempty"`
}

func (c ComponentList) AllComponents() []ComponentRef {
	buckets := []struct {
		typ   string
		names []string
	}{
		{"skills", c.Skills},
		{"agents", c.Agents},
		{"hooks", c.Hooks},
		{"rules", c.Rules},
		{"commands", c.Commands},
		{"output-styles", c.OutputStyles},
		{"settings-templates", c.SettingsTemplates},
	}
	var out []ComponentRef
	for _, b := range buckets {
		for _, n := range b.names {
			out = append(out, ComponentRef{Type: b.typ, Name: n})
		}
	}
	return out
}

type Bundle struct {
	Name        string        `yaml:"name"`
	Description string        `yaml:"description,omitempty"`
	Version     string        `yaml:"version,omitempty"`
	Members     ComponentList `yaml:"members"`
}

var ErrInvalidItemName = errors.New("invalid hub item name")

func ValidateItemName(name string) error {
	if name == "" || filepath.IsAbs(name) {
		return fmt.Errorf("%w: %q must be a relative path", ErrInvalidItemName, name)
	}
	cleaned := path.Clean(filepath.ToSlash(name))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("%w: %q must stay inside its item directory", ErrInvalidItemName, name)
	}
	return nil
}

func LoadBundle(bundlesDir, name string) (*Bundle, error) {
	if err := ValidateItemName(name); err != nil {
		return nil, err
	}
	if strings.ContainsAny(name, `/\`) {
		return nil, fmt.Errorf("%w: %q must be a single bundle directory name", ErrInvalidItemName, name)
	}
	path := filepath.Join(bundlesDir, name, BundleManifestFile)
	var b Bundle
	if err := loadYAMLFile(path, &b); err != nil {
		return nil, err
	}
	if b.Name == "" {
		b.Name = name
	}
	for _, member := range b.Members.AllComponents() {
		if err := ValidateItemName(member.Name); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return &b, nil
}

func (b *Bundle) Save(bundlesDir string) error {
	return saveYAMLFile(filepath.Join(bundlesDir, b.Name), BundleManifestFile, b)
}

func ListBundles(bundlesDir string) ([]*Bundle, error) {
	return listManifestDirs(bundlesDir, true, func(name string) (*Bundle, error) {
		return LoadBundle(bundlesDir, name)
	})
}
