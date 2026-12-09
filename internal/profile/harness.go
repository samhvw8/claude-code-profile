package profile

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

//go:embed harnesses/*.toml
var builtinHarnessesFS embed.FS

const (
	HarnessKindTOML      = "toml"
	HarnessKindExec      = "exec"
	HarnessAPIVersion    = 1
	harnessExecPrefix    = "ccp-harness-"
	harnessExecTimeout   = 10 * time.Second
	harnessExecWaitDelay = 2 * time.Second
	harnessMaxOutput     = 16 << 20
	harnessMaxStderr     = 4 << 10
)

var (
	harnessIDRe        = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	reservedHarnessIDs = []string{"claude", "omp", "opencode", "pi", "agy", "codex"}
	envExprRe          = regexp.MustCompile(`\$\{env:([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}`)
)

func ValidateHarnessID(id string) error {
	if !harnessIDRe.MatchString(id) {
		return fmt.Errorf("invalid harness id %q: use 1-32 lowercase letters, digits, or '-' starting with a letter", id)
	}
	if slices.Contains(reservedHarnessIDs, id) {
		return fmt.Errorf("harness id %q is reserved for a built-in harness", id)
	}
	return nil
}

func ExpandHarnessPath(tmpl string) (string, error) {
	s := strings.TrimSpace(tmpl)
	if s == "" {
		return "", errors.New("harness root path is empty")
	}
	var expandErr error
	s = envExprRe.ReplaceAllStringFunc(s, func(match string) string {
		if expandErr != nil {
			return match
		}
		parts := envExprRe.FindStringSubmatch(match)
		name, hasDefault, defVal := parts[1], parts[2] != "", parts[3]
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
		if hasDefault {
			return defVal
		}
		expandErr = fmt.Errorf("environment variable %s is unset or empty in path %q", name, tmpl)
		return ""
	})
	if expandErr != nil {
		return "", expandErr
	}
	if strings.Contains(s, "${") {
		return "", fmt.Errorf("invalid variable expression in path %q", tmpl)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("harness root path %q expanded to empty string", tmpl)
	}
	if s == "~" || strings.HasPrefix(s, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot resolve home directory: %w", err)
		}
		if s == "~" {
			s = home
		} else {
			s = filepath.Join(home, s[2:])
		}
	}
	if !filepath.IsAbs(s) {
		return "", fmt.Errorf("harness root path %q must be absolute (or start with ~/ or ${env:...})", tmpl)
	}
	return filepath.Clean(s), nil
}

type HarnessPlugin struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Kind    string `json:"kind"`
	Builtin bool   `json:"builtin,omitempty"`
	Path    string `json:"path"`
	Root    string `json:"root,omitempty"`
	OptedIn bool   `json:"opted_in"`
	Err     error  `json:"-"`
}

type HarnessManifest struct {
	ID          string              `toml:"id"`
	Name        string              `toml:"name"`
	Root        string              `toml:"root"`
	Context     *HarnessContextSpec `toml:"context"`
	Skills      *HarnessItemSpec    `toml:"skills"`
	Commands    *HarnessItemSpec    `toml:"commands"`
	Agents      *HarnessItemSpec    `toml:"agents"`
	Rules       *HarnessRulesSpec   `toml:"rules"`
	OutputStyle *HarnessStyleSpec   `toml:"output_style"`
}

type HarnessContextSpec struct {
	Mode string `toml:"mode"`
	Link string `toml:"link"`
	File string `toml:"file"`
}

type HarnessItemSpec struct {
	Mode string `toml:"mode"`
	Dir  string `toml:"dir"`
}

type HarnessRulesSpec struct {
	Mode string `toml:"mode"`
	Dir  string `toml:"dir"`
	File string `toml:"file"`
}

type HarnessStyleSpec struct {
	File string `toml:"file"`
}

type HarnessInput struct {
	APIVersion         int                 `json:"api_version"`
	Harness            string              `json:"harness"`
	Profile            string              `json:"profile"`
	ProfileDir         string              `json:"profile_dir"`
	CcpDir             string              `json:"ccp_dir"`
	Home               string              `json:"home"`
	ClaudeMD           *HarnessFileInput   `json:"claude_md,omitempty"`
	OutputStyle        *HarnessStyleInput  `json:"output_style,omitempty"`
	OutputStyleUnknown bool                `json:"output_style_unknown,omitempty"`
	Skills             []HarnessSkillInput `json:"skills,omitempty"`
	Agents             []HarnessFileInput  `json:"agents,omitempty"`
	Rules              []HarnessFileInput  `json:"rules,omitempty"`
	Commands           []HarnessFileInput  `json:"commands,omitempty"`
	Hooks              []string            `json:"hooks,omitempty"`
}

type HarnessFileInput struct {
	Name    string `json:"name,omitempty"`
	Path    string `json:"path"`
	HubPath string `json:"hub_path,omitempty"`
	Content string `json:"content"`
}

type HarnessSkillInput struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	HubPath string `json:"hub_path"`
}

type HarnessStyleInput struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

type HarnessPlan struct {
	APIVersion int               `json:"api_version"`
	Root       string            `json:"root"`
	Links      map[string]string `json:"links,omitempty"`
	Copies     map[string]string `json:"copies,omitempty"`
	StyleFile  string            `json:"style_file,omitempty"`
	Skipped    []string          `json:"skipped,omitempty"`
	Notes      []string          `json:"notes,omitempty"`
	keepCopies []string
}

type HarnessResult struct {
	Root                                                              string
	Written, Linked, Removed, Edited, Occupied, Skipped, Notes, Style []string
}

func (r HarnessResult) HasChanges() bool {
	return len(r.Written)+len(r.Linked)+len(r.Removed)+len(r.Edited)+len(r.Occupied)+len(r.Skipped)+len(r.Notes)+len(r.Style) > 0
}

type harnessState struct {
	Root    string            `json:"root,omitempty"`
	Profile string            `json:"profile,omitempty"`
	Files   map[string]string `json:"files,omitempty"`
	Links   []string          `json:"links,omitempty"`
}

func HarnessSyncedProfile(paths *config.Paths, id string) string {
	st, err := loadHarnessState(paths, harnessStatePath(paths, id))
	if err != nil {
		return ""
	}
	return st.Profile
}

func harnessSyncedProfileFast(paths *config.Paths, id string) string {
	data, err := os.ReadFile(harnessStatePath(paths, id))
	if err != nil {
		return ""
	}
	var hdr struct {
		Profile string `json:"profile"`
	}
	if json.Unmarshal(data, &hdr) != nil {
		return ""
	}
	return hdr.Profile
}

func harnessStatePath(paths *config.Paths, id string) string {
	return filepath.Join(paths.HarnessStateDir(), id+".json")
}

func harnessCarrierGroup(id string) string {
	if id == "pi" {
		return carrierGroupPi
	}
	return "harness:" + id + ":"
}

