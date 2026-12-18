package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

func AgyConfigDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini", "config")
}

func agyStatePath(paths *config.Paths) string {
	return filepath.Join(paths.CcpDir, "state", "agy.json")
}

func AgyOptedIn(paths *config.Paths) bool {
	_, err := os.Stat(agyStatePath(paths))
	return err == nil
}

func AgySyncedProfile(paths *config.Paths) string {
	state, err := loadCopyState(agyStatePath(paths))
	if err != nil {
		return ""
	}
	return state.Profile
}

type AgyResult struct {
	Written, Linked, Removed, Edited, Occupied, Skipped, Notes, Style, Hooks, Commands, MCP []string
}

const (
	agyRuleLimit        = 24000
	agyRulesTokenBudget = 20000
)

var (
	agyBuiltinAgents = []string{"self", "browser", "research", "deepagent", "review-agent"}
	agyTools         = []string{"read_file", "edit_file", "write_file", "run_command", "manage_task", "search_web"}
	agyAllTools      = []string{"read_file", "edit_file", "write_file", "run_command", "manage_task", "search_web", "ask_question", "invoke_subagent"}
	claudeToAgyTools = map[string][]string{
		"Read": {"read_file"}, "Glob": {"read_file"}, "Grep": {"read_file"}, "LS": {"read_file"}, "NotebookRead": {"read_file"},
		"Edit": {"edit_file"}, "MultiEdit": {"edit_file"}, "NotebookEdit": {"edit_file"},
		"Write":      {"write_file"},
		"Bash":       {"run_command", "manage_task"},
		"BashOutput": {"run_command", "manage_task"},
		"KillShell":  {"run_command", "manage_task"},
		"WebSearch":  {"search_web"}, "WebFetch": {"search_web"},
		"AskUserQuestion": {"ask_question"},
		"Task":            {"invoke_subagent"},
		"Agent":           {"invoke_subagent"},
	}
)

func AgySync(paths *config.Paths, p *Profile) (AgyResult, error) {
	dir := AgyConfigDir()
	if dir == "" {
		return AgyResult{}, fmt.Errorf("cannot locate agy's config directory")
	}
	return agySyncTo(paths, p, dir, dir, agyStatePath(paths), "", false)
}

