package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/tree"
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

type copyState = tree.OwnedState

type copyReport = tree.SyncReport

func loadCopyState(path string) (*copyState, error) {
	return tree.LoadOwnedState(path)
}

func saveCopyState(path string, state *copyState) error {
	return tree.SaveOwnedState(path, state, true)
}

func saveCopyStateOpt(path string, state *copyState, sync bool) error {
	return tree.SaveOwnedState(path, state, sync)
}

func syncCopies(dir string, state *copyState, desired map[string][]byte, frozen func(rel string) bool) (copyReport, error) {
	r, _, err := syncCopiesOpt(dir, state, desired, frozen, true, false)
	return r, err
}

func syncCopiesOpt(dir string, state *copyState, desired map[string][]byte, frozen func(rel string) bool, syncWrite, parallel bool) (copyReport, bool, error) {
	return syncCopiesPersist(dir, state, desired, frozen, syncWrite, parallel, nil)
}

func syncCopiesPersist(dir string, state *copyState, desired map[string][]byte, frozen func(rel string) bool, syncWrite, parallel bool, persist func(*copyState) error) (copyReport, bool, error) {
	return tree.SyncFiles(dir, state, desired, tree.SyncOptions{
		Frozen:    frozen,
		ModeFn:    copyMode,
		SyncWrite: syncWrite,
		Parallel:  parallel,
		Persist:   persist,
	})
}

func copyMode(rel string) os.FileMode {
	switch filepath.Base(rel) {
	case "mcp_config.json", "hooks.json", "claude-hooks.json", "config.toml":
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
	copies, stateChanged, err := syncCopiesPersist(dir, state, opencodeDesiredCopies(p, &result), nil, true, false, func(s *copyState) error {
		return saveCopyState(opencodeStatePath(paths), s)
	})
	result.Written, result.Removed, result.Edited, result.Occupied = copies.Written, copies.Removed, copies.Edited, copies.Occupied
	if err != nil {
		if stateChanged {
			_ = saveCopyState(opencodeStatePath(paths), state)
		}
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