func HarnessOptedIn(paths *config.Paths, id string) bool {
	_, err := os.Stat(harnessStatePath(paths, id))
	return err == nil
}

func loadHarnessState(paths *config.Paths, path string) (*harnessState, error) {
	st := &harnessState{Files: map[string]string{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, st); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", path, err)
	}
	if st.Files == nil {
		st.Files = map[string]string{}
	}
	if st.Root != "" {
		if !filepath.IsAbs(st.Root) {
			return nil, fmt.Errorf("invalid state %s: root %q must be absolute", path, st.Root)
		}
		st.Root = filepath.Clean(st.Root)
		if err := validateHarnessRoot(paths, st.Root); err != nil {
			return nil, fmt.Errorf("invalid state %s: %w", path, err)
		}
	}
	for rel := range st.Files {
		if err := validateRelHarnessPath(rel); err != nil {
			return nil, fmt.Errorf("invalid state %s file entry %q: %w", path, rel, err)
		}
	}
	for _, rel := range st.Links {
		if err := validateRelHarnessPath(rel); err != nil {
			return nil, fmt.Errorf("invalid state %s link entry %q: %w", path, rel, err)
		}
	}
	return st, nil
}

func saveHarnessState(path string, st *harnessState) error {
	sort.Strings(st.Links)
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, string(data)+"\n")
}

func builtinOptedIn(paths *config.Paths, id string) bool {
	if id == "pi" {
		return PiOptedIn(paths)
	}
	return HarnessOptedIn(paths, id)
}

func loadBuiltinHarness(paths *config.Paths, id string, data []byte) (HarnessPlugin, *HarnessManifest, error) {
	source := "builtin:harnesses/" + id + ".toml"
	p := HarnessPlugin{ID: id, Kind: HarnessKindTOML, Builtin: true, Path: source, OptedIn: builtinOptedIn(paths, id)}
	m, err := parseHarnessManifest(data, source, id)
	if err != nil {
		p.Err = err
		return p, nil, err
	}
	p.Name = m.Name
	root, err := ExpandHarnessPath(m.Root)
	if err != nil {
		p.Err = err
		return p, m, err
	}
	p.Root = root
	return p, m, nil
}

func discoverBuiltinHarnesses(paths *config.Paths) ([]HarnessPlugin, error) {
	entries, err := builtinHarnessesFS.ReadDir("harnesses")
	if err != nil {
		return nil, err
	}
	var out []HarnessPlugin
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".toml") {
			continue
		}
		data, err := builtinHarnessesFS.ReadFile("harnesses/" + e.Name())
		if err != nil {
			return nil, err
		}
		p, _, _ := loadBuiltinHarness(paths, strings.TrimSuffix(e.Name(), ".toml"), data)
		out = append(out, p)
	}
	return out, nil
}

func FindBuiltinHarness(paths *config.Paths, id string) (HarnessPlugin, *HarnessManifest, error) {
	data, err := builtinHarnessesFS.ReadFile("harnesses/" + id + ".toml")
	if err != nil {
		return HarnessPlugin{}, nil, fmt.Errorf("built-in harness %q not found: %w", id, err)
	}
	p, m, err := loadBuiltinHarness(paths, id, data)
	if err != nil {
		return HarnessPlugin{}, nil, err
	}
	return p, m, nil
}

