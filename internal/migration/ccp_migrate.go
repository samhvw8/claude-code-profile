package migration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/profile"
	"github.com/samhvw8/harness-ordo/internal/store"
	"github.com/samhvw8/harness-ordo/internal/tree"
)

// LegacyMigrateOptions configures a legacy ~/.ccp -> ~/.hordo upgrade run.
type LegacyMigrateOptions struct {
	Paths       *config.Paths
	LegacyDir   string // defaults to sibling ".ccp" of Paths.HordoDir
	GeminiDir   string // defaults to $HOME/.gemini
	Cwd         string // optional project directory for mise.toml/.mise.toml rewrite
	GOOS        string // defaults to runtime.GOOS
	DryRun      bool
	CredStore   CredentialStore
	SyncHarness func(paths *config.Paths, harnessID, profileName string) error
}

// LegacyMigrateReport summarizes planned or applied legacy migration steps.
type LegacyMigrateReport struct {
	Actions  []string
	Warnings []string
	Notes    []string
	Conflict bool
	MovedDir bool
}

// LegacyCcpDir returns the default sibling .ccp directory for paths.HordoDir.
func LegacyCcpDir(paths *config.Paths) string {
	if paths == nil || paths.HordoDir == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(filepath.Clean(paths.HordoDir)), ".ccp")
}

// LegacyCcpExists reports whether a legacy .ccp directory (with hub/) exists.
func LegacyCcpExists(legacyDir string) bool {
	if legacyDir == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(legacyDir, "hub"))
	return err == nil && info.IsDir()
}

// UpgradeLegacyCcp upgrades a legacy ~/.ccp installation to ~/.hordo idempotently.
func UpgradeLegacyCcp(opts LegacyMigrateOptions) (*LegacyMigrateReport, error) {
	if opts.Paths == nil {
		return nil, errors.New("paths cannot be nil")
	}
	paths := opts.Paths
	hordoDir := filepath.Clean(paths.HordoDir)
	legacyDir := opts.LegacyDir
	if legacyDir == "" {
		legacyDir = LegacyCcpDir(paths)
	}
	legacyDir = filepath.Clean(legacyDir)

	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	geminiDir := opts.GeminiDir
	if geminiDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			geminiDir = filepath.Join(home, ".gemini")
		}
	}

	report := &LegacyMigrateReport{}
	sameRoot := legacyDir == hordoDir || profile.SameDir(legacyDir, hordoDir)

	// Step a: Legacy directory check & move.
	legacyLstat, legacyErr := os.Lstat(legacyDir)
	_, hordoLstatErr := os.Lstat(hordoDir)
	legacyHasHub := LegacyCcpExists(legacyDir)
	hordoHasHub := paths.IsInitialized()

	if !sameRoot && legacyHasHub && hordoHasHub {
		report.Conflict = true
		report.Warnings = append(report.Warnings,
			fmt.Sprintf("both legacy %s and %s already exist; refusing to overwrite", legacyDir, hordoDir))
		return report, nil
	}

	inspectDir := hordoDir
	dirWillMove := false
	if !sameRoot && legacyErr == nil {
		if os.IsNotExist(hordoLstatErr) {
			if err := migrateRootDir(legacyDir, hordoDir, legacyLstat, opts.DryRun, report); err != nil {
				return report, err
			}
			dirWillMove = true
			if opts.DryRun {
				inspectDir = legacyDir
			} else {
				report.MovedDir = true
			}
		} else if hordoLstatErr == nil && !hordoHasHub && legacyHasHub {
			if err := mergeIntoUninitializedHordoDir(legacyDir, hordoDir, legacyLstat, opts.DryRun, report); err != nil {
				return report, err
			}
			dirWillMove = true
			if opts.DryRun {
				inspectDir = legacyDir
			} else {
				report.MovedDir = true
			}
		}
	}

	if _, err := os.Stat(inspectDir); os.IsNotExist(err) {
		// Neither hordoDir nor legacyDir exists; still check agy dirs & project mise.toml.
		migrateAgyDataDirs(geminiDir, opts.DryRun, report)
		if err := rewriteProjectMiseFiles(opts.Cwd, opts.DryRun, report); err != nil {
			return report, err
		}
		return report, nil
	}

	// Step b: Config and lock file rename inside hordoDir.
	if err := migrateConfigFiles(inspectDir, hordoDir, opts.DryRun, report); err != nil {
		return report, err
	}

	// Step c: Repoint ~/.claude symlink if it points into legacyDir.
	if err := repointGlobalClaudeSymlink(paths.GlobalClaudeDir, legacyDir, hordoDir, opts.DryRun, report); err != nil {
		return report, err
	}

	// Step d: Copy macOS Keychain credentials (without deleting old items) and drop stale cache.
	if err := migrateKeychainCredentials(inspectDir, legacyDir, hordoDir, goos, opts.CredStore, opts.DryRun, report); err != nil {
		return report, err
	}

	// Step e: Rename antigravity-cli-ccp-* -> antigravity-cli-hordo-*.
	migrateAgyDataDirs(geminiDir, opts.DryRun, report)

	// Step f: State ledger path rewrite, plugins/ccp cleanup, state/render removal, and harness symlink repoint.
	agyConfigDir := ""
	if geminiDir != "" {
		agyConfigDir = filepath.Join(geminiDir, "config")
	}
	stateMigrated, err := migrateStateAndPlugins(inspectDir, legacyDir, hordoDir, agyConfigDir, opts.DryRun, report)
	if err != nil {
		return report, err
	}
	harnessLinksRepointed := repointHarnessSymlinks(agyConfigDir, legacyDir, hordoDir, opts.DryRun, report)

	// Step g: Re-sync opted-in harnesses when legacy artifacts or migration changes exist.
	forceHarnessResync := dirWillMove || stateMigrated || harnessLinksRepointed || len(report.Actions) > 0
	resyncOptedInHarnesses(paths, inspectDir, agyConfigDir, forceHarnessResync, opts.DryRun, opts.SyncHarness, report)

	// Step h: Rewrite project mise.toml / .mise.toml in Cwd.
	if err := rewriteProjectMiseFiles(opts.Cwd, opts.DryRun, report); err != nil {
		return report, err
	}

	return report, nil
}

