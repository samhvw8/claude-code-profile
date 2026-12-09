package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func OpencodeConfigDir() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "opencode")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "opencode")
}

func opencodeStatePath(paths *config.Paths) string {
	return filepath.Join(paths.CcpDir, "state", "opencode.json")
}

type copyState struct {
	Files   map[string]string `json:"files"`
	Profile string            `json:"profile,omitempty"`
}

func loadCopyState(path string) (*copyState, error) {
	state := &copyState{Files: map[string]string{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return state, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, state); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", path, err)
	}
	if state.Files == nil {
		state.Files = map[string]string{}
	}
	return state, nil
}

func saveCopyState(path string, state *copyState) error {
	return saveCopyStateOpt(path, state, true)
}

func saveCopyStateOpt(path string, state *copyState, sync bool) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomicModeSync(path, append(data, '\n'), 0o644, sync)
}

type copyReport struct {
	Written, Removed, Edited, Occupied []string
}

func syncCopies(dir string, state *copyState, desired map[string][]byte, frozen func(rel string) bool) (copyReport, error) {
	r, _, err := syncCopiesOpt(dir, state, desired, frozen, true, false)
	return r, err
}

func syncCopiesOpt(dir string, state *copyState, desired map[string][]byte, frozen func(rel string) bool, syncWrite, parallel bool) (copyReport, bool, error) {
	var r copyReport
	changed := false
	isFrozen := func(rel string) bool { return frozen != nil && frozen(rel) }
	rels := sortedKeys(desired)
	type writeTask struct {
		rel, prevHash string
		content       []byte
		frozen        bool
	}
	type writeOutcome struct {
		written, occupied, edited, stateEdit bool
		newHash                              string
		err                                  error
	}
	tasks := make([]writeTask, len(rels))
	for i, rel := range rels {
		tasks[i] = writeTask{rel: rel, prevHash: state.Files[rel], content: desired[rel], frozen: isFrozen(rel)}
	}
	if parallel && len(tasks) > 1 {
		seenDirs := map[string]bool{}
		for _, t := range tasks {
			if t.frozen {
				continue
			}
			if d := filepath.Dir(filepath.Join(dir, t.rel)); !seenDirs[d] {
				seenDirs[d] = true
				_ = os.MkdirAll(d, 0o755)
			}
		}
	}
	outcomes := make([]writeOutcome, len(tasks))
	processTask := func(idx int) {
		t := tasks[idx]
		if t.frozen {
			return
		}
		path := filepath.Join(dir, t.rel)
		if info, err := os.Lstat(path); err == nil {
			if !info.Mode().IsRegular() {
				outcomes[idx].occupied = true
				return
			}
			onDisk, readErr := os.ReadFile(path)
			switch {
			case os.IsNotExist(readErr):
			case readErr != nil:
				outcomes[idx].err = readErr
				return
			case string(onDisk) == string(t.content):
				h := hashOf(t.content)
				outcomes[idx].newHash = h
				outcomes[idx].stateEdit = t.prevHash != h
				if info.Mode().Perm() != copyMode(t.rel) {
					outcomes[idx].err = os.Chmod(path, copyMode(t.rel))
				}
				return
			case t.prevHash == "":
				outcomes[idx].occupied = true
				return
			case t.prevHash != hashOf(onDisk):
				outcomes[idx].edited = true
				return
			}
		} else if !os.IsNotExist(err) {
			outcomes[idx].err = err
			return
		}
		if err := writeFileAtomicModeSync(path, t.content, copyMode(t.rel), syncWrite); err != nil {
			outcomes[idx].err = err
			return
		}
		outcomes[idx] = writeOutcome{written: true, newHash: hashOf(t.content), stateEdit: true}
	}
	if parallel {
		runIndexedWorkers(len(tasks), 8, processTask)
	} else {
		for i := range tasks {
			processTask(i)
		}
	}
	for i, o := range outcomes {
		rel := tasks[i].rel
		if o.err != nil {
			return r, changed, o.err
		}
		if o.occupied {
			r.Occupied = append(r.Occupied, rel)
			continue
		}
		if o.edited {
			r.Edited = append(r.Edited, rel)
			continue
		}
		if o.newHash != "" {
			if o.stateEdit {
				state.Files[rel] = o.newHash
				changed = true
			}
			if o.written {
				r.Written = append(r.Written, rel)
			}
		}
	}
	for _, rel := range sortedKeys(state.Files) {
		if _, ok := desired[rel]; ok || isFrozen(rel) {
			continue
		}
		path := filepath.Join(dir, rel)
		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) {
				delete(state.Files, rel)
				changed = true
				continue
			}
			return r, changed, err
		}
		if !info.Mode().IsRegular() {
			r.Edited = append(r.Edited, rel)
			delete(state.Files, rel)
			changed = true
			continue
		}
		onDisk, err := os.ReadFile(path)
		switch {
		case os.IsNotExist(err):
		case err != nil:
			return r, changed, err
		case hashOf(onDisk) != state.Files[rel]:
			r.Edited = append(r.Edited, rel)
		default:
			if err := os.Remove(path); err != nil {
				return r, changed, err
			}
			r.Removed = append(r.Removed, rel)
		}
		delete(state.Files, rel)
		changed = true
	}
	return r, changed, nil
}

func copyMode(rel string) os.FileMode {
	switch filepath.Base(rel) {
	case "mcp_config.json", "hooks.json", "config.toml":
		return 0o600
	}
	return 0o644
}

func OpencodeOptedIn(paths *config.Paths) bool {
	_, err := os.Stat(opencodeStatePath(paths))
	return err == nil
}

func OpencodeSyncedProfile(paths *config.Paths) string {
	state, err := loadCopyState(opencodeStatePath(paths))
	if err != nil {
		return ""
	}
	return state.Profile
}

