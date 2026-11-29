package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

// A Claude account may hold a 'claude setup-token' token besides its folder
// login. The token runs the account on a profile it is not linked to, through
// a token-run folder <ccp>/state/token-runs/<account>/<profile>/: built like
// an account folder (its own .claude.json, links to every other profile
// entry) but with no binding and no login of its own. ccp run passes the
// token in CLAUDE_CODE_OAUTH_TOKEN. The token itself is kept by cmd in a
// secret store; the binding records only the day it was stored.

const (
	// TokenValidityDays is how long a 'claude setup-token' token is valid.
	TokenValidityDays = 365
	// TokenWarnDays is how close to its expiry a token run warns.
	TokenWarnDays = 14
	// TokenPrefix starts every 'claude setup-token' token.
	TokenPrefix = "sk-ant-oat"
	// tokenDayLayout is the layout of token_created.
	tokenDayLayout = "2006-01-02"
)

// TokenDay formats t as a token_created value.
func TokenDay(t time.Time) string { return t.Format(tokenDayLayout) }

// TokenExpiry returns when a token stored on day created (token_created)
// expires: created + 365 days, at the start of that day (local time).
func TokenExpiry(created string) (time.Time, error) {
	t, err := time.ParseInLocation(tokenDayLayout, created, time.Local)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid token_created %q (want YYYY-MM-DD)", created)
	}
	return t.AddDate(0, 0, TokenValidityDays), nil
}

// TokenUsable reports whether an account's token can run at now: one is
// recorded and it has not expired.
func TokenUsable(created string, now time.Time) bool {
	if created == "" {
		return false
	}
	exp, err := TokenExpiry(created)
	return err == nil && now.Before(exp)
}

// TokenRunDir returns the token-run folder of account on profileName,
// absolute and clean: the exact CLAUDE_CONFIG_DIR a token run uses.
func TokenRunDir(paths *config.Paths, account, profileName string) string {
	return absClean(filepath.Join(paths.TokenRunsDir(), account, profileName))
}

// TokenRunInfo reports whether dir is a token-run folder, and of which
// account and profile.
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

// TokenRunDirs returns the existing token-run folders of account.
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

// LinkTokenRun prepares the token-run folder of account on profileName and
// returns it (absolute, clean). It is built by the same code as an account
// folder (linkProfileEntries): its own .claude.json seeded once from the
// profile state without oauthAccount and never overwritten, an absolute link
// to every other profile entry, the same skip list, stale links pruned. It
// holds no binding: the account folder and its links are never touched.
func LinkTokenRun(paths *config.Paths, account, profileName string) (dir string, warnings []string, err error) {
	if err := ValidateAccountName(account); err != nil {
		return "", nil, err
	}
	if err := validateBoundProfile(profileName); err != nil {
		return "", nil, err
	}
	profileDir, err := filepath.Abs(paths.ProfileDir(profileName))
	if err != nil {
		return "", nil, err
	}
	if info, err := os.Stat(profileDir); err != nil || !info.IsDir() {
		return "", nil, fmt.Errorf("profile not found: %s", profileName)
	}
	dir = TokenRunDir(paths, account, profileName)
	seed, seedWarning, err := accountSeed(paths, dir, profileDir)
	if err != nil {
		return "", nil, err
	}
	if seedWarning != "" {
		warnings = append(warnings, seedWarning)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", nil, fmt.Errorf("failed to create token-run folder: %w", err)
	}
	w, err := linkProfileEntries(paths, dir, profileDir, profileName, seed, fmt.Sprintf("token-run folder of account %q", account))
	warnings = append(warnings, w...)
	if err != nil {
		return "", warnings, err
	}
	return dir, warnings, nil
}

// refreshTokenRuns relinks the existing token-run folders of profileName
// after the profile changed, like RelinkAccounts does for account folders.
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
