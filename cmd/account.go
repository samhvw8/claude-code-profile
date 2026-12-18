package cmd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/accountusage"
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/migration"
	"github.com/samhvw8/claude-code-profile/internal/plan"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

const profileRuleFlag = "--profile-rule"

var (
	accountListJSON    bool
	accountAddHarness  string
	accountAddPool     string
	accountPoolClear   bool
	accountRemoveForce bool
	accountRemoveAll   bool
	accountUseProfile  string
	accountUseHarness  = profile.HarnessClaude
	accountUseGlobal   bool
	accountUseClear    bool

	newAccountUsageReader    = func() (*accountusage.Reader, error) { return accountusage.NewReader(Version) }
	accountRemoveGOOS        = func() string { return runtime.GOOS }
	newRemoveCredentialStore = migration.NewCredentialStore
	newRemoveAgyStore        = func() migration.CredentialStore { return migration.FileStore{} }
	stdinIsTerminal          = func() bool { return term.IsTerminal(os.Stdin.Fd()) }
)

var accountCmd = &cobra.Command{
	Use:     "account",
	Aliases: []string{"accounts", "acc"},
	Short:   "Manage accounts (logins a profile runs under)",
	Long:    `Manage per-account credential folders (~/.ccp/accounts/<name>/) for Claude, agy, and codex. With no subcommand, lists accounts.`,
	Args:    cobra.NoArgs,
	RunE:    runAccountList,
}

var accountListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls"},
	Short:   "List accounts with their harness, profile, pool, login and plan usage",
	Args:    cobra.NoArgs,
	RunE:    runAccountList,
}

var accountAddCmd = &cobra.Command{
	Use:   "add <name> [<profile>]",
	Short: "Create an account (unbound for agy/codex; bound to a profile for claude)",
	Long: `Create ~/.ccp/accounts/<name>/ for --harness claude, agy, or codex (optional --pool).
For agy and codex, accounts are unbound and run on any profile (omit <profile>).
For claude, <profile> defaults to the current profile.`,
	Args: cobra.RangeArgs(1, 2),
	RunE: runAccountAdd,
}

var accountPoolCmd = &cobra.Command{
	Use:   "pool <name> (<pool>|--clear)",
	Short: "Put an account in a pool, or take it out",
	Long:  `Set or clear the pool of an account for 'ccp run --account auto:<pool>'.`,
	Args:  cobra.RangeArgs(1, 2),
	RunE:  runAccountPool,
}

var accountRemoveCmd = &cobra.Command{
	Use:     "remove <name>",
	Aliases: []string{"rm"},
	Short:   "Delete an account's login, or with --all the whole account",
	Long:    `Delete an account's stored login, or with --all remove its folder and agy data directory too.`,
	Args:    cobra.ExactArgs(1),
	RunE:    runAccountRemove,
}

var accountUseCmd = &cobra.Command{
	Use:   "use [<name>|auto|auto:<pool>]",
	Short: "Set the default account rule for a profile or globally (-g)",
	Long:  `Bind an account rule (<name>, auto, auto:<pool>) to a profile in profile.toml or globally (-g) in ccp.toml, and update ~/.ccp/bin/<harness>.`,
	Args:  cobra.MaximumNArgs(1),
	RunE:  runAccountUse,
}

func init() {
	accountCmd.PersistentFlags().BoolVarP(&accountListJSON, "json", "j", false, "Output as JSON")
	accountAddCmd.Flags().StringVar(&accountAddHarness, "harness", profile.HarnessClaude, "Account harness: claude, agy, or codex")
	accountAddCmd.Flags().StringVar(&accountAddPool, "pool", "", "Put the account in a pool (for --account auto:<pool>)")
	accountPoolCmd.Flags().BoolVar(&accountPoolClear, "clear", false, "Take the account out of its pool")
	accountRemoveCmd.Flags().BoolVarP(&accountRemoveForce, "force", "f", false, "Skip confirmation prompt")
	accountRemoveCmd.Flags().BoolVar(&accountRemoveAll, "all", false, "Also delete the account folder and, for agy, its data directory")
	accountUseCmd.Flags().StringVar(&accountUseProfile, "profile", "", "Profile to bind (default: the current one)")
	accountUseCmd.Flags().StringVar(&accountUseHarness, "harness", profile.HarnessClaude, "Account harness: claude, agy, or codex")
	accountUseCmd.Flags().BoolVarP(&accountUseGlobal, "global", "g", false, "Set the global default account rule for all profiles (in ccp.toml)")
	accountUseCmd.Flags().BoolVar(&accountUseClear, "clear", false, "Remove the profile's (or global) account rule")
	accountCmd.AddCommand(accountListCmd, accountAddCmd, accountPoolCmd, accountRemoveCmd, accountUseCmd)
	rootCmd.AddCommand(accountCmd)
}