func migrateRootDir(legacyDir, hordoDir string, legacyInfo os.FileInfo, dryRun bool, report *LegacyMigrateReport) error {
	if legacyInfo.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(legacyDir)
		if err != nil {
			return fmt.Errorf("read symlink %s: %w", legacyDir, err)
		}
		linkTarget := target
		if !filepath.IsAbs(target) && filepath.Dir(legacyDir) != filepath.Dir(hordoDir) {
			linkTarget = filepath.Clean(filepath.Join(filepath.Dir(legacyDir), target))
		}
		report.Actions = append(report.Actions,
			fmt.Sprintf("Create symlink %s -> %s (do not move symlink target %s)", hordoDir, linkTarget, legacyDir))
		report.Notes = append(report.Notes,
			fmt.Sprintf("legacy %s is a symlink to %s; created matching symlink at %s without moving the target", legacyDir, linkTarget, hordoDir))
		if dryRun {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(hordoDir), 0o755); err != nil {
			return fmt.Errorf("create parent dir for %s: %w", hordoDir, err)
		}
		if err := os.Symlink(linkTarget, hordoDir); err != nil {
			return fmt.Errorf("create symlink %s -> %s: %w", hordoDir, linkTarget, err)
		}
		return nil
	}

	report.Actions = append(report.Actions, fmt.Sprintf("Move %s -> %s", legacyDir, hordoDir))
	if dryRun {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(hordoDir), 0o755); err != nil {
		return fmt.Errorf("create parent dir for %s: %w", hordoDir, err)
	}
	if err := os.Rename(legacyDir, hordoDir); err != nil {
		return fmt.Errorf("move %s to %s: %w", legacyDir, hordoDir, err)
	}
	repointInternalSymlinks(hordoDir, legacyDir, hordoDir)
	return nil
}

func mergeIntoUninitializedHordoDir(legacyDir, hordoDir string, legacyInfo os.FileInfo, dryRun bool, report *LegacyMigrateReport) error {
	entries, err := os.ReadDir(hordoDir)
	if err == nil && len(entries) == 0 && legacyInfo.Mode()&os.ModeSymlink == 0 {
		report.Actions = append(report.Actions, fmt.Sprintf("Move %s -> %s", legacyDir, hordoDir))
		if dryRun {
			return nil
		}
		if err := os.Remove(hordoDir); err != nil {
			return fmt.Errorf("remove empty %s: %w", hordoDir, err)
		}
		if err := os.Rename(legacyDir, hordoDir); err != nil {
			return fmt.Errorf("move %s to %s: %w", legacyDir, hordoDir, err)
		}
		repointInternalSymlinks(hordoDir, legacyDir, hordoDir)
		return nil
	}
	if legacyInfo.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	legacyEntries, err := os.ReadDir(legacyDir)
	if err != nil {
		return err
	}
	report.Actions = append(report.Actions, fmt.Sprintf("Move entries from %s -> %s", legacyDir, hordoDir))
	if dryRun {
		return nil
	}
	for _, e := range legacyEntries {
		src := filepath.Join(legacyDir, e.Name())
		dst := filepath.Join(hordoDir, e.Name())
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		if err := os.Rename(src, dst); err != nil {
			return fmt.Errorf("move %s to %s: %w", src, dst, err)
		}
	}
	repointInternalSymlinks(hordoDir, legacyDir, hordoDir)
	if rem, err := os.ReadDir(legacyDir); err == nil && len(rem) == 0 {
		_ = os.Remove(legacyDir)
	}
	return nil
}