func DiscoverHarnesses(paths *config.Paths) ([]HarnessPlugin, error) {
	builtins, err := discoverBuiltinHarnesses(paths)
	if err != nil {
		return nil, err
	}
	builtinIDs := make(map[string]bool, len(builtins))
	byID := make(map[string]HarnessPlugin, len(builtins))
	for _, b := range builtins {
		builtinIDs[b.ID] = true
		byID[b.ID] = b
	}
	var shadowErrors []HarnessPlugin
	addLocal := func(p HarnessPlugin, validateTOML bool) {
		if err := ValidateHarnessID(p.ID); err != nil {
			p.Err = err
			if builtinIDs[p.ID] {
				shadowErrors = append(shadowErrors, p)
				return
			}
		} else if existing, dup := byID[p.ID]; dup {
			existing.Err = fmt.Errorf("ambiguous harness %q: both %s and %s exist", p.ID, existing.Path, p.Path)
			byID[p.ID] = existing
			return
		} else if validateTOML {
			if m, mErr := loadHarnessManifest(p.Path, p.ID); mErr != nil {
				p.Err = mErr
			} else if root, rErr := ExpandHarnessPath(m.Root); rErr != nil {
				p.Name, p.Err = m.Name, rErr
			} else {
				p.Name, p.Root = m.Name, root
			}
		}
		byID[p.ID] = p
	}

	entries, err := os.ReadDir(paths.HarnessesDir())
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(paths.HarnessesDir(), name)
		info, statErr := os.Stat(fullPath)
		if statErr != nil || info.IsDir() {
			continue
		}
		if strings.HasSuffix(name, ".toml") {
			id := strings.TrimSuffix(name, ".toml")
			addLocal(HarnessPlugin{ID: id, Kind: HarnessKindTOML, Path: fullPath, OptedIn: HarnessOptedIn(paths, id)}, true)
		} else if info.Mode()&0o111 != 0 {
			addLocal(HarnessPlugin{ID: name, Kind: HarnessKindExec, Path: fullPath, OptedIn: HarnessOptedIn(paths, name)}, false)
		}
	}

	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		dirEntries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range dirEntries {
			id, ok := strings.CutPrefix(e.Name(), harnessExecPrefix)
			if !ok || id == "" || ValidateHarnessID(id) != nil {
				continue
			}
			if _, exists := byID[id]; exists {
				continue
			}
			fullPath := filepath.Join(dir, e.Name())
			if info, err := os.Stat(fullPath); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				byID[id] = HarnessPlugin{ID: id, Kind: HarnessKindExec, Path: fullPath, OptedIn: HarnessOptedIn(paths, id)}
			}
		}
	}

	out := make([]HarnessPlugin, 0, len(byID)+len(shadowErrors))
	for _, p := range byID {
		out = append(out, p)
	}
	out = append(out, shadowErrors...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		if out[i].Builtin != out[j].Builtin {
			return out[i].Builtin
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

func FindHarness(paths *config.Paths, id string) (HarnessPlugin, error) {
	if err := ValidateHarnessID(id); err != nil {
		return HarnessPlugin{}, err
	}
	plugins, err := DiscoverHarnesses(paths)
	if err != nil {
		return HarnessPlugin{}, err
	}
	for _, p := range plugins {
		if p.ID == id && !p.Builtin {
			return p, p.Err
		}
	}
	return HarnessPlugin{}, fmt.Errorf("harness %q not found in %s or on PATH (%s%s)", id, paths.HarnessesDir(), harnessExecPrefix, id)
}

func loadHarnessManifest(path, expectedID string) (*HarnessManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseHarnessManifest(data, path, expectedID)
}

func parseHarnessManifest(data []byte, source, expectedID string) (*HarnessManifest, error) {
	var m HarnessManifest
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("invalid harness manifest %s: %w", source, err)
	}
	if m.ID != "" && m.ID != expectedID {
		return nil, fmt.Errorf("harness manifest %s declares id %q, expected %q", source, m.ID, expectedID)
	}
	m.ID = expectedID
	if strings.TrimSpace(m.Root) == "" {
		return nil, fmt.Errorf("harness manifest %s must set root", source)
	}
	if err := validateManifestSpec(&m); err != nil {
		return nil, fmt.Errorf("harness manifest %s: %w", source, err)
	}
	return &m, nil
}

func validateManifestSpec(m *HarnessManifest) error {
	type manifestTarget struct{ section, path string }
	var targets []manifestTarget
	addTarget := func(section, raw string) {
		targets = append(targets, manifestTarget{section, filepath.ToSlash(filepath.Clean(raw))})
	}
	checkItem := func(label string, spec *HarnessItemSpec, allowCopy bool) error {
		if spec == nil {
			return nil
		}
		if spec.Mode != "link" && !(allowCopy && spec.Mode == "copy") {
			if allowCopy {
				return fmt.Errorf("[%s].mode must be \"link\" or \"copy\", got %q", label, spec.Mode)
			}
			return fmt.Errorf("[%s].mode must be \"link\", got %q", label, spec.Mode)
		}
		if err := validateRelHarnessPath(spec.Dir); err != nil {
			return fmt.Errorf("[%s].dir: %w", label, err)
		}
		addTarget("["+label+"].dir", spec.Dir)
		return nil
	}
	checkModeTarget := func(section, mode, link, file string) error {
		linkKey := map[bool]string{true: "link", false: "dir"}[section == "context"]
		switch mode {
		case "", "link":
			if section == "rules" && mode == "" {
				return fmt.Errorf("[rules].mode must be \"link\", \"copy\", or \"merge\", got %q", mode)
			}
			if file != "" {
				return fmt.Errorf("[%s].file is only valid when mode = \"merge\"", section)
			}
			if err := validateRelHarnessPath(link); err != nil {
				return err
			}
			addTarget(fmt.Sprintf("[%s].%s", section, linkKey), link)
			return nil
		case "copy":
			if section != "rules" {
				return fmt.Errorf("[context].mode must be \"link\" or \"merge\", got %q", mode)
			}
			if file != "" {
				return fmt.Errorf("[rules].file is only valid when mode = \"merge\"")
			}
			if err := validateRelHarnessPath(link); err != nil {
				return err
			}
			addTarget("[rules].dir", link)
			return nil
		case "merge":
			if link != "" {
				return fmt.Errorf("[%s].%s is not valid when mode = \"merge\"", section, linkKey)
			}
			if err := validateRelHarnessPath(file); err != nil {
				return err
			}
			addTarget("["+section+"].file", file)
			return nil
		}
		if section == "context" {
			return fmt.Errorf("[context].mode must be \"link\" or \"merge\", got %q", mode)
		}
		return fmt.Errorf("[rules].mode must be \"link\", \"copy\", or \"merge\", got %q", mode)
	}
	if m.Context != nil {
		if err := checkModeTarget("context", m.Context.Mode, m.Context.Link, m.Context.File); err != nil {
			return fmt.Errorf("[context]: %w", err)
		}
	}
	for _, spec := range []struct {
		label     string
		item      *HarnessItemSpec
		allowCopy bool
	}{{"skills", m.Skills, false}, {"commands", m.Commands, true}, {"agents", m.Agents, true}} {
		if err := checkItem(spec.label, spec.item, spec.allowCopy); err != nil {
			return err
		}
	}
	if m.Rules != nil {
		if err := checkModeTarget("rules", m.Rules.Mode, m.Rules.Dir, m.Rules.File); err != nil {
			return fmt.Errorf("[rules]: %w", err)
		}
	}
	if m.OutputStyle != nil {
		if err := validateRelHarnessPath(m.OutputStyle.File); err != nil {
			return fmt.Errorf("[output_style].file: %w", err)
		}
		addTarget("[output_style].file", m.OutputStyle.File)
	}
	for i := 0; i < len(targets); i++ {
		for j := i + 1; j < len(targets); j++ {
			a, b := targets[i], targets[j]
			if a.path == b.path || strings.HasPrefix(b.path, a.path+"/") || strings.HasPrefix(a.path, b.path+"/") {
				return fmt.Errorf("path collision between %s (%q) and %s (%q)", a.section, a.path, b.section, b.path)
			}
		}
	}
	return nil
}

func validateRelHarnessPath(rel string) error {
	if rel == "" {
		return errors.New("path cannot be empty")
	}
	if strings.Contains(rel, "\\") {
		return fmt.Errorf("path %q must use '/' separators", rel)
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") {
		return fmt.Errorf("path %q must be relative to harness root", rel)
	}
	clean := filepath.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %q escapes harness root", rel)
	}
	return nil
}

func harnessDesiredLinks(paths *config.Paths, manifest *Manifest, itemType config.HubItemType) map[string]string {
	out := BundleMemberLinks(paths, manifest, itemType)
	for _, name := range manifest.GetHubItems(itemType) {
		linkName := name
		if itemType == config.HubRules {
			linkName = filepath.Base(name)
		}
		out[linkName] = paths.HubItemPath(itemType, name)
	}
	return out
}

func HarnessBuildPlan(paths *config.Paths, plugin HarnessPlugin, p *Profile) (HarnessPlan, error) {
	if plugin.Err != nil {
		return HarnessPlan{}, plugin.Err
	}
	var plan HarnessPlan
	var err error
	switch {
	case plugin.Builtin:
		_, m, mErr := FindBuiltinHarness(paths, plugin.ID)
		if mErr != nil {
			return HarnessPlan{}, mErr
		}
		plan, err = buildManifestHarnessPlan(paths, plugin.ID, m, p)
	case plugin.Kind == HarnessKindTOML:
		m, mErr := loadHarnessManifest(plugin.Path, plugin.ID)
		if mErr != nil {
			return HarnessPlan{}, mErr
		}
		plan, err = buildManifestHarnessPlan(paths, plugin.ID, m, p)
	case plugin.Kind == HarnessKindExec:
		plan, err = buildExecHarnessPlan(paths, plugin, p)
	default:
		return HarnessPlan{}, fmt.Errorf("unknown harness kind %q", plugin.Kind)
	}
	if err != nil {
		return HarnessPlan{}, err
	}
	if err := validateHarnessPlan(paths, &plan, plugin.Kind == HarnessKindExec); err != nil {
		return HarnessPlan{}, err
	}
	return plan, nil
}

