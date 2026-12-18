package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/accountusage"
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
	"github.com/samhvw8/claude-code-profile/internal/store"
)

var (
	errNoFileLock      = store.ErrNoFileLock
	errNoUsableAccount = errors.New("no usable account")

	lockAccount      = lockAccountDir
	readAccountUsage = func(accounts []profile.Account) ([]accountusage.Status, error) {
		reader, err := newAccountUsageReader()
		if err != nil {
			return nil, err
		}
		return reader.Read(accounts), nil
	}
	accountHasLogin = func(paths *config.Paths, harness, name string) (bool, error) {
		switch harness {
		case profile.HarnessAgy:
			tp, err := profile.AgyTokenPath(name)
			if err != nil {
				return false, err
			}
			info, err := os.Stat(tp)
			return err == nil && info.Size() > 0, nil
		case profile.HarnessCodex:
			tp := profile.CodexTokenPath(paths, name)
			info, err := os.Stat(tp)
			return err == nil && info.Size() > 0, nil
		default:
			return true, nil
		}
	}
)

func noRelease() {}

func lockForLink(dir string) (func(), error) {
	release, err := lockAccount(dir)
	if errors.Is(err, errNoFileLock) {
		return noRelease, nil
	}
	if err != nil {
		return noRelease, fmt.Errorf("cannot lock account folder %s: %w", dir, err)
	}
	return release, nil
}

func lockAccountDir(dir string) (func(), error) {
	return store.AcquireLock(store.SiblingLockPath(dir))
}

func lockForFile(lockPath string) (func(), error) {
	release, err := store.AcquireLock(lockPath)
	if errors.Is(err, errNoFileLock) {
		return noRelease, nil
	}
	if err != nil {
		return noRelease, fmt.Errorf("cannot lock %s: %w", lockPath, err)
	}
	return release, nil
}

func lockedActivationDir(paths *config.Paths, profileName, account string, accountSet bool) (string, func(), error) {
	return lockedActivationDirChecked(paths, profileName, account, accountSet, false)
}

func lockedActivationDirChecked(paths *config.Paths, profileName, account string, accountSet, mustExist bool) (string, func(), error) {
	if account == "" {
		dir, err := activationDir(paths, profileName, account, accountSet)
		return dir, noRelease, err
	}
	if err := profile.ValidateAccountName(account); err != nil {
		return "", noRelease, err
	}
	accountDir := paths.AccountDir(account)
	release, err := lockForLink(accountDir)
	if err != nil {
		return "", noRelease, err
	}
	if mustExist {
		if _, statErr := os.Stat(accountDir); errors.Is(statErr, os.ErrNotExist) {
			release()
			return "", noRelease, fmt.Errorf("account %q was removed", account)
		}
	}
	dir, err := activationDir(paths, profileName, account, accountSet)
	if err != nil {
		release()
		return "", noRelease, err
	}
	return dir, release, nil
}

func setPoolLocked(paths *config.Paths, name, pool string) error {
	release, err := lockForLink(paths.AccountDir(name))
	if err != nil {
		return err
	}
	defer release()
	return profile.SetAccountPool(paths.AccountDir(name), pool)
}

func withUnreadable(paths *config.Paths, err error) error {
	if !errors.Is(err, errNoUsableAccount) {
		return err
	}
	all, _ := profile.ListAccounts(paths)
	var names []string
	for _, a := range all {
		if a.Err != nil {
			names = append(names, a.Name)
		}
	}
	if len(names) == 0 {
		return err
	}
	return fmt.Errorf("%w; the binding of %s cannot be read, so their pool is unknown (see 'ccp doctor'; 'ccp account pool <name> --clear' repairs a bad pool value)", err, strings.Join(names, ", "))
}

func currentProfileOrNone(mgr *profile.Manager) (*profile.Profile, error) {
	p, err := mgr.GetCurrent()
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return p, err
}

func activationProfile(paths *config.Paths, name, account string) (string, error) {
	return activationProfileForHarness(paths, name, account, "")
}