func repointInternalSymlinks(root, legacyDir, hordoDir string) {
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		raw, err := os.Readlink(path)
		if err != nil || !filepath.IsAbs(raw) {
			return nil
		}
		if next, ok := repointLegacyTarget(raw, filepath.Dir(path), legacyDir, hordoDir); ok && next != raw {
			_ = store.AtomicSymlink(next, path)
		}
		return nil
	})
}

func migrateConfigFiles(inspectDir, hordoDir string, dryRun bool, report *LegacyMigrateReport) error {
	pairs := [][2]string{
		{"ccp.toml", "hordo.toml"},
		{"ccp.lock", "hordo.lock"},
	}
	for _, pair := range pairs {
		srcInspect := filepath.Join(inspectDir, pair[0])
		dstInspect := filepath.Join(inspectDir, pair[1])
		if _, err := os.Lstat(srcInspect); err != nil {
			continue
		}
		if _, err := os.Lstat(dstInspect); err == nil {
			continue
		}
		src := filepath.Join(hordoDir, pair[0])
		dst := filepath.Join(hordoDir, pair[1])
		report.Actions = append(report.Actions, fmt.Sprintf("Rename %s -> %s", src, dst))
		if !dryRun {
			if err := os.Rename(src, dst); err != nil {
				return fmt.Errorf("rename %s to %s: %w", src, dst, err)
			}
		}
	}
	return nil
}

func repointGlobalClaudeSymlink(claudeDir, legacyDir, hordoDir string, dryRun bool, report *LegacyMigrateReport) error {
	if claudeDir == "" {
		return nil
	}
	info, err := os.Lstat(claudeDir)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return nil
	}
	raw, err := os.Readlink(claudeDir)
	if err != nil {
		return fmt.Errorf("read symlink %s: %w", claudeDir, err)
	}
	next, ok := repointLegacyTarget(raw, filepath.Dir(claudeDir), legacyDir, hordoDir)
	if !ok || next == raw {
		return nil
	}
	report.Actions = append(report.Actions, fmt.Sprintf("Repoint %s symlink (%s -> %s)", claudeDir, raw, next))
	if !dryRun {
		if err := store.AtomicSymlink(next, claudeDir); err != nil {
			return fmt.Errorf("repoint %s: %w", claudeDir, err)
		}
	}
	return nil
}

func repointLegacyTarget(rawTarget, linkParent, legacyDir, hordoDir string) (string, bool) {
	cleanLegacy := filepath.Clean(legacyDir)
	cleanHordo := filepath.Clean(hordoDir)
	sep := string(filepath.Separator)

	if filepath.IsAbs(rawTarget) {
		clean := filepath.Clean(rawTarget)
		if clean == cleanLegacy {
			return cleanHordo, true
		}
		if strings.HasPrefix(clean, cleanLegacy+sep) {
			return cleanHordo + clean[len(cleanLegacy):], true
		}
		return "", false
	}

	abs := filepath.Clean(filepath.Join(linkParent, rawTarget))
	var newAbs string
	switch {
	case abs == cleanLegacy:
		newAbs = cleanHordo
	case strings.HasPrefix(abs, cleanLegacy+sep):
		newAbs = cleanHordo + abs[len(cleanLegacy):]
	default:
		return "", false
	}
	rel, err := filepath.Rel(linkParent, newAbs)
	if err != nil {
		return newAbs, true
	}
	return rel, true
}