func agySyncTo(paths *config.Paths, p *Profile, dir, finalDir, statePath, styleOverride string, renderMode bool) (AgyResult, error) {
	var result AgyResult
	state, err := loadCopyState(statePath)
	if err != nil {
		return result, err
	}
	refused := map[string]bool{}
	for _, sub := range []string{"rules", "agents", "skills", "plugins"} {
		if problem := agyDirProblem(filepath.Join(dir, sub), sub); problem != "" {
			refused[sub] = true
			result.Notes = append(result.Notes, problem)
		}
	}
	desired := map[string][]byte{}
	alwaysOnBytes := 0
	if claudeData, err := os.ReadFile(filepath.Join(p.Path, "CLAUDE.md")); err == nil {
		alwaysOnBytes += len(claudeData)
	}
	if !refused[string(config.HubRules)] {
		for _, rule := range profileRules(paths, p) {
			ref := string(config.HubRules) + "/" + rule.Name
			data, err := os.ReadFile(rule.Path)
			if err != nil {
				result.Skipped = append(result.Skipped, ref+": "+err.Error())
				continue
			}
			if !ruleMatchesHarness(data, "agy") {
				continue
			}
			out, trigger, err := convertAgyRuleWithTrigger(data)
			if err != nil {
				result.Skipped = append(result.Skipped, ref+": "+err.Error())
				continue
			}
			if _, dup := desired[ref]; dup {
				result.Skipped = append(result.Skipped, fmt.Sprintf("%s: another profile item already becomes %s", ref, ref))
				continue
			}
			if len(out) > agyRuleLimit {
				result.Notes = append(result.Notes, fmt.Sprintf("%s: %s, over agy's %d-byte rule limit — agy truncates it", ref, ompHumanSize(len(out)), agyRuleLimit))
			}
			if trigger == "always_on" {
				alwaysOnBytes += len(out)
			}
			desired[ref] = out
		}
	}
	if tokens := alwaysOnBytes / 4; tokens > agyRulesTokenBudget {
		result.Notes = append(result.Notes, fmt.Sprintf("always-on context + rules (~%d tokens) exceed agy's %d-token rules budget; agy demotes excess rules to path pointers", tokens, agyRulesTokenBudget))
	}
	if !p.Manifest.AgyCustomAgentsEnabled() {
		result.Notes = append(result.Notes, "agents: disabled by profile.toml [agy] custom_agents = false")
	} else if !refused[string(config.HubAgents)] {
		for _, name := range agyProfileFiles(p, config.HubAgents) {
			ref := string(config.HubAgents) + "/" + name
			data, err := os.ReadFile(filepath.Join(p.Path, string(config.HubAgents), name))
			if err != nil {
				result.Skipped = append(result.Skipped, ref+": "+err.Error())
				continue
			}
			target, out, err := convertAgyAgent(strings.TrimSuffix(name, ".md"), data)
			if err != nil {
				result.Skipped = append(result.Skipped, ref+": "+err.Error())
				continue
			}
			rel := string(config.HubAgents) + "/" + target
			if !strings.HasSuffix(rel, ".md") {
				rel += ".md"
			}
			if _, dup := desired[rel]; dup {
				result.Skipped = append(result.Skipped, fmt.Sprintf("%s: another profile item already becomes %s", ref, rel))
				continue
			}
			desired[rel] = out
		}
	}
	if !refused["plugins"] {
		for rel, data := range agyPluginFiles(paths, p, dir, finalDir, state, &result) {
			desired[rel] = data
		}
	}
	frozen := func(rel string) bool { return refused[strings.SplitN(rel, "/", 2)[0]] }
	copies, stateChanged, err := syncCopiesPersist(dir, state, desired, frozen, !renderMode, renderMode, func(s *copyState) error {
		return saveCopyStateOpt(statePath, s, !renderMode)
	})
	agyPruneEmptyDirs(dir, copies.Removed)
	result.Written, result.Removed, result.Edited, result.Occupied = copies.Written, copies.Removed, copies.Edited, copies.Occupied
	if err != nil {
		if stateChanged {
			_ = saveCopyStateOpt(statePath, state, !renderMode)
		}
		return result, err
	}
	if stateChanged || state.Profile != p.Name {
		state.Profile = p.Name
		if err := saveCopyStateOpt(statePath, state, !renderMode); err != nil {
			return result, err
		}
	}
	if !refused["skills"] {
		if err := agySyncSkills(paths, p, filepath.Join(dir, "skills"), &result); err != nil {
			return result, err
		}
	}
	if err := agySyncAgentsMd(paths, p, dir, &result); err != nil {
		return result, err
	}
	if renderMode {
		return result, syncDirectStyleFile(filepath.Join(dir, "GEMINI.md"), p, styleOverride)
	}
	lines, _, err := syncStyleCarriers(paths, p, carrierGroupAgy, filepath.Join(dir, "GEMINI.md"))
	result.Style = lines
	return result, err
}

func AgyFollowProfile(paths *config.Paths, p *Profile) (AgyResult, bool, error) {
	if !AgyOptedIn(paths) {
		return AgyResult{}, false, nil
	}
	result, err := AgySync(paths, p)
	return result, true, err
}

func agyProfileFiles(p *Profile, itemType config.HubItemType) []string {
	entries, _ := os.ReadDir(filepath.Join(p.Path, string(itemType)))
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names
}

