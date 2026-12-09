package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/samhvw8/claude-code-profile/internal/accountusage"
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/migration"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

const (
	relinkLockFile    = ".ccp-relink.lock"
	tokenKeychainPref = "ccp-account-token-"
	tokenKeychainAcct = "ccp"
	tokenFile         = ".ccp-token"
	maxTokenInput     = 4096
	oauthTokenEnv     = "CLAUDE_CODE_OAUTH_TOKEN"
)

var (
	errNoFileLock      = errors.New("account locks need flock, which this system lacks")
	errNoUsableAccount = errors.New("no usable account")

	lockAccount      = lockAccountDir
	newProcessLister = migration.NewProcessLister
	checkCodexBusy   = defaultCheckCodexBusy
	readAccountUsage = func(accounts []profile.Account) ([]accountusage.Status, error) {
		reader, err := newAccountUsageReader()
		if err != nil {
			return nil, err
		}
		return reader.Read(accounts), nil
	}

	tokenGOOS     = func() string { return "darwin" } // overridden below via init or runtime.GOOS
	newTokenStore = func(goos string) migration.CredentialStore {
		if goos == "darwin" {
			return migration.NewStdinOnlyKeychainStore(tokenKeychainAcct)
		}
		return migration.FileStore{}
	}
	tokenNow        = time.Now
	tokenStdin      = func() io.Reader { return os.Stdin }
	readTokenPrompt = func() ([]byte, error) {
		fmt.Fprint(os.Stderr, "Token (input hidden): ")
		b, err := term.ReadPassword(os.Stdin.Fd())
		fmt.Fprintln(os.Stderr)
		return b, err
	}
)

func init() {
	tokenGOOS = accountRemoveGOOS
}

func noRelease() {}

func lockForLink(dir string) (func(), error) {
	release, err := lockAccount(dir)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errNoFileLock) {
		return noRelease, nil
	}
	if err != nil {
		return noRelease, fmt.Errorf("cannot lock account folder %s: %w", dir, err)
	}
	return release, nil
}

func lockedActivationDir(paths *config.Paths, profileName, account string, accountSet, relink bool) (string, func(), error) {
	if account == "" {
		dir, err := activationDir(paths, profileName, account, accountSet, relink)
		return dir, noRelease, err
	}
	if err := profile.ValidateAccountName(account); err != nil {
		return "", noRelease, err
	}
	release, err := lockForLink(paths.AccountDir(account))
	if err != nil {
		return "", noRelease, err
	}
	dir, err := activationDir(paths, profileName, account, accountSet, relink)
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

func activationProfile(paths *config.Paths, name, account string) (string, error) {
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
	isAuto, _, err := profile.ParseAutoAccount(account)
	if err != nil {
		return "", err
	}
	if isAuto {
		p, err := mgr.GetCurrent()
		if err != nil {
			return "", err
		}
		if p == nil {
			return "", fmt.Errorf("no current profile for --account %s; name one: ccp run <profile> --account %s", account, account)
		}
		return p.Name, nil
	}
	if err := profile.ValidateAccountName(account); err != nil {
		return "", err
	}
	bound, harness, err := profile.AccountInfo(paths.AccountDir(account))
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("account %q does not exist yet; name its profile the first time: ccp run <profile> --account %s", account, account)
	}
	if err != nil {
		return "", err
	}
	if (harness == profile.HarnessAgy || harness == profile.HarnessCodex) && !mgr.Exists(bound) {
		p, err := mgr.GetCurrent()
		if err != nil || p == nil {
			return "", fmt.Errorf("account %q defaults to profile %q, which no longer exists; name one: ccp run <profile> --account %s", account, bound, account)
		}
		return p.Name, nil
	}
	return bound, nil
}

func chooseAccount(paths *config.Paths, profileName, account string, relink bool, harness string) (string, error) {
	return pickAccount(paths, profileName, account, relink, harness, false)
}

func pickAccount(paths *config.Paths, profileName, account string, relink bool, harness string, anyProfile bool) (string, error) {
	name, err := pickAccountFrom(paths, profileName, account, relink, harness, anyProfile)
	if _, pool, _ := profile.ParseAutoAccount(account); pool != "" {
		err = withUnreadable(paths, err)
	}
	return name, err
}

