package profile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/store"
	"github.com/samhvw8/claude-code-profile/internal/tree"
)

func RenderKey(profileName, styleOverride string) (string, error) {
	if !isSafeSingleSegment(profileName) {
		return "", fmt.Errorf("invalid profile name for render key: %q", profileName)
	}
	trimmed := strings.TrimSpace(styleOverride)
	if trimmed == "" {
		return profileName, nil
	}
	key := profileName + "--style-" + slugifyStyleKey(trimmed)
	if !isSafeSingleSegment(key) {
		return "", fmt.Errorf("invalid render key %q", key)
	}
	return key, nil
}

func isSafeSingleSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\")
}

func slugifyStyleKey(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case !lastDash:
			b.WriteByte('-')
			lastDash = true
		}
	}
	if slug := strings.Trim(b.String(), "-"); slug != "" {
		return slug
	}
	return "style"
}

func stringSet(words string) map[string]bool {
	fields := strings.Fields(words)
	m := make(map[string]bool, len(fields))
	for _, w := range fields {
		m[w] = true
	}
	return m
}

func renderSession(harness string, paths *config.Paths, p *Profile, styleOverride string, at func(*config.Paths, *Profile, string, string) (string, error)) (string, error) {
	return renderSessionStage(harness, paths, p, styleOverride, func(paths *config.Paths, p *Profile, canonicalOverride, stageDir, _ string) (string, error) {
		return at(paths, p, canonicalOverride, stageDir)
	})
}

func renderSessionStage(harness string, paths *config.Paths, p *Profile, styleOverride string, stageFn func(*config.Paths, *Profile, string, string, string) (string, error)) (string, error) {
	key, canonicalOverride, err := resolveRenderStyleKey(p, styleOverride)
	if err != nil {
		return "", err
	}
	fp := computeRenderFingerprint(harness, paths, p, canonicalOverride)
	baseDir := filepath.Dir(paths.RenderDir(harness, key))
	snapName := key + "--" + fp[:12]
	finalDir := filepath.Join(baseDir, snapName)
	dir, _, err := tree.Materialize(baseDir, snapName, func(stageDir string) error {
		_, err := stageFn(paths, p, canonicalOverride, stageDir, finalDir)
		return err
	})
	return dir, err
}

func renderWithCache(harness string, paths *config.Paths, p *Profile, styleOverride, renderRoot, claudeSentinel string, sentinels []string, build func(root string) error) (string, error) {
	if abs, err := filepath.Abs(renderRoot); err == nil {
		renderRoot = abs
	}
	if err := os.MkdirAll(renderRoot, 0o700); err != nil {
		return "", err
	}
	fp := computeRenderFingerprint(harness, paths, p, styleOverride)
	checks := sentinels
	if claudeSentinel != "" {
		if _, err := os.Stat(filepath.Join(p.Path, "CLAUDE.md")); err == nil {
			checks = append(append([]string(nil), sentinels...), claudeSentinel)
		}
	}
	if renderCacheHit(renderRoot, fp, checks) {
		return renderRoot, nil
	}
	_ = os.Remove(filepath.Join(renderRoot, renderFingerprintFile))
	if err := build(renderRoot); err != nil {
		return "", err
	}
	if err := writeRenderFingerprint(renderRoot, fp); err != nil {
		return "", err
	}
	return renderRoot, nil
}

func syncRenderCopies(renderRoot string, desired map[string][]byte) error {
	statePath := filepath.Join(renderRoot, ".ccp-state.json")
	state, err := loadCopyState(statePath)
	if err != nil {
		return err
	}
	_, stateMissing := os.Lstat(statePath)
	_, changed, err := syncCopiesPersist(renderRoot, state, desired, nil, false, true, func(s *copyState) error {
		return saveCopyStateOpt(statePath, s, false)
	})
	if err != nil {
		if changed {
			_ = saveCopyStateOpt(statePath, state, false)
		}
		return err
	}
	if changed || os.IsNotExist(stateMissing) {
		return saveCopyStateOpt(statePath, state, false)
	}
	return nil
}

