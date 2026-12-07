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

// Output styles are Claude Code's way to change the system prompt: a linked
// output-styles/<name>.md becomes selectable, and the outputStyle setting picks
// one. Other harnesses have no such setting, so ccp carries the active style's
// prompt to them in a file it generates: APPEND_SYSTEM.md for omp and pi, and
// an instructions file for opencode. style_carriers.go owns those files.

// OutputStyle is the style a profile's settings select.
type OutputStyle struct {
	Name string // the name outputStyle uses
	Ref  string // output-styles/<file>
	Body string // the prompt, without frontmatter
}

// claudeBuiltinOutputStyles are the styles Claude Code ships. They have no file,
// so there is nothing to carry to another harness.
var claudeBuiltinOutputStyles = map[string]bool{"default": true, "explanatory": true, "learning": true}

// StyleSelection is what a profile's settings select, as far as ccp can tell.
type StyleSelection struct {
	Style   *OutputStyle // nil: no linked style is selected
	Builtin string       // non-empty for Claude Code built-in styles ("Explanatory", "Learning")
	Note    string       // a gap or read problem worth reporting
	// Unknown means ccp could not tell what is selected — settings.json or a
	// style file is unreadable, or a name could only be guessed. Carriers are
	// then left exactly as they are: a read failure is not proof the style was
	// deselected.
	Unknown bool
}

var claudeBuiltinCanonical = map[string]string{
	"explanatory": "Explanatory",
	"learning":    "Learning",
}

