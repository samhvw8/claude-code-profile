package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
)

// OutputStyle is the style a profile's settings select.
type OutputStyle struct {
	Name string
	Ref  string
	Body string
}

// StyleSelection is what a profile's settings select, as far as ccp can tell.
type StyleSelection struct {
	Style   *OutputStyle
	Builtin string
	Note    string
	Unknown bool
}

var (
	claudeBuiltinOutputStyles = map[string]bool{"default": true, "explanatory": true, "learning": true}
	claudeBuiltinCanonical    = map[string]string{"explanatory": "Explanatory", "learning": "Learning"}
)

func findUniqueStyleMatch(styles []*OutputStyle, needle string, matchStem bool) (*OutputStyle, []string) {
	var exact, folded []*OutputStyle
	matches := func(s *OutputStyle, eq func(string, string) bool) bool {
		return eq(s.Name, needle) || (matchStem && eq(strings.TrimSuffix(filepath.Base(s.Ref), ".md"), needle))
	}
	for _, s := range styles {
		switch {
		case matches(s, func(a, b string) bool { return a == b }):
			exact = append(exact, s)
		case matches(s, strings.EqualFold):
			folded = append(folded, s)
		}
	}
	for _, group := range [][]*OutputStyle{exact, folded} {
		if len(group) == 1 {
			return group[0], nil
		}
		if len(group) > 1 {
			refs := make([]string, len(group))
			for i, m := range group {
				refs[i] = m.Ref
			}
			return nil, refs
		}
	}
	return nil, nil
}

// ActiveOutputStyle returns the linked output style selected by settings.json.
func ActiveOutputStyle(p *Profile) StyleSelection {
	selected, err := selectedOutputStyle(p)
	if err != nil {
		return StyleSelection{Note: err.Error(), Unknown: true}
	}
	if selected == "" || claudeBuiltinOutputStyles[strings.ToLower(selected)] {
		return StyleSelection{}
	}
	styles, unsure, err := readLinkedOutputStyles(p)
	if err != nil {
		return StyleSelection{Note: err.Error(), Unknown: true}
	}
	if match, ambig := findUniqueStyleMatch(styles, selected, false); match != nil {
		return StyleSelection{Style: match}
	} else if len(ambig) > 0 {
		return StyleSelection{Note: fmt.Sprintf("outputStyle '%s' matches %s — carried nowhere until only one answers to it", selected, strings.Join(ambig, " and "))}
	}
	if len(unsure) > 0 {
		return StyleSelection{
			Note:    fmt.Sprintf("outputStyle '%s' not found, and %s — left as it was", selected, strings.Join(unsure, "; ")),
			Unknown: true,
		}
	}
	return StyleSelection{Note: fmt.Sprintf("outputStyle '%s' matches no linked output style — link it with 'ccp link %s output-styles/<file>'", selected, p.Name)}
}

// ListOutputStyles returns the linked output styles in profile p, sorted by file name.
func ListOutputStyles(p *Profile) ([]OutputStyle, error) {
	styles, _, err := readLinkedOutputStyles(p)
	if err != nil {
		return nil, err
	}
	out := make([]OutputStyle, len(styles))
	for i, s := range styles {
		out[i] = *s
	}
	return out, nil
}

// ResolveOutputStyle resolves an explicit style override or the profile's settings.json style.
func ResolveOutputStyle(p *Profile, override string) (StyleSelection, error) {
	trimmed := strings.TrimSpace(override)
	if trimmed == "" {
		return ActiveOutputStyle(p), nil
	}
	lower := strings.ToLower(trimmed)
	if lower == "none" || lower == "default" {
		return StyleSelection{}, nil
	}
	if canon, ok := claudeBuiltinCanonical[lower]; ok {
		return StyleSelection{Builtin: canon}, nil
	}
	styles, _, err := readLinkedOutputStyles(p)
	if err != nil {
		return StyleSelection{}, err
	}
	if match, ambig := findUniqueStyleMatch(styles, trimmed, true); match != nil {
		return StyleSelection{Style: match}, nil
	} else if len(ambig) > 0 {
		return StyleSelection{}, fmt.Errorf("output style %q is ambiguous: matches %s", trimmed, strings.Join(ambig, " and "))
	}
	if len(styles) == 0 {
		return StyleSelection{}, fmt.Errorf("profile %q has no linked output styles — link one with 'ccp link %s output-styles/<file>'", p.Name, p.Name)
	}
	names := make([]string, len(styles))
	for i, s := range styles {
		names[i] = s.Name
	}
	return StyleSelection{}, fmt.Errorf("output style %q not found in profile %q (available: %s)", trimmed, p.Name, strings.Join(names, ", "))
}