func syncAllowlistLinks(srcDir, dstDir string, names []string) error {
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return err
	}
	for _, name := range names {
		if !isSafeSingleSegment(name) {
			return fmt.Errorf("unsafe allowlist entry %q", name)
		}
		src, dst := filepath.Join(srcDir, name), filepath.Join(dstDir, name)
		if _, srcErr := os.Lstat(src); os.IsNotExist(srcErr) {
			if info, dstErr := os.Lstat(dst); dstErr == nil && info.Mode()&os.ModeSymlink != 0 {
				if err := os.Remove(dst); err != nil {
					return err
				}
			}
			continue
		} else if srcErr != nil {
			return srcErr
		}
		if info, dstErr := os.Lstat(dst); dstErr == nil {
			if info.Mode()&os.ModeSymlink == 0 {
				continue
			}
			if cur, err := os.Readlink(dst); err == nil && cur == src {
				continue
			}
			if err := atomicSymlink(src, dst); err != nil {
				return err
			}
			continue
		} else if !os.IsNotExist(dstErr) {
			return dstErr
		}
		if err := atomicSymlink(src, dst); err != nil {
			return err
		}
	}
	return nil
}

func syncDirectStyleFile(path string, p *Profile, styleOverride string) error {
	sel, err := ResolveOutputStyle(p, styleOverride)
	if err != nil || sel.Unknown {
		return err
	}
	if sel.Style == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return writeRenderFileIfChanged(path, []byte(outputStyleCarrier(p, sel.Style)), 0o644)
}

func syncRenderSymlinks(dir string, desired map[string]string, ccpDir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	realDir, realCcp := ompRealPath(dir), ompRealPath(ccpDir)
	for _, e := range entries {
		if _, wanted := desired[e.Name()]; wanted {
			continue
		}
		linkPath := filepath.Join(dir, e.Name())
		if _, _, ok := resolveCcpLinkCached(linkPath, realDir, realCcp, false); !ok {
			continue
		}
		if err := os.Remove(linkPath); err != nil {
			return err
		}
	}
	names := sortedKeys(desired)
	if len(names) == 0 {
		return nil
	}
	realParentCache := make(map[string]string, 4)
	for _, target := range desired {
		parent := filepath.Dir(target)
		if _, ok := realParentCache[parent]; !ok {
			realParentCache[parent] = ompRealPath(parent)
		}
	}
	errs := make([]error, len(names))
	runIndexedWorkers(len(names), 8, func(idx int) {
		name := names[idx]
		_, errs[idx] = ompReplaceLinkCached(filepath.Join(dir, name), desired[name], realDir, realCcp, realParentCache)
	})
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func resolveRenderStyleKey(p *Profile, styleOverride string) (key, canonicalOverride string, err error) {
	trimmed := strings.TrimSpace(styleOverride)
	if trimmed == "" {
		k, err := RenderKey(p.Name, "")
		return k, "", err
	}
	sel, err := ResolveOutputStyle(p, trimmed)
	if err != nil {
		return "", "", err
	}
	canonicalOverride = "none"
	if sel.Style != nil {
		canonicalOverride = sel.Style.Name
	}
	k, err := RenderKey(p.Name, canonicalOverride)
	return k, canonicalOverride, err
}

func writeRenderFileIfChanged(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink == 0 {
		if cur, rerr := os.ReadFile(path); rerr == nil && string(cur) == string(data) && info.Mode().Perm() == mode.Perm() {
			return nil
		}
	}
	return writeFileAtomicModeSync(path, data, mode, false)
}

func ensureRenderSymlink(linkPath, target, ccpDir string) error {
	realDir, realCcp := ompRealPath(filepath.Dir(linkPath)), ompRealPath(ccpDir)
	if target == "" {
		if _, _, ok := resolveCcpLinkCached(linkPath, realDir, realCcp, false); ok {
			if err := os.Remove(linkPath); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o700); err != nil {
		return err
	}
	_, err := ompReplaceLinkCached(linkPath, target, realDir, realCcp, nil)
	return err
}

func envValue(env []string, key string) string {
	prefix, val := key+"=", ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, prefix); ok {
			val = v
		}
	}
	return val
}