func migrateKeychainCredentials(inspectDir, legacyDir, hordoDir, goos string, credStore CredentialStore, dryRun bool, report *LegacyMigrateReport) error {
	cachePath := filepath.Join(hordoDir, "state", "keychain-services-cache.json")
	if _, err := os.Lstat(filepath.Join(inspectDir, "state", "keychain-services-cache.json")); err == nil {
		report.Actions = append(report.Actions, fmt.Sprintf("Remove stale %s", cachePath))
		if !dryRun {
			_ = os.Remove(cachePath)
		}
	}

	if credStore == nil && goos != "darwin" {
		return nil
	}
	if credStore == nil {
		credStore = NewKeychainStore()
	}

	var dirPairs [][2]string
	profilesDir := filepath.Join(inspectDir, "profiles")
	if entries, err := os.ReadDir(profilesDir); err == nil {
		for _, e := range entries {
			if e.Name() == "shared" {
				continue
			}
			if info, err := os.Stat(filepath.Join(profilesDir, e.Name())); err == nil && info.IsDir() {
				dirPairs = append(dirPairs, [2]string{
					filepath.Join(legacyDir, "profiles", e.Name()),
					filepath.Join(hordoDir, "profiles", e.Name()),
				})
			}
		}
	}
	accountsDir := filepath.Join(inspectDir, "accounts")
	if entries, err := os.ReadDir(accountsDir); err == nil {
		for _, e := range entries {
			acctDir := filepath.Join(accountsDir, e.Name())
			info, err := os.Stat(acctDir)
			if err != nil || !info.IsDir() {
				continue
			}
			if profile.IsAgyAccountDir(e.Name(), acctDir) || profile.IsCodexAccountDir(acctDir) {
				continue
			}
			dirPairs = append(dirPairs, [2]string{
				filepath.Join(legacyDir, "accounts", e.Name()),
				filepath.Join(hordoDir, "accounts", e.Name()),
			})
		}
	}

	for _, pair := range dirPairs {
		oldSvc := KeychainServiceFor(filepath.Clean(pair[0]), false)
		newSvc := KeychainServiceFor(filepath.Clean(pair[1]), false)
		if oldSvc == newSvc {
			continue
		}
		secret, acct, found, err := credStore.Get(oldSvc)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("keychain lookup %s: %v", oldSvc, err))
			continue
		}
		if !found {
			continue
		}
		_, _, newFound, err := credStore.Get(newSvc)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("keychain lookup %s: %v", newSvc, err))
			continue
		}
		if newFound {
			continue
		}
		report.Actions = append(report.Actions, fmt.Sprintf("Copy Keychain item %s -> %s (preserving legacy item)", oldSvc, newSvc))
		if !dryRun {
			if err := credStore.Set(newSvc, acct, secret); err != nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("keychain copy %s -> %s: %v", oldSvc, newSvc, err))
			}
		}
	}
	return nil
}

func migrateAgyDataDirs(geminiDir string, dryRun bool, report *LegacyMigrateReport) {
	if geminiDir == "" {
		return
	}
	entries, err := os.ReadDir(geminiDir)
	if err != nil {
		return
	}
	const legacyPrefix = "antigravity-cli-ccp-"
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), legacyPrefix) {
			continue
		}
		acct := strings.TrimPrefix(e.Name(), legacyPrefix)
		if acct == "" {
			continue
		}
		oldDir := filepath.Join(geminiDir, e.Name())
		newDir := filepath.Join(geminiDir, profile.AgyAppDataDirName(acct))
		if _, err := os.Lstat(newDir); err == nil {
			continue
		}
		report.Actions = append(report.Actions, fmt.Sprintf("Rename %s -> %s", oldDir, newDir))
		if !dryRun {
			if err := os.Rename(oldDir, newDir); err != nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("could not rename %s to %s: %v", oldDir, newDir, err))
			}
		}
	}
}

func migrateStateAndPlugins(inspectDir, legacyDir, hordoDir, agyConfigDir string, dryRun bool, report *LegacyMigrateReport) (bool, error) {
	changed := false
	stateFiles := collectStateJSONFiles(inspectDir)
	for _, inspectPath := range stateFiles {
		if filepath.Base(inspectPath) == "keychain-services-cache.json" {
			continue
		}
		rel, err := filepath.Rel(inspectDir, inspectPath)
		if err != nil {
			continue
		}
		targetPath := filepath.Join(hordoDir, rel)
		raw, err := os.ReadFile(inspectPath)
		if err != nil {
			continue
		}
		rewritten, modified := rewriteJSONPathPrefixes(raw, legacyDir, hordoDir)
		if !modified {
			continue
		}
		changed = true
		report.Actions = append(report.Actions, fmt.Sprintf("Rewrite legacy paths in %s", targetPath))
		if !dryRun {
			if err := store.WriteAtomic(targetPath, rewritten, 0o644); err != nil {
				return changed, fmt.Errorf("rewrite state %s: %w", targetPath, err)
			}
		}
	}

	if agyConfigDir != "" {
		pluginCleaned, err := cleanupLegacyAgyPlugin(inspectDir, hordoDir, agyConfigDir, dryRun, report)
		if err != nil {
			return changed, err
		}
		if pluginCleaned {
			changed = true
		}
	}

	inspectRender := filepath.Join(inspectDir, "state", "render")
	if info, err := os.Stat(inspectRender); err == nil && info.IsDir() {
		targetRender := filepath.Join(hordoDir, "state", "render")
		changed = true
		report.Actions = append(report.Actions, fmt.Sprintf("Remove stale render cache %s", targetRender))
		if !dryRun {
			if err := os.RemoveAll(targetRender); err != nil {
				return changed, fmt.Errorf("remove %s: %w", targetRender, err)
			}
		}
	}

	return changed, nil
}