func runAccountPool(cmd *cobra.Command, args []string) error {
	name := args[0]
	pool := ""
	switch {
	case accountPoolClear && len(args) == 2:
		return fmt.Errorf("give a pool or --clear, not both")
	case !accountPoolClear && len(args) == 1:
		return fmt.Errorf("give a pool name, or --clear to take %s out of its pool", name)
	case len(args) == 2:
		pool = args[1]
		if pool == "" {
			return fmt.Errorf("empty pool name; use --clear to take %s out of its pool", name)
		}
	}
	cmd.SilenceUsage = true
	if err := profile.ValidateAccountName(name); err != nil {
		return err
	}
	if pool != "" {
		if err := profile.ValidatePoolName(pool); err != nil {
			return err
		}
	}
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	if _, err := os.Stat(paths.AccountDir(name)); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("account %q does not exist; add it with 'ccp account add %s'", name, name)
	}
	if err := setPoolLocked(paths, name, pool); err != nil {
		return err
	}
	if pool == "" {
		fmt.Printf("Account %s is in no pool\n", name)
	} else {
		fmt.Printf("Account %s is in pool %s; pick from it with: ccp run --account auto:%s\n", name, pool, pool)
	}
	return nil
}

func runAccountList(cmd *cobra.Command, _ []string) error {
	cmd.SilenceUsage = true
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	accounts, err := profile.ListAccounts(paths)
	if err != nil {
		return err
	}
	statuses := readAccountStatuses(paths)
	if accountListJSON {
		out := accountJSON(statuses)
		if out == nil {
			out = []accountStatusJSON{}
		}
		return encodeJSONStdout(out)
	}
	otherLogins := readOtherLogins(paths)
	if len(accounts) == 0 {
		fmt.Println("No accounts yet. Add one, then log in once:")
		fmt.Println("  ccp account add <name> [<profile>]")
		fmt.Println("  ccp run --account <name>        # type /login in Claude Code")
		if len(otherLogins) > 0 {
			fmt.Println()
			printOtherLogins(otherLogins)
		}
		return nil
	}
	printAccounts(statuses)
	printAccountRules(paths)
	if len(otherLogins) > 0 {
		printOtherLogins(otherLogins)
	}
	return nil
}