// SetProfileOutputStyle updates outputStyle in settings-fragment.json and applies it.
func SetProfileOutputStyle(paths *config.Paths, p *Profile, style string) (canonical string, uncaptured []string, err error) {
	trimmed := strings.TrimSpace(style)
	if trimmed != "" && !strings.EqualFold(trimmed, "none") && !strings.EqualFold(trimmed, "default") {
		sel, err := ResolveOutputStyle(p, trimmed)
		if err != nil {
			return "", nil, err
		}
		if sel.Style != nil {
			canonical = sel.Style.Name
		} else if sel.Builtin != "" {
			canonical = sel.Builtin
		}
	}

	if _, err := UncapturedSettings(paths, p.Path, p.Manifest); err != nil {
		return "", nil, err
	}
	fragment, err := loadFragment(p.Path)
	if err != nil {
		return "", nil, err
	}
	if fragment == nil {
		fragment = make(map[string]any)
	}

	var baseStyle string
	var hasBaseStyle bool
	if p.Manifest.SettingsTemplate != "" {
		tmpl, err := hub.NewTemplateManager(paths.HubDir).Load(p.Manifest.SettingsTemplate)
		if err != nil {
			return "", nil, fmt.Errorf("failed to load template %s: %w", p.Manifest.SettingsTemplate, err)
		}
		baseStyle, hasBaseStyle = tmpl.Settings["outputStyle"].(string)
	}

	if canonical == "" {
		if hasBaseStyle && baseStyle != "" {
			fragment["outputStyle"] = nil
		} else {
			delete(fragment, "outputStyle")
		}
	} else if hasBaseStyle && baseStyle == canonical {
		delete(fragment, "outputStyle")
	} else {
		fragment["outputStyle"] = canonical
	}

	fragmentPath := filepath.Join(p.Path, SettingsFragmentFile)
	if len(fragment) == 0 {
		if err := os.Remove(fragmentPath); err != nil && !os.IsNotExist(err) {
			return "", nil, fmt.Errorf("failed to remove empty settings fragment: %w", err)
		}
	} else if err := writeJSONFile(fragmentPath, fragment); err != nil {
		return "", nil, fmt.Errorf("failed to write settings fragment: %w", err)
	}

	uncaptured, err = ApplySettings(paths, p.Path, p.Manifest, false)
	if err != nil {
		return "", nil, err
	}
	if len(uncaptured) > 0 {
		current, err := readSettingsMap(p.Path)
		if err != nil {
			return "", nil, err
		}
		if current == nil {
			current = make(map[string]any)
		}
		if canonical == "" {
			delete(current, "outputStyle")
		} else {
			current["outputStyle"] = canonical
		}
		if err := writeJSONFile(filepath.Join(p.Path, "settings.json"), current); err != nil {
			return "", nil, fmt.Errorf("failed to update settings.json: %w", err)
		}
	}
	return canonical, uncaptured, nil
}

func readLinkedOutputStyles(p *Profile) (styles []*OutputStyle, unsure []string, err error) {
	dir := filepath.Join(p.Path, "output-styles")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("output-styles/ is unreadable: %w", err)
	}
	var files []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".md") && !strings.HasPrefix(entry.Name(), ".") {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)

	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			unsure = append(unsure, "output-styles/"+file+" is unreadable")
			continue
		}
		name, certain := outputStyleName(file, data)
		if !certain {
			unsure = append(unsure, "output-styles/"+file+" has frontmatter that is not valid YAML")
		}
		styles = append(styles, &OutputStyle{
			Name: name,
			Ref:  "output-styles/" + file,
			Body: stripFrontmatter(string(data)),
		})
	}
	return styles, unsure, nil
}

func outputStyleName(file string, data []byte) (name string, certain bool) {
	name = strings.TrimSuffix(file, ".md")
	if fm, _, err := splitFrontmatter(data); err == nil {
		if v := stringField(fm, "name"); v != "" {
			name = v
		}
		return name, true
	}
	for _, line := range strings.Split(string(data), "\n")[1:] {
		if ompFence(line) {
			break
		}
		if m := ompFrontmatterFieldLine.FindStringSubmatch(line); m != nil && m[1] == "name" {
			if v := unquote(strings.TrimSpace(m[2])); v != "" {
				name = v
			}
		}
	}
	return name, false
}

func selectedOutputStyle(p *Profile) (string, error) {
	data, err := os.ReadFile(filepath.Join(p.Path, "settings.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("cannot read settings.json for the output style: %w", err)
	}
	var settings struct {
		OutputStyle string `json:"outputStyle"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return "", fmt.Errorf("settings.json is not valid JSON, so the output style is left as it was: %w", err)
	}
	return strings.TrimSpace(settings.OutputStyle), nil
}

func outputStyleCarrier(p *Profile, s *OutputStyle) string {
	safe := strings.NewReplacer("-->", "-- >").Replace
	return fmt.Sprintf("%s — output style '%s' of profile '%s'; edit %s in the hub, not this file. -->\n\n%s\n",
		generatedMarker, safe(s.Name), safe(p.Name), safe(s.Ref), s.Body)
}
