package source

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

type InstallMode int

const (
	Shadow InstallMode = iota
	Clone
)

type ItemState int

const (
	ItemMissing ItemState = iota
	ItemShadow
	ItemCopySame
	ItemCopyDiffers
	ItemUnresolved
	ItemForeignLink
)

const (
	reshadowSuffix = ".ccp-reshadow"
	cloneSuffix    = ".ccp-clone"
)

func leftoverPath(dstPath, suffix string) string {
	return filepath.Join(filepath.Dir(dstPath), "."+filepath.Base(dstPath)+suffix)
}

func validItem(item string) bool {
	itemType, name, ok := strings.Cut(item, "/")
	if !ok || itemType == "" || name == "" || filepath.IsAbs(item) {
		return false
	}
	for part := range strings.SplitSeq(item, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func (i *Installer) linkShadow(srcPath, dstPath string) error {
	if err := i.checkContained(srcPath); err != nil {
		return err
	}
	return symlink.CreateRelative(dstPath, srcPath)
}

func (i *Installer) checkContained(srcPath string) error {
	sources := symlink.RealPath(i.paths.SourcesDir())
	root := symlink.RealPath(srcPath)
	if !symlink.Within(root, sources) {
		return fmt.Errorf("%s resolves outside the sources directory (to %s): refusing to install it", srcPath, root)
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return err
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || (d.IsDir() && d.Name() == ".git") {
			if d != nil && d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if target := symlink.RealPath(path); !symlink.Within(target, sources) {
				return fmt.Errorf("%s links outside the sources directory (to %s): refusing to install it", path, target)
			}
		}
		return nil
	})
}

func (i *Installer) IsShadow(path string) bool {
	return symlink.PointsInto(path, i.paths.SourcesDir())
}

func (i *Installer) resolveInstalled(sourceDir, dstItem string) (string, error) {
	if !validItem(dstItem) {
		return "", fmt.Errorf("invalid item: %q", dstItem)
	}
	if src, dst, err := i.resolveItemPaths(sourceDir, dstItem); err == nil && dst == dstItem {
		return src, nil
	}
	for _, spec := range i.DiscoverItems(sourceDir) {
		if src, dst, err := i.resolveItemPaths(sourceDir, spec); err == nil && dst == dstItem {
			return src, nil
		}
	}
	if itemType, name, _ := strings.Cut(dstItem, "/"); itemType == "skills" {
		var found string
		_ = filepath.WalkDir(sourceDir, func(path string, d fs.DirEntry, err error) error {
			if found != "" {
				return filepath.SkipAll
			}
			if err != nil {
				return nil
			}
			if d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			if d.IsDir() && rootSkillName(path) == name {
				found = path
				return filepath.SkipAll
			}
			return nil
		})
		if found != "" {
			return found, nil
		}
	}
	return "", fmt.Errorf("item not found in source: %s", dstItem)
}

func (i *Installer) State(sourceID, item string) ItemState {
	if !validItem(item) {
		return ItemUnresolved
	}
	dstPath := filepath.Join(i.paths.HubDir, filepath.FromSlash(item))
	info, err := os.Lstat(dstPath)
	if err != nil {
		return ItemMissing
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if !i.IsShadow(dstPath) {
			return ItemForeignLink
		}
		if _, err := os.Stat(dstPath); err != nil {
			return ItemMissing
		}
		return ItemShadow
	}
	sourceDir := i.paths.SourceDir(sourceID)
	srcPath, err := i.resolveInstalled(sourceDir, item)
	if err != nil {
		return ItemUnresolved
	}
	same, err := sameTree(dstPath, srcPath, gitIgnored(sourceDir, srcPath))
	if err != nil {
		return ItemUnresolved
	}
	if same {
		return ItemCopySame
	}
	return ItemCopyDiffers
}

func (i *Installer) Reshadow(sourceID, item string) error {
	if state := i.State(sourceID, item); state != ItemCopySame {
		return fmt.Errorf("%s is not an unchanged copy of %s", item, sourceID)
	}
	srcPath, err := i.resolveInstalled(i.paths.SourceDir(sourceID), item)
	if err != nil {
		return err
	}
	if err := i.checkContained(srcPath); err != nil {
		return err
	}
	dstPath := filepath.Join(i.paths.HubDir, filepath.FromSlash(item))
	aside := leftoverPath(dstPath, reshadowSuffix)
	if err := os.Rename(dstPath, aside); err != nil {
		return err
	}
	if err := i.linkShadow(srcPath, dstPath); err != nil {
		_ = os.Rename(aside, dstPath)
		return err
	}
	return os.RemoveAll(aside)
}

func (i *Installer) cloneShadow(sourceID, sourceDir, dstItem, dstPath string) error {
	rel, err := filepath.Rel(symlink.RealPath(sourceDir), symlink.RealPath(dstPath))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s is a shadow of another source, not %s", dstItem, sourceID)
	}
	tmp := leftoverPath(dstPath, cloneSuffix)
	_ = os.RemoveAll(tmp)
	if err := CopyTree(symlink.RealPath(dstPath), tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.Remove(dstPath); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.Rename(tmp, dstPath); err != nil {
		return fmt.Errorf("the copy is at %s, move it to %s: %w", tmp, dstPath, err)
	}
	_ = i.registry.RemoveInstalled(sourceID, dstItem)
	if err := discardGitChanges(sourceDir, rel); err != nil {
		return fmt.Errorf("%s is now a local item, but its path in the clone was not reset (source update stays blocked until it is): %w", dstItem, err)
	}
	return nil
}

type treeEntry struct {
	path string
	mode fs.FileMode
}

func sameTree(a, b string, ignored func(extra map[string]treeEntry) map[string]bool) (bool, error) {
	ta, err := treeEntries(a)
	if err != nil {
		return false, err
	}
	tb, err := treeEntries(b)
	if err != nil {
		return false, err
	}
	if ignored != nil {
		extra := map[string]treeEntry{}
		for rel, e := range ta {
			if _, ok := tb[rel]; !ok {
				extra[rel] = e
			}
		}
		for rel := range ignored(extra) {
			delete(ta, rel)
		}
	}
	if len(ta) != len(tb) {
		return false, nil
	}
	for rel, ea := range ta {
		eb, ok := tb[rel]
		if !ok || ea.mode != eb.mode {
			return false, nil
		}
		if ea.mode.IsDir() {
			continue
		}
		da, err := os.ReadFile(ea.path)
		if err != nil {
			return false, err
		}
		db, err := os.ReadFile(eb.path)
		if err != nil || !bytes.Equal(da, db) {
			return false, err
		}
	}
	return true, nil
}

func gitIgnored(sourceDir, srcPath string) func(map[string]treeEntry) map[string]bool {
	return func(extra map[string]treeEntry) map[string]bool {
		if len(extra) == 0 || !isGitRepo(sourceDir) {
			return nil
		}
		base, err := filepath.Rel(symlink.RealPath(sourceDir), symlink.RealPath(srcPath))
		if err != nil {
			return nil
		}
		byPath := map[string]string{}
		var input strings.Builder
		for rel, e := range extra {
			path := filepath.ToSlash(filepath.Join(base, rel))
			if e.mode.IsDir() {
				path += "/"
			}
			byPath[path] = rel
			input.WriteString(path + "\x00")
		}
		cmd := exec.Command("git", "-C", sourceDir, "check-ignore", "--stdin", "-z")
		cmd.Stdin = strings.NewReader(input.String())
		out, _ := cmd.Output()
		ignored := map[string]bool{}
		for path := range strings.SplitSeq(string(out), "\x00") {
			if rel, ok := byPath[path]; ok {
				ignored[rel] = true
			}
		}
		return ignored
	}
}

func treeEntries(root string) (map[string]treeEntry, error) {
	entries := map[string]treeEntry{}
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		entries["."] = treeEntry{root, info.Mode()}
		return entries, nil
	}
	visiting := map[string]bool{}
	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		real := symlink.RealPath(dir)
		if visiting[real] {
			return fmt.Errorf("symlink loop at %s", dir)
		}
		visiting[real] = true
		defer delete(visiting, real)

		list, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range list {
			if entry.Name() == ".git" {
				continue
			}
			path, key := filepath.Join(dir, entry.Name()), filepath.Join(rel, entry.Name())
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			switch {
			case info.IsDir():
				entries[key] = treeEntry{path, fs.ModeDir}
				if err := walk(path, key); err != nil {
					return err
				}
			case info.Mode().IsRegular():
				entries[key] = treeEntry{path, info.Mode().Perm()}
			}
		}
		return nil
	}
	return entries, walk(root, "")
}