func pickAccountFrom(paths *config.Paths, profileName, account string, relink bool, harness string, anyProfile bool) (string, error) {
	isAuto, pool, err := profile.ParseAutoAccount(account)
	if err != nil {
		return "", err
	}
	if !isAuto {
		return account, nil
	}
	if relink {
		return "", fmt.Errorf("--relink needs a named account, not --account %s", account)
	}
	harness = profile.DefaultHarness(harness)
	var candidates []profile.Account
	if pool == "" {
		bound, err := autoCandidates(paths, profileName, pool)
		if err != nil {
			return "", err
		}
		candidates = withHarness(bound, harness)
		if len(candidates) == 0 {
			switch harness {
			case profile.HarnessAgy:
				return "", fmt.Errorf("%w: no agy account is linked to profile %q; add one with 'ccp account add <name> %s --harness agy'", errNoUsableAccount, profileName, profileName)
			case profile.HarnessCodex:
				return "", fmt.Errorf("%w: no codex account is linked to profile %q; add one with 'ccp account add <name> %s --harness codex'", errNoUsableAccount, profileName, profileName)
			default:
				return "", fmt.Errorf("%w: no account is linked to profile %q; add one with 'ccp account add <name> %s' and /login in it", errNoUsableAccount, profileName, profileName)
			}
		}
	} else {
		members, err := autoCandidates(paths, profileName, pool)
		if err != nil {
			return "", err
		}
		members = withHarness(members, harness)
		if anyProfile {
			candidates = members
		} else {
			for _, a := range members {
				if a.Profile == profileName {
					candidates = append(candidates, a)
				}
			}
		}
		if len(candidates) == 0 {
			if len(members) == 0 {
				return "", fmt.Errorf("%w: pool %q has no %s account; add one with 'ccp account pool <name> %s'", errNoUsableAccount, pool, harness, pool)
			}
			return "", fmt.Errorf("%w: no account of pool %q is linked to profile %q, and env and session never relink across profiles; use 'ccp run --account auto:%s'", errNoUsableAccount, pool, profileName, pool)
		}
	}
	statuses, err := readAccountUsage(candidates)
	if err != nil {
		return "", err
	}
	picked, reason, err := accountusage.Pick(statuses, time.Now())
	if err != nil {
		where := fmt.Sprintf("profile %q", profileName)
		if pool != "" {
			where = fmt.Sprintf("pool %q", pool)
		}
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

func currentTokenRunDir(paths *config.Paths) (string, string, bool) {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" || os.Getenv(oauthTokenEnv) == "" {
		return "", "", false
	}
	_, prof, ok := profile.TokenRunInfo(paths, dir)
	if !ok {
		return "", "", false
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", "", false
	}
	return dir, prof, true
}

func markAccountUsed(dir string) {
	if err := accountusage.Touch(dir, time.Now()); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not record the account's last use: %v\n", err)
	}
}

func chooseRunAccount(paths *config.Paths, profileName, account string, relink bool, harness string) (string, *tokenRun, func(), error) {
	_, pool, err := profile.ParseAutoAccount(account)
	if err != nil {
		return "", nil, noRelease, err
	}
	if pool == "" || harness == profile.HarnessAgy || harness == profile.HarnessCodex {
		name, err := pickAccount(paths, profileName, account, relink, harness, pool != "")
		return name, nil, noRelease, err
	}
	if relink {
		return "", nil, noRelease, fmt.Errorf("--relink needs a named account, not --account %s", account)
	}
	name, tr, release, err := choosePooledClaude(paths, profileName, pool)
	return name, tr, release, withUnreadable(paths, err)
}

