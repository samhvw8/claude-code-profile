package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/samhvw8/harness-ordo/internal/accountusage"
	"github.com/samhvw8/harness-ordo/internal/config"
	harnesspkg "github.com/samhvw8/harness-ordo/internal/harness"
	"github.com/samhvw8/harness-ordo/internal/plan"
	"github.com/samhvw8/harness-ordo/internal/profile"
)

var runCmd = &cobra.Command{
	Use:    "run [<profile>] [--style <name|none>] [--account <name>|auto|auto:<pool> [--or-profile]] [-- [<command>] [args...]]",
	Hidden: true,
	Short:  "Run a command with a specific profile active",
	Long: `Execute a command with a specific hordo profile active.

For Claude Code, hordo sets CLAUDE_CONFIG_DIR to the profile or account folder.
For agy, opencode, omp and pi, hordo reuses the global harness config when it
already mirrors the target profile (and no --style override is set), and
otherwise renders an isolated per-session folder under ~/.hordo/state/render/
and launches the harness with its isolation flags/env vars so concurrent
sessions on different profiles never collide or leak global settings.

--style <name|none> overrides the profile's active output style for this
session only (pass "none" or "default" to disable output style for the run).

With --account, a Claude account uses ~/.hordo/accounts/<name> as CLAUDE_CONFIG_DIR
and links everything else to the profile. An agy account (--harness agy) runs
agy with --app_data_dir, SSH_CLIENT and AGY_CLI_FORCE_FILE_TOKEN_STORAGE set
(the account's own login file) while keeping CLAUDE_CONFIG_DIR set to the
profile folder; it runs on any profile, and its binding only names the profile
used when none is given. The profile may be left out: a named account runs its
own profile, and its default command is claude (or agy for agy accounts).

--account auto picks, among the accounts of the matching harness linked to the
profile (the current one when none is named), the one with the most plan limit
left: cached at most every 5 minutes per account, else the account started
least recently.

--account auto:<pool> picks the same way among the accounts of a pool ('hordo
account pool <name> <pool>') matching the target profile (or any unbound
agy/codex account in the pool). Claude accounts stay bound to their profile and
are never relinked across profiles.

With --account auto or auto:<pool> and no command, if every candidate account is
agy, hordo starts agy instead of claude (not with --or-profile).

Words after -- that start with "-" are arguments for the default command:
'hordo run --account agy1 -- --model x' runs 'agy --model x'.

--or-profile (with --account auto or auto:<pool>) never fails for lack of an account: a
session already on an account keeps it, and with no account free and logged in it
runs on the profile itself. The shim from 'hordo use --accounts' passes it.

Examples:
  hordo run --account work1                  # claude, account work1's profile
  hordo run --account agy1                   # agy, account agy1's profile
  hordo run dev --style concise -- agy       # agy isolated on dev with style Concise
  hordo run dev -- opencode                  # opencode isolated on dev (--standalone)
  hordo run dev -- omp                       # omp isolated on dev via overlay.yml
  hordo run dev -- pi                        # pi isolated on dev via --agent-dir
  hordo run --account agy1 -- --model x      # agy --model x (flags only: default command)
  hordo run --account auto -- claude -c      # continue on the freest Claude account
  hordo run --account auto -- agy            # start on the freest agy account
  hordo run companyA --account auto:company  # freest account of pool company
  hordo run companyA --account auto
  hordo run minimal -- claude "fix this bug"
  hordo run dev -- npm test`,
	DisableFlagParsing: true,
	RunE:               runRunCmd,
}

func init() {
	rootCmd.AddCommand(runCmd)
}

