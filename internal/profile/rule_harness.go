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

// profileRule is a rule file belonging to a profile, identified by its
// basename and resolved to the path ccp should read it from.
type profileRule struct {
	Name string
	Path string
}

// ruleMatchesHarness reports whether a rule's YAML frontmatter allows it to
// sync to the named harness. A rule without a "harness" frontmatter key (or
// with a null value) applies to all harnesses.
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

// ruleFileMatchesHarness reads path and checks ruleMatchesHarness. Unreadable
// or missing files return true so callers report them through their normal
// missing/unreadable error paths instead of silently dropping them.
func ruleFileMatchesHarness(path, harness string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return true
	}
	return ruleMatchesHarness(data, harness)
}

func parseHarnessList(raw any) []string {
	var out []string
	add := func(s string) {
		s = strings.ToLower(strings.Trim(strings.TrimSpace(s), `"'`))
		if s != "" {
			out = append(out, s)
		}
	}
	switch v := raw.(type) {
	case []any:
		for _, item := range v {
			if item == nil {
				continue
			}
			add(fmt.Sprint(item))
		}
	case []string:
		for _, item := range v {
			add(item)
		}
	case string:
		s := strings.TrimSpace(v)
		if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
			inner := strings.TrimSpace(s[1 : len(s)-1])
			if inner == "" {
				return nil
			}
			for _, part := range strings.Split(inner, ",") {
				add(part)
			}
		} else {
			add(s)
		}
	}
	return out
}

// stripHarnessFrontmatter removes the "harness" key from a rule's YAML
// frontmatter so harnesses that do not understand it never see it. When the
// rule has no "harness" key, data is returned unchanged. When "harness" was the
// only frontmatter key, the entire frontmatter block is removed.
func stripHarnessFrontmatter(data []byte) []byte {
	block, body, err := cutFrontmatter(data)
	if err != nil || block == "" {
		return data
	}

	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(block), &doc); err == nil &&
		doc.Kind == yaml.DocumentNode &&
		len(doc.Content) == 1 &&
		doc.Content[0].Kind == yaml.MappingNode {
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
		out, err := yaml.Marshal(m)
		if err == nil {
			return []byte("---\n" + string(out) + "---\n" + body)
		}
	}

	// Lenient fallback for frontmatter with unquoted prose colons.
	lines := strings.Split(block, "\n")
	kept := make([]string, 0, len(lines))
	removed := false
	skipIndented := false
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
			if strings.TrimSpace(m[2]) == "" {
				skipIndented = true
			}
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

// profileRules collects all rule files belonging to profile p, sorted by
// basename. It merges rules present in p.Path/rules/ (profile-local rules and
// Claude-linked hub rules) with rules declared in p.Manifest (including bundle
// members) that were not symlinked into p.Path/rules/ because their harness:
// frontmatter excluded Claude Code.
func profileRules(paths *config.Paths, p *Profile) []profileRule {
	manifestDesired := map[string]string{}
	if paths != nil && p.Manifest != nil {
		for linkName, target := range BundleMemberLinks(paths, p.Manifest, config.HubRules) {
			if strings.HasSuffix(linkName, ".md") && !strings.HasPrefix(linkName, ".") {
				manifestDesired[linkName] = target
			}
		}
		for _, name := range p.Manifest.GetHubItems(config.HubRules) {
			linkName := filepath.Base(name)
			if strings.HasSuffix(linkName, ".md") && !strings.HasPrefix(linkName, ".") {
				manifestDesired[linkName] = paths.HubItemPath(config.HubRules, name)
			}
		}
	}

	rules := map[string]string{}
	rulesDir := filepath.Join(p.Path, string(config.HubRules))
	entries, err := os.ReadDir(rulesDir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			entryPath := filepath.Join(rulesDir, e.Name())
			// If a hub/bundle symlink is still sitting in p.Path/rules/ after
			// being removed from profile.toml, do not mirror the orphan into
			// other harnesses.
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

	names := make([]string, 0, len(rules))
	for name := range rules {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]profileRule, 0, len(names))
	for _, name := range names {
		out = append(out, profileRule{Name: name, Path: rules[name]})
	}
	return out
}