func agySyncSkills(paths *config.Paths, p *Profile, skillsDir string, result *AgyResult) error {
	desiredSkills := ompDesiredLinks(paths, p.Manifest)[config.HubSkills]
	names := sortedKeys(desiredSkills)
	type skillCheck struct {
		name, source, skipped string
		ok, keep              bool
	}
	checks := make([]skillCheck, len(names))
	runIndexedWorkers(len(names), 8, func(idx int) {
		name, source := names[idx], desiredSkills[names[idx]]
		ref := "skills/" + name
		fm, err := ompFrontmatter(filepath.Join(source, "SKILL.md"))
		if err != nil {
			checks[idx] = skillCheck{name: name, keep: true, skipped: fmt.Sprintf("%s: cannot read SKILL.md", ref)}
			return
		}
		if strings.TrimSpace(ompText(fm["description"])) == "" {
			checks[idx] = skillCheck{name: name, skipped: fmt.Sprintf("%s: SKILL.md has no description, which agy requires", ref)}
			return
		}
		checks[idx] = skillCheck{name: name, source: source, ok: true}
	})

	want, keep := make(map[string]string, len(names)), map[string]bool{}
	for _, c := range checks {
		if c.skipped != "" {
			result.Skipped = append(result.Skipped, c.skipped)
		}
		if c.keep {
			keep[c.name] = true
		}
		if c.ok {
			want[c.name] = c.source
		}
	}
	entries, err := os.ReadDir(skillsDir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	realDir, realCcp := ompRealPath(skillsDir), ompRealPath(paths.CcpDir)
	for _, e := range entries {
		if _, wanted := want[e.Name()]; wanted || keep[e.Name()] {
			continue
		}
		linkPath := filepath.Join(skillsDir, e.Name())
		if _, _, ok := resolveCcpLinkCached(linkPath, realDir, realCcp, false); !ok {
			continue
		}
		if err := os.Remove(linkPath); err != nil {
			return err
		}
		result.Removed = append(result.Removed, "skills/"+e.Name())
	}

	wantNames := sortedKeys(want)
	if len(wantNames) == 0 {
		return nil
	}
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		return err
	}
	realDir = ompRealPath(skillsDir)
	realParentCache := make(map[string]string, 4)
	for _, src := range want {
		if parent := filepath.Dir(src); realParentCache[parent] == "" {
			realParentCache[parent] = ompRealPath(parent)
		}
	}
	type linkOutcome struct {
		name   string
		linked bool
		err    error
	}
	outcomes := make([]linkOutcome, len(wantNames))
	runIndexedWorkers(len(wantNames), 8, func(idx int) {
		name := wantNames[idx]
		linked, err := ompReplaceLinkCached(filepath.Join(skillsDir, name), want[name], realDir, realCcp, realParentCache)
		outcomes[idx] = linkOutcome{name: name, linked: linked, err: err}
	})
	for _, o := range outcomes {
		switch {
		case errors.Is(o.err, errOmpPathOccupied):
			result.Occupied = append(result.Occupied, "skills/"+o.name)
		case o.err != nil:
			return fmt.Errorf("link skills/%s: %w", o.name, o.err)
		case o.linked:
			result.Linked = append(result.Linked, "skills/"+o.name)
		}
	}
	return nil
}

func agySyncAgentsMd(paths *config.Paths, p *Profile, dir string, result *AgyResult) error {
	symMgr := symlink.New()
	agentsPath, claudeMd := filepath.Join(dir, "AGENTS.md"), filepath.Join(p.Path, "CLAUDE.md")
	if _, err := os.Stat(claudeMd); err == nil {
		linked, err := ompReplaceLink(symMgr, agentsPath, claudeMd, paths.CcpDir)
		switch {
		case errors.Is(err, errOmpPathOccupied):
			result.Occupied = append(result.Occupied, "AGENTS.md")
		case err != nil:
			return err
		case linked:
			result.Linked = append(result.Linked, "AGENTS.md → CLAUDE.md")
		}
		return nil
	}
	if _, _, isCcpLink := resolveCcpLink(symMgr, agentsPath, paths.CcpDir); isCcpLink {
		if err := os.Remove(agentsPath); err != nil {
			return err
		}
		result.Removed = append(result.Removed, "AGENTS.md (profile has no CLAUDE.md)")
	}
	return nil
}

func AgyManagedLinks(paths *config.Paths) []string {
	dir := AgyConfigDir()
	if dir == "" {
		return nil
	}
	symMgr := symlink.New()
	var links []string
	if agyDirProblem(filepath.Join(dir, "skills"), "skills") == "" {
		entries, _ := os.ReadDir(filepath.Join(dir, "skills"))
		for _, e := range entries {
			path := filepath.Join(dir, "skills", e.Name())
			if _, _, ok := resolveCcpLink(symMgr, path, paths.CcpDir); ok {
				links = append(links, path)
			}
		}
	}
	agentsPath := filepath.Join(dir, "AGENTS.md")
	if _, _, ok := resolveCcpLink(symMgr, agentsPath, paths.CcpDir); ok {
		links = append(links, agentsPath)
	}
	return links
}

func convertAgyRule(data []byte) ([]byte, error) {
	out, _, err := convertAgyRuleWithTrigger(data)
	return out, err
}

func convertAgyRuleWithTrigger(data []byte) ([]byte, string, error) {
	fm, body, err := splitFrontmatterLenient(data)
	if err != nil {
		return nil, "", err
	}
	desc := stringField(fm, "description")
	out := struct {
		Trigger     string `yaml:"trigger"`
		Globs       string `yaml:"globs,omitempty"`
		Description string `yaml:"description,omitempty"`
	}{Trigger: "always_on", Description: desc}
	if globs := agyGlobs(fm["paths"]); len(globs) > 0 {
		out.Trigger, out.Globs = "glob", strings.Join(globs, ", ")
	} else if isExplicitFalse(fm["alwaysApply"]) && desc != "" {
		out.Trigger = "model_decision"
	}
	b, err := joinFrontmatter(out, body)
	return b, out.Trigger, err
}