func collectStateJSONFiles(inspectDir string) []string {
	var files []string
	for _, pattern := range []string{
		filepath.Join(inspectDir, "state", "*.json"),
		filepath.Join(inspectDir, "state", "harnesses", "*.json"),
	} {
		matches, _ := filepath.Glob(pattern)
		files = append(files, matches...)
	}
	sort.Strings(files)
	return files
}

func rewriteJSONPathPrefixes(raw []byte, legacyDir, hordoDir string) ([]byte, bool) {
	if legacyDir == "" || legacyDir == hordoDir {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, false
	}
	replaced, changed := rewriteJSONValue(doc, filepath.Clean(legacyDir), filepath.Clean(hordoDir))
	if !changed {
		return nil, false
	}
	out, err := json.MarshalIndent(replaced, "", "  ")
	if err != nil {
		return nil, false
	}
	return append(out, '\n'), true
}

func rewriteJSONValue(v any, legacyDir, hordoDir string) (any, bool) {
	switch val := v.(type) {
	case string:
		next, ok := rewritePathString(val, legacyDir, hordoDir)
		return next, ok
	case []any:
		changed := false
		out := make([]any, len(val))
		for i, item := range val {
			next, ok := rewriteJSONValue(item, legacyDir, hordoDir)
			out[i] = next
			if ok {
				changed = true
			}
		}
		return out, changed
	case map[string]any:
		changed := false
		out := make(map[string]any, len(val))
		for k, item := range val {
			nk, kChanged := rewritePathString(k, legacyDir, hordoDir)
			nv, vChanged := rewriteJSONValue(item, legacyDir, hordoDir)
			out[nk] = nv
			if kChanged || vChanged {
				changed = true
			}
		}
		return out, changed
	default:
		return v, false
	}
}

func rewritePathString(s, legacyDir, hordoDir string) (string, bool) {
	if s == legacyDir {
		return hordoDir, true
	}
	prefix := legacyDir + string(filepath.Separator)
	if strings.Contains(s, prefix) {
		return strings.ReplaceAll(s, prefix, hordoDir+string(filepath.Separator)), true
	}
	if slashPrefix := filepath.ToSlash(legacyDir) + "/"; slashPrefix != prefix && strings.Contains(s, slashPrefix) {
		return strings.ReplaceAll(s, slashPrefix, filepath.ToSlash(hordoDir)+"/"), true
	}
	return s, false
}