func runRunCmd(cmd *cobra.Command, args []string) error {
	ra, err := parseRunArgs(args)
	if err != nil {
		return err
	}
	if ra.help {
		return cmd.Help()
	}
	// Past argument parsing an error is about profiles or accounts, not usage.
	cmd.SilenceUsage = true

	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}

	if !paths.IsInitialized() {
		if hasLegacyCcpHub(paths) {
			return fmt.Errorf("hordo not initialized, but legacy ~/.ccp found: run 'hordo migrate' first")
		}
		return fmt.Errorf("hordo not initialized: run 'hordo init' first")
	}

	if ra.accountSet && ra.account == "" {
		return profile.ValidateAccountName("")
	}
	execCmd, release, err := prepareRunCmd(paths, ra)
	if err != nil {
		return err
	}
	defer release()
	execCmd.Stdin = os.Stdin
	execCmd.Stdout = os.Stdout
	execCmd.Stderr = os.Stderr
	// A pooled pick holds its account's lock until the process exists, never
	// for the session: start, release, then wait.
	err = execCmd.Start()
	release()
	if err != nil {
		return err
	}
	return execCmd.Wait()
}

func detectRunHarness(cmd0 string) string {
	switch filepath.Base(cmd0) {
	case profile.HarnessClaude:
		return profile.HarnessClaude
	case profile.HarnessAgy:
		return profile.HarnessAgy
	case profile.HarnessCodex:
		return profile.HarnessCodex
	case "opencode", "omp", "pi":
		return filepath.Base(cmd0)
	default:
		return ""
	}
}

func commandHarness(cmd0 string) string {
	switch h := detectRunHarness(cmd0); h {
	case profile.HarnessAgy, profile.HarnessCodex, "opencode", "omp", "pi":
		return h
	default:
		return profile.HarnessClaude
	}
}

// hasAgyFlag reports whether args set the Go-style flag name (-name, --name,
// with or without =value) before a "--".
func hasAgyFlag(args []string, name string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--"+name || a == "-"+name ||
			strings.HasPrefix(a, "--"+name+"=") || strings.HasPrefix(a, "-"+name+"=") {
			return true
		}
	}
	return false
}