func hasCLIFlag(args []string, names ...string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		for _, name := range names {
			if arg == "--"+name || arg == "-"+name ||
				strings.HasPrefix(arg, "--"+name+"=") || strings.HasPrefix(arg, "-"+name+"=") {
				return true
			}
		}
	}
	return false
}

func cliEqFlagValues(args []string, names ...string) []string {
	var vals []string
	for _, arg := range args {
		if arg == "--" {
			break
		}
		for _, name := range names {
			if v, ok := strings.CutPrefix(arg, "--"+name+"="); ok {
				vals = append(vals, v)
			} else if v, ok := strings.CutPrefix(arg, "-"+name+"="); ok {
				vals = append(vals, v)
			}
		}
	}
	return vals
}

func firstPositionalArg(args []string, valueFlags map[string]bool) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return ""
		}
		if strings.HasPrefix(a, "-") {
			if !strings.Contains(a, "=") {
				name := strings.TrimPrefix(strings.TrimPrefix(a, "--"), "-")
				if valueFlags[name] && i+1 < len(args) && args[i+1] != "--" && !strings.HasPrefix(args[i+1], "-") {
					i++
				}
			}
			continue
		}
		return a
	}
	return ""
}

func stripBOM(data []byte) []byte {
	return []byte(strings.TrimPrefix(string(data), "\ufeff"))
}

func globalCarrierCurrent(paths *config.Paths, p *Profile, group, globalDir, relPath string) bool {
	if globalDir == "" {
		return false
	}
	return globalStyleCarrierCurrent(paths, p, group, filepath.Join(globalDir, relPath))
}

func globalStyleCarrierCurrent(paths *config.Paths, p *Profile, group, stylePath string) bool {
	sel := ActiveOutputStyle(p)
	if sel.Unknown {
		return true
	}
	data, err := os.ReadFile(stylePath)
	if sel.Style == nil {
		if os.IsNotExist(err) {
			return true
		}
		if carriers, cErr := OwnedStyleCarriers(paths, group); cErr == nil {
			for _, c := range carriers {
				if SamePath(c.Path, stylePath) {
					return false
				}
			}
		}
		return true
	}
	return err == nil && string(data) == outputStyleCarrier(p, sel.Style)
}

func profileActiveGlobalName(paths *config.Paths) string {
	info, err := os.Lstat(paths.GlobalClaudeDir)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return ""
	}
	target, err := os.Readlink(paths.GlobalClaudeDir)
	if err != nil {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(paths.GlobalClaudeDir), target)
	}
	name := filepath.Base(target)
	if !isSafeSingleSegment(name) {
		return ""
	}
	if pInfo, err := os.Stat(paths.ProfileDir(name)); err != nil || !pInfo.IsDir() {
		return ""
	}
	return name
}

var shimmedHarnessEnvVars = map[string]string{
	HarnessAgy:      "CCP_AGY_PROFILE",
	HarnessCodex:    "CCP_CODEX_PROFILE",
	harnessOpencode: "CCP_OPENCODE_PROFILE",
	harnessOmp:      "CCP_OMP_PROFILE",
	harnessPi:       "CCP_PI_PROFILE",
}

// ShimmedHarnesses lists the non-Claude harnesses supported by shared PATH shims.
var ShimmedHarnesses = []string{HarnessAgy, HarnessCodex, harnessOpencode, harnessOmp, harnessPi}

func HarnessProfileEnvVar(harness string) string {
	return shimmedHarnessEnvVars[strings.ToLower(strings.TrimSpace(harness))]
}