func isGitRepo(dir string) bool { _, err := os.Stat(filepath.Join(dir, ".git")); return err == nil }

func (i *Installer) LocalEdits(sourceID string) ([]string, error) {
	src, err := i.registry.GetSource(sourceID)
	if err != nil {
		return nil, err
	}
	if src.Path == "" {
		return nil, fmt.Errorf("source %s has no path in ccp.toml", sourceID)
	}
	if !isGitRepo(src.Path) {
		return nil, nil
	}
	out, err := exec.Command("git", "-C", src.Path, "status", "--porcelain", "-z").Output()
	if err != nil {
		return nil, &SourceError{Op: "git status", Source: src.Path, Err: err}
	}

	var scopes []string
	sourceReal := symlink.RealPath(src.Path)
	for _, item := range src.Installed {
		if srcPath, err := i.resolveInstalled(src.Path, item); err == nil {
			if rel, err := filepath.Rel(sourceReal, symlink.RealPath(srcPath)); err == nil {
				scopes = append(scopes, filepath.ToSlash(rel))
			}
		}
	}
	inScope := func(path string) bool {
		for _, scope := range scopes {
			if scope == "." || path == scope || strings.HasPrefix(path, scope+"/") {
				return true
			}
		}
		return false
	}

	var edits []string
	fields := strings.Split(string(out), "\x00")
	for n := 0; n < len(fields); n++ {
		entry := fields[n]
		if len(entry) < 4 {
			continue
		}
		status, path := entry[:2], entry[3:]
		if status[0] == 'R' || status[0] == 'C' {
			n++
		}
		if status != "??" || inScope(path) {
			edits = append(edits, path)
		}
	}
	return edits, nil
}

