package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

const harnessCodex = HarnessCodex

var codexSupportedHooks = map[config.HookType]bool{
	config.HookSessionStart:              true,
	config.HookUserPromptSubmit:          true,
	config.HookPreToolUse:                true,
	config.HookPostToolUse:               true,
	config.HookStop:                      true,
	config.HookSubagentStop:              true,
	config.HookType("SubagentStart"):     true,
	config.HookType("PreCompact"):        true,
	config.HookType("PostCompact"):       true,
	config.HookType("PermissionRequest"): true,
	config.HookType("SessionEnd"):        true,
}

var codexReasoningEfforts = map[string]bool{
	"none": true, "minimal": true, "low": true, "medium": true,
	"high": true, "xhigh": true, "max": true,
}

type CodexResult struct {
	Written, Linked, Removed, Edited, Occupied, Skipped, Notes, Hooks, MCP []string
}

func CodexHomeDir() string {
	if v := strings.TrimSpace(os.Getenv("CODEX_HOME")); v != "" {
		return filepath.Clean(v)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex")
}

func codexStatePath(paths *config.Paths) string {
	return filepath.Join(paths.CcpDir, "state", "codex.json")
}

func codexSkillHopDir(paths *config.Paths) string {
	return filepath.Join(paths.CcpDir, "state", "codex-skills")
}

func CodexOptedIn(paths *config.Paths) bool {
	_, err := os.Stat(codexStatePath(paths))
	return err == nil
}

func CodexSyncedProfile(paths *config.Paths) string {
	state, err := loadCopyState(codexStatePath(paths))
	if err != nil {
		return ""
	}
	return state.Profile
}

func CodexSync(paths *config.Paths, p *Profile) (CodexResult, error) {
	dir := CodexHomeDir()
	if dir == "" {
		return CodexResult{}, fmt.Errorf("cannot locate codex home directory")
	}
	return codexSyncTo(paths, p, dir, codexStatePath(paths), "", false)
}

func CodexFollowProfile(paths *config.Paths, p *Profile) (CodexResult, bool, error) {
	if !CodexOptedIn(paths) {
		return CodexResult{}, false, nil
	}
	res, err := CodexSync(paths, p)
	return res, true, err
}

func CodexRemove(paths *config.Paths) (CodexResult, error) {
	var result CodexResult
	dir := CodexHomeDir()
	if dir == "" {
		return result, nil
	}
	statePath := codexStatePath(paths)
	state, err := loadCopyState(statePath)
	if err != nil {
		return result, err
	}
	removed := map[string]bool{}
	for _, rel := range sortedKeys(state.Files) {
		path := filepath.Join(dir, rel)
		onDisk, err := os.ReadFile(path)
		switch {
		case os.IsNotExist(err):
			delete(state.Files, rel)
		case err != nil:
			return result, err
		case hashOf(onDisk) != state.Files[rel]:
			result.Edited = append(result.Edited, rel)
			delete(state.Files, rel)
		default:
			if err := os.Remove(path); err != nil {
				return result, err
			}
			result.Removed = append(result.Removed, rel)
			removed[rel] = true
			delete(state.Files, rel)
		}
	}
	for rel := range removed {
		if d := filepath.Dir(filepath.Join(dir, rel)); d != dir {
			_ = os.Remove(d)
		}
	}
	if err := removeCodexLinks(paths, dir, &result); err != nil {
		return result, err
	}
	if err := os.RemoveAll(codexSkillHopDir(paths)); err != nil {
		return result, err
	}
	if err := os.Remove(statePath); err != nil && !os.IsNotExist(err) {
		return result, err
	}
	return result, nil
}

func removeCodexLinks(paths *config.Paths, dir string, result *CodexResult) error {
	for _, sub := range []string{"skills", "prompts"} {
		subDir := filepath.Join(dir, sub)
		if agyDirProblem(subDir, sub) != "" {
			continue
		}
		entries, err := os.ReadDir(subDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		realSub, realCcp := ompRealPath(subDir), ompRealPath(paths.CcpDir)
		for _, e := range entries {
			linkPath := filepath.Join(subDir, e.Name())
			if _, _, ok := resolveCcpLinkCached(linkPath, realSub, realCcp, false); !ok {
				continue
			}
			if err := os.Remove(linkPath); err != nil {
				return err
			}
			result.Removed = append(result.Removed, sub+"/"+e.Name())
		}
	}
	return nil
}

func CodexManagedLinks(paths *config.Paths) []string {
	dir := CodexHomeDir()
	if dir == "" {
		return nil
	}
	var links []string
	for _, sub := range []string{"skills", "prompts"} {
		subDir := filepath.Join(dir, sub)
		if agyDirProblem(subDir, sub) != "" {
			continue
		}
		entries, _ := os.ReadDir(subDir)
		realSub, realCcp := ompRealPath(subDir), ompRealPath(paths.CcpDir)
		for _, e := range entries {
			p := filepath.Join(subDir, e.Name())
			if _, _, ok := resolveCcpLinkCached(p, realSub, realCcp, false); ok {
				links = append(links, p)
			}
		}
	}
	return links
}

func codexSyncTo(paths *config.Paths, p *Profile, dir, statePath, styleOverride string, renderMode bool) (CodexResult, error) {
	var result CodexResult
	state, err := loadCopyState(statePath)
	if err != nil {
		return result, err
	}
	refused := map[string]bool{}
	for _, sub := range []string{"agents", "skills", "prompts"} {
		if problem := agyDirProblem(filepath.Join(dir, sub), sub); problem != "" {
			refused[sub] = true
			result.Notes = append(result.Notes, problem)
		}
	}

	desired := map[string][]byte{}
	if agentsMD, skipped, err := buildCodexAgentsMD(paths, p, styleOverride); err != nil {
		return result, err
	} else {
		result.Skipped = append(result.Skipped, skipped...)
		if agentsMD != "" {
			desired["AGENTS.md"] = []byte(agentsMD)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "AGENTS.override.md")); err == nil {
		result.Notes = append(result.Notes, "AGENTS.override.md exists in "+dir+"; codex reads it ahead of AGENTS.md")
	}

	if !refused["agents"] {
		for _, name := range agyProfileFiles(p, config.HubAgents) {
			ref := string(config.HubAgents) + "/" + name
			data, err := os.ReadFile(filepath.Join(p.Path, string(config.HubAgents), name))
			if err != nil {
				result.Skipped = append(result.Skipped, ref+": "+err.Error())
				continue
			}
			target, out, err := convertCodexAgent(strings.TrimSuffix(name, ".md"), data)
			if err != nil {
				result.Skipped = append(result.Skipped, ref+": "+err.Error())
				continue
			}
			rel := "agents/" + target + ".toml"
			if _, dup := desired[rel]; dup {
				result.Skipped = append(result.Skipped, fmt.Sprintf("%s: another profile item already becomes %s", ref, rel))
				continue
			}
			desired[rel] = out
		}
	}

	if hooksData, notes := buildCodexHooksJSON(paths, p); len(hooksData) > 0 {
		desired["hooks.json"] = hooksData
		result.Hooks = append(result.Hooks, notes...)
		if !renderMode {
			result.Notes = append(result.Notes, "hooks.json written; review and trust new hooks inside codex via /hooks")
		}
	} else if len(notes) > 0 {
		result.Hooks = append(result.Hooks, notes...)
	}

	frozen := func(rel string) bool { return refused[strings.SplitN(rel, "/", 2)[0]] }
	copies, stateChanged, err := syncCopiesOpt(dir, state, desired, frozen, !renderMode, renderMode)
	agyPruneEmptyDirs(dir, copies.Removed)
	result.Written, result.Removed, result.Edited, result.Occupied = copies.Written, copies.Removed, copies.Edited, copies.Occupied
	if err != nil {
		return result, err
	}
	if stateChanged || state.Profile != p.Name {
		state.Profile = p.Name
		if err := saveCopyStateOpt(statePath, state, !renderMode); err != nil {
			return result, err
		}
	}

	if !refused["skills"] {
		hopDir := codexSkillHopDir(paths)
		if renderMode {
			hopDir = filepath.Join(dir, ".ccp-skill-links")
		}
		if err := codexSyncSkills(paths, p, filepath.Join(dir, "skills"), hopDir, &result); err != nil {
			return result, err
		}
	}
	if !refused["prompts"] {
		if err := codexSyncPrompts(paths, p, filepath.Join(dir, "prompts"), &result); err != nil {
			return result, err
		}
	}
	if !renderMode {
		codexNoteGlobalMCP(p, dir, &result)
	}
	return result, nil
}

func buildCodexAgentsMD(paths *config.Paths, p *Profile, styleOverride string) (string, []string, error) {
	base, skipped, _ := buildMergedContext(paths, p, harnessCodex)
	var sel StyleSelection
	if strings.TrimSpace(styleOverride) != "" {
		var err error
		sel, err = ResolveOutputStyle(p, styleOverride)
		if err != nil {
			return "", skipped, err
		}
	} else {
		sel = ActiveOutputStyle(p)
	}
	styleBody := ""
	if sel.Style != nil {
		styleBody = strings.TrimSpace(sel.Style.Body)
	}
	switch {
	case base == "" && styleBody == "":
		return "", skipped, nil
	case base == "":
		return fmt.Sprintf("<!-- generated by ccp from profile %s (output style %s) -->\n\n%s\n", p.Name, sel.Style.Name, styleBody), skipped, nil
	case styleBody == "":
		return base, skipped, nil
	default:
		return strings.TrimRight(base, "\n") + "\n\n---\n\n" + styleBody + "\n", skipped, nil
	}
}

type codexAgentTOML struct {
	Name                  string `toml:"name"`
	Description           string `toml:"description"`
	DeveloperInstructions string `toml:"developer_instructions"`
	Model                 string `toml:"model,omitempty"`
	ModelReasoningEffort  string `toml:"model_reasoning_effort,omitempty"`
}

func convertCodexAgent(stem string, data []byte) (string, []byte, error) {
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
	desc := stringField(fm, "description")
	if desc == "" {
		return "", nil, fmt.Errorf("no description, which codex requires")
	}
	instructions := strings.TrimSpace(body)
	if instructions == "" {
		instructions = desc
	}
	spec := codexAgentTOML{
		Name:                  name,
		Description:           desc,
		DeveloperInstructions: instructions,
		Model:                 codexAgentModel(stringField(fm, "model")),
	}
	if effort := strings.ToLower(stringField(fm, "effort")); codexReasoningEfforts[effort] {
		spec.ModelReasoningEffort = effort
	}
	out, err := toml.Marshal(spec)
	if err != nil {
		return "", nil, err
	}
	return name, out, nil
}

func codexAgentModel(model string) string {
	m := strings.TrimSpace(model)
	lower := strings.ToLower(m)
	switch {
	case m == "", lower == "inherit", lower == "haiku", lower == "sonnet", lower == "opus", strings.HasPrefix(lower, "claude-"):
		return ""
	default:
		return m
	}
}

func buildCodexHooksJSON(paths *config.Paths, p *Profile) ([]byte, []string) {
	generated, err := GenerateSettingsHooks(paths, p.Path, p.Manifest)
	if err != nil {
		return nil, []string{err.Error()}
	}
	if len(generated) == 0 {
		return nil, nil
	}
	ported := config.NewHooksJSON()
	var notes []string
	types := make([]string, 0, len(generated))
	for t := range generated {
		types = append(types, string(t))
	}
	slices.Sort(types)
	for _, ts := range types {
		ht := config.HookType(ts)
		entries := generated[ht]
		if !codexSupportedHooks[ht] {
			notes = append(notes, ts+": codex has no matching hook event")
			continue
		}
		for _, e := range entries {
			for _, c := range e.Hooks {
				if c.Type == "" || c.Type == "command" {
					ported.AddHook(ht, e.Matcher, c.Command, c.Timeout)
				} else {
					notes = append(notes, fmt.Sprintf("%s (%s): codex only runs command hooks", ts, c.Type))
				}
			}
		}
	}
	if len(ported.Hooks) == 0 {
		return nil, notes
	}
	data, err := json.MarshalIndent(ported, "", "  ")
	if err != nil {
		return nil, append(notes, err.Error())
	}
	return append(data, '\n'), notes
}

func codexSyncSkills(paths *config.Paths, p *Profile, skillsDir, hopDir string, result *CodexResult) error {
	desiredSkills := ompDesiredLinks(paths, p.Manifest)[config.HubSkills]
	want := make(map[string]string, len(desiredSkills))
	usedHops := make(map[string]bool)
	for _, name := range sortedKeys(desiredSkills) {
		src := desiredSkills[name]
		skillMD := filepath.Join(src, "SKILL.md")
		if _, err := os.Stat(skillMD); err != nil {
			result.Skipped = append(result.Skipped, "skills/"+name+": cannot read SKILL.md")
			continue
		}
		target := src
		if linfo, lerr := os.Lstat(skillMD); lerr == nil && linfo.Mode()&os.ModeSymlink != 0 {
			if resolved, rerr := filepath.EvalSymlinks(skillMD); rerr == nil && filepath.Base(resolved) == "SKILL.md" {
				hopPath := filepath.Join(hopDir, name)
				if err := ensureCodexSkillHopLink(hopPath, filepath.Dir(resolved)); err != nil {
					return fmt.Errorf("skill hop %s: %w", name, err)
				}
				target = hopPath
				usedHops[name] = true
			}
		}
		want[name] = target
	}
	if err := pruneCodexSkillHopDir(hopDir, usedHops); err != nil {
		return err
	}
	return codexApplyDirLinks(paths, skillsDir, "skills", want, result)
}

func ensureCodexSkillHopLink(hopPath, realDir string) error {
	if err := os.MkdirAll(filepath.Dir(hopPath), 0o755); err != nil {
		return err
	}
	if info, err := os.Lstat(hopPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if cur, rerr := os.Readlink(hopPath); rerr == nil && cur == realDir {
				return nil
			}
		}
		if err := os.RemoveAll(hopPath); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.Symlink(realDir, hopPath)
}

func pruneCodexSkillHopDir(hopDir string, keep map[string]bool) error {
	entries, err := os.ReadDir(hopDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if keep[e.Name()] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(hopDir, e.Name())); err != nil {
			return err
		}
	}
	if len(keep) == 0 {
		_ = os.Remove(hopDir)
	}
	return nil
}

func codexSyncPrompts(paths *config.Paths, p *Profile, promptsDir string, result *CodexResult) error {
	desired := harnessDesiredLinks(paths, p.Manifest, config.HubCommands)
	want := make(map[string]string, len(desired))
	for _, name := range sortedKeys(desired) {
		if strings.HasSuffix(name, ".md") && !strings.HasPrefix(name, ".") {
			want[name] = desired[name]
		}
	}
	for _, name := range agyProfileFiles(p, config.HubCommands) {
		if _, exists := want[name]; !exists {
			want[name] = filepath.Join(p.Path, string(config.HubCommands), name)
		}
	}
	return codexApplyDirLinks(paths, promptsDir, "prompts", want, result)
}

func codexApplyDirLinks(paths *config.Paths, dir, prefix string, want map[string]string, result *CodexResult) error {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	realDir, realCcp := ompRealPath(dir), ompRealPath(paths.CcpDir)
	for _, e := range entries {
		if _, ok := want[e.Name()]; ok {
			continue
		}
		linkPath := filepath.Join(dir, e.Name())
		if _, _, ok := resolveCcpLinkCached(linkPath, realDir, realCcp, false); !ok {
			continue
		}
		if err := os.Remove(linkPath); err != nil {
			return err
		}
		result.Removed = append(result.Removed, prefix+"/"+e.Name())
	}
	wantNames := sortedKeys(want)
	if len(wantNames) == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	realDir = ompRealPath(dir)
	parentCache := map[string]string{}
	for _, name := range wantNames {
		src := want[name]
		if parent := filepath.Dir(src); parentCache[parent] == "" {
			parentCache[parent] = ompRealPath(parent)
		}
		linked, err := ompReplaceLinkCached(filepath.Join(dir, name), src, realDir, realCcp, parentCache)
		switch {
		case errors.Is(err, errOmpPathOccupied):
			result.Occupied = append(result.Occupied, prefix+"/"+name)
		case err != nil:
			return fmt.Errorf("link %s/%s: %w", prefix, name, err)
		case linked:
			result.Linked = append(result.Linked, prefix+"/"+name)
		}
	}
	return nil
}

func codexGlobalMCPNames(dir string) map[string]bool {
	out := map[string]bool{}
	data, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		return out
	}
	var cfg map[string]any
	if toml.Unmarshal(data, &cfg) != nil {
		return out
	}
	if servers, ok := cfg["mcp_servers"].(map[string]any); ok {
		for name := range servers {
			out[name] = true
		}
	}
	return out
}

func codexNoteGlobalMCP(p *Profile, dir string, result *CodexResult) {
	servers := mcpServersOf(filepath.Join(p.Path, MCPFile))
	if len(servers) == 0 {
		return
	}
	existing := codexGlobalMCPNames(dir)
	for _, name := range sortedKeys(servers) {
		if existing[name] {
			continue
		}
		result.MCP = append(result.MCP, fmt.Sprintf("%s: not in global config.toml; injected in isolated 'ccp run -- codex' sessions", name))
	}
}