func NormalizeUseHarness(raw string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(raw))
	switch h {
	case HarnessClaude, HarnessAgy, HarnessCodex, harnessOpencode, harnessOmp, harnessPi:
		return h, nil
	default:
		return "", fmt.Errorf("unknown harness %q (valid: claude, agy, codex, opencode, omp, pi)", raw)
	}
}

const (
	renderCacheVersion    = "v1"
	renderFingerprintFile = ".ccp-fingerprint"
)

func hashStatInfo(h hash.Hash, tag, path string, follow bool) {
	var (
		info os.FileInfo
		err  error
	)
	if follow {
		info, err = os.Stat(path)
	} else {
		info, err = os.Lstat(path)
	}
	if err != nil {
		fmt.Fprintf(h, "%s:%s:missing\n", tag, path)
		return
	}
	fmt.Fprintf(h, "%s:%s:%d:%d:%x:%d\n", tag, path, info.Size(), info.ModTime().UnixNano(), uint32(info.Mode()), store.FileInode(info))
	if !follow && info.Mode()&os.ModeSymlink != 0 {
		if target, rerr := os.Readlink(path); rerr == nil {
			fmt.Fprintf(h, "lnk:%s:%s\n", path, target)
		}
	}
}

func hashDirEntries(h hash.Hash, dir, subFile string) {
	hashStatInfo(h, "d", dir, false)
	hashStatInfo(h, "df", dir, true)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	checkTarget := filepath.Base(dir) != string(config.HubSkills)
	for _, e := range entries {
		ep := filepath.Join(dir, e.Name())
		hashStatInfo(h, "el", ep, false)
		if subFile != "" {
			hashStatInfo(h, "es", filepath.Join(ep, subFile), true)
			hashStatInfo(h, "esl", filepath.Join(ep, subFile), false)
		} else if checkTarget {
			hashStatInfo(h, "ef", ep, true)
		}
	}
}

func hashManifestRules(h hash.Hash, paths *config.Paths, p *Profile) {
	if p == nil || p.Manifest == nil {
		return
	}
	for _, name := range p.Manifest.GetHubItems(config.HubRules) {
		hashStatInfo(h, "mr", paths.HubItemPath(config.HubRules, name), true)
	}
}

func hashHookDir(h hash.Hash, dir string) {
	hashStatInfo(h, "hd", dir, true)
	for _, f := range []string{"hooks.json", "hook.yaml", "hook.toml"} {
		hashStatInfo(h, "hf", filepath.Join(dir, f), true)
	}
}

func hashHooksUnderDir(h hash.Hash, hooksDir string) {
	hashDirEntries(h, hooksDir, "")
	if entries, err := os.ReadDir(hooksDir); err == nil {
		for _, e := range entries {
			hashHookDir(h, filepath.Join(hooksDir, e.Name()))
		}
	}
}