func choosePooledClaude(paths *config.Paths, profileName, pool string) (string, *tokenRun, func(), error) {
	members, err := profile.AccountsInPool(paths, pool)
	if err != nil {
		return "", nil, noRelease, err
	}
	members = withHarness(members, profile.HarnessClaude)
	if len(members) == 0 {
		return "", nil, noRelease, fmt.Errorf("%w: pool %q has no Claude account; add one with 'ccp account pool <name> %s'", errNoUsableAccount, pool, pool)
	}
	var candidates []profile.Account
	var procs []migration.ClaudeProcess
	var scanErr error
	scanned := false
	for _, a := range members {
		if a.Profile == profileName {
			candidates = append(candidates, a)
			continue
		}
		if !scanned {
			procs, scanErr = scanClaudeProcesses()
			scanned = true
		}
		if !accountBusy(procs, scanErr, a.Dir) || profile.TokenUsable(a.TokenCreated, tokenNow()) {
			candidates = append(candidates, a)
		}
	}
	if len(candidates) == 0 {
		why := "a Claude Code session runs on each"
		if scanErr != nil {
			why = "running sessions cannot be checked (" + scanErr.Error() + ")"
		}
		return "", nil, noRelease, fmt.Errorf("%w: every account of pool %q is linked to another profile and %s, with no unexpired token ('ccp account token')", errNoUsableAccount, pool, why)
	}
	statuses, err := readAccountUsage(candidates)
	if err != nil {
		return "", nil, noRelease, err
	}
	var lost []string
	for len(statuses) > 0 {
		picked, reason, err := accountusage.Pick(statuses, time.Now())
		if err != nil {
			return "", nil, noRelease, pickFailedError(fmt.Sprintf("pool %q", pool), profile.HarnessClaude, err)
		}
		drop := func(why string) {
			lost = append(lost, picked.Name+": "+why)
			statuses = slices.DeleteFunc(statuses, func(s accountusage.Status) bool { return s.Name == picked.Name })
		}
		release, err := lockAccount(picked.Dir)
		if err != nil {
			drop("lock: " + err.Error())
			continue
		}
		from, tr, why, err := claimPooled(paths, picked.Name, profileName, pool)
		if err != nil {
			why = err.Error()
		}
		if why != "" {
			release()
			drop(why)
			continue
		}
		switch {
		case tr != nil:
			reason = "token run, linked to " + from + ", " + reason
		case from != "":
			reason = "relinked from " + from + ", " + reason
		}
		fmt.Fprintf(os.Stderr, "ccp: account %s (pool %s, %s)\n", picked.Name, pool, reason)
		return picked.Name, tr, release, nil
	}
	return "", nil, noRelease, fmt.Errorf("%w: no account of pool %q could be taken: %s", errNoUsableAccount, pool, strings.Join(lost, "; "))
}

func claimPooled(paths *config.Paths, name, profileName, pool string) (from string, tr *tokenRun, why string, err error) {
	a := profile.ReadAccount(paths, name)
	switch {
	case a.Err != nil:
		return "", nil, "binding unreadable: " + a.Err.Error(), nil
	case a.Pool != pool:
		return "", nil, "left the pool", nil
	case a.Harness != profile.HarnessClaude:
		return "", nil, "not a Claude account", nil
	}
	relink := a.Profile != profileName
	if relink {
		procs, scanErr := scanClaudeProcesses()
		if accountBusy(procs, scanErr, a.Dir) {
			if !profile.TokenUsable(a.TokenCreated, tokenNow()) {
				return "", nil, "in use on profile " + a.Profile, nil
			}
			tr, err := startTokenRun(paths, a, profileName, false)
			if err != nil {
				return "", nil, "token run: " + err.Error(), nil
			}
			return a.Profile, tr, "", nil
		}
	}
	_, warnings, err := profile.LinkAccount(paths, name, profileName, relink)
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	if err != nil {
		return "", nil, "", fmt.Errorf("link account %q to %q: %w", name, profileName, err)
	}
	if !relink {
		return "", nil, "", nil
	}
	return a.Profile, nil, "", nil
}

func scanClaudeProcesses() ([]migration.ClaudeProcess, error) {
	lister := newProcessLister()
	if lister == nil {
		return nil, errors.New("no process lister on this system")
	}
	return lister.ClaudeProcesses()
}

func accountBusy(procs []migration.ClaudeProcess, scanErr error, dir string) bool {
	if scanErr != nil {
		return true
	}
	for _, p := range procs {
		if !p.EnvKnown || (p.ConfigDir != "" && (!filepath.IsAbs(p.ConfigDir) || profile.SameDir(p.ConfigDir, dir))) {
			return true
		}
	}
	return false
}

