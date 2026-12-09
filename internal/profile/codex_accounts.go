package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

const codexHomeSubdir = "codex-home"

func CodexAccountHomeDir(paths *config.Paths, account string) string {
	return filepath.Join(paths.AccountDir(account), codexHomeSubdir)
}

func CodexTokenPath(paths *config.Paths, account string) string {
	return filepath.Join(CodexAccountHomeDir(paths, account), "auth.json")
}

func IsCodexAccountDir(accountDir string) bool {
	b, err := readBinding(accountDir)
	if b.Harness == HarnessCodex {
		return true
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		if info, sErr := os.Stat(filepath.Join(accountDir, codexHomeSubdir)); sErr == nil && info.IsDir() {
			return true
		}
	}
	return false
}

func CreateCodexAccount(paths *config.Paths, account, profileName string) (string, error) {
	_, dir, err := resolveValidAccountTarget(paths, account, profileName)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(dir); err == nil {
		bound, _ := AccountProfile(dir)
		return "", fmt.Errorf("account %q already exists (profile %q)", account, bound)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	codexHome := CodexAccountHomeDir(paths, account)
	createdDir := false
	defer func() {
		if createdDir {
			os.RemoveAll(dir)
		}
	}()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create account folder: %w", err)
	}
	createdDir = true
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		return "", fmt.Errorf("failed to create codex account folder: %w", err)
	}
	if err := writeAccountBinding(dir, accountBinding{Profile: profileName, Harness: HarnessCodex}); err != nil {
		return "", fmt.Errorf("failed to record account binding: %w", err)
	}
	createdDir = false
	return dir, nil
}

func RelinkCodexAccount(paths *config.Paths, account, profileName string, relink bool) (string, error) {
	_, dir, err := resolveValidAccountTarget(paths, account, profileName)
	if err != nil {
		return "", err
	}
	existing, err := readBinding(dir)
	switch {
	case err == nil && existing.Profile == profileName:
		return dir, nil
	case err != nil && !relink:
		return "", fmt.Errorf("%w; fix the file or rerun with --relink", err)
	case !relink:
		return "", fmt.Errorf("account %q is linked to profile %q; close its codex sessions, then rerun with --relink", account, existing.Profile)
	}
	if err := writeAccountBinding(dir, rebound(existing, profileName, HarnessCodex)); err != nil {
		return "", fmt.Errorf("failed to record account binding: %w", err)
	}
	return dir, nil
}