func computeRenderFingerprint(harness string, paths *config.Paths, p *Profile, canonicalOverride string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%s|%s\n", renderCacheVersion, harness, p.Name, p.Path, canonicalOverride)
	for _, f := range []string{"profile.toml", "CLAUDE.md", "settings.json", "mcp.json"} {
		fp := filepath.Join(p.Path, f)
		hashStatInfo(h, "pf", fp, false)
		hashStatInfo(h, "pff", fp, true)
	}
	for _, ht := range []config.HubItemType{config.HubRules, config.HubOutputStyles, config.HubAgents, config.HubCommands} {
		if ht == config.HubRules || ht == config.HubOutputStyles || harness != harnessPi {
			hashDirEntries(h, filepath.Join(p.Path, string(ht)), "")
		}
	}
	hashManifestRules(h, paths, p)
	if harness == harnessPi {
		hashDirEntries(h, filepath.Join(p.Path, string(config.HubCommands)), "")
	}
	if harness == HarnessAgy || harness == harnessCodex {
		hashHooksUnderDir(h, filepath.Join(p.Path, string(config.HubHooks)))
		if p.Manifest != nil {
			for _, name := range p.Manifest.GetHubItems(config.HubHooks) {
				hashHookDir(h, paths.HubItemPath(config.HubHooks, name))
			}
		}
		hashDirEntries(h, filepath.Join(p.Path, string(config.HubSkills)), "SKILL.md")
	} else {
		hashDirEntries(h, filepath.Join(p.Path, string(config.HubSkills)), "")
	}
	if p.Manifest != nil {
		for _, b := range p.Manifest.GetHubItems(config.HubBundles) {
			bDir := paths.BundleDir(b)
			hashStatInfo(h, "bt", filepath.Join(bDir, hub.BundleManifestFile), true)
			hashDirEntries(h, filepath.Join(bDir, string(config.HubSkills)), "SKILL.md")
			for _, ht := range []config.HubItemType{config.HubAgents, config.HubCommands, config.HubRules} {
				hashDirEntries(h, filepath.Join(bDir, string(ht)), "")
			}
			if harness == HarnessAgy || harness == harnessCodex {
				hashHooksUnderDir(h, filepath.Join(bDir, string(config.HubHooks)))
			}
		}
	}
	switch harness {
	case HarnessAgy:
		fmt.Fprintf(h, "agybin:%s\n", agyAdapterBinary())
		fmt.Fprintf(h, "agy-custom-agents:%v\n", p.Manifest.AgyCustomAgentsEnabled())
		if globalDir := AgyConfigDir(); globalDir != "" {
			for _, name := range agyAllowlistEntries {
				fp := filepath.Join(globalDir, name)
				hashStatInfo(h, "ga", fp, false)
				hashStatInfo(h, "gaf", fp, true)
			}
			hashDirEntries(h, filepath.Join(globalDir, "plugins"), "mcp_config.json")
		}
	case harnessOpencode:
		if globalDir := OpencodeConfigDir(); globalDir != "" {
			for _, f := range []string{"opencode.json", "opencode.jsonc"} {
				hashStatInfo(h, "oc", filepath.Join(globalDir, f), true)
			}
			for _, name := range opencodeAllowlistEntries {
				hashStatInfo(h, "oa", filepath.Join(globalDir, name), false)
			}
		}
	case harnessOmp:
		if globalDir := OmpAgentDir(); globalDir != "" {
			hashStatInfo(h, "ocfg", filepath.Join(globalDir, "config.yml"), true)
			for _, name := range ompAllowlistEntries {
				hashStatInfo(h, "ompa", filepath.Join(globalDir, name), false)
			}
			hashDirEntries(h, filepath.Join(globalDir, "agents"), "")
		}
	case harnessPi:
		if globalDir := PiAgentDir(); globalDir != "" {
			for _, name := range piAllowlistEntries {
				hashStatInfo(h, "pia", filepath.Join(globalDir, name), false)
			}
		}
	case harnessCodex:
		fmt.Fprintf(h, "codex-hookadapt-v2|bin:%s\n", agyAdapterBinary())
		if globalDir := CodexHomeDir(); globalDir != "" {
			hashStatInfo(h, "cdxcfg", filepath.Join(globalDir, "config.toml"), true)
			for _, name := range codexAllowlistEntries {
				hashStatInfo(h, "cdxa", filepath.Join(globalDir, name), false)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func renderCacheHit(renderRoot, fp string, sentinels []string) bool {
	if fp == "" {
		return false
	}
	data, err := os.ReadFile(filepath.Join(renderRoot, renderFingerprintFile))
	if err != nil || strings.TrimSpace(string(data)) != fp {
		return false
	}
	for _, rel := range sentinels {
		if _, err := os.Lstat(filepath.Join(renderRoot, rel)); err != nil {
			return false
		}
	}
	return true
}

func writeRenderFingerprint(renderRoot, fp string) error {
	return writeFileAtomicModeSync(filepath.Join(renderRoot, renderFingerprintFile), []byte(fp+"\n"), 0o600, false)
}