func buildManifestHarnessPlan(paths *config.Paths, id string, m *HarnessManifest, p *Profile) (HarnessPlan, error) {
	root, err := ExpandHarnessPath(m.Root)
	if err != nil {
		return HarnessPlan{}, err
	}
	plan := HarnessPlan{APIVersion: HarnessAPIVersion, Root: root, Links: map[string]string{}, Copies: map[string]string{}}
	applyMerge := func(file string, fn func(*config.Paths, *Profile, string) (string, []string, bool)) {
		targetRel := filepath.ToSlash(filepath.Clean(file))
		merged, skipped, hadReadErr := fn(paths, p, id)
		plan.Skipped = append(plan.Skipped, skipped...)
		if hadReadErr {
			plan.keepCopies = append(plan.keepCopies, targetRel)
		} else if merged != "" {
			plan.Copies[targetRel] = merged
		}
	}
	if m.Context != nil {
		switch m.Context.Mode {
		case "", "link":
			claudeMD := filepath.Join(p.Path, "CLAUDE.md")
			if _, err := os.Stat(claudeMD); err == nil {
				plan.Links[filepath.ToSlash(filepath.Clean(m.Context.Link))] = absClean(claudeMD)
			}
		case "merge":
			applyMerge(m.Context.File, buildMergedContext)
		}
	}
	addItemSpec := func(itemType config.HubItemType, spec *HarnessItemSpec) {
		if spec == nil {
			return
		}
		dir := filepath.ToSlash(filepath.Clean(spec.Dir))
		switch spec.Mode {
		case "link":
			desired := harnessDesiredLinks(paths, p.Manifest, itemType)
			for _, name := range sortedKeys(desired) {
				target := absClean(desired[name])
				if _, err := os.Stat(target); err != nil {
					plan.Skipped = append(plan.Skipped, fmt.Sprintf("%s/%s: target missing or unreadable", itemType, name))
					continue
				}
				if itemType == config.HubRules && !ruleFileMatchesHarness(target, id) {
					continue
				}
				plan.Links[dir+"/"+name] = target
			}
		case "copy":
			copyFile := func(name, path string, isRule bool) {
				data, err := os.ReadFile(path)
				if err != nil {
					plan.Skipped = append(plan.Skipped, fmt.Sprintf("%s/%s: %v", itemType, name, err))
					plan.keepCopies = append(plan.keepCopies, dir+"/"+name)
					return
				}
				if isRule {
					if !ruleMatchesHarness(data, id) {
						return
					}
					data = stripHarnessFrontmatter(data)
				}
				plan.Copies[dir+"/"+name] = string(data)
			}
			if itemType == config.HubRules {
				for _, rule := range profileRules(paths, p) {
					copyFile(rule.Name, rule.Path, true)
				}
				return
			}
			for _, name := range agyProfileFiles(p, itemType) {
				copyFile(name, filepath.Join(p.Path, string(itemType), name), false)
			}
		}
	}
	addItemSpec(config.HubSkills, m.Skills)
	addItemSpec(config.HubCommands, m.Commands)
	addItemSpec(config.HubAgents, m.Agents)
	if m.Rules != nil {
		switch m.Rules.Mode {
		case "link", "copy":
			addItemSpec(config.HubRules, &HarnessItemSpec{Mode: m.Rules.Mode, Dir: m.Rules.Dir})
		case "merge":
			applyMerge(m.Rules.File, buildMergedRules)
		}
	}
	if m.OutputStyle != nil {
		plan.StyleFile = filepath.ToSlash(filepath.Clean(m.OutputStyle.File))
	}
	return plan, nil
}

func buildMergedRulesBody(paths *config.Paths, p *Profile, harnessID string) (string, []string, bool) {
	rules := profileRules(paths, p)
	if len(rules) == 0 {
		return "", nil, false
	}
	var b strings.Builder
	var skipped []string
	written, hadReadErr := 0, false
	for _, rule := range rules {
		data, err := os.ReadFile(rule.Path)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("rules/%s: %v", rule.Name, err))
			hadReadErr = true
			continue
		}
		if !ruleMatchesHarness(data, harnessID) {
			continue
		}
		if written > 0 {
			b.WriteString("\n---\n\n")
		}
		b.WriteString(strings.TrimSpace(string(stripHarnessFrontmatter(data))) + "\n")
		written++
	}
	return b.String(), skipped, hadReadErr
}

func buildMergedRules(paths *config.Paths, p *Profile, harnessID string) (string, []string, bool) {
	body, skipped, hadReadErr := buildMergedRulesBody(paths, p, harnessID)
	if body == "" {
		return "", skipped, hadReadErr
	}
	return fmt.Sprintf("<!-- generated by ccp from profile %s rules -->\n\n%s", p.Name, body), skipped, hadReadErr
}