func activationProfileForHarness(paths *config.Paths, name, account, harness string) (string, error) {
	mgr := profile.NewManager(paths)
	if name != "" {
		if !mgr.Exists(name) {
			return "", fmt.Errorf("profile not found: %s", name)
		}
		return name, nil
	}
	if account == "" {
		return "", fmt.Errorf("profile name required (or --account)")
	}
	isAuto, pool, err := profile.ParseAutoAccount(account)
	if err != nil {
		return "", err
	}
	if isAuto {
		if profile.IsProfilelessHarness(harness) {
			if prof, _ := resolveEffectiveHarnessProfile(paths, harness); prof != "" {
				if !mgr.Exists(prof) {
					return "", fmt.Errorf("profile not found: %s", prof)
				}
				return prof, nil
			}
			p, err := currentProfileOrNone(mgr)
			if err != nil {
				return "", err
			}
			if p != nil {
				return p.Name, nil
			}
			return "", nil
		}
		if harness == "" {
			if autoH, dErr := detectAutoHarness(paths, "", pool); dErr == nil && profile.IsProfilelessHarness(autoH) {
				if prof, _ := resolveEffectiveHarnessProfile(paths, autoH); prof != "" {
					if !mgr.Exists(prof) {
						return "", fmt.Errorf("profile not found: %s", prof)
					}
					return prof, nil
				}
			}
		}
		p, err := currentProfileOrNone(mgr)
		if err != nil {
			return "", err
		}
		if p != nil {
			return p.Name, nil
		}
		if harness == "" {
			if autoH, dErr := detectAutoHarness(paths, "", pool); dErr == nil && profile.IsProfilelessHarness(autoH) {
				return "", nil
			}
		}
		return "", fmt.Errorf("no current profile for --account %s; name one: ccp run <profile> --account %s", account, account)
	}
	if err := profile.ValidateAccountName(account); err != nil {
		return "", err
	}
	bound, acctHarness, err := profile.AccountInfo(paths.AccountDir(account))
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("account %q does not exist yet; name its profile the first time: ccp run <profile> --account %s", account, account)
	}
	if err != nil {
		return "", err
	}
	if profile.IsProfilelessHarness(acctHarness) {
		if prof, _ := resolveEffectiveHarnessProfile(paths, acctHarness); prof != "" {
			if !mgr.Exists(prof) {
				return "", fmt.Errorf("profile not found: %s", prof)
			}
			return prof, nil
		}
		p, err := currentProfileOrNone(mgr)
		if err != nil {
			return "", err
		}
		if p != nil {
			return p.Name, nil
		}
		return "", nil
	}
	return bound, nil
}

func chooseAccount(paths *config.Paths, profileName, account, harness string) (string, error) {
	return pickAccount(paths, profileName, account, harness)
}

func pickAccount(paths *config.Paths, profileName, account, harness string) (string, error) {
	name, err := pickAccountFrom(paths, profileName, account, harness)
	if _, pool, _ := profile.ParseAutoAccount(account); pool != "" {
		err = withUnreadable(paths, err)
	}
	return name, err
}

func selectAutoCandidates(paths *config.Paths, profileName, pool, harness string) (where string, candidates []profile.Account, err error) {
	harness = profile.DefaultHarness(harness)
	if pool == "" {
		if profile.IsProfilelessHarness(harness) {
			candidates, err = profile.AccountsByHarness(paths, harness)
			if err != nil {
				return "", nil, err
			}
			if len(candidates) == 0 {
				return "", nil, fmt.Errorf("%w: no %s account exists; add one with 'ccp account add <name> --harness %s'", errNoUsableAccount, harness, harness)
			}
			return fmt.Sprintf("%s accounts", harness), candidates, nil
		}
		bound, err := autoCandidates(paths, profileName, pool)
		if err != nil {
			return "", nil, err
		}
		candidates = withHarness(bound, harness)
		if len(candidates) == 0 {
			return "", nil, fmt.Errorf("%w: no account is linked to profile %q; add one with 'ccp account add <name> %s' and /login in it", errNoUsableAccount, profileName, profileName)
		}
		return fmt.Sprintf("profile %q", profileName), candidates, nil
	}
	members, err := autoCandidates(paths, profileName, pool)
	if err != nil {
		return "", nil, err
	}
	members = withHarness(members, harness)
	if profile.IsProfilelessHarness(harness) {
		candidates = members
	} else {
		for _, a := range members {
			if a.Profile == profileName {
				candidates = append(candidates, a)
			}
		}
	}
	if len(candidates) == 0 {
		harnessLabel := harness
		if harness == profile.HarnessClaude {
			harnessLabel = "Claude"
		}
		if len(members) == 0 {
			return "", nil, fmt.Errorf("%w: pool %q has no %s account; add one with 'ccp account pool <name> %s'", errNoUsableAccount, pool, harnessLabel, pool)
		}
		return "", nil, fmt.Errorf("%w: no account of pool %q is linked to profile %q", errNoUsableAccount, pool, profileName)
	}
	return fmt.Sprintf("pool %q", pool), candidates, nil
}

func pickAccountFrom(paths *config.Paths, profileName, account, harness string) (string, error) {
	isAuto, pool, err := profile.ParseAutoAccount(account)
	if err != nil {
		return "", err
	}
	if !isAuto {
		return account, nil
	}
	harness = profile.DefaultHarness(harness)
	where, candidates, err := selectAutoCandidates(paths, profileName, pool, harness)
	if err != nil {
		return "", err
	}
	statuses, err := readAccountUsage(candidates)
	if err != nil {
		return "", err
	}
	picked, reason, err := accountusage.Pick(statuses, time.Now())
	if err != nil {
		return "", pickFailedError(where, harness, err)
	}
	if pool != "" {
		reason = "pool " + pool + ", " + reason
	}
	fmt.Fprintf(os.Stderr, "ccp: account %s (%s)\n", picked.Name, reason)
	return picked.Name, nil
}