type OpencodeResult struct {
	Written, Removed, Edited, Occupied, Skipped, Hooks, Style []string
	Instructions                                              string
}

const opencodeStyleFile = "output-style.md"

func OpencodeSync(paths *config.Paths, p *Profile) (OpencodeResult, error) {
	var result OpencodeResult
	dir := OpencodeConfigDir()
	if dir == "" {
		return result, fmt.Errorf("cannot locate opencode's config directory")
	}
	state, err := loadCopyState(opencodeStatePath(paths))
	if err != nil {
		return result, err
	}
	copies, err := syncCopies(dir, state, opencodeDesiredCopies(p, &result), nil)
	result.Written, result.Removed, result.Edited, result.Occupied = copies.Written, copies.Removed, copies.Edited, copies.Occupied
	if err != nil {
		return result, err
	}
	result.Hooks = append(result.Hooks, p.Manifest.Hub.Hooks...)
	state.Profile = p.Name
	if err := saveCopyState(opencodeStatePath(paths), state); err != nil {
		return result, err
	}
	stylePath := filepath.Join(dir, opencodeStyleFile)
	lines, owned, err := syncStyleCarriers(paths, p, carrierGroupOpencode, stylePath)
	result.Style = lines
	if err != nil {
		return result, err
	}
	if owned && !opencodeInstructionsName(dir, opencodeStyleFile) {
		result.Instructions = stylePath
	}
	return result, nil
}

func opencodeInstructionsName(dir, file string) bool {
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil && strings.Contains(string(data), file) {
			return true
		}
	}
	return false
}

func OpencodeFollowProfile(paths *config.Paths, p *Profile) (OpencodeResult, bool, error) {
	if !OpencodeOptedIn(paths) {
		return OpencodeResult{}, false, nil
	}
	result, err := OpencodeSync(paths, p)
	return result, true, err
}

func opencodeDesiredCopies(p *Profile, result *OpencodeResult) map[string][]byte {
	type copyJob struct {
		src, ref, rel string
		convert       func([]byte) ([]byte, error)
	}
	var jobsList []copyJob
	for _, kind := range []struct {
		itemType config.HubItemType
		target   string
		convert  func([]byte) ([]byte, error)
	}{
		{config.HubAgents, "agent", convertOpencodeAgent},
		{config.HubCommands, "command", convertOpencodeCommand},
	} {
		entries, _ := os.ReadDir(filepath.Join(p.Path, string(kind.itemType)))
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".md") {
				jobsList = append(jobsList, copyJob{
					src:     filepath.Join(p.Path, string(kind.itemType), e.Name()),
					ref:     string(kind.itemType) + "/" + e.Name(),
					rel:     kind.target + "/" + e.Name(),
					convert: kind.convert,
				})
			}
		}
	}
	type copyResult struct {
		rel, skipped string
		out          []byte
	}
	res := make([]copyResult, len(jobsList))
	runIndexedWorkers(len(jobsList), 8, func(idx int) {
		j := jobsList[idx]
		data, err := os.ReadFile(j.src)
		if err != nil {
			res[idx] = copyResult{skipped: j.ref + ": " + err.Error()}
			return
		}
		out, err := j.convert(data)
		if err != nil {
			res[idx] = copyResult{skipped: j.ref + ": " + err.Error()}
			return
		}
		res[idx] = copyResult{rel: j.rel, out: out}
	})
	desired := make(map[string][]byte, len(jobsList))
	for _, r := range res {
		if r.skipped != "" {
			if result != nil {
				result.Skipped = append(result.Skipped, r.skipped)
			}
			continue
		}
		desired[r.rel] = r.out
	}
	return desired
}

var claudeToOpencodeTools = map[string]string{
	"Read": "read", "Write": "write", "Edit": "edit", "MultiEdit": "edit",
	"Bash": "bash", "Glob": "glob", "Grep": "grep", "WebFetch": "webfetch",
	"WebSearch": "websearch", "Task": "task", "Agent": "task", "TodoWrite": "todowrite",
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func convertOpencodeAgent(data []byte) ([]byte, error) {
	fm, body, err := splitFrontmatter(data)
	if err != nil {
		return nil, err
	}
	description := stringField(fm, "description")
	if description == "" {
		return nil, fmt.Errorf("no description, which opencode requires")
	}
	out := struct {
		Description string          `yaml:"description"`
		Mode        string          `yaml:"mode"`
		Model       string          `yaml:"model,omitempty"`
		Color       string          `yaml:"color,omitempty"`
		Tools       map[string]bool `yaml:"tools,omitempty"`
	}{Description: description, Mode: "subagent", Model: opencodeModel(fm), Color: stringField(fm, "color")}
	if !hexColor.MatchString(out.Color) {
		out.Color = ""
	}
	if tools := stringField(fm, "tools"); tools != "" {
		out.Tools = map[string]bool{}
		for _, name := range claudeToOpencodeTools {
			out.Tools[name] = false
		}
		for name := range strings.SplitSeq(tools, ",") {
			if oc, ok := claudeToOpencodeTools[strings.TrimSpace(name)]; ok {
				out.Tools[oc] = true
			}
		}
	}
	return joinFrontmatter(out, body)
}

func convertOpencodeCommand(data []byte) ([]byte, error) {
	fm, body, err := splitFrontmatter(data)
	if err != nil {
		return nil, err
	}
	return joinFrontmatter(struct {
		Description string `yaml:"description,omitempty"`
		Model       string `yaml:"model,omitempty"`
	}{stringField(fm, "description"), opencodeModel(fm)}, body)
}

func opencodeModel(fm map[string]any) string {
	if model := stringField(fm, "model"); strings.Contains(model, "/") {
		return model
	}
	return ""
}
