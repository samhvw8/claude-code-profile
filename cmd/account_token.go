package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/migration"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

// An account token is a 'claude setup-token' token (scope user:inference,
// valid one year, no refresh) stored for a Claude account. The account keeps
// its folder login; the token only runs it on a profile it is not linked to
// (see startTokenRun). It lives in a secret store ccp owns: a Keychain item
// on macOS, <account>/.ccp-token (0600) elsewhere. It is never put in argv,
// a log, an error, or .ccp-account.toml, which records only the day it was
// stored (token_created).

// tokenKeychainPrefix starts the Keychain service of an account token.
const tokenKeychainPrefix = "ccp-account-token-"

// tokenKeychainAcct is the Keychain account the token items are written under.
const tokenKeychainAcct = "ccp"

// tokenFile holds the token where there is no Keychain. Its name starts with
// .ccp-, so it is never linked into or out of a profile.
const tokenFile = ".ccp-token"

// maxTokenInput caps what 'ccp account token' reads from stdin.
const maxTokenInput = 4096

var accountTokenClear bool

// Test seams: no test touches the real Keychain, clock or terminal.
var (
	tokenGOOS     = func() string { return runtime.GOOS }
	newTokenStore = func(goos string) migration.CredentialStore {
		if goos == "darwin" {
			// A write too long for "security -i" fails: the token never
			// goes through argv. Reads and deletes target tokenKeychainAcct only.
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

var accountTokenCmd = &cobra.Command{
	Use:   "token <name> [--clear]",
	Short: "Store a 'claude setup-token' token to run a Claude account on other profiles",
	Long: `Store a token for a Claude account, so 'ccp run <profile> --account <name>'
can run it on a profile it is not linked to while it stays linked (and while a
session runs on it). The account keeps its own login: that one still reads
plan usage and runs on the linked profile with claude.ai connectors.

Create the token with 'claude setup-token' while the browser is signed in to
the same claude.ai account as this account's login. ccp cannot check which
account a token belongs to. The token is valid for one year.

The token is read from stdin when stdin is not a terminal, else from a prompt
that does not echo. It is never taken as an argument. It is kept in the
Keychain (item "ccp-account-token-<name>") on macOS, in
~/.ccp/accounts/<name>/.ccp-token (0600) elsewhere.

A token run has no claude.ai connectors and no Remote Control, and every
process the session starts can read the token from its environment.

  claude setup-token                       # prints the token; copy it
  ccp account token ca1                    # paste it at the prompt
  pbpaste | ccp account token ca1          # or pipe it in
  ccp account token ca1 --clear            # delete it`,
	Args: cobra.ExactArgs(1),
	RunE: runAccountToken,
}

func init() {
	accountTokenCmd.Flags().BoolVar(&accountTokenClear, "clear", false, "Delete the account's token")
	accountCmd.AddCommand(accountTokenCmd)
}

// tokenKey returns where the token of account name (folder accountDir) is
// kept on goos.
func tokenKey(goos, accountDir, name string) string {
	if goos == "darwin" {
		return tokenKeychainPrefix + name
	}
	return filepath.Join(accountDir, tokenFile)
}

// checkNotSymlink refuses a symlinked token file on non-macOS systems.
func checkNotSymlink(goos, key string) error {
	if goos == "darwin" {
		return nil
	}
	if info, err := os.Lstat(key); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink; ccp keeps the token in a file of its own: remove the link first", key)
	}
	return nil
}

// tokenLocation names that place for messages.
func tokenLocation(goos, accountDir, name string) string {
	if goos == "darwin" {
		return fmt.Sprintf("Keychain item %q", tokenKey(goos, accountDir, name))
	}
	return tokenKey(goos, accountDir, name)
}

// validToken trims a pasted token and checks its shape; the error never
// quotes the input.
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

func runAccountToken(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	name := args[0]
	if err := profile.ValidateAccountName(name); err != nil {
		return err
	}
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	if !paths.IsInitialized() {
		return fmt.Errorf("ccp not initialized: run 'ccp init' first")
	}
	dir, err := filepath.Abs(paths.AccountDir(name))
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("account %q does not exist; add it with 'ccp account add %s'", name, name)
	}
	a := profile.ReadAccount(paths, name)
	if a.Err != nil {
		return a.Err
	}
	if a.Harness != profile.HarnessClaude {
		return fmt.Errorf("account %q uses harness %s; tokens are for Claude accounts only (agy accounts already run on any profile)", name, a.Harness)
	}
	goos := tokenGOOS()
	key := tokenKey(goos, dir, name)
	if err := checkNotSymlink(goos, key); err != nil {
		return err
	}
	store := newTokenStore(goos)

	if accountTokenClear {
		release, err := lockForLink(dir)
		if err != nil {
			return err
		}
		defer release()
		if err := checkNotSymlink(goos, key); err != nil {
			return err
		}
		if _, err := store.Delete(key, tokenKeychainAcct); err != nil {
			return fmt.Errorf("delete token of account %s (%s): %w", name, tokenLocation(goos, dir, name), err)
		}
		if err := profile.SetAccountTokenCreated(dir, ""); err != nil {
			return err
		}
		fmt.Printf("Deleted the token of account %s\n", name)
		return nil
	}

	fmt.Fprintln(os.Stderr, "Create the token with 'claude setup-token' while the browser is signed in to the claude.ai account of "+name+"; ccp cannot check which account it belongs to.")
	var raw []byte
	if stdinIsTerminal() {
		raw, err = readTokenPrompt()
	} else {
		raw, err = io.ReadAll(io.LimitReader(tokenStdin(), maxTokenInput))
	}
	if err != nil {
		return fmt.Errorf("read token: %w", err)
	}
	tok, err := validToken(raw)
	if err != nil {
		return err
	}
	release, err := lockForLink(dir)
	if err != nil {
		return err
	}
	defer release()
	if err := checkNotSymlink(goos, key); err != nil {
		return err
	}
	if err := store.Set(key, tokenKeychainAcct, []byte(tok)); err != nil {
		return fmt.Errorf("store token of account %s (%s): %w", name, tokenLocation(goos, dir, name), err)
	}
	day := profile.TokenDay(tokenNow())
	if err := profile.SetAccountTokenCreated(dir, day); err != nil {
		// The binding is the index of tokens: never keep one it does not name.
		if _, delErr := store.Delete(key, tokenKeychainAcct); delErr != nil {
			return errors.Join(err, fmt.Errorf("the token stays in %s: %w", tokenLocation(goos, dir, name), delErr))
		}
		return err
	}
	exp, _ := profile.TokenExpiry(day)
	fmt.Printf("Stored the token of account %s (%s, expires %s); 'ccp run <profile> --account %s' now runs it on profiles it is not linked to\n", name, tokenLocation(goos, dir, name), profile.TokenDay(exp), name)
	return nil
}

// loadAccountToken reads the stored token of a Claude account. A token the
// binding records but the store lacks is an error, never a silent fallback.
// Callers hold the account's relink lock.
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

// tokenRun is a run of an account with its token: CLAUDE_CONFIG_DIR is dir
// (a token-run folder), CLAUDE_CODE_OAUTH_TOKEN is token.
type tokenRun struct {
	dir, token string
}

// startTokenRun prepares a token run of Claude account a on profileName,
// a profile it is not linked to: it checks the token's expiry, reads it,
// builds the token-run folder and says so on stderr. The caller holds the
// account's lock and marks the account used.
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
	if left := exp.Sub(now); left < profile.TokenWarnDays*24*time.Hour {
		fmt.Fprintf(os.Stderr, "Warning: token of account %s expires on %s; create a new one with 'claude setup-token' and store it with 'ccp account token %s'\n", a.Name, profile.TokenDay(exp), a.Name)
	}
	if announce {
		fmt.Fprintf(os.Stderr, "ccp: account %s is linked to profile %s; running on profile %s with its token (no claude.ai connectors)\n", a.Name, a.Profile, profileName)
	}
	return &tokenRun{dir: dir, token: tok}, nil
}

// namedClaudeRunDir is lockedActivationDir for 'ccp run' with a named Claude
// account and no --relink: an account linked to another profile runs there
// with its token, if it has one, instead of being refused. It returns the
// CLAUDE_CONFIG_DIR, the token run (nil for a folder run) and the held lock.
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

// tokenState describes an account's token for 'ccp account': "-" (none),
// "expires <day>", "expired <day>", or "invalid".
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

// withoutEnv drops key from an environment list.
func withoutEnv(env []string, key string) []string {
	out := env[:0:0]
	for _, e := range env {
		if !strings.HasPrefix(e, key+"=") {
			out = append(out, e)
		}
	}
	return out
}

// oauthTokenEnv is the variable Claude Code reads a setup-token token from.
const oauthTokenEnv = "CLAUDE_CODE_OAUTH_TOKEN"