func cleanupLegacyAgyPlugin(inspectDir, hordoDir, agyConfigDir string, dryRun bool, report *LegacyMigrateReport) (bool, error) {
	inspectStatePath := filepath.Join(inspectDir, "state", "agy.json")
	stateExists := false
	if _, err := os.Stat(inspectStatePath); err == nil {
		stateExists = true
	}
	st, err := tree.LoadOwnedState(inspectStatePath)
	if err != nil {
		return false, err
	}

	const ccpPluginPrefix = "plugins/ccp/"
	var ownedRels []string
	seen := map[string]bool{}
	for rel := range st.Files {
		if strings.HasPrefix(rel, ccpPluginPrefix) && !seen[rel] {
			seen[rel] = true
			ownedRels = append(ownedRels, rel)
		}
	}
	for rel := range st.Pending {
		if strings.HasPrefix(rel, ccpPluginPrefix) && !seen[rel] {
			seen[rel] = true
			ownedRels = append(ownedRels, rel)
		}
	}

	if len(ownedRels) == 0 {
		// Fallback when state/agy.json is absent or lacks entries, but plugins/ccp/plugin.json
		// explicitly identifies itself as written by ccp.
		pluginJSON := filepath.Join(agyConfigDir, "plugins", "ccp", "plugin.json")
		if data, rErr := os.ReadFile(pluginJSON); rErr == nil && isLegacyCcpPluginManifest(data) {
			for _, rel := range []string{
				"plugins/ccp/plugin.json",
				"plugins/ccp/hooks.json",
				"plugins/ccp/claude-hooks.json",
				"plugins/ccp/mcp_config.json",
				"plugins/ccp/skills/output-style/SKILL.md",
			} {
				if _, sErr := os.Lstat(filepath.Join(agyConfigDir, filepath.FromSlash(rel))); sErr == nil {
					ownedRels = append(ownedRels, rel)
				}
			}
		}
	}

	if len(ownedRels) == 0 {
		return false, nil
	}
	sort.Strings(ownedRels)

	anyOnDisk := false
	for _, rel := range ownedRels {
		if _, err := os.Lstat(filepath.Join(agyConfigDir, filepath.FromSlash(rel))); err == nil {
			anyOnDisk = true
			break
		}
	}
	if !anyOnDisk && !stateExists {
		return false, nil
	}

	legacyPluginRoot := filepath.Join(agyConfigDir, "plugins", "ccp")
	report.Actions = append(report.Actions, fmt.Sprintf("Remove legacy ccp-owned files in %s", legacyPluginRoot))
	if dryRun {
		return true, nil
	}

	for _, rel := range ownedRels {
		p := filepath.Join(agyConfigDir, filepath.FromSlash(rel))
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return false, fmt.Errorf("remove legacy plugin file %s: %w", p, err)
		}
		delete(st.Files, rel)
		delete(st.Pending, rel)
	}
	pruneEmptyPluginDirs(agyConfigDir, ownedRels)

	if stateExists {
		targetStatePath := filepath.Join(hordoDir, "state", "agy.json")
		if err := tree.SaveOwnedState(targetStatePath, st, true); err != nil {
			return false, fmt.Errorf("save %s: %w", targetStatePath, err)
		}
	}
	return true, nil
}

func isLegacyCcpPluginManifest(data []byte) bool {
	s := string(data)
	return strings.Contains(s, "Written by 'ccp agy sync'") ||
		(strings.Contains(s, `"name": "ccp"`) && strings.Contains(s, "ccp"))
}

func pruneEmptyPluginDirs(agyConfigDir string, rels []string) {
	for _, rel := range rels {
		for d := filepath.Dir(rel); strings.HasPrefix(d, "plugins/"); d = filepath.Dir(d) {
			if os.Remove(filepath.Join(agyConfigDir, filepath.FromSlash(d))) != nil {
				break
			}
		}
	}
	_ = os.Remove(filepath.Join(agyConfigDir, "plugins", "ccp"))
}

func repointHarnessSymlinks(agyConfigDir, legacyDir, hordoDir string, dryRun bool, report *LegacyMigrateReport) bool {
	if legacyDir == hordoDir {
		return false
	}
	var roots []string
	if ompDir := profile.OmpAgentDir(); ompDir != "" {
		roots = append(roots,
			filepath.Join(ompDir, "skills"),
			filepath.Join(ompDir, "agents"),
			filepath.Join(ompDir, "commands"),
			filepath.Join(ompDir, "AGENTS.md"),
		)
	}
	if agyConfigDir != "" {
		roots = append(roots,
			filepath.Join(agyConfigDir, "skills"),
			filepath.Join(agyConfigDir, "AGENTS.md"),
		)
	}
	if codexDir := profile.CodexHomeDir(); codexDir != "" {
		roots = append(roots,
			filepath.Join(codexDir, "skills"),
			filepath.Join(codexDir, "prompts"),
		)
	}
	if piDir := profile.PiAgentDir(); piDir != "" {
		roots = append(roots,
			filepath.Join(piDir, "skills"),
			filepath.Join(piDir, "prompts"),
		)
	}

	repointed := 0
	for _, root := range roots {
		info, err := os.Lstat(root)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if repointOneSymlink(root, legacyDir, hordoDir, dryRun) {
				repointed++
			}
			continue
		}
		if !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			p := filepath.Join(root, e.Name())
			if e.Type()&os.ModeSymlink != 0 && repointOneSymlink(p, legacyDir, hordoDir, dryRun) {
				repointed++
			}
		}
	}
	if repointed > 0 {
		report.Actions = append(report.Actions, fmt.Sprintf("Repoint %d harness symlink(s) from %s -> %s", repointed, legacyDir, hordoDir))
		return true
	}
	return false
}

func repointOneSymlink(linkPath, legacyDir, hordoDir string, dryRun bool) bool {
	raw, err := os.Readlink(linkPath)
	if err != nil {
		return false
	}
	next, ok := repointLegacyTarget(raw, filepath.Dir(linkPath), legacyDir, hordoDir)
	if !ok || next == raw {
		return false
	}
	if !dryRun {
		_ = store.AtomicSymlink(next, linkPath)
	}
	return true
}