func buildMergedContext(paths *config.Paths, p *Profile, harnessID string) (string, []string, bool) {
	var skipped []string
	claudeBody, hadReadErr := "", false
	claudeMD := filepath.Join(p.Path, "CLAUDE.md")
	if data, err := os.ReadFile(claudeMD); err != nil {
		if _, lerr := os.Lstat(claudeMD); lerr == nil || !os.IsNotExist(err) {
			skipped = append(skipped, fmt.Sprintf("CLAUDE.md: %v", err))
			hadReadErr = true
		}
	} else {
		claudeBody = strings.TrimSpace(string(data))
	}
	rulesBody, ruleSkipped, ruleReadErr := buildMergedRulesBody(paths, p, harnessID)
	skipped = append(skipped, ruleSkipped...)
	hadReadErr = hadReadErr || ruleReadErr
	rulesBody = strings.TrimSpace(rulesBody)
	if claudeBody == "" && rulesBody == "" {
		return "", skipped, hadReadErr
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<!-- generated by ccp from profile %s (CLAUDE.md + rules) -->\n\n", p.Name)
	if claudeBody != "" {
		b.WriteString(claudeBody)
		if rulesBody != "" {
			b.WriteString("\n\n---\n\n")
		}
	}
	if rulesBody != "" {
		b.WriteString(rulesBody)
	}
	b.WriteString("\n")
	return b.String(), skipped, hadReadErr
}

func buildHarnessInput(paths *config.Paths, harnessID string, p *Profile) HarnessInput {
	home, _ := os.UserHomeDir()
	in := HarnessInput{
		APIVersion: HarnessAPIVersion, Harness: harnessID, Profile: p.Name,
		ProfileDir: absClean(p.Path), CcpDir: absClean(paths.CcpDir), Home: home,
	}
	if desiredHooks := harnessDesiredLinks(paths, p.Manifest, config.HubHooks); len(desiredHooks) > 0 {
		in.Hooks = sortedKeys(desiredHooks)
	}
	claudeMD := filepath.Join(p.Path, "CLAUDE.md")
	if data, err := os.ReadFile(claudeMD); err == nil {
		in.ClaudeMD = &HarnessFileInput{Name: "CLAUDE.md", Path: absClean(claudeMD), Content: string(data)}
	}
	sel := ActiveOutputStyle(p)
	in.OutputStyleUnknown = sel.Unknown
	if sel.Style != nil {
		in.OutputStyle = &HarnessStyleInput{Name: sel.Style.Name, Path: absClean(filepath.Join(p.Path, sel.Style.Ref)), Content: sel.Style.Body}
	}
	desiredSkills := harnessDesiredLinks(paths, p.Manifest, config.HubSkills)
	for _, name := range sortedKeys(desiredSkills) {
		in.Skills = append(in.Skills, HarnessSkillInput{
			Name: name, Path: absClean(filepath.Join(p.Path, string(config.HubSkills), name)), HubPath: absClean(desiredSkills[name]),
		})
	}
	readFiles := func(itemType config.HubItemType) []HarnessFileInput {
		desired := harnessDesiredLinks(paths, p.Manifest, itemType)
		var out []HarnessFileInput
		for _, name := range agyProfileFiles(p, itemType) {
			fp := filepath.Join(p.Path, string(itemType), name)
			data, err := os.ReadFile(fp)
			if err != nil {
				continue
			}
			item := HarnessFileInput{Name: name, Path: absClean(fp), Content: string(data)}
			if hubPath, ok := desired[name]; ok {
				item.HubPath = absClean(hubPath)
			}
			out = append(out, item)
		}
		return out
	}
	in.Agents = readFiles(config.HubAgents)
	desiredRules := harnessDesiredLinks(paths, p.Manifest, config.HubRules)
	for _, rule := range profileRules(paths, p) {
		data, err := os.ReadFile(rule.Path)
		if err != nil || !ruleMatchesHarness(data, harnessID) {
			continue
		}
		item := HarnessFileInput{Name: rule.Name, Path: absClean(rule.Path), Content: string(stripHarnessFrontmatter(data))}
		if hubPath, ok := desiredRules[rule.Name]; ok {
			item.HubPath = absClean(hubPath)
		}
		in.Rules = append(in.Rules, item)
	}
	in.Commands = readFiles(config.HubCommands)
	return in
}

func buildExecHarnessPlan(paths *config.Paths, plugin HarnessPlugin, p *Profile) (HarnessPlan, error) {
	payload, err := json.Marshal(buildHarnessInput(paths, plugin.ID, p))
	if err != nil {
		return HarnessPlan{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), harnessExecTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, plugin.Path)
	cmd.WaitDelay = harnessExecWaitDelay
	cmd.Stdin = bytes.NewReader(payload)
	var stdout cappedBuffer
	stdout.max = harnessMaxOutput
	stderr := &cappedBuffer{max: harnessMaxStderr, truncate: true}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return HarnessPlan{}, fmt.Errorf("harness plugin %q timed out after %s", plugin.ID, harnessExecTimeout)
		}
		if msg := sanitizeStderr(stderr.buf.String()); msg != "" {
			return HarnessPlan{}, fmt.Errorf("harness plugin %q failed: %v (%s)", plugin.ID, err, msg)
		}
		return HarnessPlan{}, fmt.Errorf("harness plugin %q failed: %w", plugin.ID, err)
	}
	var plan HarnessPlan
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(stdout.buf.Bytes())))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&plan); err != nil {
		return HarnessPlan{}, fmt.Errorf("harness plugin %q returned invalid JSON: %w", plugin.ID, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return HarnessPlan{}, fmt.Errorf("harness plugin %q returned trailing data after JSON object", plugin.ID)
	}
	if plan.APIVersion != HarnessAPIVersion {
		return HarnessPlan{}, fmt.Errorf("harness plugin %q returned api_version %d, expected %d", plugin.ID, plan.APIVersion, HarnessAPIVersion)
	}
	if strings.TrimSpace(plan.Root) == "" {
		return HarnessPlan{}, fmt.Errorf("harness plugin %q returned empty root", plugin.ID)
	}
	root, err := ExpandHarnessPath(plan.Root)
	if err != nil {
		return HarnessPlan{}, fmt.Errorf("harness plugin %q root: %w", plugin.ID, err)
	}
	plan.Root = root
	return plan, nil
}

type cappedBuffer struct {
	buf      bytes.Buffer
	max      int
	truncate bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	rem := c.max - c.buf.Len()
	if len(p) > rem {
		if !c.truncate {
			return 0, fmt.Errorf("output exceeded %d bytes", c.max)
		}
		if rem > 0 {
			c.buf.Write(p[:rem])
		}
		return len(p), nil
	}
	return c.buf.Write(p)
}

func sanitizeStderr(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"))
	if s == "" {
		return ""
	}
	var clean strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\t' || (r >= 0x20 && r != 0x7f) {
			clean.WriteRune(r)
		}
	}
	lines := strings.Split(clean.String(), "\n")
	if len(lines) > 3 {
		lines = append(lines[:3], "...")
	}
	out := strings.Join(lines, " | ")
	if runes := []rune(out); len(runes) > 300 {
		out = string(runes[:300]) + "..."
	}
	return out
}

func ValidateHarnessPlan(paths *config.Paths, plan *HarnessPlan) error {
	return validateHarnessPlan(paths, plan, true)
}