func removeTokenRuns(goos, root string, dirs []string, removed *[]string) error {
	if len(dirs) > 0 {
		store, err := newRemoveCredentialStore(goos)
		if err != nil {
			return err
		}
		for _, d := range dirs {
			key := migration.LoginKey(goos, d)
			_, acct, found, err := store.Get(key)
			if err != nil {
				return fmt.Errorf("read credential %s: %w", migration.LoginLocation(goos, d), err)
			}
			if !found || goos != "darwin" {
				continue
			}
			if _, err := store.Delete(key, acct); err != nil {
				return fmt.Errorf("remove credential %s: %w", migration.LoginLocation(goos, d), err)
			}
			*removed = append(*removed, key)
		}
	}
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := os.RemoveAll(root); err != nil {
		return fmt.Errorf("remove token-run folders %s: %w (the account folder is kept; run the command again)", root, err)
	}
	*removed = append(*removed, root)
	return nil
}

func checkAccountNotBusy(harness, name, accountDir, agyDataDir string, pairDirs []string) error {
	if harness == profile.HarnessAgy {
		procs, scanErr := scanAgyProcesses()
		if agyAccountBusy(procs, scanErr, profile.AgyAppDataDirName(name), agyDataDir) {
			if scanErr != nil {
				return fmt.Errorf("cannot verify whether agy is running on account %q: %w", name, scanErr)
			}
			return fmt.Errorf("cannot remove account %q: an agy session is running on it, or an agy process ccp cannot read may be (close it first)", name)
		}
		return nil
	}
	if harness == profile.HarnessCodex {
		return checkCodexBusy(name, accountDir)
	}
	procs, scanErr := scanClaudeProcesses()
	busy := accountBusy(procs, scanErr, accountDir)
	for _, d := range pairDirs {
		busy = busy || accountBusy(procs, scanErr, d)
	}
	if busy {
		if scanErr != nil {
			return fmt.Errorf("cannot verify whether Claude Code is running on account %q: %w", name, scanErr)
		}
		return fmt.Errorf("cannot remove account %q: a Claude Code session is running on it, or a process ccp cannot read may be (close it first)", name)
	}
	return nil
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

func scanAgyProcesses() ([]migration.AgyProcess, error) {
	lister := newProcessLister()
	if lister == nil {
		return nil, errors.New("no process lister on this system")
	}
	return lister.AgyProcesses()
}

func agyAccountBusy(procs []migration.AgyProcess, scanErr error, appDataDirName, agyDataDir string) bool {
	if scanErr != nil {
		return true
	}
	for _, p := range procs {
		if !p.ArgsKnown {
			return true
		}
		if strings.EqualFold(filepath.Base(filepath.Clean(p.AppDataDir)), appDataDirName) {
			return true
		}
		if agyDataDir != "" && filepath.IsAbs(p.AppDataDir) && profile.SameDir(p.AppDataDir, agyDataDir) {
			return true
		}
	}
	return false
}

func defaultCheckCodexBusy(name, accountDir string) error {
	out, err := exec.Command("ps", "-ax", "-o", "command=").Output()
	if err != nil {
		return nil
	}
	acctMarker := "--acct-" + name
	codexHome := filepath.Join(accountDir, "codex-home")
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, "codex") {
			continue
		}
		if strings.Contains(line, acctMarker) || strings.Contains(line, codexHome) {
			return fmt.Errorf("cannot remove account %q: a codex session is running on it (close it first)", name)
		}
	}
	return nil
}

func tokenKey(goos, accountDir, name string) string {
	if goos == "darwin" {
		return tokenKeychainPref + name
	}
	return filepath.Join(accountDir, tokenFile)
}

func checkNotSymlink(goos, key string) error {
	if goos != "darwin" {
		if info, err := os.Lstat(key); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symlink; ccp keeps the token in a file of its own: remove the link first", key)
		}
	}
	return nil
}

func tokenLocation(goos, accountDir, name string) string {
	if goos == "darwin" {
		return fmt.Sprintf("Keychain item %q", tokenKey(goos, accountDir, name))
	}
	return tokenKey(goos, accountDir, name)
}

func validToken(raw []byte) (string, error) {
	tok := strings.TrimSpace(string(raw))
	switch {
	case tok == "":
		return "", errors.New("no token given; create one with 'claude setup-token'")
	case !strings.HasPrefix(tok, profile.TokenPrefix):
		return "", fmt.Errorf("not a 'claude setup-token' token: it must start with %s", profile.TokenPrefix)
	case strings.ContainsAny(tok, " \t\r\n"):
		return "", errors.New("expected one token, got several words or lines")
	}
	return tok, nil
}