// prepareRunCmd resolves the profile, account, and harness, returning the ready
// exec.Cmd with environment and flags applied, and a release func (never nil,
// safe to call twice) the caller must call right after starting the command:
// a Claude account stays locked (its relink lock) from its binding check
// until then. On an error the lock is already released.
func prepareRunCmd(paths *config.Paths, ra runArgs) (_ *exec.Cmd, release func(), err error) {
	release = noRelease
	if ra.profileRule {
		var plain bool
		ra, plain, err = applyProfileRule(paths, ra)
		if err != nil {
			return nil, release, err
		}
		if plain {
			return plainCmd(ra.command), release, nil
		}
	}
	defer func() {
		if err != nil {
			release()
			release = noRelease
		}
	}()
	cmdArgs := slices.Clone(ra.command)
	if ra.profile == "" && !ra.accountSet && len(cmdArgs) > 0 {
		if prof, _ := resolveEffectiveHarnessProfile(paths, detectRunHarness(cmdArgs[0])); prof != "" {
			ra.profile = prof
		}
	}
	harness := ""
	claudeMustExist := false
	isAuto, pool, err := profile.ParseAutoAccount(ra.account)
	if err != nil {
		return nil, release, err
	}
	if ra.account != "" && !isAuto {
		if err := profile.ValidateAccountName(ra.account); err != nil {
			return nil, release, err
		}
		_, acctHarness, bindErr := profile.AccountInfo(paths.AccountDir(ra.account))
		switch {
		case bindErr == nil:
			claudeMustExist = true
			if !ra.commandExplicit && (acctHarness == profile.HarnessAgy || acctHarness == profile.HarnessCodex) {
				cmdArgs[0] = acctHarness
			}
			if cmdH := commandHarness(cmdArgs[0]); cmdH != acctHarness {
				return nil, release, fmt.Errorf("account %q uses harness %s; cannot run %q", ra.account, acctHarness, filepath.Base(cmdArgs[0]))
			}
			harness = acctHarness
		case errors.Is(bindErr, os.ErrNotExist):
			switch commandHarness(cmdArgs[0]) {
			case profile.HarnessAgy:
				return nil, release, fmt.Errorf("agy account %q does not exist yet; create it with 'hordo account add %s --harness agy'", ra.account, ra.account)
			case profile.HarnessCodex:
				return nil, release, fmt.Errorf("codex account %q does not exist yet; create it with 'hordo account add %s --harness codex'", ra.account, ra.account)
			}
			harness = profile.HarnessClaude
		default:
			claudeMustExist = true
			return nil, release, bindErr
		}
	} else if isAuto {
		harness = commandHarness(cmdArgs[0])
	}

	if ra.style != "" && detectRunHarness(cmdArgs[0]) == "" {
		return nil, release, fmt.Errorf("--style requires a harness command (claude, agy, codex, opencode, omp, pi)")
	}

	if ra.orProfile {
		if dir := currentAccountDir(paths); dir != "" {
			if h, err := profile.AccountHarness(dir); err == nil && h == harness && h == profile.HarnessClaude && commandHarness(cmdArgs[0]) == profile.HarnessClaude {
				if bound, err := profile.AccountProfile(dir); err == nil {
					if cmdArgs, err = prepareClaudeLaunchArgs(paths, bound, ra.style, cmdArgs); err != nil {
						return nil, release, err
					}
				}
				execCmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
				execCmd.Env = profile.WithEnv(os.Environ(), "CLAUDE_CONFIG_DIR="+dir)
				return execCmd, release, nil
			}
		}
	}

	actHarness := harness
	if isAuto && !ra.commandExplicit {
		actHarness = ""
	}
	profileName := ""
	cmdH := detectRunHarness(cmdArgs[0])
	hasGlobalRule := false
	if ra.profile == "" && ra.account == "" && profile.IsProfilelessHarness(cmdH) {
		if rule, _ := effectiveAccountRule(paths, nil, cmdH); rule != "" {
			hasGlobalRule = true
		}
	}
	if hasGlobalRule {
		if p, pErr := currentProfileOrNone(profile.NewManager(paths)); pErr == nil && p != nil {
			profileName = p.Name
		}
	} else {
		profileName, err = activationProfileForHarness(paths, ra.profile, ra.account, actHarness)
		if err != nil {
			return nil, release, err
		}
	}
	// When running agy or codex with no explicit --account, honor the profile's
	// account_<harness> rule or the global ccp.toml rule if set.
	if !ra.accountSet && ra.account == "" && !ra.ruleChecked {
		if cmdH := detectRunHarness(cmdArgs[0]); profile.IsProfilelessHarness(cmdH) {
			var p *profile.Profile
			if profileName != "" {
				if got, pErr := profile.NewManager(paths).Get(profileName); pErr == nil {
					p = got
				}
			}
			if rule, isGlobal := effectiveAccountRule(paths, p, cmdH); rule != "" {
				if vErr := validateAccountRuleForHarness(paths, profileName, rule, cmdH); vErr != nil {
					if isGlobal {
						fmt.Fprintf(os.Stderr, "hordo: global %s account rule: %v; running without an account\n", cmdH, vErr)
					} else {
						fmt.Fprintf(os.Stderr, "hordo: account rule of profile %s: %v; running without an account\n", profileName, vErr)
					}
				} else {
					ra.account, ra.accountSet, harness = rule, true, cmdH
					isAuto, pool, _ = profile.ParseAutoAccount(rule)
					if isAuto {
						ra.orProfile = true
					}
				}
			}
		}
	}
	if isAuto {
		claudeMustExist = true
	}
	// Not with --or-profile: its fallback runs the command on the profile
	// itself, and a bare agy/codex there would use the shared login.
	if isAuto && !ra.commandExplicit && !ra.orProfile {
		autoH, err := detectAutoHarness(paths, profileName, pool)
		if err != nil {
			return nil, release, err
		}
		if autoH != "" {
			cmdArgs[0] = autoH
			harness = autoH
			switch {
			case pool != "":
				fmt.Fprintf(os.Stderr, "hordo: every account of pool %s is %s; starting %s\n", pool, autoH, autoH)
			case profileName != "":
				fmt.Fprintf(os.Stderr, "hordo: every account of profile %s is %s; starting %s\n", profileName, autoH, autoH)
			default:
				fmt.Fprintf(os.Stderr, "hordo: every account is %s; starting %s\n", autoH, autoH)
			}
		}
	}
	account, acctRelease, err := chooseRunAccount(paths, profileName, ra.account, harness)
	locked := acctRelease != nil
	if locked {
		release = acctRelease
	}
	runH := detectRunHarness(cmdArgs[0])
	if ra.orProfile && errors.Is(err, errNoUsableAccount) {
		if runH == profile.HarnessAgy || runH == profile.HarnessCodex || runH == "opencode" || runH == "omp" || runH == "pi" {
			// Non-Claude harnesses isolate per session even when no account is usable.
			if profileName == "" {
				fmt.Fprintf(os.Stderr, "hordo: no %s account is logged in; running without an account\n", runH)
				if ra.plainFallback {
					return plainCmd(ra.command), release, nil
				}
			} else {
				fmt.Fprintf(os.Stderr, "hordo: no %s account is logged in; running on profile %s\n", runH, profileName)
			}
			account = ""
			err = nil
		} else {
			if ra.plainFallback {
				fmt.Fprintf(os.Stderr, "hordo: account rule %s of profile %s: %v; running without an account\n", ra.account, profileName, err)
				return plainCmd(ra.command), release, nil
			}
			switch {
			case errors.Is(err, accountusage.ErrNoActiveSubscription) && pool != "":
				fmt.Fprintf(os.Stderr, "hordo: no account of pool %s has an active subscription; running on profile %s\n", pool, profileName)
			case errors.Is(err, accountusage.ErrNoActiveSubscription):
				fmt.Fprintf(os.Stderr, "hordo: no account of profile %s has an active subscription; running on the profile\n", profileName)
			case pool != "":
				fmt.Fprintf(os.Stderr, "hordo: no account of pool %s is free and logged in; running on profile %s\n", pool, profileName)
			default:
				fmt.Fprintf(os.Stderr, "hordo: no account of profile %s is logged in; running on the profile\n", profileName)
			}
			if cmdArgs, err = prepareClaudeLaunchArgs(paths, profileName, ra.style, cmdArgs); err != nil {
				return nil, release, err
			}
			execCmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
			execCmd.Env = profile.WithEnv(os.Environ(), "CLAUDE_CONFIG_DIR="+paths.ProfileDir(profileName))
			return execCmd, release, nil
		}
	}
	if err != nil {
		return nil, release, err
	}

	if ra.style != "" && runH == "" {
		return nil, release, fmt.Errorf("--style requires a harness command (claude, agy, codex, opencode, omp, pi)")
	}

	if runH == profile.HarnessAgy {
		realAgy := resolveOutsideHarnessShims(cmdArgs[0], globalBinDir(paths))
		exe, err := exec.LookPath(realAgy)
		if err != nil {
			return nil, release, fmt.Errorf("agy not found on PATH; install Antigravity CLI (agy) first: %w", err)
		}
		if isCcpShimDir(filepath.Dir(exe), paths) {
			return nil, release, fmt.Errorf("agy not found outside %s", filepath.Dir(exe))
		}
		mgr := profile.NewManager(paths)
		var settingsPath string
		if account != "" {
			// Held until the process has started, so 'ccp account remove' never
			// deletes the account between this check and the start.
			if !locked {
				release, err = lockForLink(paths.AccountDir(account))
				if err != nil {
					return nil, release, err
				}
			}
			_, actualHarness, err := profile.AccountInfo(paths.AccountDir(account))
			if err != nil {
				return nil, release, fmt.Errorf("%w; fix %s", err, filepath.Join(paths.AccountDir(account), profile.AccountFile))
			}
			if actualHarness != profile.HarnessAgy {
				return nil, release, fmt.Errorf("account %q uses harness %s; cannot run agy", account, actualHarness)
			}
			if isAuto {
				ok, lErr := accountHasLogin(paths, profile.HarnessAgy, account)
				if lErr != nil {
					return nil, release, lErr
				}
				if !ok {
					return nil, release, fmt.Errorf("%w: agy account %q is no longer logged in", errNoUsableAccount, account)
				}
			}
			if profileName != "" && !mgr.Exists(profileName) {
				return nil, release, fmt.Errorf("profile not found: %s", profileName)
			}
			settingsPath, err = profile.WriteAgySessionSettings(paths, account)
			if err != nil {
				return nil, release, err
			}
			markAccountUsed(paths.AccountDir(account))
		}
		var p *profile.Profile
		if profileName != "" {
			p, err = mgr.Get(profileName)
			if err != nil {
				return nil, release, err
			}
		}
		flags, launchEnv, usedRender, err := profile.AgySessionLaunch(paths, p, account, ra.style, settingsPath, cmdArgs[1:])
		if err != nil {
			return nil, release, err
		}
		if p != nil && account != "" && usedRender == "" {
			warnAgyProfileMismatch(paths, profileName)
		}
		launchArgs := append(slices.Clone(flags), cmdArgs[1:]...)
		execCmd := exec.Command(exe, launchArgs...)
		if profileName != "" {
			profileDir := paths.ProfileDir(profileName)
			if abs, err := filepath.Abs(profileDir); err == nil {
				profileDir = abs
			}
			launchEnv = append(launchEnv, "CLAUDE_CONFIG_DIR="+profileDir)
		}
		execCmd.Env = profile.WithEnv(os.Environ(), launchEnv...)
		return execCmd, release, nil
	}

	if runH == profile.HarnessCodex {
		realCodex := resolveOutsideHarnessShims(cmdArgs[0], globalBinDir(paths))
		exe, err := exec.LookPath(realCodex)
		if err != nil {
			return nil, release, fmt.Errorf("codex not found on PATH; install Codex CLI (codex) first: %w", err)
		}
		if isCcpShimDir(filepath.Dir(exe), paths) {
			return nil, release, fmt.Errorf("codex not found outside %s", filepath.Dir(exe))
		}
		mgr := profile.NewManager(paths)
		if account != "" {
			// Held until the process has started, so 'ccp account remove' never
			if !locked {
				release, err = lockForLink(paths.AccountDir(account))
				if err != nil {
					return nil, release, err
				}
			}
			_, actualHarness, err := profile.AccountInfo(paths.AccountDir(account))
			if err != nil {
				return nil, release, fmt.Errorf("%w; fix %s", err, filepath.Join(paths.AccountDir(account), profile.AccountFile))
			}
			if actualHarness != profile.HarnessCodex {
				return nil, release, fmt.Errorf("account %q uses harness %s; cannot run codex", account, actualHarness)
			}
			if isAuto {
				ok, lErr := accountHasLogin(paths, profile.HarnessCodex, account)
				if lErr != nil {
					return nil, release, lErr
				}
				if !ok {
					return nil, release, fmt.Errorf("%w: codex account %q is no longer logged in", errNoUsableAccount, account)
				}
			}
			if profileName != "" && !mgr.Exists(profileName) {
				return nil, release, fmt.Errorf("profile not found: %s", profileName)
			}
			markAccountUsed(paths.AccountDir(account))
		}
		var p *profile.Profile
		if profileName != "" {
			p, err = mgr.Get(profileName)
			if err != nil {
				return nil, release, err
			}
		}
		flags, launchEnv, _, err := profile.CodexSessionLaunch(paths, p, account, ra.style, cmdArgs[1:], os.Environ())
		if err != nil {
			return nil, release, err
		}
		launchArgs := append(slices.Clone(flags), cmdArgs[1:]...)
		execCmd := exec.Command(exe, launchArgs...)
		execCmd.Env = profile.WithEnv(os.Environ(), launchEnv...)
		return execCmd, release, nil
	}

	if drv, ok := harnesspkg.Lookup(runH); ok && drv.Account == nil && drv.SessionLaunch != nil {
		if account != "" {
			return nil, release, fmt.Errorf("--account is not supported for %s", runH)
		}
		realCmd := resolveOutsideHarnessShims(cmdArgs[0], globalBinDir(paths))
		if resolved, lookErr := exec.LookPath(realCmd); lookErr == nil && isCcpShimDir(filepath.Dir(resolved), paths) {
			return nil, release, fmt.Errorf("%s not found outside %s", runH, filepath.Dir(resolved))
		}
		p, err := profile.NewManager(paths).Get(profileName)
		if err != nil {
			return nil, release, err
		}
		res, err := drv.SessionLaunch(paths, p, harnesspkg.LaunchOptions{
			StyleOverride: ra.style,
			UserArgs:      cmdArgs[1:],
			BaseEnv:       os.Environ(),
		})
		if err != nil {
			return nil, release, err
		}
		env := os.Environ()
		for _, k := range res.UnsetEnv {
			env = withoutEnv(env, k)
		}
		launchArgs := append(slices.Clone(res.Flags), cmdArgs[1:]...)
		execCmd := exec.Command(realCmd, launchArgs...)
		execCmd.Env = profile.WithEnv(env, res.Env...)
		return execCmd, release, nil
	}

	var configDir string
	if locked {
		if claudeMustExist {
			if _, statErr := os.Stat(paths.AccountDir(account)); errors.Is(statErr, os.ErrNotExist) {
				return nil, release, fmt.Errorf("account %q was removed", account)
			}
		}
		configDir, err = activationDir(paths, profileName, account, ra.accountSet)
	} else if account != "" && !isAuto {
		configDir, release, err = namedClaudeRunDir(paths, profileName, account, claudeMustExist)
	} else {
		configDir, release, err = lockedActivationDirChecked(paths, profileName, account, ra.accountSet, claudeMustExist)
	}
	if err != nil {
		return nil, release, err
	}
	env := os.Environ()
	if account != "" {
		markAccountUsed(configDir)
		reportAccountOnlyMCP(paths, profileName, account, configDir)
	}
	if runH == profile.HarnessClaude {
		if cmdArgs, err = prepareClaudeLaunchArgs(paths, profileName, ra.style, cmdArgs); err != nil {
			return nil, release, err
		}
	} else {
		cmdArgs = withProfileMCP(paths, profileName, cmdArgs)
	}
	execCmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	execCmd.Env = profile.WithEnv(env, "CLAUDE_CONFIG_DIR="+configDir)
	return execCmd, release, nil
}