// ActiveOutputStyle returns the linked output style that the profile's
// settings.json selects. Style is nil when it selects none or a built-in one,
// and when two linked styles answer to the selected name: carrying either would
// let a style that merely reuses a name replace the one the user chose.
// Nothing here is fatal: a sync of agents, rules or links must not fail
// because the style lookup did.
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

	// An exact match wins over a case-insensitive one.
	var exact, folded []*OutputStyle
	for _, style := range styles {
		switch {
		case style.Name == selected:
			exact = append(exact, style)
		case strings.EqualFold(style.Name, selected):
			folded = append(folded, style)
		}
	}

	for _, matches := range [][]*OutputStyle{exact, folded} {
		switch {
		case len(matches) == 1:
			return StyleSelection{Style: matches[0]}
		case len(matches) > 1:
			refs := make([]string, len(matches))
			for i, m := range matches {
				refs[i] = m.Ref
			}
			return StyleSelection{Note: fmt.Sprintf("outputStyle '%s' matches %s — carried nowhere until only one answers to it",
				selected, strings.Join(refs, " and "))}
		}
	}
	if len(unsure) > 0 {
		// One of those files may be the selected style.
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

// ResolveOutputStyle resolves either an explicit style override or (when empty)
// the profile's active settings.json style. "none" and Claude Code built-ins
// return Style: nil (with Builtin populated for Explanatory/Learning).
func ResolveOutputStyle(p *Profile, override string) (StyleSelection, error) {
	trimmed := strings.TrimSpace(override)
	if trimmed == "" {
		return ActiveOutputStyle(p), nil
	}
	lower := strings.ToLower(trimmed)
	if strings.EqualFold(trimmed, "none") || lower == "default" {
		return StyleSelection{}, nil
	}
	if canon, ok := claudeBuiltinCanonical[lower]; ok {
		return StyleSelection{Builtin: canon}, nil
	}

	styles, _, err := readLinkedOutputStyles(p)
	if err != nil {
		return StyleSelection{}, err
	}

	var exact, folded []*OutputStyle
	for _, style := range styles {
		stem := strings.TrimSuffix(filepath.Base(style.Ref), ".md")
		switch {
		case style.Name == trimmed || stem == trimmed:
			exact = append(exact, style)
		case strings.EqualFold(style.Name, trimmed) || strings.EqualFold(stem, trimmed):
			folded = append(folded, style)
		}
	}
	for _, matches := range [][]*OutputStyle{exact, folded} {
		if len(matches) == 1 {
			return StyleSelection{Style: matches[0]}, nil
		}
		if len(matches) > 1 {
			refs := make([]string, len(matches))
			for i, m := range matches {
				refs[i] = m.Ref
			}
			return StyleSelection{}, fmt.Errorf("output style %q is ambiguous: matches %s", trimmed, strings.Join(refs, " and "))
		}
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

// SetProfileOutputStyle updates the profile's outputStyle in settings-fragment.json
// and applies it to settings.json, returning the canonical style name ("" when
// cleared) and any uncaptured top-level keys that prevented full regeneration.
func SetProfileOutputStyle(paths *config.Paths, p *Profile, style string) (canonical string, uncaptured []string, err error) {
	trimmed := strings.TrimSpace(style)
	if trimmed != "" && !strings.EqualFold(trimmed, "none") && !strings.EqualFold(trimmed, "default") {
		sel, err := ResolveOutputStyle(p, trimmed)
		if err != nil {
			return "", nil, err
		}
		switch {
		case sel.Style != nil:
			canonical = sel.Style.Name
		case sel.Builtin != "":
			canonical = sel.Builtin
		}
	}

	// Validate settings.json and template before mutating settings-fragment.json.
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
	} else {
		if hasBaseStyle && baseStyle == canonical {
			delete(fragment, "outputStyle")
		} else {
			fragment["outputStyle"] = canonical
		}
	}

	fragmentPath := filepath.Join(p.Path, SettingsFragmentFile)
	if len(fragment) == 0 {
		if err := os.Remove(fragmentPath); err != nil && !os.IsNotExist(err) {
			return "", nil, fmt.Errorf("failed to remove empty settings fragment: %w", err)
		}
	} else {
		if err := writeJSONFile(fragmentPath, fragment); err != nil {
			return "", nil, fmt.Errorf("failed to write settings fragment: %w", err)
		}
	}

	uncaptured, err = ApplySettings(paths, p.Path, p.Manifest, false)
	if err != nil {
		return "", nil, err
	}
	if len(uncaptured) > 0 {
		// Preserve uncaptured edits in settings.json while updating outputStyle.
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

// outputStyleName returns the name a style answers to: frontmatter name, else
// the filename without .md. certain is false when the frontmatter is not valid
// YAML and the name came from a line-by-line guess.
func outputStyleName(file string, data []byte) (name string, certain bool) {
	name = strings.TrimSuffix(file, ".md")
	fm, _, err := splitFrontmatter(data)
	if err == nil {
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

// unquote removes one pair of matching YAML quotes.
func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// selectedOutputStyle reads the outputStyle setting from the profile's
// settings.json, the file Claude Code reads at user level. A project's
// /output-style choice lives in that project's .claude/settings.local.json and
// is deliberately not followed: it is per project, and the other harnesses'
// carriers are global.
func selectedOutputStyle(p *Profile) (string, error) {
	path := filepath.Join(p.Path, "settings.json")
	data, err := os.ReadFile(path)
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

// stripFrontmatter returns a markdown file's body. The fence rules are omp's,
// which tolerate a BOM, CRLF and prose that is not valid YAML.
func stripFrontmatter(text string) string {
	text = strings.TrimPrefix(text, "\ufeff")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && ompFence(lines[0]) {
		for i := 1; i < len(lines); i++ {
			if ompFence(lines[i]) {
				text = strings.Join(lines[i+1:], "\n")
				break
			}
		}
	}
	return strings.TrimSpace(text)
}

// outputStyleCarrier is the file ccp generates to carry a style to a harness
// without output styles. Its header names the source so a reader knows where to
// edit; ownership is decided by the carrier ledger, not by this text. The
// content does not name the harness, so omp and pi sharing a directory cannot
// make their syncs undo each other.
func outputStyleCarrier(p *Profile, s *OutputStyle) string {
	safe := strings.NewReplacer("-->", "-- >").Replace // keep the header one comment
	return fmt.Sprintf("%s — output style '%s' of profile '%s'; edit %s in the hub, not this file. -->\n\n%s\n",
		generatedMarker, safe(s.Name), safe(p.Name), safe(s.Ref), s.Body)
}
