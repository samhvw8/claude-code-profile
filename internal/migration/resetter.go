package migration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

// Resetter handles the reset/uninstall process.
type Resetter struct{ paths *config.Paths }

func NewResetter(paths *config.Paths) *Resetter { return &Resetter{paths: paths} }

// Execute restores the active profile to ~/.claude and removes ~/.ccp.
func (r *Resetter) Execute() error {
	activeProfile, err := os.Readlink(r.paths.ClaudeDir)
	if err != nil {
		return fmt.Errorf("failed to read symlink %s: %w (is ccp initialized?)", r.paths.ClaudeDir, err)
	}
	if !filepath.IsAbs(activeProfile) {
		activeProfile = filepath.Join(filepath.Dir(r.paths.ClaudeDir), activeProfile)
	}
	profileInfo, err := os.Stat(activeProfile)
	if err != nil {
		return fmt.Errorf("failed to stat profile %s: %w (profile may be corrupted)", activeProfile, err)
	}
	profilePerm := profileInfo.Mode().Perm()

	tempDir, err := os.MkdirTemp(filepath.Dir(r.paths.ClaudeDir), ".claude-restore-")
	if err != nil {
		return fmt.Errorf("failed to create temp dir in %s: %w (check disk space and permissions)", filepath.Dir(r.paths.ClaudeDir), err)
	}
	defer os.RemoveAll(tempDir)

	if err := r.copyProfileContents(activeProfile, tempDir); err != nil {
		return fmt.Errorf("failed to copy profile contents from %s: %w", activeProfile, err)
	}
	if err := os.Remove(r.paths.ClaudeDir); err != nil {
		return fmt.Errorf("failed to remove symlink %s: %w (check permissions)", r.paths.ClaudeDir, err)
	}
	if err := os.Rename(tempDir, r.paths.ClaudeDir); err != nil {
		return fmt.Errorf("failed to rename %s to %s: %w", tempDir, r.paths.ClaudeDir, err)
	}
	if err := os.Chmod(r.paths.ClaudeDir, profilePerm); err != nil {
		return fmt.Errorf("failed to set permissions on %s: %w", r.paths.ClaudeDir, err)
	}
	if err := r.rewriteSettingsHooks(activeProfile); err != nil {
		fmt.Printf("Warning: failed to rewrite settings.json hook paths: %v\n", err)
	}
	if err := os.RemoveAll(r.paths.CcpDir); err != nil {
		return fmt.Errorf("failed to remove ccp dir %s: %w (manual cleanup may be needed)", r.paths.CcpDir, err)
	}
	return nil
}

func (r *Resetter) copyProfileContents(profileDir, destDir string) error {
	return r.copyDirResolvingSymlinks(profileDir, destDir, true)
}

func (r *Resetter) copyDirResolvingSymlinks(srcDir, dstDir string, isRoot bool) error {
	srcInfo, err := os.Stat(srcDir)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dstDir, srcInfo.Mode()); err != nil {
		return err
	}
	for _, entry := range entries {
		if isRoot && (entry.Name() == "profile.toml" || entry.Name() == "profile.yaml") {
			continue
		}
		srcPath, dstPath := filepath.Join(srcDir, entry.Name()), filepath.Join(dstDir, entry.Name())
		info, err := os.Lstat(srcPath)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := filepath.EvalSymlinks(srcPath)
			if err != nil {
				continue
			}
			targetInfo, err := os.Stat(target)
			if err != nil {
				continue
			}
			if targetInfo.IsDir() {
				err = copyDir(target, dstPath)
			} else {
				err = copyFile(target, dstPath)
			}
			if err != nil {
				return err
			}
		case info.IsDir():
			if err := r.copyDirResolvingSymlinks(srcPath, dstPath, false); err != nil {
				return err
			}
		default:
			if err := copyFile(srcPath, dstPath); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Resetter) rewriteSettingsHooks(oldProfileDir string) error {
	settingsPath := filepath.Join(r.paths.ClaudeDir, "settings.json")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	content := strings.ReplaceAll(string(data), toHomeRelative(oldProfileDir+"/hooks/"), "$HOME/.claude/hooks/")
	return os.WriteFile(settingsPath, []byte(content), 0644)
}
