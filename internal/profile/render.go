package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

// RenderKey returns the single-segment directory key for a harness session
// render: profileName when styleOverride is empty, else profileName + "--style-" + slug.
func RenderKey(profileName, styleOverride string) (string, error) {
	if !isSafeSingleSegment(profileName) {
		return "", fmt.Errorf("invalid profile name for render key: %q", profileName)
	}
	trimmed := strings.TrimSpace(styleOverride)
	if trimmed == "" {
		return profileName, nil
	}
	slug := slugifyStyleKey(trimmed)
	key := profileName + "--style-" + slug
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
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "style"
	}
	return slug
}

// syncAllowlistLinks creates or updates symlinks in dstDir pointing to existing
// entries in srcDir, and removes stale symlinks when the source entry disappears.
// Non-symlink entries in dstDir are never overwritten or removed.
func syncAllowlistLinks(srcDir, dstDir string, names []string) error {
	if err := os.MkdirAll(dstDir, 0700); err != nil {
		return err
	}
	for _, name := range names {
		if !isSafeSingleSegment(name) {
			return fmt.Errorf("unsafe allowlist entry %q", name)
		}
		src := filepath.Join(srcDir, name)
		dst := filepath.Join(dstDir, name)
		_, srcErr := os.Lstat(src)
		if os.IsNotExist(srcErr) {
			if info, dstErr := os.Lstat(dst); dstErr == nil && info.Mode()&os.ModeSymlink != 0 {
				if err := os.Remove(dst); err != nil {
					return err
				}
			}
			continue
		}
		if srcErr != nil {
			return srcErr
		}
		if info, dstErr := os.Lstat(dst); dstErr == nil {
			if info.Mode()&os.ModeSymlink == 0 {
				continue
			}
			if cur, err := os.Readlink(dst); err == nil && cur == src {
				continue
			}
			if err := os.Remove(dst); err != nil {
				return err
			}
		} else if !os.IsNotExist(dstErr) {
			return dstErr
		}
		if err := os.Symlink(src, dst); err != nil {
			return err
		}
	}
	return nil
}

// syncDirectStyleFile writes or removes a style carrier file directly inside a
// ccp-owned render directory without modifying the global carrier ledger.
func syncDirectStyleFile(path string, p *Profile, styleOverride string) error {
	sel, err := ResolveOutputStyle(p, styleOverride)
	if err != nil {
		return err
	}
	if sel.Unknown {
		return nil
	}
	if sel.Style == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	want := outputStyleCarrier(p, sel.Style)
	if cur, err := os.ReadFile(path); err == nil && string(cur) == want {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return writeFileAtomic(path, want)
}

// syncRenderSymlinks links desired[name] -> target inside dir and prunes stale
// ccp-owned symlinks no longer in desired.
func syncRenderSymlinks(dir string, desired map[string]string, ccpDir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	symMgr := symlink.New()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		linkPath := filepath.Join(dir, e.Name())
		if _, _, ok := resolveCcpLink(symMgr, linkPath, ccpDir); !ok {
			continue
		}
		if _, wanted := desired[e.Name()]; wanted {
			continue
		}
		if err := os.Remove(linkPath); err != nil {
			return err
		}
	}
	for _, name := range sortedNames(desired) {
		if _, err := ompReplaceLink(symMgr, filepath.Join(dir, name), desired[name], ccpDir); err != nil {
			return err
		}
	}
	return nil
}

// resolveRenderStyleKey resolves styleOverride (if set) to a canonical style
// name (or "none" when explicitly cleared) before computing RenderKey, so
// equivalent names like "ste-lite" and "STE Lite" share one render folder.
func resolveRenderStyleKey(p *Profile, styleOverride string) (key string, canonicalOverride string, err error) {
	trimmed := strings.TrimSpace(styleOverride)
	if trimmed == "" {
		k, err := RenderKey(p.Name, "")
		return k, "", err
	}
	sel, err := ResolveOutputStyle(p, trimmed)
	if err != nil {
		return "", "", err
	}
	if sel.Style == nil {
		canonicalOverride = "none"
	} else {
		canonicalOverride = sel.Style.Name
	}
	k, err := RenderKey(p.Name, canonicalOverride)
	return k, canonicalOverride, err
}

// writeRenderFileIfChanged writes data to path atomically only if content or mode differs.
func writeRenderFileIfChanged(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink == 0 {
		if cur, rerr := os.ReadFile(path); rerr == nil && string(cur) == string(data) && info.Mode().Perm() == mode.Perm() {
			return nil
		}
	}
	return writeFileAtomicMode(path, data, mode)
}

// ensureRenderSymlink updates a single symlink linkPath -> target inside a render
// directory, replacing only a ccp-owned link and removing it when target is "".
func ensureRenderSymlink(linkPath, target, ccpDir string) error {
	symMgr := symlink.New()
	if target == "" {
		if _, _, ok := resolveCcpLink(symMgr, linkPath, ccpDir); ok {
			if err := os.Remove(linkPath); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(linkPath), 0700); err != nil {
		return err
	}
	_, err := ompReplaceLink(symMgr, linkPath, target, ccpDir)
	return err
}

func envValue(env []string, key string) string {
	prefix := key + "="
	val := ""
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

// cliEqFlagValues extracts values from --name=val / -name=val flags before "--"
// without consuming the following positional argument for boolean flags.
func cliEqFlagValues(args []string, names ...string) []string {
	var vals []string
	for _, arg := range args {
		if arg == "--" {
			break
		}
		for _, name := range names {
			switch {
			case strings.HasPrefix(arg, "--"+name+"="):
				vals = append(vals, strings.TrimPrefix(arg, "--"+name+"="))
			case strings.HasPrefix(arg, "-"+name+"="):
				vals = append(vals, strings.TrimPrefix(arg, "-"+name+"="))
			}
		}
	}
	return vals
}

// firstPositionalArg returns the first positional argument before "--",
// skipping values belonging to space-separated valueFlags.
func firstPositionalArg(args []string, valueFlags map[string]bool) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return ""
		}
		if strings.HasPrefix(a, "-") {
			if !strings.Contains(a, "=") {
				name := strings.TrimPrefix(a, "--")
				if name == a {
					name = strings.TrimPrefix(a, "-")
				}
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

func containsFold(slice []string, target string) bool {
	return slices.ContainsFunc(slice, func(s string) bool {
		return strings.EqualFold(s, target)
	})
}

// globalStyleCarrierCurrent reports whether the global style carrier at
// stylePath already matches p's ActiveOutputStyle (or is absent when none is
// wanted). Returns false when a stale ccp-owned carrier disagrees.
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
		carriers, cErr := OwnedStyleCarriers(paths, group)
		if cErr == nil {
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

// profileActiveGlobalName returns the name of the profile ~/.claude points to,
// or "" if ~/.claude is not a ccp symlink.
func profileActiveGlobalName(paths *config.Paths) string {
	global := *paths
	global.ClaudeDir = paths.GlobalClaudeDir
	if !global.ClaudeDirIsSymlink() {
		return ""
	}
	active, err := NewManager(&global).GetActive()
	if err != nil || active == nil {
		return ""
	}
	return active.Name
}