func pickFailedError(where, harness string, err error) error {
	if errors.Is(err, accountusage.ErrNoActiveSubscription) {
		return fmt.Errorf("%w: %w (%s); renew billing or add another account", errNoUsableAccount, err, where)
	}
	if harness == profile.HarnessAgy {
		return fmt.Errorf("%w: %w (%s); sign in once with 'ccp run --account <name>'", errNoUsableAccount, err, where)
	}
	if harness == profile.HarnessCodex {
		return fmt.Errorf("%w: %w (%s); sign in once with 'ccp run --account <name> -- codex login'", errNoUsableAccount, err, where)
	}
	return fmt.Errorf("%w: %w (%s); log in with 'ccp run --account <name>' and /login", errNoUsableAccount, err, where)
}

func autoCandidates(paths *config.Paths, profileName, pool string) ([]profile.Account, error) {
	if pool != "" {
		return profile.AccountsInPool(paths, pool)
	}
	return profile.AccountsBoundTo(paths, profileName)
}

func withHarness(accounts []profile.Account, harness string) []profile.Account {
	var out []profile.Account
	for _, a := range accounts {
		if profile.DefaultHarness(a.Harness) == harness {
			out = append(out, a)
		}
	}
	return out
}

func refuseAgyAccountForEnvOrSession(paths *config.Paths, account string) error {
	if isAuto, _, _ := profile.ParseAutoAccount(account); account == "" || isAuto {
		return nil
	}
	if profile.IsAgyAccountDir(account, paths.AccountDir(account)) {
		return fmt.Errorf("agy accounts need a command-line flag; start them with ccp run --account %s -- agy ...", account)
	}
	if profile.IsCodexAccountDir(paths.AccountDir(account)) {
		return fmt.Errorf("codex accounts need CODEX_HOME isolation; start them with ccp run --account %s -- codex ...", account)
	}
	return nil
}

func currentAccountDir(paths *config.Paths) string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		return ""
	}
	dir = filepath.Clean(dir)
	if filepath.Dir(dir) != filepath.Clean(paths.AccountsDir()) {
		return ""
	}
	if _, err := profile.AccountProfile(dir); err != nil {
		return ""
	}
	return dir
}

func markAccountUsed(dir string) {
	if err := accountusage.Touch(dir, time.Now()); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not record the account's last use: %v\n", err)
	}
}

func chooseRunAccount(paths *config.Paths, profileName, account, harness string) (string, func(), error) {
	isAuto, pool, err := profile.ParseAutoAccount(account)
	if err != nil {
		return "", nil, err
	}
	if !isAuto {
		return account, nil, nil
	}
	wrap := func(e error) error {
		if pool != "" {
			return withUnreadable(paths, e)
		}
		return e
	}
	harness = profile.DefaultHarness(harness)
	where, candidates, err := selectAutoCandidates(paths, profileName, pool, harness)
	if err != nil {
		return "", nil, wrap(err)
	}
	statuses, err := readAccountUsage(candidates)
	if err != nil {
		return "", nil, err
	}
	remaining := append([]accountusage.Status(nil), statuses...)
	var lastLockErr error
	for len(remaining) > 0 {
		picked, reason, pickErr := accountusage.Pick(remaining, time.Now())
		if pickErr != nil {
			if lastLockErr != nil {
				return "", nil, wrap(fmt.Errorf("%w: %w", errNoUsableAccount, lastLockErr))
			}
			return "", nil, wrap(pickFailedError(where, harness, pickErr))
		}
		rel, lockErr := lockForLink(paths.AccountDir(picked.Name))
		if lockErr != nil {
			lastLockErr = lockErr
			next := remaining[:0]
			for _, s := range remaining {
				if s.Name != picked.Name {
					next = append(next, s)
				}
			}
			remaining = next
			continue
		}
		if pool != "" {
			reason = "pool " + pool + ", " + reason
		}
		fmt.Fprintf(os.Stderr, "ccp: account %s (%s)\n", picked.Name, reason)
		return picked.Name, rel, nil
	}
	if lastLockErr != nil {
		return "", nil, wrap(fmt.Errorf("%w: %w", errNoUsableAccount, lastLockErr))
	}
	return "", nil, wrap(pickFailedError(where, harness, fmt.Errorf("no accounts left")))
}

func agyAccountWithoutBinding(name, accountDir string) bool {
	if _, err := os.Lstat(filepath.Join(accountDir, profile.AccountFile)); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	if _, err := os.Lstat(filepath.Join(accountDir, ".claude.json")); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	dataDir, err := profile.AgyAccountDataDir(name)
	if err != nil {
		return false
	}
	info, err := os.Stat(dataDir)
	return err == nil && info.IsDir()
}

func namedClaudeRunDir(paths *config.Paths, profileName, account string, mustExist bool) (string, func(), error) {
	return lockedActivationDirChecked(paths, profileName, account, true, mustExist)
}