func isExplicitFalse(v any) bool {
	switch t := v.(type) {
	case bool:
		return !t
	case string:
		return strings.EqualFold(strings.TrimSpace(t), "false")
	}
	return false
}

func agyGlobs(v any) []string {
	var raw []string
	switch t := v.(type) {
	case string:
		raw = splitOutsideBraces(t)
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok {
				raw = append(raw, splitOutsideBraces(s)...)
			}
		}
	}
	var globs []string
	for _, pattern := range raw {
		for _, g := range expandBraces(pattern) {
			g = strings.TrimPrefix(strings.TrimSpace(g), "./")
			if g == "" {
				continue
			}
			if !strings.HasPrefix(g, "/") && !strings.HasPrefix(g, "**/") && g != "**" {
				g = "**/" + g
			}
			if !slices.Contains(globs, g) {
				globs = append(globs, g)
			}
		}
	}
	return globs
}

func splitOutsideBraces(s string) []string {
	var parts []string
	depth, start := 0, 0
	for i, r := range s {
		switch r {
		case '{':
			depth++
		case '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, s[start:])
}

func expandBraces(pattern string) []string {
	open := strings.Index(pattern, "{")
	if open < 0 {
		return []string{pattern}
	}
	depth := 0
	for i := open; i < len(pattern); i++ {
		switch pattern[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				var out []string
				for _, alt := range splitOutsideBraces(pattern[open+1 : i]) {
					out = append(out, expandBraces(pattern[:open]+alt+pattern[i+1:])...)
				}
				return out
			}
		}
	}
	return []string{pattern}
}

func convertAgyAgent(stem string, data []byte) (string, []byte, error) {
	fm, body, err := splitFrontmatterLenient(data)
	if err != nil {
		return "", nil, err
	}
	name := stringField(fm, "name")
	if name == "" {
		name = stem
	}
	if strings.ContainsAny(name, `/\`) {
		return "", nil, fmt.Errorf("name %q is not a file name", name)
	}
	if slices.Contains(agyBuiltinAgents, name) {
		name = "claude-" + name
	}
	description := stringField(fm, "description")
	if description == "" {
		return "", nil, fmt.Errorf("no description, which agy requires")
	}
	out := struct {
		Name        string   `yaml:"name"`
		Description string   `yaml:"description"`
		Tools       []string `yaml:"tools"`
		Subagent    bool     `yaml:"subagent"`
		MainAgent   bool     `yaml:"mainAgent"`
		Model       string   `yaml:"model,omitempty"`
	}{Name: name, Description: description, Tools: agyAgentTools(fm), Subagent: true, Model: agyModel(stringField(fm, "model"))}
	content, err := joinFrontmatter(out, body)
	return name, content, err
}

func agyAgentTools(fm map[string]any) []string {
	grant := map[string]bool{}
	if allowed := claudeToolNames(fm["tools"]); len(allowed) > 0 {
		for _, name := range allowed {
			for _, t := range claudeToAgyTools[name] {
				grant[t] = true
			}
		}
	} else {
		for _, t := range agyTools {
			grant[t] = true
		}
		denied := map[string]bool{}
		for _, raw := range claudeToolEntries(fm["disallowedTools"]) {
			if !strings.Contains(raw, "(") {
				denied[raw] = true
			}
		}
		for src, targets := range map[string][]string{
			"Read": {"read_file"}, "Edit": {"edit_file"}, "Write": {"write_file"}, "Bash": {"run_command", "manage_task"},
		} {
			if denied[src] {
				for _, t := range targets {
					grant[t] = false
				}
			}
		}
		if denied["WebSearch"] && denied["WebFetch"] {
			grant["search_web"] = false
		}
	}
	tools := []string{}
	for _, t := range agyAllTools {
		if grant[t] {
			tools = append(tools, t)
		}
	}
	return tools
}

func claudeToolEntries(v any) []string {
	var raw []string
	switch t := v.(type) {
	case string:
		raw = strings.Split(t, ",")
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok {
				raw = append(raw, s)
			}
		}
	}
	var entries []string
	for _, r := range raw {
		if r = strings.TrimSpace(r); r != "" {
			entries = append(entries, r)
		}
	}
	return entries
}

func claudeToolNames(v any) []string {
	var names []string
	for _, entry := range claudeToolEntries(v) {
		if i := strings.Index(entry, "("); i >= 0 {
			entry = strings.TrimSpace(entry[:i])
		}
		names = append(names, entry)
	}
	return names
}

func agyModel(model string) string {
	switch model {
	case "haiku":
		return "flash"
	case "opus":
		return "pro"
	case "flash", "flash_lite", "pro", "inherit":
		return model
	}
	return ""
}