func prepareClaudeLaunchArgs(paths *config.Paths, profileName, styleOverride string, cmdArgs []string) ([]string, error) {
	cmdArgs = withProfileMCP(paths, profileName, cmdArgs)
	if styleOverride != "" {
		return applyClaudeStyleFlag(paths, profileName, styleOverride, cmdArgs)
	}
	return cmdArgs, nil
}

func applyClaudeStyleFlag(paths *config.Paths, profileName, styleOverride string, cmdArgs []string) ([]string, error) {
	if hasAgyFlag(cmdArgs[1:], "settings") {
		return nil, fmt.Errorf("do not pass --settings with --style; hordo sets --settings for the style override")
	}
	p, err := profile.NewManager(paths).Get(profileName)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("profile not found: %s", profileName)
	}
	sel, err := profile.ResolveOutputStyle(p, styleOverride)
	if err != nil {
		return nil, err
	}
	styleVal := "default"
	switch {
	case sel.Style != nil:
		styleVal = sel.Style.Name
	case sel.Builtin != "":
		styleVal = sel.Builtin
	}
	payload, err := json.Marshal(map[string]string{"outputStyle": styleVal})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(cmdArgs)+1)
	out = append(out, cmdArgs[0], "--settings="+string(payload))
	out = append(out, cmdArgs[1:]...)
	return out, nil
}