func loadAccountToken(name, accountDir string) (string, error) {
	goos := tokenGOOS()
	key := tokenKey(goos, accountDir, name)
	if err := checkNotSymlink(goos, key); err != nil {
		return "", err
	}
	secret, _, found, err := newTokenStore(goos).Get(key)
	if err != nil {
		return "", fmt.Errorf("read token of account %s (%s): %w", name, tokenLocation(goos, accountDir, name), err)
	}
	if !found {
		return "", fmt.Errorf("account %s records a token, but %s is missing; store it again with 'ccp account token %s'", name, tokenLocation(goos, accountDir, name), name)
	}
	tok, err := validToken(secret)
	if err != nil {
		return "", fmt.Errorf("stored token of account %s is unusable (%v); store it again with 'ccp account token %s'", name, err, name)
	}
	return tok, nil
}

type tokenRun struct {
	dir, token string
}

func startTokenRun(paths *config.Paths, a profile.Account, profileName string, announce bool) (*tokenRun, error) {
	exp, err := profile.TokenExpiry(a.TokenCreated)
	if err != nil {
		return nil, fmt.Errorf("account %s: %w; store the token again with 'ccp account token %s'", a.Name, err, a.Name)
	}
	now := tokenNow()
	if !now.Before(exp) {
		return nil, fmt.Errorf("token of account %s expired on %s; create a new one with 'claude setup-token' and store it with 'ccp account token %s'", a.Name, profile.TokenDay(exp), a.Name)
	}
	tok, err := loadAccountToken(a.Name, a.Dir)
	if err != nil {
		return nil, err
	}
	dir, warnings, err := profile.LinkTokenRun(paths, a.Name, profileName)
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	if err != nil {
		return nil, err
	}
	if exp.Sub(now) < profile.TokenWarnDays*24*time.Hour {
		fmt.Fprintf(os.Stderr, "Warning: token of account %s expires on %s; create a new one with 'claude setup-token' and store it with 'ccp account token %s'\n", a.Name, profile.TokenDay(exp), a.Name)
	}
	if announce {
		fmt.Fprintf(os.Stderr, "ccp: account %s is linked to profile %s; running on profile %s with its token (no claude.ai connectors)\n", a.Name, a.Profile, profileName)
	}
	return &tokenRun{dir: dir, token: tok}, nil
}

func namedClaudeRunDir(paths *config.Paths, profileName, account string) (string, *tokenRun, func(), error) {
	if err := profile.ValidateAccountName(account); err != nil {
		return "", nil, noRelease, err
	}
	release, err := lockForLink(paths.AccountDir(account))
	if err != nil {
		return "", nil, noRelease, err
	}
	a := profile.ReadAccount(paths, account)
	if a.Err == nil && a.Harness == profile.HarnessClaude && a.Profile != profileName {
		if a.TokenCreated == "" {
			release()
			return "", nil, noRelease, fmt.Errorf("%w; or store a token with 'ccp account token %s' to run it on other profiles while it stays linked", &profile.LinkedElsewhereError{Account: account, Profile: a.Profile}, account)
		}
		tr, err := startTokenRun(paths, a, profileName, true)
		if err != nil {
			release()
			return "", nil, noRelease, err
		}
		return tr.dir, tr, release, nil
	}
	dir, err := activationDir(paths, profileName, account, true, false)
	if err != nil {
		release()
		return "", nil, noRelease, err
	}
	return dir, nil, release, nil
}

func tokenState(created string, now time.Time) string {
	if created == "" {
		return "-"
	}
	exp, err := profile.TokenExpiry(created)
	switch {
	case err != nil:
		return "invalid"
	case now.Before(exp):
		return "expires " + profile.TokenDay(exp)
	default:
		return "expired " + profile.TokenDay(exp)
	}
}

func withoutEnv(env []string, key string) []string {
	out := env[:0:0]
	for _, e := range env {
		if !strings.HasPrefix(e, key+"=") {
			out = append(out, e)
		}
	}
	return out
}
