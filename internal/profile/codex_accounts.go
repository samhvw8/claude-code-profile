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

func CreateCodexAccount(paths *config.Paths, account string) (string, error) {
	if err := ValidateAccountName(account); err != nil {
		return "", err
	}
	dir := absClean(paths.AccountDir(account))
	if _, err := os.Stat(dir); err == nil {
		bound, _ := AccountProfile(dir)
		if bound != "" {
			return "", fmt.Errorf("account %q already exists (profile %q)", account, bound)
		}
		return "", fmt.Errorf("account %q already exists", account)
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
	if err := writeAccountBinding(dir, accountBinding{Harness: HarnessCodex}); err != nil {
		return "", fmt.Errorf("failed to record account binding: %w", err)
	}
	createdDir = false
	return dir, nil
}