type runArgs struct {
	profile, account string
	style            string
	accountSet       bool
	orProfile        bool
	// profileRule: the account comes from the loaded profile's rule
	// (--profile-rule, passed by the global shim).
	profileRule bool
	// plainFallback: with no usable account, run the command with the
	// environment unchanged instead of on the profile folder.
	plainFallback   bool
	help            bool
	commandExplicit bool
	ruleChecked     bool
	command         []string
}

// parseRunArgs reads "[<profile>] [--account <name>] [-- <command>]".
// Flag parsing is off for run so the command's own flags pass through; only
// the arguments before "--" belong to ccp. Without "--" the command is claude
// (or agy when the named account uses harness agy). Words after "--" that
// start with "-" are arguments for that default command.
func parseRunArgs(args []string) (runArgs, error) {
	var ra runArgs
	own, command := args, []string{"claude"}
	if sep := slices.Index(args, "--"); sep >= 0 {
		own, command = args[:sep], args[sep+1:]
		ra.commandExplicit = true
		// A program name never starts with "-": such words are arguments
		// for the default command.
		if len(command) > 0 && strings.HasPrefix(command[0], "-") {
			command = append([]string{"claude"}, command...)
			ra.commandExplicit = false
		}
	}
	// Flag parsing is off, so cobra never sees a help flag: handle it here.
	if slices.Contains(own, "-h") || slices.Contains(own, "--help") {
		ra.help = true
		return ra, nil
	}
	for i := 0; i < len(own); i++ {
		arg := own[i]
		switch {
		case arg == "--or-profile":
			ra.orProfile = true
		case arg == profileRuleFlag:
			ra.profileRule = true
		case arg == "--account":
			if i+1 >= len(own) {
				return ra, fmt.Errorf("--account needs a name")
			}
			i++
			ra.account = own[i]
			ra.accountSet = true
		case strings.HasPrefix(arg, "--account="):
			ra.account = strings.TrimPrefix(arg, "--account=")
			ra.accountSet = true
		case arg == "--style":
			if i+1 >= len(own) {
				return ra, fmt.Errorf("--style needs a name")
			}
			i++
			ra.style = own[i]
			if strings.TrimSpace(ra.style) == "" {
				return ra, fmt.Errorf("--style needs a name")
			}
		case strings.HasPrefix(arg, "--style="):
			ra.style = strings.TrimPrefix(arg, "--style=")
			if strings.TrimSpace(ra.style) == "" {
				return ra, fmt.Errorf("--style needs a name")
			}
		case strings.HasPrefix(arg, "-"):
			return ra, fmt.Errorf("unknown flag before --: %s", arg)
		case ra.profile == "":
			ra.profile = arg
		default:
			return ra, fmt.Errorf("unexpected argument before --: %s", arg)
		}
	}
	ra.command = command
	if ra.profileRule {
		if ra.profile != "" || ra.accountSet || ra.orProfile || ra.style != "" {
			return ra, fmt.Errorf("%s takes no profile, --account, --style, or --or-profile: the loaded profile's rule decides", profileRuleFlag)
		}
		if len(ra.command) == 0 {
			return ra, fmt.Errorf("command required after --")
		}
		return ra, nil
	}
	if ra.profile == "" && !ra.accountSet {
		h := ""
		if len(ra.command) > 0 {
			h = detectRunHarness(ra.command[0])
		}
		hasOverride := false
		if _, envVal := resolveHarnessEnvOverride(h); envVal != "" {
			hasOverride = true
		} else if h != "" {
			if p, err := config.ResolvePaths(); err == nil {
				if workspaceProfileFromEnv(p) != "" {
					hasOverride = true
				} else if profile.IsProfilelessHarness(h) {
					if rule, _ := effectiveAccountRule(p, nil, h); rule != "" {
						hasOverride = true
					}
				}
			}
		}
		if !hasOverride {
			return ra, fmt.Errorf("profile name required (or --account)")
		}
	}
	if len(ra.command) == 0 {
		return ra, fmt.Errorf("command required after --")
	}
	if ra.accountSet && ra.account == "" {
		return ra, profile.ValidateAccountName("")
	}
	isAuto, _, err := profile.ParseAutoAccount(ra.account)
	if err != nil {
		return ra, err
	}
	if ra.orProfile && !isAuto {
		return ra, fmt.Errorf("--or-profile needs --account auto or auto:<pool>")
	}
	return ra, nil
}