func validateHarnessPlan(paths *config.Paths, plan *HarnessPlan, strictTargets bool) error {
	if plan.Root == "" || !filepath.IsAbs(plan.Root) {
		return fmt.Errorf("harness plan root %q must be an absolute path", plan.Root)
	}
	plan.Root = filepath.Clean(plan.Root)
	if err := validateHarnessRoot(paths, plan.Root); err != nil {
		return err
	}
	realCcp, _ := filepath.EvalSymlinks(paths.CcpDir)
	realParentCache := map[string]string{}
	resolveParent := func(dir string) string {
		if r, ok := realParentCache[dir]; ok {
			return r
		}
		r, _ := filepath.EvalSymlinks(dir)
		realParentCache[dir] = r
		return r
	}
	normLinks := make(map[string]string, len(plan.Links))
	for _, rel := range sortedKeys(plan.Links) {
		target := plan.Links[rel]
		if err := validateRelHarnessPath(rel); err != nil {
			return fmt.Errorf("link %q: %w", rel, err)
		}
		cleanRel := filepath.ToSlash(filepath.Clean(rel))
		if _, dup := normLinks[cleanRel]; dup {
			return fmt.Errorf("duplicate link path %q after normalization", cleanRel)
		}
		if !filepath.IsAbs(target) {
			return fmt.Errorf("link %q target %q must be an absolute path", rel, target)
		}
		cleanTarget := filepath.Clean(target)
		var targetOK bool
		if realCcp != "" {
			if linfo, lerr := os.Lstat(cleanTarget); lerr == nil && linfo.Mode()&os.ModeSymlink == 0 {
				if rp := resolveParent(filepath.Dir(cleanTarget)); rp != "" {
					targetOK = isStrictlyUnderDir(filepath.Join(rp, filepath.Base(cleanTarget)), realCcp)
				}
			} else {
				targetOK = targetInsideCcpWithReal(realCcp, cleanTarget)
				if !strictTargets && !targetOK {
					targetOK = targetParentInsideCcpWithReal(realCcp, cleanTarget)
				}
			}
		}
		if !targetOK {
			return fmt.Errorf("link %q target %q must resolve strictly inside %s", rel, target, paths.CcpDir)
		}
		normLinks[cleanRel] = cleanTarget
	}
	plan.Links = normLinks

	normCopies := make(map[string]string, len(plan.Copies))
	for _, rel := range sortedKeys(plan.Copies) {
		if err := validateRelHarnessPath(rel); err != nil {
			return fmt.Errorf("copy %q: %w", rel, err)
		}
		cleanRel := filepath.ToSlash(filepath.Clean(rel))
		if _, dup := normCopies[cleanRel]; dup {
			return fmt.Errorf("duplicate copy path %q after normalization", cleanRel)
		}
		if _, conflict := plan.Links[cleanRel]; conflict {
			return fmt.Errorf("path %q appears in both links and copies", cleanRel)
		}
		normCopies[cleanRel] = plan.Copies[rel]
	}
	plan.Copies = normCopies

	if plan.StyleFile != "" {
		if err := validateRelHarnessPath(plan.StyleFile); err != nil {
			return fmt.Errorf("style_file %q: %w", plan.StyleFile, err)
		}
		plan.StyleFile = filepath.ToSlash(filepath.Clean(plan.StyleFile))
		if _, conflict := plan.Links[plan.StyleFile]; conflict {
			return fmt.Errorf("style_file %q conflicts with a planned link", plan.StyleFile)
		}
		if _, conflict := plan.Copies[plan.StyleFile]; conflict {
			return fmt.Errorf("style_file %q conflicts with a planned copy", plan.StyleFile)
		}
	}

	pathSet := make(map[string]bool, len(plan.Links)+len(plan.Copies)+1)
	for rel := range plan.Links {
		pathSet[rel] = true
	}
	for rel := range plan.Copies {
		pathSet[rel] = true
	}
	if plan.StyleFile != "" {
		pathSet[plan.StyleFile] = true
	}
	for _, rel := range sortedKeys(pathSet) {
		for dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(rel))); dir != "." && dir != ""; dir = filepath.ToSlash(filepath.Dir(filepath.FromSlash(dir))) {
			if pathSet[dir] {
				return fmt.Errorf("conflicting nested paths %q and %q in harness plan", dir, rel)
			}
		}
	}
	return nil
}

func validateHarnessRoot(paths *config.Paths, root string) error {
	clean := filepath.Clean(root)
	resolved := resolveDeepestPath(clean)
	checkPair := func(candidate string) error {
		if candidate == string(filepath.Separator) || filepath.Dir(candidate) == candidate {
			return fmt.Errorf("harness root %q cannot be the filesystem root", root)
		}
		if home, err := os.UserHomeDir(); err == nil {
			for _, h := range pathVariants(home) {
				if SamePath(candidate, h) {
					return fmt.Errorf("harness root %q cannot be the home directory", root)
				}
			}
		}
		for _, bad := range []string{paths.CcpDir, paths.GlobalClaudeDir} {
			if bad == "" {
				continue
			}
			for _, v := range pathVariants(bad) {
				if SamePath(candidate, v) || isStrictlyUnderDir(candidate, v) {
					return fmt.Errorf("harness root %q cannot be inside %s", root, bad)
				}
			}
		}
		return nil
	}
	if err := checkPair(clean); err != nil {
		return err
	}
	if resolved != clean {
		return checkPair(resolved)
	}
	return nil
}

func pathVariants(p string) []string {
	clean := filepath.Clean(p)
	if resolved := resolveDeepestPath(clean); resolved != clean {
		return []string{clean, resolved}
	}
	return []string{clean}
}

func targetInsideCcp(paths *config.Paths, target string) bool {
	realCcp, err := filepath.EvalSymlinks(paths.CcpDir)
	return err == nil && targetInsideCcpWithReal(realCcp, target)
}

func targetInsideCcpWithReal(realCcp, target string) bool {
	if realCcp == "" {
		return false
	}
	realTarget, err := filepath.EvalSymlinks(target)
	return err == nil && isStrictlyUnderDir(realTarget, realCcp)
}

func targetParentInsideCcpWithReal(realCcp, target string) bool {
	if realCcp == "" {
		return false
	}
	if _, err := os.Stat(target); err != nil {
		return false
	}
	realParent, err := filepath.EvalSymlinks(filepath.Dir(target))
	return err == nil && underDir(realParent, realCcp)
}

func isProfileCcpLink(symMgr *symlink.Manager, linkPath string, paths *config.Paths) bool {
	info, err := symMgr.Info(linkPath)
	if err != nil || !info.Exists || !info.IsSymlink {
		return false
	}
	raw, err := os.Readlink(linkPath)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(resolveDeepestPath(filepath.Dir(linkPath)), raw)
	}
	realProfiles := resolveDeepestPath(paths.ProfilesDir)
	return isStrictlyUnderDir(resolveDeepestPath(raw), realProfiles) ||
		isStrictlyUnderDir(filepath.Join(resolveDeepestPath(filepath.Dir(raw)), filepath.Base(raw)), realProfiles)
}

func harnessSyncPlugin(paths *config.Paths, id string, p *Profile, builtin bool) (HarnessResult, error) {
	var (
		plugin HarnessPlugin
		err    error
	)
	if builtin {
		plugin, _, err = FindBuiltinHarness(paths, id)
	} else {
		plugin, err = FindHarness(paths, id)
	}
	if err != nil {
		return HarnessResult{}, err
	}
	plan, err := HarnessBuildPlan(paths, plugin, p)
	if err != nil {
		return HarnessResult{}, err
	}
	return applyHarnessPlan(paths, id, p, plan)
}

func HarnessCheck(paths *config.Paths, id string, p *Profile) (HarnessPlan, error) {
	if plugin, _, err := FindBuiltinHarness(paths, id); err == nil {
		return HarnessBuildPlan(paths, plugin, p)
	}
	plugin, err := FindHarness(paths, id)
	if err != nil {
		return HarnessPlan{}, err
	}
	return HarnessBuildPlan(paths, plugin, p)
}

func HarnessSync(paths *config.Paths, id string, p *Profile) (HarnessResult, error) {
	return harnessSyncPlugin(paths, id, p, false)
}