func runAccountAdd(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	name := args[0]
	if err := profile.ValidateAccountName(name); err != nil {
		return err
	}
	harness, err := profile.NormalizeHarness(accountAddHarness)
	if err != nil {
		return err
	}
	if accountAddPool != "" {
		if err := profile.ValidatePoolName(accountAddPool); err != nil {
			return err
		}
	}
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	release, err := lockForLink(paths.AccountDir(name))
	if err != nil {
		return err
	}
	defer release()
	if _, err := os.Stat(paths.AccountDir(name)); err == nil {
		bound, _ := profile.AccountProfile(paths.AccountDir(name))
		if bound != "" {
			return fmt.Errorf("account %q already exists (profile %q); start it with: ccp run --account %s", name, bound, name)
		}
		return fmt.Errorf("account %q already exists; start it with: ccp run --account %s", name, name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if profile.IsProfilelessHarness(harness) {
		if len(args) == 2 {
			return fmt.Errorf("%s accounts are not bound to a profile; run 'ccp account add %s --harness %s'", harness, name, harness)
		}
		var (
			dir string
			err error
		)
		switch harness {
		case profile.HarnessAgy:
			dir, err = profile.CreateAgyAccount(paths, name)
		case profile.HarnessCodex:
			dir, err = profile.CreateCodexAccount(paths, name)
		}
		if err != nil {
			return err
		}
		if err := setNewAccountPool(dir); err != nil {
			return err
		}
		fmt.Printf("Account %s (%s) created: %s\n", name, harness, dir)
		printNewAccountPool()
		if harness == profile.HarnessCodex {
			fmt.Printf("Sign in once with:\n  ccp run --account %s -- codex login\n", name)
		} else {
			fmt.Printf("Sign in once with:\n  ccp run --account %s\n", name)
		}
		return nil
	}

	var profileName string
	if len(args) == 2 {
		profileName = args[1]
		if !mgr.Exists(profileName) {
			return fmt.Errorf("profile not found: %s", profileName)
		}
	} else {
		p, err := mgr.GetCurrent()
		if err != nil || p == nil {
			return fmt.Errorf("no current profile; name one: ccp account add %s <profile>", name)
		}
		profileName = p.Name
	}

	dir, warnings, err := profile.LinkAccount(paths, name, profileName)
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	if err != nil {
		return err
	}
	if err := setNewAccountPool(dir); err != nil {
		return err
	}
	fmt.Printf("Account %s created for profile %s: %s\n", name, profileName, dir)
	printNewAccountPool()
	fmt.Printf("Log in once:\n  ccp run --account %s        # type /login in Claude Code\n", name)
	return nil
}

func setNewAccountPool(dir string) error {
	if accountAddPool == "" {
		return nil
	}
	if err := profile.SetAccountPool(dir, accountAddPool); err != nil {
		return fmt.Errorf("account created, but its pool was not set: %w", err)
	}
	return nil
}

func printNewAccountPool() {
	if accountAddPool != "" {
		fmt.Printf("In pool %s (ccp run --account auto:%s)\n", accountAddPool, accountAddPool)
	}
}

type accountRemoveJSON struct {
	Name    string   `json:"name"`
	Harness string   `json:"harness"`
	Mode    string   `json:"mode"`
	Removed []string `json:"removed"`
}

func runAccountRemove(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true
	name := args[0]
	if err := profile.ValidateAccountName(name); err != nil {
		return err
	}
	if accountListJSON && !accountRemoveForce {
		return fmt.Errorf("--json requires --force")
	}
	paths, err := requireInitPaths()
	if err != nil {
		return err
	}
	accountDir, err := filepath.Abs(paths.AccountDir(name))
	if err != nil {
		return err
	}
	info, err := os.Lstat(accountDir)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("account %q does not exist; list accounts with 'ccp account'", name)
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("account folder %s is a symlink; ccp does not remove through a link: delete the link and its target yourself", accountDir)
	}
	if !info.IsDir() {
		return fmt.Errorf("account path %s is not a directory", accountDir)
	}

	harness := profile.HarnessClaude
	switch {
	case profile.IsAgyAccountDir(name, accountDir) || agyAccountWithoutBinding(name, accountDir):
		harness = profile.HarnessAgy
	case profile.IsCodexAccountDir(accountDir):
		harness = profile.HarnessCodex
	}
	goos := accountRemoveGOOS()
	var claudeLoginKey, agyDataDir, agyTokenPath, codexTokenPath, loginLabel, claudeCredFile string

	switch harness {
	case profile.HarnessAgy:
		if agyDataDir, err = profile.AgyAccountDataDir(name); err != nil {
			return err
		}
		if agyTokenPath, err = profile.AgyTokenPath(name); err != nil {
			return err
		}
		loginLabel = agyTokenPath
	case profile.HarnessCodex:
		codexTokenPath = profile.CodexTokenPath(paths, name)
		loginLabel = codexTokenPath
	default:
		claudeLoginKey = migration.LoginKey(goos, accountDir)
		loginLabel = migration.LoginLocation(goos, accountDir)
		if f := filepath.Join(accountDir, ".credentials.json"); f != claudeLoginKey {
			if _, err := os.Lstat(f); err == nil {
				claudeCredFile = f
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}

	if !accountRemoveForce {
		if !stdinIsTerminal() {
			return fmt.Errorf("refusing to remove account %q without a terminal; pass --force to skip confirmation", name)
		}
		if !accountRemoveAll {
			fmt.Printf("Will remove login for account %q (%s):\n  Login:    %s\n", name, harness, loginLabel)
			if claudeCredFile != "" {
				fmt.Printf("  Login:    %s\n", claudeCredFile)
			}
		} else {
			fmt.Printf("Will remove account %q (%s):\n  Login:    %s\n", name, harness, loginLabel)
			switch harness {
			case profile.HarnessAgy:
				fmt.Printf("  Folder:   %s\n  Data dir: %s (agy conversations and settings)\n", accountDir, agyDataDir)
			case profile.HarnessCodex:
				fmt.Printf("  Folder:   %s (codex auth and sessions)\n", accountDir)
			default:
				fmt.Printf("  Folder:   %s (with the state only this account has, such as MCP servers added on it)\n", accountDir)
			}
		}
		ok, err := confirmPrompt("Remove? [y/N]: ")
		if err != nil {
			return err
		}
		if !ok {
			fmt.Println("Cancelled")
			return nil
		}
	}

	release, err := lockForLink(accountDir)
	if err != nil {
		return err
	}
	defer release()

	info, err = os.Lstat(accountDir)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("account %q does not exist; list accounts with 'ccp account'", name)
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("account folder %s is a symlink; ccp does not remove through a link: delete the link and its target yourself", accountDir)
	}
	if !info.IsDir() {
		return fmt.Errorf("account path %s is not a directory", accountDir)
	}
	harness = profile.HarnessClaude
	agyDataDir, agyTokenPath, codexTokenPath, claudeLoginKey, claudeCredFile = "", "", "", "", ""
	switch {
	case profile.IsAgyAccountDir(name, accountDir) || agyAccountWithoutBinding(name, accountDir):
		harness = profile.HarnessAgy
		if agyDataDir, err = profile.AgyAccountDataDir(name); err != nil {
			return err
		}
		if agyTokenPath, err = profile.AgyTokenPath(name); err != nil {
			return err
		}
		loginLabel = agyTokenPath
	case profile.IsCodexAccountDir(accountDir):
		harness = profile.HarnessCodex
		codexTokenPath = profile.CodexTokenPath(paths, name)
		loginLabel = codexTokenPath
	default:
		claudeLoginKey = migration.LoginKey(goos, accountDir)
		loginLabel = migration.LoginLocation(goos, accountDir)
		if f := filepath.Join(accountDir, ".credentials.json"); f != claudeLoginKey {
			if _, err := os.Lstat(f); err == nil {
				claudeCredFile = f
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}

	removed := []string{}
	switch harness {
	case profile.HarnessAgy:
		_, statErr := os.Lstat(agyTokenPath)
		existed := statErr == nil
		warn, delErr := newRemoveAgyStore().Delete(agyTokenPath, "")
		if delErr != nil {
			return fmt.Errorf("remove login %s: %w", agyTokenPath, delErr)
		}
		if warn != "" {
			fmt.Fprintf(os.Stderr, "Warning: %s\n", warn)
		}
		if existed {
			removed = append(removed, agyTokenPath)
		}
	case profile.HarnessCodex:
		if _, statErr := os.Lstat(codexTokenPath); statErr == nil {
			if delErr := os.Remove(codexTokenPath); delErr != nil {
				return fmt.Errorf("remove login %s: %w", codexTokenPath, delErr)
			}
			removed = append(removed, codexTokenPath)
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("check login %s: %w", codexTokenPath, statErr)
		}
	default:
		store, storeErr := newRemoveCredentialStore(goos)
		if storeErr != nil {
			return storeErr
		}
		_, acct, found, getErr := store.Get(claudeLoginKey)
		if getErr != nil {
			return fmt.Errorf("read login %s: %w", loginLabel, getErr)
		}
		if found {
			warn, delErr := store.Delete(claudeLoginKey, acct)
			if delErr != nil {
				return fmt.Errorf("remove login %s: %w", loginLabel, delErr)
			}
			if warn != "" {
				fmt.Fprintf(os.Stderr, "Warning: %s\n", warn)
			}
			removed = append(removed, claudeLoginKey)
		}
		if claudeCredFile != "" {
			if err := os.Remove(claudeCredFile); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove login %s: %w", claudeCredFile, err)
			}
			removed = append(removed, claudeCredFile)
		}
	}

	mode := "creds-only"
	if accountRemoveAll {
		mode = "all"
		if harness == profile.HarnessAgy {
			_, dStatErr := os.Stat(agyDataDir)
			if err := os.RemoveAll(agyDataDir); err != nil {
				return fmt.Errorf("remove agy data dir %s: %w (the account folder is kept; run the command again)", agyDataDir, err)
			}
			if dStatErr == nil {
				removed = append(removed, agyDataDir)
			}
			if sp, err := profile.AgySessionSettingsPath(paths, name); err == nil {
				if err := os.Remove(sp); err == nil {
					removed = append(removed, sp)
				} else if !errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("remove %s: %w (the account folder is kept; run the command again)", sp, err)
				}
			}
		} else if harness == profile.HarnessCodex {
			_ = profile.RemoveCodexAccountRenders(paths, name)
		}
		if err := os.RemoveAll(accountDir); err != nil {
			return fmt.Errorf("remove account folder %s: %w", accountDir, err)
		}
		clearDanglingAccountRules(paths, name)
		removed = append(removed, accountDir)
	} else if err := os.Remove(filepath.Join(accountDir, accountusage.UsageFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove saved usage of account %s: %w", name, err)
	}

	if accountListJSON {
		return encodeJSONStdout(accountRemoveJSON{Name: name, Harness: harness, Mode: mode, Removed: removed})
	}
	if !accountRemoveAll {
		if len(removed) == 0 {
			fmt.Printf("No login found for account %s (%s); nothing removed\n", name, harness)
		} else {
			fmt.Printf("Removed login for account %s (%s)\n", name, harness)
		}
		return nil
	}
	fmt.Printf("Removed account %s (%s)\n", name, harness)
	return nil
}

// clearDanglingAccountRules clears references to a removed account from ccp.toml and all profile manifests.
func clearDanglingAccountRules(paths *config.Paths, acctName string) {
	if paths == nil || acctName == "" {
		return
	}
	unlock, err := lockForFile(filepath.Join(paths.CcpDir, "state", "account-rules.lock"))
	if err == nil {
		defer unlock()
	}
	harnesses := []string{profile.HarnessClaude, profile.HarnessAgy, profile.HarnessCodex}
	if cfg, err := config.LoadCcpConfig(paths.CcpDir); err == nil && cfg != nil {
		dirty := false
		for _, h := range harnesses {
			if cfg.GlobalAccountRule(h) == acctName {
				cfg.SetGlobalAccountRule(h, "")
				dirty = true
			}
		}
		if dirty {
			_ = cfg.Save(paths.CcpDir)
		}
	}
	mgr := profile.NewManager(paths)
	profiles, err := mgr.List()
	if err != nil {
		return
	}
	for _, p := range profiles {
		if p == nil || p.Manifest == nil {
			continue
		}
		dirty := false
		for _, h := range harnesses {
			if p.Manifest.AccountForHarness(h) == acctName {
				p.Manifest.SetAccountForHarness(h, "")
				dirty = true
			}
		}
		if dirty {
			_ = p.Manifest.Save(profile.ManifestPath(p.Path))
		}
	}
}

// effectiveAccountRule returns the active account rule for harness on p (which may be nil)
// and whether it came from the global ccp.toml default rather than p's profile.toml.
func effectiveAccountRule(paths *config.Paths, p *profile.Profile, harness string) (string, bool) {
	var m *profile.Manifest
	if p != nil {
		m = p.Manifest
	}
	return effectiveAccountRuleFromManifest(paths, m, harness)
}

func effectiveAccountRuleFromManifest(paths *config.Paths, m *profile.Manifest, harness string) (string, bool) {
	return plan.EffectiveAccountRule(paths, m, harness)
}

func runAccountUse(cmd *cobra.Command, args []string) error {
	if accountUseClear && len(args) == 1 {
		return fmt.Errorf("give a rule or --clear, not both")
	}
	if accountUseGlobal && accountUseProfile != "" {
		return fmt.Errorf("use --global or --profile, not both")
	}
	cmd.SilenceUsage = true
	harness, err := profile.NormalizeHarness(accountUseHarness)
	if err != nil {
		return err
	}
	paths, mgr, err := requireProfileManager()
	if err != nil {
		return err
	}
	if accountUseGlobal {
		if len(args) > 0 || accountUseClear {
			releaseRules, lockErr := lockForFile(filepath.Join(paths.CcpDir, "state", "account-rules.lock"))
			if lockErr != nil {
				return lockErr
			}
			defer releaseRules()
		}
		cfg, err := config.LoadCcpConfig(paths.CcpDir)
		if err != nil {
			return err
		}
		switch {
		case len(args) == 0 && !accountUseClear:
			rule := cfg.GlobalAccountRule(harness)
			if rule == "" {
				fmt.Printf("No global %s account rule set\n", harness)
			} else {
				fmt.Printf("Global %s account rule: %s\n", harness, rule)
			}
			return nil
		case accountUseClear:
			cfg.SetGlobalAccountRule(harness, "")
			if err := cfg.Save(paths.CcpDir); err != nil {
				return err
			}
			fmt.Printf("Cleared global %s account rule\n", harness)
			return nil
		default:
			if err := validateAccountRuleForHarness(paths, "", args[0], harness); err != nil {
				return err
			}
			cfg.SetGlobalAccountRule(harness, args[0])
			if err := cfg.Save(paths.CcpDir); err != nil {
				return err
			}
			fmt.Printf("Global %s account rule: %s\n", harness, args[0])
			return ensureGlobalShimFor(paths, harness)
		}
	}
	name := accountUseProfile
	if name == "" {
		p, err := mgr.GetCurrent()
		if err != nil || p == nil {
			if profile.IsProfilelessHarness(harness) {
				return fmt.Errorf("no current profile; use --global (-g) for all profiles or --profile <name>")
			}
			return fmt.Errorf("no current profile; name one with --profile <name>")
		}
		name = p.Name
	}
	if err := profile.ValidateProfileName(name); err != nil {
		return err
	}
	if len(args) > 0 || accountUseClear {
		releaseRules, lockErr := lockForFile(filepath.Join(paths.CcpDir, "state", "account-rules.lock"))
		if lockErr != nil {
			return lockErr
		}
		defer releaseRules()
	}
	p, err := mgr.Get(name)
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("profile not found: %s", name)
	}
	switch {
	case len(args) == 0 && !accountUseClear:
		rule := p.Manifest.AccountForHarness(harness)
		if rule == "" {
			if harness == profile.HarnessClaude {
				fmt.Printf("Profile %s has no account rule; plain claude runs on the profile\n", name)
			} else {
				fmt.Printf("Profile %s has no %s account rule; plain %s runs on the profile\n", name, harness, harness)
			}
		} else if harness == profile.HarnessClaude {
			fmt.Printf("Profile %s: account rule %s\n", name, rule)
		} else {
			fmt.Printf("Profile %s (%s): account rule %s\n", name, harness, rule)
		}
		return nil
	case accountUseClear:
		p.Manifest.SetAccountForHarness(harness, "")
	default:
		if err := validateAccountRuleForHarness(paths, name, args[0], harness); err != nil {
			return err
		}
		p.Manifest.SetAccountForHarness(harness, args[0])
	}
	if err := p.Manifest.Save(profile.ManifestPath(p.Path)); err != nil {
		return err
	}
	if accountUseClear {
		if harness == profile.HarnessClaude {
			fmt.Printf("Profile %s has no account rule; plain claude runs on the profile\n", name)
		} else {
			fmt.Printf("Profile %s has no %s account rule; plain %s runs on the profile\n", name, harness, harness)
		}
		return nil
	}
	if harness == profile.HarnessClaude {
		fmt.Printf("Profile %s: account rule %s\n", name, p.Manifest.AccountForHarness(harness))
	} else {
		fmt.Printf("Profile %s (%s): account rule %s\n", name, harness, p.Manifest.AccountForHarness(harness))
	}
	return ensureGlobalShimFor(paths, harness)
}

func validateAccountRule(paths *config.Paths, profileName, rule string) error {
	return validateAccountRuleForHarness(paths, profileName, rule, profile.HarnessClaude)
}

func validateAccountRuleForHarness(paths *config.Paths, profileName, rule, targetHarness string) error {
	targetHarness = profile.DefaultHarness(targetHarness)
	isAuto, _, err := profile.ParseAutoAccount(rule)
	if err != nil {
		return err
	}
	if isAuto {
		return nil
	}
	if targetHarness == profile.HarnessClaude && profileName == "" {
		return fmt.Errorf("global account rule for claude only supports 'auto' or 'auto:<pool>' because named claude accounts are linked to a single profile")
	}
	if err := profile.ValidateAccountName(rule); err != nil {
		return err
	}
	bound, harness, err := profile.AccountInfo(paths.AccountDir(rule))
	if errors.Is(err, os.ErrNotExist) {
		if targetHarness == profile.HarnessClaude {
			return fmt.Errorf("account %q does not exist; add it with 'ccp account add %s %s'", rule, rule, profileName)
		}
		return fmt.Errorf("account %q does not exist; add it with 'ccp account add %s --harness %s'", rule, rule, targetHarness)
	}
	if err != nil {
		return err
	}
	if harness != targetHarness {
		if targetHarness == profile.HarnessClaude {
			return fmt.Errorf("account %q is an %s account; the rule names the Claude login plain claude runs on", rule, harness)
		}
		return fmt.Errorf("account %q uses harness %s, not %s", rule, harness, targetHarness)
	}
	if targetHarness == profile.HarnessClaude && bound != profileName {
		return fmt.Errorf("account %q is linked to profile %q, not %q; put same-profile accounts in a pool and use auto:<pool>", rule, bound, profileName)
	}
	return nil
}

func applyProfileRule(paths *config.Paths, ra runArgs) (_ runArgs, plain bool, err error) {
	harness := profile.HarnessClaude
	if len(ra.command) > 0 {
		if h := detectRunHarness(ra.command[0]); h != "" {
			harness = h
		}
	}
	if harness == profile.HarnessClaude {
		if currentAccountDir(paths) != "" {
			ra.account, ra.accountSet, ra.orProfile, ra.plainFallback, ra.ruleChecked = profile.AutoAccount, true, true, true, true
			return ra, false, nil
		}
	}
	mgr := profile.NewManager(paths)
	overrideProf, overrideSrc := resolveEffectiveHarnessProfile(paths, harness)
	var p *profile.Profile
	if overrideProf != "" {
		p, err = mgr.Get(overrideProf)
		if err == nil && p == nil {
			return ra, false, fmt.Errorf("profile not found: %s", overrideProf)
		}
	} else if harness != profile.HarnessClaude {
		if synced, _ := globalSyncedHarnessInfo(paths, harness); synced != "" {
			p, err = mgr.Get(synced)
		}
	} else {
		p, err = currentProfileOrNone(mgr)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccp: cannot read the current profile (%v); running without an account\n", err)
		return ra, true, nil
	}
	if p == nil {
		rule, _ := effectiveAccountRule(paths, nil, harness)
		if rule == "" || !profile.IsProfilelessHarness(harness) {
			return ra, true, nil
		}
		if err := validateAccountRuleForHarness(paths, "", rule, harness); err != nil {
			fmt.Fprintf(os.Stderr, "ccp: global %s account rule: %v; running without an account\n", harness, err)
			return ra, true, nil
		}
		ra.account, ra.accountSet, ra.ruleChecked = rule, true, true
		if isAuto, _, _ := profile.ParseAutoAccount(rule); isAuto {
			ra.orProfile, ra.plainFallback = true, true
		}
		return ra, false, nil
	}
	rule, isGlobal := effectiveAccountRule(paths, p, harness)
	if rule == "" {
		if harness != profile.HarnessClaude && overrideSrc != "" {
			ra.profile, ra.ruleChecked = p.Name, true
			return ra, false, nil
		}
		return ra, true, nil
	}
	if err := validateAccountRuleForHarness(paths, p.Name, rule, harness); err != nil {
		if isGlobal {
			fmt.Fprintf(os.Stderr, "ccp: global %s account rule: %v; running without an account\n", harness, err)
		} else {
			fmt.Fprintf(os.Stderr, "ccp: account rule of profile %s: %v; running without an account\n", p.Name, err)
		}
		if harness != profile.HarnessClaude && overrideSrc != "" {
			ra.profile, ra.ruleChecked = p.Name, true
			return ra, false, nil
		}
		return ra, true, nil
	}
	ra.profile, ra.account, ra.accountSet, ra.ruleChecked = p.Name, rule, true, true
	if isAuto, _, _ := profile.ParseAutoAccount(rule); isAuto {
		ra.orProfile, ra.plainFallback = true, true
	}
	return ra, false, nil
}

func plainCmd(command []string) *exec.Cmd {
	c := exec.Command(command[0], command[1:]...)
	c.Env = os.Environ()
	return c
}

func globalShimPath(paths *config.Paths) string {
	return globalShimPathFor(paths, profile.HarnessClaude)
}

func globalShimPathFor(paths *config.Paths, harness string) string {
	return filepath.Join(paths.CcpDir, "bin", profile.DefaultHarness(harness))
}

func ensureGlobalShim(paths *config.Paths) error {
	return ensureGlobalShimFor(paths, profile.HarnessClaude)
}

func ensureGlobalShimFor(paths *config.Paths, harness string) error {
	harness = profile.DefaultHarness(harness)
	shim, want := globalShimPathFor(paths, harness), globalShimScriptFor(harness)
	if cur, err := os.ReadFile(shim); err != nil || string(cur) != want {
		if err := os.MkdirAll(filepath.Dir(shim), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(shim, []byte(want), 0o755); err != nil {
			return err
		}
		if err := os.Chmod(shim, 0o755); err != nil {
			return err
		}
		fmt.Printf("Wrote %s: plain %s follows the loaded profile's account rule\n", shim, harness)
	}
	if found, err := exec.LookPath(harness); err == nil && filepath.Clean(found) == filepath.Clean(shim) {
		return nil
	}
	dir := filepath.Dir(shim)
	fmt.Printf("Put %s first on PATH so plain %s uses the shim, for example in your global mise config:\n  [env]\n  _.path = [%q]\n", dir, harness, dir)
	return nil
}

func printAccountRules(paths *config.Paths) {
	var rows [][2]string
	w := len("SCOPE")
	if cfg, err := config.LoadCcpConfig(paths.CcpDir); err == nil {
		for _, h := range []string{profile.HarnessClaude, profile.HarnessAgy, profile.HarnessCodex} {
			if rule := cfg.GlobalAccountRule(h); rule != "" {
				label := fmt.Sprintf("global (%s)", h)
				rows = append(rows, [2]string{label, rule})
				w = max(w, len(label))
			}
		}
	}
	if profiles, err := profile.NewManager(paths).List(); err == nil {
		for _, p := range profiles {
			for _, h := range []string{profile.HarnessClaude, profile.HarnessAgy, profile.HarnessCodex} {
				if rule := p.Manifest.AccountForHarness(h); rule != "" {
					label := p.Name
					if h != profile.HarnessClaude {
						label = fmt.Sprintf("%s (%s)", p.Name, h)
					}
					rows = append(rows, [2]string{label, rule})
					w = max(w, len(label))
				}
			}
		}
	}
	if len(rows) == 0 {
		return
	}
	fmt.Println("--- Account rules (ccp account use) ---")
	fmt.Printf("  %-*s  %s\n", w, "SCOPE", "RULE")
	for _, r := range rows {
		fmt.Printf("  %-*s  %s\n", w, r[0], r[1])
	}
	fmt.Println()
}

func readAccountStatuses(paths *config.Paths) []accountusage.Status {
	accounts, err := profile.ListAccounts(paths)
	if err != nil || len(accounts) == 0 {
		return nil
	}
	reader, err := newAccountUsageReader()
	if err != nil {
		out := make([]accountusage.Status, len(accounts))
		for i, a := range accounts {
			out[i] = accountusage.Status{Name: a.Name, Profile: a.Profile, Harness: a.Harness, Dir: a.Dir, Pool: a.Pool, Note: err.Error()}
		}
		return out
	}
	return reader.Read(accounts)
}

func readOtherLogins(paths *config.Paths) []accountusage.OtherLogin {
	reader, err := newAccountUsageReader()
	if err != nil {
		return nil
	}
	return reader.ReadOtherLogins(paths)
}

func percent(w *accountusage.Window, now time.Time) string {
	if v, ok := w.At(now); ok {
		return fmt.Sprintf("%.0f%%", v)
	}
	return "-"
}

func printAccounts(statuses []accountusage.Status) {
	now := time.Now()
	fmt.Println("--- Accounts ---")
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  ACCOUNT\tHARNESS\tPROFILE\tPOOL\tEMAIL\t5H\t7D\tMODEL WEEK\tAS OF\tLAST USED")
	for _, s := range statuses {
		harness := profile.DefaultHarness(s.Harness)
		prof, email, five, week, scoped, asOf, last := s.Profile, s.Email, "-", "-", "-", "-", "never"
		if prof == "" {
			if profile.IsProfilelessHarness(harness) {
				prof = "-"
			} else {
				prof = "?"
			}
		}
		pool := s.Pool
		if pool == "" {
			pool = "-"
		}
		if email == "" {
			email = "-"
		}
		if !s.LoggedIn {
			email = "(not logged in)"
		}
		if s.Usage != nil {
			five, week = percent(s.Usage.FiveHour, now), percent(s.Usage.SevenDay, now)
			var parts []string
			for _, sc := range s.Usage.Scoped {
				parts = append(parts, sc.Name+" "+percent(&sc.Window, now))
			}
			if len(parts) > 0 {
				scoped = strings.Join(parts, ", ")
			}
			asOf = accountusage.Ago(now, s.Usage.FetchedAt)
		}
		if !s.LastUsed.IsZero() {
			last = accountusage.Ago(now, s.LastUsed)
		}
		fmt.Fprintf(w, "  %s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", s.Name, harness, prof, pool, email, five, week, scoped, asOf, last)
	}
	w.Flush()
	for _, s := range statuses {
		if s.LoggedIn && s.Note != "" {
			fmt.Printf("  %s: %s\n", s.Name, s.Note)
		}
	}
	fmt.Println()
}

func printOtherLogins(others []accountusage.OtherLogin) {
	now := time.Now()
	fmt.Println("--- Other logins (not accounts) ---")
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  KIND\tWHERE\tEMAIL\t5H\t7D\tAS OF")
	hasClaudeProfile := false
	hasAgy := false
	for _, o := range others {
		email, five, week, asOf := o.Email, "-", "-", "-"
		if email == "" {
			email = "-"
		}
		if o.Usage != nil {
			five, week = percent(o.Usage.FiveHour, now), percent(o.Usage.SevenDay, now)
			asOf = accountusage.Ago(now, o.Usage.FetchedAt)
		}
		if o.Kind == accountusage.OtherKindClaudeProfile {
			hasClaudeProfile = true
		}
		if o.Harness == profile.HarnessAgy {
			hasAgy = true
		}
		fmt.Fprintf(w, "  %s\t%s\t%s\t%s\t%s\t%s\n", o.Kind, o.Where, email, five, week, asOf)
	}
	w.Flush()
	for _, o := range others {
		if o.Note != "" {
			fmt.Printf("  %s (%s): %s\n", o.Kind, o.Where, o.Note)
		}
	}
	if hasClaudeProfile || hasAgy {
		fmt.Println()
		if hasClaudeProfile {
			fmt.Println("  ccp migrate --accounts --dry-run previews moving profile logins into accounts (it moves every profile, including the global login)")
		}
		if hasAgy {
			fmt.Println("  add more agy logins with: ccp account add <name> --harness agy")
		}
	}
	fmt.Println()
}

type accountStatusJSON struct {
	Name         string   `json:"name"`
	Harness      string   `json:"harness"`
	Profile      string   `json:"profile,omitempty"`
	Pool         string   `json:"pool,omitempty"`
	Email        string   `json:"email,omitempty"`
	LoggedIn     bool     `json:"logged_in"`
	Subscription string   `json:"subscription,omitempty"`
	FiveHour     *float64 `json:"five_hour_percent,omitempty"`
	SevenDay     *float64 `json:"seven_day_percent,omitempty"`
	AsOf         string   `json:"usage_as_of,omitempty"`
	LastUsed     string   `json:"last_used,omitempty"`
	Note         string   `json:"note,omitempty"`
}

func accountJSON(statuses []accountusage.Status) []accountStatusJSON {
	now := time.Now()
	out := make([]accountStatusJSON, len(statuses))
	for i, s := range statuses {
		j := accountStatusJSON{Name: s.Name, Harness: profile.DefaultHarness(s.Harness), Profile: s.Profile, Pool: s.Pool, Email: s.Email, LoggedIn: s.LoggedIn, Subscription: s.SubscriptionStatus, Note: s.Note}
		if s.Usage != nil {
			if v, ok := s.Usage.FiveHour.At(now); ok {
				j.FiveHour = &v
			}
			if v, ok := s.Usage.SevenDay.At(now); ok {
				j.SevenDay = &v
			}
			j.AsOf = s.Usage.FetchedAt.Format(time.RFC3339)
		}
		if !s.LastUsed.IsZero() {
			j.LastUsed = s.LastUsed.Format(time.RFC3339)
		}
		out[i] = j
	}
	return out
}