// activationDir returns the CLAUDE_CONFIG_DIR for a profile, or for the
// profile run under an account when one is given (see profile.LinkAccount).
// Warnings go to stderr so shell output stays evaluable. accountSet means the
// flag was given: an empty name then is an error, never the profile folder.
func activationDir(paths *config.Paths, profileName, account string, accountSet bool) (string, error) {
	if accountSet && account == "" {
		return "", profile.ValidateAccountName(account)
	}
	if account == "" {
		return paths.ProfileDir(profileName), nil
	}
	dir, warnings, err := profile.LinkAccount(paths, account, profileName)
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	return dir, err
}

// detectAutoHarness returns "agy" or "codex" when every readable candidate
// account of pool (or of profileName plus unbound agy/codex accounts when pool
// is empty) shares that harness.
func detectAutoHarness(paths *config.Paths, profileName, pool string) (string, error) {
	var candidates []profile.Account
	if pool != "" {
		var err error
		candidates, err = profile.AccountsInPool(paths, pool)
		if err != nil {
			return "", err
		}
	} else {
		hasBound := false
		if profileName != "" {
			bound, err := profile.AccountsBoundTo(paths, profileName)
			if err != nil {
				return "", err
			}
			hasBound = len(bound) > 0
			candidates = append(candidates, bound...)
		}
		includeUnbound := true
		if profileName != "" && !hasBound {
			if claudeAccts, err := profile.AccountsByHarness(paths, profile.HarnessClaude); err == nil && len(claudeAccts) > 0 {
				includeUnbound = false
			}
		}
		if includeUnbound {
			for _, h := range []string{profile.HarnessAgy, profile.HarnessCodex} {
				unbound, err := profile.AccountsByHarness(paths, h)
				if err != nil {
					return "", err
				}
				candidates = append(candidates, unbound...)
			}
		}
	}
	if allAgyAccounts(candidates) {
		return profile.HarnessAgy, nil
	}
	if allAccountsOfHarness(candidates, profile.HarnessCodex) {
		return profile.HarnessCodex, nil
	}
	return "", nil
}