func HarnessSyncBuiltin(paths *config.Paths, id string, p *Profile) (HarnessResult, error) {
	return harnessSyncPlugin(paths, id, p, true)
}

func applyHarnessPlan(paths *config.Paths, id string, p *Profile, plan HarnessPlan) (result HarnessResult, retErr error) {
	result = HarnessResult{
		Root:    plan.Root,
		Skipped: slices.Clone(plan.Skipped),
		Notes:   slices.Clone(plan.Notes),
	}
	statePath := harnessStatePath(paths, id)
	st, err := loadHarnessState(paths, statePath)
	if err != nil {
		return result, err
	}
	dirty := false
	defer func() {
		if dirty {
			if saveErr := saveHarnessState(statePath, st); saveErr != nil && retErr == nil {
				retErr = saveErr
			}
		}
	}()
	oldRoot := st.Root
	if oldRoot != "" && !SamePath(oldRoot, plan.Root) {
		oldRes, err := cleanHarnessRoot(paths, oldRoot, st)
		result.Removed = append(result.Removed, oldRes.Removed...)
		result.Edited = append(result.Edited, oldRes.Edited...)
		result.Notes = append(result.Notes, oldRes.Notes...)
		dirty = true
		if err != nil {
			return result, err
		}
		if len(st.Files) > 0 || len(st.Links) > 0 {
			return result, fmt.Errorf("cannot move harness %q from %s to %s: refused entries remain in %s (resolve symlinked directories first)", id, oldRoot, plan.Root, oldRoot)
		}
	}
	st.Root, st.Profile, dirty = plan.Root, p.Name, true

	symMgr := symlink.New()
	seenNotes := map[string]bool{}
	addNote := func(note string) {
		if note != "" && !seenNotes[note] {
			seenNotes[note] = true
			result.Notes = append(result.Notes, note)
		}
	}
	var keptLinks []string
	for i, rel := range st.Links {
		if problem := parentDirProblem(plan.Root, rel); problem != "" {
			addNote(problem)
			keptLinks = append(keptLinks, rel)
			continue
		}
		if _, wanted := plan.Links[rel]; wanted {
			keptLinks = append(keptLinks, rel)
			continue
		}
		linkPath := filepath.Join(plan.Root, filepath.FromSlash(rel))
		if _, _, ok := resolveCcpLink(symMgr, linkPath, paths.CcpDir); ok {
			if err := os.Remove(linkPath); err != nil && !os.IsNotExist(err) {
				st.Links, dirty = append(keptLinks, st.Links[i:]...), true
				return result, err
			}
			if _, upgrading := plan.Copies[rel]; !upgrading && plan.StyleFile != rel {
				result.Removed = append(result.Removed, rel)
			}
			dirty = true
		}
	}
	st.Links = keptLinks

	refusedProblems := map[string]string{}
	checkRel := func(rel string) {
		if problem := parentDirProblem(plan.Root, rel); problem != "" {
			refusedProblems[rel] = problem
			addNote(problem)
		}
	}
	for _, m := range []map[string]string{plan.Copies, plan.Links, st.Files} {
		for rel := range m {
			checkRel(rel)
		}
	}
	for _, rel := range st.Links {
		checkRel(rel)
	}
	if plan.StyleFile != "" {
		checkRel(plan.StyleFile)
	}
	keepCopies := make(map[string]bool, len(plan.keepCopies))
	for _, rel := range plan.keepCopies {
		keepCopies[rel] = true
	}
	frozen := func(rel string) bool { return refusedProblems[rel] != "" || keepCopies[rel] }

	group, keepStylePath := harnessCarrierGroup(id), ""
	if plan.StyleFile != "" {
		keepStylePath = filepath.Join(plan.Root, filepath.FromSlash(plan.StyleFile))
	}
	if err := retireOtherHarnessStyleCarriers(paths, group, []string{oldRoot, plan.Root}, keepStylePath, &result); err != nil {
		return result, err
	}
	for _, rel := range sortedKeys(plan.Copies) {
		if !frozen(rel) {
			copyPath := filepath.Join(plan.Root, filepath.FromSlash(rel))
			if isProfileCcpLink(symMgr, copyPath, paths) {
				if err := os.Remove(copyPath); err != nil {
					return result, err
				}
			}
		}
	}
	desiredCopies := make(map[string][]byte, len(plan.Copies))
	for rel, content := range plan.Copies {
		desiredCopies[rel] = []byte(content)
	}
	if err := applyCopySync(plan.Root, st, desiredCopies, frozen, &result); err != nil {
		return result, err
	}
	dirty = true

	nextLinks := map[string]bool{}
	for _, rel := range st.Links {
		nextLinks[rel] = true
	}
	for _, rel := range sortedKeys(plan.Links) {
		if frozen(rel) {
			continue
		}
		linked, err := ompReplaceLink(symMgr, filepath.Join(plan.Root, filepath.FromSlash(rel)), plan.Links[rel], paths.CcpDir)
		switch {
		case errors.Is(err, errOmpPathOccupied):
			result.Occupied = append(result.Occupied, rel)
		case err != nil:
			st.Links = sortedKeys(nextLinks)
			return result, fmt.Errorf("link %s: %w", rel, err)
		default:
			nextLinks[rel] = true
			if linked {
				result.Linked = append(result.Linked, rel)
			}
		}
	}
	st.Links = sortedKeys(nextLinks)
	if plan.StyleFile != "" && !frozen(plan.StyleFile) {
		lines, _, err := syncStyleCarriers(paths, p, group, keepStylePath)
		result.Style = lines
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

func retireOtherHarnessStyleCarriers(paths *config.Paths, group string, roots []string, keepPath string, result *HarnessResult) error {
	checkSafe := func(target string) string {
		for _, root := range roots {
			if root == "" {
				continue
			}
			if rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target)); err == nil &&
				rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				if problem := parentDirProblem(root, filepath.ToSlash(rel)); problem != "" {
					return problem
				}
			}
		}
		return ""
	}
	removed, edited, notes, err := retireStyleCarrierGroup(paths, group, keepPath, checkSafe)
	result.Removed = append(result.Removed, removed...)
	result.Edited = append(result.Edited, edited...)
	result.Notes = append(result.Notes, notes...)
	return err
}

func applyCopySync(root string, st *harnessState, desired map[string][]byte, frozen func(string) bool, res *HarnessResult) error {
	cs := &copyState{Files: st.Files}
	copies, err := syncCopies(root, cs, desired, frozen)
	st.Files = cs.Files
	res.Written = append(res.Written, copies.Written...)
	res.Removed = append(res.Removed, copies.Removed...)
	res.Edited = append(res.Edited, copies.Edited...)
	res.Occupied = append(res.Occupied, copies.Occupied...)
	return err
}