func resyncOptedInHarnesses(paths *config.Paths, inspectDir, agyConfigDir string, forceResync, dryRun bool, syncFn func(*config.Paths, string, string) error, report *LegacyMigrateReport) {
	if syncFn == nil {
		syncFn = defaultSyncHarness
	}
	harnesses := []string{"codex", "agy", "omp", "opencode", "pi"}
	for _, h := range harnesses {
		profName := detectOptedInHarnessProfile(inspectDir, h)
		if profName == "" {
			continue
		}
		profDir := filepath.Join(inspectDir, "profiles", profName)
		if info, err := os.Stat(profDir); err != nil || !info.IsDir() {
			continue
		}
		if !forceResync && !harnessHasLegacyArtifacts(h, inspectDir, agyConfigDir) {
			continue
		}
		report.Actions = append(report.Actions, fmt.Sprintf("Re-sync opted-in harness %s (profile %q)", h, profName))
		if dryRun {
			continue
		}
		if err := syncFn(paths, h, profName); err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("re-sync %s (%s): %v", h, profName, err))
			continue
		}
		cleanupLegacyHarnessStateFile(paths.HordoDir, h)
	}
}

func detectOptedInHarnessProfile(inspectDir, harnessID string) string {
	switch harnessID {
	case "codex", "agy", "opencode":
		st, err := tree.LoadOwnedState(filepath.Join(inspectDir, "state", harnessID+".json"))
		if err == nil && strings.TrimSpace(st.Profile) != "" {
			return strings.TrimSpace(st.Profile)
		}
	case "pi":
		for _, p := range []string{
			filepath.Join(inspectDir, "state", "harnesses", "pi.json"),
			filepath.Join(inspectDir, "state", "pi.json"),
		} {
			if st, err := tree.LoadOwnedState(p); err == nil && strings.TrimSpace(st.Profile) != "" {
				return strings.TrimSpace(st.Profile)
			}
		}
	case "omp":
		for _, p := range []string{
			filepath.Join(inspectDir, "state", "omp-sync-stamp.json"),
			filepath.Join(inspectDir, "state", "omp.json"),
		} {
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			var doc struct {
				Profile string `json:"profile"`
			}
			if json.Unmarshal(data, &doc) == nil && strings.TrimSpace(doc.Profile) != "" {
				return strings.TrimSpace(doc.Profile)
			}
		}
	}
	return ""
}

func harnessHasLegacyArtifacts(harnessID, inspectDir, agyConfigDir string) bool {
	containsAny := func(path string, needles ...string) bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		s := string(data)
		for _, n := range needles {
			if strings.Contains(s, n) {
				return true
			}
		}
		return false
	}
	switch harnessID {
	case "codex":
		if dir := profile.CodexHomeDir(); dir != "" {
			return containsAny(filepath.Join(dir, "hooks.json"), "ccp hook-adapt") ||
				containsAny(filepath.Join(dir, "AGENTS.md"), "<!-- generated by ccp")
		}
	case "agy":
		if agyConfigDir != "" {
			pluginJSON := filepath.Join(agyConfigDir, "plugins", "ccp", "plugin.json")
			if data, err := os.ReadFile(pluginJSON); err == nil && isLegacyCcpPluginManifest(data) {
				return true
			}
			for _, rel := range []string{"hooks.json", "claude-hooks.json", "mcp_config.json"} {
				if _, err := os.Lstat(filepath.Join(agyConfigDir, "plugins", "ccp", rel)); err == nil {
					if st, sErr := tree.LoadOwnedState(filepath.Join(inspectDir, "state", "agy.json")); sErr == nil {
						if _, ok := st.Files["plugins/ccp/"+rel]; ok {
							return true
						}
					}
				}
			}
			return containsAny(filepath.Join(agyConfigDir, "plugins", "hordo", "hooks.json"), "ccp hook-adapt") ||
				containsAny(filepath.Join(agyConfigDir, "GEMINI.md"), "<!-- generated by ccp")
		}
	case "omp":
		if _, err := os.Stat(filepath.Join(inspectDir, "state", "omp.json")); err == nil {
			return true
		}
		if dir := profile.OmpAgentDir(); dir != "" {
			return containsAny(filepath.Join(dir, "RULES.md"), "<!-- generated by ccp") ||
				containsAny(filepath.Join(dir, "APPEND_SYSTEM.md"), "<!-- generated by ccp")
		}
	case "opencode":
		if dir := profile.OpencodeConfigDir(); dir != "" {
			return containsAny(filepath.Join(dir, "output-style.md"), "<!-- generated by ccp")
		}
	case "pi":
		if _, err := os.Stat(filepath.Join(inspectDir, "state", "pi.json")); err == nil {
			return true
		}
		if dir := profile.PiAgentDir(); dir != "" {
			return containsAny(filepath.Join(dir, "AGENTS.md"), "<!-- generated by ccp") ||
				containsAny(filepath.Join(dir, "APPEND_SYSTEM.md"), "<!-- generated by ccp")
		}
	}
	return false
}