func allAgyAccounts(accounts []profile.Account) bool {
	return allAccountsOfHarness(accounts, profile.HarnessAgy)
}

func allAccountsOfHarness(accounts []profile.Account, target string) bool {
	seen := false
	for _, a := range accounts {
		if a.Err != nil {
			continue
		}
		if profile.DefaultHarness(a.Harness) != target {
			return false
		}
		seen = true
	}
	return seen
}

func workspaceProfileFromEnv(paths *config.Paths) string {
	return plan.WorkspaceProfile(paths, os.Getenv("CLAUDE_CONFIG_DIR"))
}

func resolveEffectiveHarnessProfile(paths *config.Paths, harness string) (profileName, source string) {
	if envVar, envVal := resolveHarnessEnvOverride(harness); envVar != "" && envVal != "" {
		res := plan.Resolve(plan.Input{
			Harness:          harness,
			EnvVarName:       envVar,
			EnvVarProfile:    envVal,
			WorkspaceProfile: workspaceProfileFromEnv(paths),
		})
		return res.OverrideProfile, res.OverrideSource
	}
	return plan.EffectiveHarnessOverride(paths, harness, os.Getenv)
}

func isCcpShimDir(dir string, paths *config.Paths) bool {
	if profile.IsCcpShimDir(dir) {
		return true
	}
	if paths != nil {
		if profile.SameDir(dir, globalBinDir(paths)) {
			return true
		}
	}
	return false
}

func withoutEnv(env []string, key string) []string {
	out := env[:0:0]
	prefix := key + "="
	for _, e := range env {
		if !strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	return out
}