func discardGitChanges(sourceDir, rel string) error {
	if !isGitRepo(sourceDir) {
		return nil
	}
	run := func(args ...string) error {
		if out, err := exec.Command("git", append([]string{"-C", sourceDir}, args...)...).CombinedOutput(); err != nil {
			return &SourceError{Op: "git " + args[0], Source: sourceDir, Err: fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))}
		}
		return nil
	}
	if out, _ := exec.Command("git", "-C", sourceDir, "ls-tree", "--name-only", "HEAD", "--", rel).Output(); len(bytes.TrimSpace(out)) > 0 {
		if err := run("checkout", "HEAD", "--", rel); err != nil {
			return err
		}
	}
	return run("clean", "-fdq", "--", rel)
}

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func ValidCommit(commit string) bool { return shaPattern.MatchString(commit) }
func validRef(ref string) bool       { return !strings.HasPrefix(ref, "-") }

func (p *GitProvider) CheckoutCommit(ctx context.Context, sourceDir, commit string) error {
	if !ValidCommit(commit) {
		return &SourceError{Op: "git checkout", Source: sourceDir, Err: fmt.Errorf("not a full commit id: %q", commit)}
	}
	if p.getCommit(sourceDir) == commit {
		return nil
	}
	for _, args := range [][]string{
		{"fetch", "--depth", "1", "origin", commit},
		{"reset", "--hard", commit, "--"},
	} {
		if out, err := exec.CommandContext(ctx, "git", append([]string{"-C", sourceDir}, args...)...).CombinedOutput(); err != nil {
			return &SourceError{Op: "git " + args[0], Source: sourceDir, Err: fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))}
		}
	}
	return nil
}

func SweepLeftovers(hubDir string, fix bool) ([]string, error) {
	var found []string
	typeDirs, err := os.ReadDir(hubDir)
	if err != nil {
		return nil, err
	}
	for _, typeDir := range typeDirs {
		dir := filepath.Join(hubDir, typeDir.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name, item := entry.Name(), ""
			for _, suffix := range []string{reshadowSuffix, cloneSuffix} {
				if strings.HasPrefix(name, ".") && strings.HasSuffix(name, suffix) {
					item = strings.TrimSuffix(strings.TrimPrefix(name, "."), suffix)
				}
			}
			if item == "" {
				continue
			}
			leftover := filepath.Join(dir, name)
			found = append(found, leftover)
			if !fix {
				continue
			}
			itemPath := filepath.Join(dir, item)
			if _, err := os.Lstat(itemPath); err == nil {
				err = os.RemoveAll(leftover)
			} else {
				err = os.Rename(leftover, itemPath)
			}
			if err != nil {
				return found, err
			}
		}
	}
	return found, nil
}
