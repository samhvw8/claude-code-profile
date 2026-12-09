package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

const (
	TokenValidityDays = 365
	TokenWarnDays     = 14
	TokenPrefix       = "sk-ant-oat"
	tokenDayLayout    = "2006-01-02"
)

func TokenDay(t time.Time) string { return t.Format(tokenDayLayout) }

func TokenExpiry(created string) (time.Time, error) {
	t, err := time.ParseInLocation(tokenDayLayout, created, time.Local)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid token_created %q (want YYYY-MM-DD)", created)
	}
	return t.AddDate(0, 0, TokenValidityDays), nil
}

func TokenUsable(created string, now time.Time) bool {
	if created == "" {
		return false
	}
	exp, err := TokenExpiry(created)
	return err == nil && now.Before(exp)
}

func TokenRunDir(paths *config.Paths, account, profileName string) string {
	return absClean(filepath.Join(paths.TokenRunsDir(), account, profileName))
}

func TokenRunInfo(paths *config.Paths, dir string) (account, profileName string, ok bool) {
	clean := absClean(dir)
	parent := filepath.Dir(clean)
	if filepath.Dir(parent) != absClean(paths.TokenRunsDir()) {
		return "", "", false
	}
	account, profileName = filepath.Base(parent), filepath.Base(clean)
	if ValidateAccountName(account) != nil || validateBoundProfile(profileName) != nil {
		return "", "", false
	}
	return account, profileName, true
}

func TokenRunDirs(paths *config.Paths, account string) ([]string, error) {
	if err := ValidateAccountName(account); err != nil {
		return nil, err
	}
	base := absClean(filepath.Join(paths.TokenRunsDir(), account))
	entries, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, filepath.Join(base, e.Name()))
		}
	}
	return out, nil
}

func LinkTokenRun(paths *config.Paths, account, profileName string) (dir string, warnings []string, err error) {
	profileDir, _, err := resolveValidAccountTarget(paths, account, profileName)
	if err != nil {
		return "", nil, err
	}
	dir = TokenRunDir(paths, account, profileName)
	seed, seedWarning, err := accountSeed(paths, dir, profileDir)
	if err != nil {
		return "", nil, err
	}
	if seedWarning != "" {
		warnings = append(warnings, seedWarning)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, fmt.Errorf("failed to create token-run folder: %w", err)
	}
	w, err := linkProfileEntries(paths, dir, profileDir, profileName, seed, fmt.Sprintf("token-run folder of account %q", account))
	warnings = append(warnings, w...)
	if err != nil {
		return "", warnings, err
	}
	return dir, warnings, nil
}

func refreshTokenRuns(paths *config.Paths, profileName string) error {
	entries, err := os.ReadDir(paths.TokenRunsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if !e.IsDir() || ValidateAccountName(e.Name()) != nil {
			continue
		}
		if info, err := os.Stat(TokenRunDir(paths, e.Name(), profileName)); err != nil || !info.IsDir() {
			continue
		}
		if _, _, err := LinkTokenRun(paths, e.Name(), profileName); err != nil {
			errs = append(errs, fmt.Errorf("account %q: %w", e.Name(), err))
		}
	}
	return errors.Join(errs...)
}