func cleanHarnessRoot(paths *config.Paths, root string, st *harnessState) (HarnessResult, error) {
	var res HarnessResult
	refused, seenNotes := map[string]bool{}, map[string]bool{}
	checkRel := func(rel string) {
		if problem := parentDirProblem(root, rel); problem != "" {
			refused[rel] = true
			if !seenNotes[problem] {
				seenNotes[problem] = true
				res.Notes = append(res.Notes, problem)
			}
		}
	}
	for rel := range st.Files {
		checkRel(rel)
	}
	for _, rel := range st.Links {
		checkRel(rel)
	}
	frozen := func(rel string) bool { return refused[rel] }
	if err := applyCopySync(root, st, nil, frozen, &res); err != nil {
		return res, err
	}
	symMgr := symlink.New()
	var remaining []string
	for i, rel := range st.Links {
		if frozen(rel) {
			remaining = append(remaining, rel)
			continue
		}
		linkPath := filepath.Join(root, filepath.FromSlash(rel))
		if _, _, ok := resolveCcpLink(symMgr, linkPath, paths.CcpDir); ok {
			if err := os.Remove(linkPath); err != nil && !os.IsNotExist(err) {
				st.Links = append(remaining, st.Links[i:]...)
				return res, err
			}
			res.Removed = append(res.Removed, rel)
		}
	}
	st.Links = remaining
	return res, nil
}

func HarnessRemove(paths *config.Paths, id string) (HarnessResult, error) {
	if err := ValidateHarnessID(id); err != nil {
		return HarnessResult{}, err
	}
	return harnessRemoveByID(paths, id)
}

func harnessRemoveByID(paths *config.Paths, id string) (HarnessResult, error) {
	var result HarnessResult
	statePath := harnessStatePath(paths, id)
	st, err := loadHarnessState(paths, statePath)
	if err != nil {
		return result, err
	}
	result.Root = st.Root
	if st.Root != "" {
		cleanRes, err := cleanHarnessRoot(paths, st.Root, st)
		result.Removed = append(result.Removed, cleanRes.Removed...)
		result.Edited = append(result.Edited, cleanRes.Edited...)
		result.Notes = append(result.Notes, cleanRes.Notes...)
		if err != nil {
			_ = saveHarnessState(statePath, st)
			return result, err
		}
	}
	roots := []string{st.Root}
	if st.Root == "" && id == "pi" {
		if piDir := PiAgentDir(); piDir != "" {
			roots = []string{piDir}
		}
	}
	if err := retireOtherHarnessStyleCarriers(paths, harnessCarrierGroup(id), roots, "", &result); err != nil {
		_ = saveHarnessState(statePath, st)
		return result, err
	}
	if len(st.Files) > 0 || len(st.Links) > 0 {
		if err := saveHarnessState(statePath, st); err != nil {
			return result, err
		}
		return result, fmt.Errorf("harness %q still has refused entries under %s; resolve symlinked directories and rerun remove", id, st.Root)
	}
	if err := os.Remove(statePath); err != nil && !os.IsNotExist(err) {
		return result, err
	}
	return result, nil
}

type HarnessFollowResult struct {
	ID     string
	Result HarnessResult
	Err    error
}

func HarnessFollowAll(paths *config.Paths, p *Profile) []HarnessFollowResult {
	return HarnessFollowExcept(paths, p, nil)
}

func harnessStateIDs(paths *config.Paths, includePi bool) []string {
	entries, err := os.ReadDir(paths.HarnessStateDir())
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if !(includePi && id == "pi") && ValidateHarnessID(id) != nil {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

func forEachHarnessState(paths *config.Paths, includePi bool, fn func(id string, st *harnessState)) {
	for _, id := range harnessStateIDs(paths, includePi) {
		if st, err := loadHarnessState(paths, harnessStatePath(paths, id)); err == nil && st.Root != "" {
			fn(id, st)
		}
	}
}

func HarnessFollowExcept(paths *config.Paths, p *Profile, skip []string) []HarnessFollowResult {
	var out []HarnessFollowResult
	for _, id := range harnessStateIDs(paths, false) {
		if !slices.Contains(skip, id) {
			res, err := HarnessSync(paths, id, p)
			out = append(out, HarnessFollowResult{ID: id, Result: res, Err: err})
		}
	}
	return out
}

type HarnessLink struct{ Path, Target string }

func HarnessManagedLinks(paths *config.Paths) map[string][]HarnessLink {
	symMgr := symlink.New()
	out := map[string][]HarnessLink{}
	forEachHarnessState(paths, true, func(_ string, st *harnessState) {
		for _, rel := range st.Links {
			if parentDirProblem(st.Root, rel) != "" {
				continue
			}
			linkPath := filepath.Join(st.Root, filepath.FromSlash(rel))
			if _, _, ok := resolveCcpLink(symMgr, linkPath, paths.CcpDir); ok {
				if rawTarget, err := os.Readlink(linkPath); err == nil {
					out[st.Root] = append(out[st.Root], HarnessLink{Path: linkPath, Target: rawTarget})
				}
			}
		}
	})
	return out
}

func HarnessLinkUnchanged(link HarnessLink) bool {
	info, err := os.Lstat(link.Path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return false
	}
	cur, err := os.Readlink(link.Path)
	return err == nil && cur == link.Target
}

func canonicalLinkPath(p string) string {
	clean := filepath.Clean(p)
	return filepath.Join(resolveDeepestPath(filepath.Dir(clean)), filepath.Base(clean))
}

func piManagedLinkSet(paths *config.Paths) map[string]bool {
	st, err := loadHarnessState(paths, harnessStatePath(paths, "pi"))
	if err != nil || st.Root == "" || len(st.Links) == 0 {
		return nil
	}
	out := make(map[string]bool, len(st.Links))
	for _, rel := range st.Links {
		if parentDirProblem(st.Root, rel) == "" {
			out[canonicalLinkPath(filepath.Join(st.Root, filepath.FromSlash(rel)))] = true
		}
	}
	return out
}

type HarnessCopy struct {
	Path string
	hash string
}

func HarnessManagedCopies(paths *config.Paths) map[string][]HarnessCopy {
	out := map[string][]HarnessCopy{}
	forEachHarnessState(paths, true, func(_ string, st *harnessState) {
		for _, rel := range sortedKeys(st.Files) {
			if parentDirProblem(st.Root, rel) != "" {
				continue
			}
			copyPath := filepath.Join(st.Root, filepath.FromSlash(rel))
			if info, err := os.Lstat(copyPath); err == nil && info.Mode().IsRegular() {
				out[st.Root] = append(out[st.Root], HarnessCopy{Path: copyPath, hash: st.Files[rel]})
			}
		}
	})
	return out
}

func RemoveHarnessCopies(copies []HarnessCopy) (removed, kept []string) {
	files := make([]hashedFile, len(copies))
	for i, c := range copies {
		files[i] = hashedFile{path: c.Path, hash: c.hash}
	}
	return removeHashedFiles(files)
}
