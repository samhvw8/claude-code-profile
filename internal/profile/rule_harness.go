package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

type profileRule struct {
	Name string
	Path string
}

func ruleMatchesHarness(data []byte, harness string) bool {
	fm, _, err := splitFrontmatterLenient(data)
	if err != nil {
		return true
	}
	raw, ok := fm["harness"]
	if !ok || raw == nil {
		return true
	}
	target := strings.ToLower(strings.TrimSpace(harness))
	for _, h := range parseHarnessList(raw) {
		if h == target {
			return true
		}
	}
	return false
}

func ruleFileMatchesHarness(path, harness string) bool {
	data, err := os.ReadFile(path)
	return err != nil || ruleMatchesHarness(data, harness)
}

func parseHarnessList(raw any) []string {
	var out []string
	add := func(s string) {
		if s = strings.ToLower(strings.Trim(strings.TrimSpace(s), `"'`)); s != "" {
			out = append(out, s)
		}
	}
	switch v := raw.(type) {
	case []any:
		for _, item := range v {
			if item != nil {
				add(fmt.Sprint(item))
			}
		}
	case []string:
		for _, item := range v {
			add(item)
		}
	case string:
		s := strings.TrimSpace(v)
		if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
			for _, part := range strings.Split(strings.TrimSpace(s[1:len(s)-1]), ",") {
				add(part)
			}
		} else {
			add(s)
		}
	}
	return out
}

func stripHarnessFrontmatter(data []byte) []byte {
	block, body, err := cutFrontmatter(data)
	if err != nil || block == "" {
		return data
	}

	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(block), &doc); err == nil &&
		doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 && doc.Content[0].Kind == yaml.MappingNode {
		m := doc.Content[0]
		found := false
		filtered := make([]*yaml.Node, 0, len(m.Content))
		for i := 0; i+1 < len(m.Content); i += 2 {
			if m.Content[i].Value == "harness" {
				found = true
				continue
			}
			filtered = append(filtered, m.Content[i], m.Content[i+1])
		}
		if !found {
			return data
		}
		if len(filtered) == 0 {
			return []byte(strings.TrimLeft(body, "\r\n"))
		}
		m.Content = filtered
		if out, err := yaml.Marshal(m); err == nil {
			return []byte("---\n" + string(out) + "---\n" + body)
		}
	}

	lines := strings.Split(block, "\n")
	kept := make([]string, 0, len(lines))
	removed, skipIndented := false, false
	for _, line := range lines {
		trimmed := strings.TrimRight(line, "\r")
		if skipIndented {
			if strings.HasPrefix(trimmed, " ") || strings.HasPrefix(trimmed, "\t") {
				continue
			}
			skipIndented = false
		}
		if m := ompFrontmatterFieldLine.FindStringSubmatch(trimmed); m != nil && m[1] == "harness" {
			removed = true
			skipIndented = strings.TrimSpace(m[2]) == ""
			continue
		}
		kept = append(kept, line)
	}
	if !removed {
		return data
	}
	remaining := strings.TrimSpace(strings.Join(kept, "\n"))
	if remaining == "" {
		return []byte(strings.TrimLeft(body, "\r\n"))
	}
	return []byte("---\n" + remaining + "\n---\n" + body)
}

func profileRules(paths *config.Paths, p *Profile) []profileRule {
	manifestDesired := map[string]string{}
	addRule := func(linkName, target string) {
		if strings.HasSuffix(linkName, ".md") && !strings.HasPrefix(linkName, ".") {
			manifestDesired[linkName] = target
		}
	}
	if paths != nil && p.Manifest != nil {
		for linkName, target := range BundleMemberLinks(paths, p.Manifest, config.HubRules) {
			addRule(linkName, target)
		}
		for _, name := range p.Manifest.GetHubItems(config.HubRules) {
			addRule(filepath.Base(name), paths.HubItemPath(config.HubRules, name))
		}
	}

	rules := map[string]string{}
	rulesDir := filepath.Join(p.Path, string(config.HubRules))
	if entries, err := os.ReadDir(rulesDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			entryPath := filepath.Join(rulesDir, e.Name())
			if paths != nil && p.Manifest != nil {
				if _, ok := manifestDesired[e.Name()]; !ok && symlink.PointsInto(entryPath, paths.HubDir) {
					continue
				}
			}
			rules[e.Name()] = entryPath
		}
	}
	for name, hubPath := range manifestDesired {
		if _, exists := rules[name]; !exists {
			rules[name] = hubPath
		}
	}

	names := sortedKeys(rules)
	sort.Strings(names)
	out := make([]profileRule, len(names))
	for i, name := range names {
		out[i] = profileRule{Name: name, Path: rules[name]}
	}
	return out
}
