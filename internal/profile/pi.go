package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/tree"
)

// HarnessResult summarizes changes made while mirroring a profile into pi.
type HarnessResult struct {
	Root     string
	Written  []string
	Linked   []string
	Removed  []string
	Edited   []string
	Occupied []string
	Skipped  []string
	Style    []string
	Notes    []string
}

func (r HarnessResult) HasChanges() bool {
	return len(r.Written)+len(r.Linked)+len(r.Removed)+len(r.Edited)+
		len(r.Occupied)+len(r.Skipped)+len(r.Style)+len(r.Notes) > 0
}

// HarnessLink describes one symlink tracked in pi state for reset teardown.
type HarnessLink struct {
	Path, Target, Hash string
}

// HarnessLinkUnchanged reports whether a managed symlink still points inside ~/.ccp.
func HarnessLinkUnchanged(l HarnessLink) bool {
	info, err := os.Lstat(l.Path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// RemoveHarnessCopies deletes tracked copies whose contents still match their hash.
func RemoveHarnessCopies(copies []hashedFile) (removed, kept []string) {
	return removeHashedFiles(copies)
}

// PiAgentDir returns pi's user-level agent directory: PI_CODING_AGENT_DIR when
// set, else ~/.pi/agent.
func PiAgentDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR"))
	switch {
	case v == "":
		return filepath.Join(home, ".pi", "agent")
	case v == "~":
		return home
	case strings.HasPrefix(v, "~/"):
		return filepath.Join(home, v[2:])
	default:
		return filepath.Clean(v)
	}
}

func piStatePath(paths *config.Paths) string {
	return filepath.Join(paths.HarnessStateDir(), "pi.json")
}

func HarnessOptedIn(paths *config.Paths, id string) bool {
	if id == harnessPi {
		return PiOptedIn(paths)
	}
	_, err := os.Stat(filepath.Join(paths.HarnessStateDir(), id+".json"))
	return err == nil
}

func HarnessSyncedProfile(paths *config.Paths, id string) string {
	if id != harnessPi {
		return ""
	}
	return PiSyncedProfile(paths)
}

func harnessSyncedProfileFast(paths *config.Paths, id string) string {
	if id != harnessPi {
		return ""
	}
	data, err := os.ReadFile(piStatePath(paths))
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

// PiOptedIn reports whether ccp has synced to pi before.
func PiOptedIn(paths *config.Paths) bool {
	if _, err := os.Stat(piStatePath(paths)); err == nil {
		return true
	}
	ledger, err := loadCarrierLedger(paths)
	return err == nil && ledger.follows(carrierGroupPi)
}

// PiSyncedProfile returns the profile name last synced to pi, or "".
func PiSyncedProfile(paths *config.Paths) string {
	st, err := tree.LoadOwnedState(piStatePath(paths))
	if err != nil {
		return ""
	}
	return st.Profile
}

func piDesired(paths *config.Paths, p *Profile) (copies map[string][]byte, links map[string]string, skipped []string, claudeErr bool) {
	copies = map[string][]byte{}
	links = map[string]string{}
	merged, sk, hadErr := buildMergedContext(paths, p, harnessPi)
	skipped = append(skipped, sk...)
	if hadErr {
		for _, s := range sk {
			if strings.HasPrefix(s, "CLAUDE.md:") {
				claudeErr = true
				break
			}
		}
	}
	if merged != "" {
		copies["AGENTS.md"] = []byte(merged)
	}

	desired := ompDesiredLinks(paths, p.Manifest)
	for name, target := range desired[config.HubSkills] {
		links["skills/"+name] = target
	}
	for name, target := range desired[config.HubCommands] {
		links["prompts/"+name] = target
	}
	return copies, links, skipped, claudeErr
}

// PiSync mirrors p into pi's agent directory and records opt-in for following.
func PiSync(paths *config.Paths, p *Profile) (HarnessResult, error) {
	dir := PiAgentDir()
	if dir == "" {
		return HarnessResult{}, fmt.Errorf("cannot locate pi's agent directory")
	}
	if info, err := os.Lstat(dir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return HarnessResult{}, fmt.Errorf("pi root %s is a symlink; ccp does not write through it", dir)
	}
	if !filepath.IsAbs(dir) {
		return HarnessResult{}, fmt.Errorf("pi root %q must be absolute", dir)
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return HarnessResult{}, err
	}

	statePath := piStatePath(paths)
	st, err := tree.LoadOwnedState(statePath)
	if err != nil {
		return HarnessResult{}, err
	}
	res := HarnessResult{Root: dir}
	copies, desiredLinks, skipped, claudeErr := piDesired(paths, p)
	res.Skipped = append(res.Skipped, skipped...)

	agentsPath := filepath.Join(dir, "AGENTS.md")
	// Upgrade an old ccp profile AGENTS.md symlink (or tracked symlink) to a merged regular file.
	if _, tracked := copies["AGENTS.md"]; tracked {
		if slices.Contains(st.Links, "AGENTS.md") || isProfileCcpLink(agentsPath, paths) {
			if err := os.Remove(agentsPath); err != nil && !os.IsNotExist(err) {
				return res, err
			}
			st.Links = slices.DeleteFunc(st.Links, func(s string) bool { return s == "AGENTS.md" })
		}
	}

	frozen := func(rel string) bool {
		return rel == "AGENTS.md" && claudeErr
	}
	if claudeErr {
		if _, tracked := st.Files["AGENTS.md"]; tracked {
			delete(copies, "AGENTS.md")
		}
	}

	rep, _, err := tree.SyncFiles(dir, st, copies, tree.SyncOptions{
		Frozen:    frozen,
		ModeFn:    copyMode,
		SyncWrite: true,
		Persist: func(s *tree.OwnedState) error {
			s.Profile = p.Name
			s.Root = dir
			return tree.SaveOwnedState(statePath, s, true)
		},
	})
	if err != nil {
		return res, err
	}
	res.Written = append(res.Written, rep.Written...)
	res.Removed = append(res.Removed, rep.Removed...)
	res.Edited = append(res.Edited, rep.Edited...)
	res.Occupied = append(res.Occupied, rep.Occupied...)

	if err := syncPiLinks(paths, dir, st, desiredLinks, &res); err != nil {
		return res, err
	}

	notes, _, styleErr := syncStyleCarriers(paths, p, carrierGroupPi, filepath.Join(dir, "APPEND_SYSTEM.md"))
	res.Style = append(res.Style, notes...)
	if styleErr != nil {
		return res, styleErr
	}

	st.Profile = p.Name
	st.Root = dir
	if err := tree.SaveOwnedState(statePath, st, true); err != nil {
		return res, err
	}
	_ = clearCarrierFollow(paths, carrierGroupPi)
	return res, nil
}

func syncPiLinks(paths *config.Paths, dir string, st *tree.OwnedState, desired map[string]string, res *HarnessResult) error {
	realDir := ompRealPath(dir)
	realCcp := ompRealPath(paths.CcpDir)
	keptLinks := make([]string, 0, len(desired))

	// Prune stale previously tracked links.
	for _, rel := range st.Links {
		if _, want := desired[rel]; want {
			continue
		}
		lp := filepath.Join(dir, filepath.FromSlash(rel))
		info, err := os.Lstat(lp)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 && isManagedCcpSymlink(lp, realDir, realCcp, paths) {
			if err := os.Remove(lp); err != nil {
				return err
			}
			res.Removed = append(res.Removed, rel)
		}
	}

	// Create or update desired links.
	for _, rel := range tree.SortedKeys(desired) {
		target := desired[rel]
		if !targetInsideCcpWithReal(realCcp, target) {
			res.Skipped = append(res.Skipped, rel+": target escapes ~/.ccp")
			continue
		}
		lp := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(lp), 0o755); err != nil {
			return err
		}
		info, err := os.Lstat(lp)
		switch {
		case err == nil && info.Mode()&os.ModeSymlink == 0:
			res.Occupied = append(res.Occupied, rel)
			continue
		case err == nil:
			if cur, rerr := os.Readlink(lp); rerr == nil && cur == target {
				keptLinks = append(keptLinks, rel)
				continue
			}
			if !slices.Contains(st.Links, rel) && !isManagedCcpSymlink(lp, realDir, realCcp, paths) {
				res.Occupied = append(res.Occupied, rel)
				continue
			}
			if err := atomicSymlink(target, lp); err != nil {
				return err
			}
			res.Linked = append(res.Linked, rel)
			keptLinks = append(keptLinks, rel)
		case os.IsNotExist(err):
			if err := atomicSymlink(target, lp); err != nil {
				return err
			}
			res.Linked = append(res.Linked, rel)
			keptLinks = append(keptLinks, rel)
		default:
			return err
		}
	}
	sort.Strings(keptLinks)
	st.Links = keptLinks
	return nil
}

func isManagedCcpSymlink(linkPath, realDir, realCcp string, paths *config.Paths) bool {
	if _, _, ok := resolveCcpLinkCached(linkPath, realDir, realCcp, false); ok {
		return true
	}
	return isProfileCcpLink(linkPath, paths)
}

// PiRemove removes ccp-owned files, links, output-style carriers, state, and
// legacy follow opt-in for pi.
func PiRemove(paths *config.Paths) (HarnessResult, error) {
	dir := PiAgentDir()
	res := HarnessResult{Root: dir}
	statePath := piStatePath(paths)
	st, err := tree.LoadOwnedState(statePath)
	if err != nil {
		return res, err
	}
	root := dir
	if st.Root != "" {
		root = st.Root
	}
	if root != "" {
		rep, err := tree.ResetFiles(root, st)
		if err != nil {
			return res, err
		}
		res.Removed = append(res.Removed, rep.Removed...)
		res.Edited = append(res.Edited, rep.Edited...)

		realDir, realCcp := ompRealPath(root), ompRealPath(paths.CcpDir)
		for _, rel := range st.Links {
			lp := filepath.Join(root, filepath.FromSlash(rel))
			if info, err := os.Lstat(lp); err == nil && info.Mode()&os.ModeSymlink != 0 && isManagedCcpSymlink(lp, realDir, realCcp, paths) {
				if err := os.Remove(lp); err != nil {
					return res, err
				}
				res.Removed = append(res.Removed, rel)
			}
		}
	}
	if carriers, err := OwnedStyleCarriers(paths, carrierGroupPi); err == nil && len(carriers) > 0 {
		removed, kept := RemoveStyleCarriers(carriers)
		for _, p := range removed {
			res.Removed = append(res.Removed, filepath.Base(p))
		}
		for _, p := range kept {
			res.Edited = append(res.Edited, filepath.Base(p))
		}
	}
	if err := os.Remove(statePath); err != nil && !os.IsNotExist(err) {
		return res, err
	}
	if err := clearCarrierFollow(paths, carrierGroupPi); err != nil {
		return res, err
	}
	return res, nil
}

// PiFollowProfile re-syncs after the active profile changed, when opted in.
func PiFollowProfile(paths *config.Paths, p *Profile) (HarnessResult, error) {
	if !PiOptedIn(paths) {
		return HarnessResult{}, nil
	}
	return PiSync(paths, p)
}

// PiManagedLinks returns tracked ccp symlinks in pi's root for 'ccp reset'.
func PiManagedLinks(paths *config.Paths) map[string][]HarnessLink {
	out := map[string][]HarnessLink{}
	st, err := tree.LoadOwnedState(piStatePath(paths))
	if err != nil || st.Root == "" || len(st.Links) == 0 {
		return out
	}
	for _, rel := range st.Links {
		lp := filepath.Join(st.Root, filepath.FromSlash(rel))
		info, err := os.Lstat(lp)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		target, err := os.Readlink(lp)
		if err != nil {
			continue
		}
		out[st.Root] = append(out[st.Root], HarnessLink{Path: lp, Target: target})
	}
	return out
}

// PiManagedCopies returns tracked ccp-generated copies in pi's root for 'ccp reset'.
func PiManagedCopies(paths *config.Paths) map[string][]hashedFile {
	out := map[string][]hashedFile{}
	st, err := tree.LoadOwnedState(piStatePath(paths))
	if err != nil || st.Root == "" || len(st.Files) == 0 {
		return out
	}
	for _, rel := range tree.SortedKeys(st.Files) {
		out[st.Root] = append(out[st.Root], hashedFile{
			path: filepath.Join(st.Root, filepath.FromSlash(rel)),
			hash: st.Files[rel],
		})
	}
	return out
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

func targetInsideCcpWithReal(realCcp, target string) bool {
	if realCcp == "" {
		return false
	}
	realTarget, err := filepath.EvalSymlinks(target)
	return err == nil && isStrictlyUnderDir(realTarget, realCcp)
}

func canonicalLinkPath(p string) string {
	return resolveDeepestPath(filepath.Clean(p))
}

func piManagedLinkSet(paths *config.Paths) map[string]bool {
	set := map[string]bool{}
	st, err := tree.LoadOwnedState(piStatePath(paths))
	if err != nil || st.Root == "" {
		return set
	}
	for _, rel := range st.Links {
		set[canonicalLinkPath(filepath.Join(st.Root, filepath.FromSlash(rel)))] = true
	}
	return set
}

func isProfileCcpLink(linkPath string, paths *config.Paths) bool {
	info, err := os.Lstat(linkPath)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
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