func cleanupLegacyHarnessStateFile(hordoDir, harnessID string) {
	switch harnessID {
	case "omp":
		legacy := filepath.Join(hordoDir, "state", "omp.json")
		if _, err := os.Stat(filepath.Join(hordoDir, "state", "omp-sync-stamp.json")); err == nil {
			_ = os.Remove(legacy)
		}
	case "pi":
		legacy := filepath.Join(hordoDir, "state", "pi.json")
		if _, err := os.Stat(filepath.Join(hordoDir, "state", "harnesses", "pi.json")); err == nil {
			_ = os.Remove(legacy)
		}
	}
}

func defaultSyncHarness(paths *config.Paths, harnessID, profileName string) error {
	p, err := profile.NewManager(paths).Get(profileName)
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("profile not found: %s", profileName)
	}
	switch harnessID {
	case "codex":
		_, err := profile.CodexSync(paths, p)
		return err
	case "agy":
		_, err := profile.AgySync(paths, p)
		return err
	case "omp":
		_, err := profile.OmpSync(paths, p)
		return err
	case "opencode":
		_, err := profile.OpencodeSync(paths, p)
		return err
	case "pi":
		_, err := profile.PiSync(paths, p)
		return err
	default:
		return fmt.Errorf("unknown harness %q", harnessID)
	}
}

var legacyMiseReplacements = []string{
	"/.ccp/profiles/", "/.hordo/profiles/",
	"/.ccp/bin", "/.hordo/bin",
	"CCP_OPENCODE_PROFILE", "HORDO_OPENCODE_PROFILE",
	"CCP_CODEX_PROFILE", "HORDO_CODEX_PROFILE",
	"CCP_OMP_PROFILE", "HORDO_OMP_PROFILE",
	"CCP_AGY_PROFILE", "HORDO_AGY_PROFILE",
	"CCP_PI_PROFILE", "HORDO_PI_PROFILE",
	"CCP_AGY_CONFIG_DIR", "HORDO_AGY_CONFIG_DIR",
	"CCP_PI_AGENT_DIR", "HORDO_PI_AGENT_DIR",
	"CCP_HARNESS", "HORDO_HARNESS",
	"CCP_BYPASS", "HORDO_BYPASS",
	"CCP_RENDER", "HORDO_RENDER",
	"CCP_PROFILE", "HORDO_PROFILE",
	"CCP_DIR", "HORDO_DIR",
}

func rewriteProjectMiseFiles(cwd string, dryRun bool, report *LegacyMigrateReport) error {
	if cwd == "" {
		return nil
	}
	replacer := strings.NewReplacer(legacyMiseReplacements...)
	for _, name := range []string{"mise.toml", ".mise.toml"} {
		path := filepath.Join(cwd, name)
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		updated := replacer.Replace(string(raw))
		if updated == string(raw) {
			continue
		}
		report.Actions = append(report.Actions, fmt.Sprintf("Rewrite legacy ccp references in %s", path))
		if !dryRun {
			if err := store.WriteAtomic(path, []byte(updated), info.Mode().Perm()); err != nil {
				return fmt.Errorf("write %s: %w", path, err)
			}
		}
	}
	return nil
}

// LegacyEnvVarsSet returns the names of any legacy CCP_* environment variables currently set.
func LegacyEnvVarsSet() []string {
	vars := []string{
		"CCP_DIR",
		"CCP_BYPASS",
		"CCP_PROFILE",
		"CCP_RENDER",
		"CCP_HARNESS",
		"CCP_AGY_PROFILE",
		"CCP_CODEX_PROFILE",
		"CCP_OPENCODE_PROFILE",
		"CCP_OMP_PROFILE",
		"CCP_PI_PROFILE",
		"CCP_AGY_CONFIG_DIR",
		"CCP_PI_AGENT_DIR",
	}
	var set []string
	for _, v := range vars {
		if strings.TrimSpace(os.Getenv(v)) != "" {
			set = append(set, v)
		}
	}
	slices.Sort(set)
	return set
}
