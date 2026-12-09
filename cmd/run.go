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

	"github.com/samhvw8/claude-code-profile/internal/accountusage"
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var runCmd = &cobra.Command{
	Use:    "run [<profile>] [--style <name|none>] [--account <name>|auto|auto:<pool> [--relink|--or-profile]] [-- [<command>] [args...]]",
	Hidden: true,
	Short:  "Run a command with a specific profile active",
	Long: `Execute a command with a specific ccp profile active.

For Claude Code, ccp sets CLAUDE_CONFIG_DIR to the profile or account folder.
For agy, opencode, omp and pi, ccp reuses the global harness config when it
already mirrors the target profile (and no --style override is set), and
otherwise renders an isolated per-session folder under ~/.ccp/state/render/
and launches the harness with its isolation flags/env vars so concurrent
sessions on different profiles never collide or leak global settings.

--style <name|none> overrides the profile's active output style for this
session only (pass "none" or "default" to disable output style for the run).

With --account, a Claude account uses ~/.ccp/accounts/<name> as CLAUDE_CONFIG_DIR
and links everything else to the profile. An agy account (--harness agy) runs
agy with --app_data_dir, SSH_CLIENT and AGY_CLI_FORCE_FILE_TOKEN_STORAGE set
(the account's own login file) while keeping CLAUDE_CONFIG_DIR set to the
profile folder; it runs on any profile, and its binding only names the profile
used when none is given. The profile may be left out: a named account runs its
own profile, and its default command is claude (or agy for agy accounts).
--relink moves an account that is linked to another profile (for agy, it
changes the default profile).

--account auto picks, among the accounts of the matching harness linked to the
profile (the current one when none is named), the one with the most plan limit
left: cached at most every 5 minutes per account, else the account started
least recently.

--account auto:<pool> picks the same way among the accounts of a pool ('ccp
account pool <name> <pool>'), whatever profile they are linked to. An agy
account runs on any profile as is. A Claude account linked to another profile
is relinked to this one, but only while no Claude Code process runs on its
folder (a process ccp cannot read counts as running there); busy accounts are
skipped. The pick line names the pool and any relink.

With --account auto or auto:<pool> and no command, if every candidate account is
agy, ccp starts agy instead of claude (not with --or-profile).

Words after -- that start with "-" are arguments for the default command:
'ccp run --account agy1 -- --model x' runs 'agy --model x'.

--or-profile (with --account auto or auto:<pool>) never fails for lack of an account: a
session already on an account keeps it, and with no account free and logged in it
runs on the profile itself. The shim from 'ccp use --accounts' passes it.

Examples:
  ccp run --account work1                  # claude, account work1's profile
  ccp run --account agy1                   # agy, account agy1's profile
  ccp run dev --style concise -- agy       # agy isolated on dev with style Concise
  ccp run dev -- opencode                  # opencode isolated on dev (--standalone)
  ccp run dev -- omp                       # omp isolated on dev via overlay.yml
  ccp run dev -- pi                        # pi isolated on dev via --agent-dir
  ccp run --account agy1 -- --model x      # agy --model x (flags only: default command)
  ccp run --account auto -- claude -c      # continue on the freest Claude account
  ccp run --account auto -- agy            # start on the freest agy account
  ccp run companyA --account auto:company  # freest account of pool company
  ccp run companyA --account auto
  ccp run minimal -- claude "fix this bug"
  ccp run dev -- npm test`,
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
		return fmt.Errorf("ccp not initialized: run 'ccp init' first")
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
		if ra, plain = applyProfileRule(paths, ra); plain {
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
				profHint := "<profile>"
				if ra.profile != "" {
					profHint = ra.profile
				}
				return nil, release, fmt.Errorf("agy account %q does not exist yet; create it with 'ccp account add %s %s --harness agy'", ra.account, ra.account, profHint)
			case profile.HarnessCodex:
				profHint := "<profile>"
				if ra.profile != "" {
					profHint = ra.profile
				}
				return nil, release, fmt.Errorf("codex account %q does not exist yet; create it with 'ccp account add %s %s --harness codex'", ra.account, ra.account, profHint)
			}
			harness = profile.HarnessClaude
		default:
			if !ra.relink {
				return nil, release, fmt.Errorf("%w; fix the file or rerun with --relink", bindErr)
			}
			switch {
			case profile.IsAgyAccountDir(ra.account, paths.AccountDir(ra.account)) || commandHarness(cmdArgs[0]) == profile.HarnessAgy:
				if !ra.commandExplicit {
					cmdArgs[0] = profile.HarnessAgy
				}
				if commandHarness(cmdArgs[0]) != profile.HarnessAgy {
					return nil, release, fmt.Errorf("account %q uses harness %s; cannot run %q", ra.account, profile.HarnessAgy, filepath.Base(cmdArgs[0]))
				}
				harness = profile.HarnessAgy
			case profile.IsCodexAccountDir(paths.AccountDir(ra.account)) || commandHarness(cmdArgs[0]) == profile.HarnessCodex:
				if !ra.commandExplicit {
					cmdArgs[0] = profile.HarnessCodex
				}
				if commandHarness(cmdArgs[0]) != profile.HarnessCodex {
					return nil, release, fmt.Errorf("account %q uses harness %s; cannot run %q", ra.account, profile.HarnessCodex, filepath.Base(cmdArgs[0]))
				}
				harness = profile.HarnessCodex
			default:
				harness = profile.HarnessClaude
			}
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
				execCmd.Env = profile.WithEnv(withoutEnv(os.Environ(), oauthTokenEnv), "CLAUDE_CONFIG_DIR="+dir)
				return execCmd, release, nil
			}
		}
		if harness == profile.HarnessClaude && commandHarness(cmdArgs[0]) == profile.HarnessClaude {
			if _, prof, ok := currentTokenRunDir(paths); ok {
				if cmdArgs, err = prepareClaudeLaunchArgs(paths, prof, ra.style, cmdArgs); err != nil {
					return nil, release, err
				}
				execCmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
				execCmd.Env = os.Environ()
				return execCmd, release, nil
			}
		}
	}

	profileName, err := activationProfile(paths, ra.profile, ra.account)
	if err != nil {
		return nil, release, err
	}
	// When running agy or codex with a profile (e.g. via project shim
	// CCP_AGY_PROFILE) and no explicit --account, honor the profile's
	// account_<harness> rule if set.
	if !ra.accountSet && ra.account == "" {
		if cmdH := detectRunHarness(cmdArgs[0]); cmdH == profile.HarnessAgy || cmdH == profile.HarnessCodex {
			if p, pErr := profile.NewManager(paths).Get(profileName); pErr == nil && p != nil {
				if rule := p.Manifest.AccountForHarness(cmdH); rule != "" {
					if vErr := validateAccountRuleForHarness(paths, p.Name, rule, cmdH); vErr != nil {
						fmt.Fprintf(os.Stderr, "ccp: account rule of profile %s: %v; running without an account\n", p.Name, vErr)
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
	}
	// Not with --or-profile: its fallback runs the command on the profile
	// itself, and a bare agy/codex there would use the shared login.
	if isAuto && !ra.commandExplicit && !ra.relink && !ra.orProfile {
		autoH, err := detectAutoHarness(paths, profileName, pool)
		if err != nil {
			return nil, release, err
		}
		if autoH != "" {
			cmdArgs[0] = autoH
			harness = autoH
			if pool != "" {
				fmt.Fprintf(os.Stderr, "ccp: every account of pool %s is %s; starting %s\n", pool, autoH, autoH)
			} else {
				fmt.Fprintf(os.Stderr, "ccp: every account of profile %s is %s; starting %s\n", profileName, autoH, autoH)
			}
		}
	}
	account, pooledToken, release, err := chooseRunAccount(paths, profileName, ra.account, ra.relink, harness)
	pooledLock := pool != "" && harness == profile.HarnessClaude && err == nil
	runH := detectRunHarness(cmdArgs[0])
	if ra.orProfile && errors.Is(err, errNoUsableAccount) {
		if runH == profile.HarnessAgy || runH == profile.HarnessCodex || runH == "opencode" || runH == "omp" || runH == "pi" {
			// Non-Claude harnesses isolate per session even when no account is usable.
			fmt.Fprintf(os.Stderr, "ccp: no account of profile %s is logged in; running on the profile\n", profileName)
			account = ""
			err = nil
		} else {
			if ra.plainFallback {
				fmt.Fprintf(os.Stderr, "ccp: account rule %s of profile %s: %v; running without an account\n", ra.account, profileName, err)
				return plainCmd(ra.command), release, nil
			}
			switch {
			case errors.Is(err, accountusage.ErrNoActiveSubscription) && pool != "":
				fmt.Fprintf(os.Stderr, "ccp: no account of pool %s has an active subscription; running on profile %s\n", pool, profileName)
			case errors.Is(err, accountusage.ErrNoActiveSubscription):
				fmt.Fprintf(os.Stderr, "ccp: no account of profile %s has an active subscription; running on the profile\n", profileName)
			case pool != "":
				fmt.Fprintf(os.Stderr, "ccp: no account of pool %s is free and logged in; running on profile %s\n", pool, profileName)
			default:
				fmt.Fprintf(os.Stderr, "ccp: no account of profile %s is logged in; running on the profile\n", profileName)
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
		realAgy := resolveOutsideHarnessShims(cmdArgs[0], paths.HarnessBinDir())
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
			release, err = lockForLink(paths.AccountDir(account))
			if err != nil {
				return nil, release, err
			}
			// An agy account runs on any profile; its binding only names the
			// default one, and only --relink rewrites it.
			if ra.relink {
				if _, err := profile.RelinkAgyAccount(paths, account, profileName, true); err != nil {
					return nil, release, err
				}
			} else if _, _, err := profile.AccountInfo(paths.AccountDir(account)); err != nil {
				return nil, release, fmt.Errorf("%w; fix the file or rerun with --relink", err)
			} else if !mgr.Exists(profileName) {
				return nil, release, fmt.Errorf("profile not found: %s", profileName)
			}
			settingsPath, err = profile.WriteAgySessionSettings(paths, account)
			if err != nil {
				return nil, release, err
			}
			markAccountUsed(paths.AccountDir(account))
		}
		p, err := mgr.Get(profileName)
		if err != nil {
			return nil, release, err
		}
		flags, launchEnv, usedRender, err := profile.AgySessionLaunch(paths, p, account, ra.style, settingsPath, cmdArgs[1:])
		if err != nil {
			return nil, release, err
		}
		if account != "" && usedRender == "" {
			warnAgyProfileMismatch(paths, profileName)
		}
		profileDir := paths.ProfileDir(profileName)
		if abs, err := filepath.Abs(profileDir); err == nil {
			profileDir = abs
		}
		launchArgs := append(slices.Clone(flags), cmdArgs[1:]...)
		execCmd := exec.Command(exe, launchArgs...)
		execCmd.Env = profile.WithEnv(os.Environ(), append(launchEnv, "CLAUDE_CONFIG_DIR="+profileDir)...)
		return execCmd, release, nil
	}

	if runH == profile.HarnessCodex {
		realCodex := resolveOutsideHarnessShims(cmdArgs[0], paths.HarnessBinDir())
		exe, err := exec.LookPath(realCodex)
		if err != nil {
			return nil, release, fmt.Errorf("codex not found on PATH; install Codex CLI (codex) first: %w", err)
		}
		if isCcpShimDir(filepath.Dir(exe), paths) {
			return nil, release, fmt.Errorf("codex not found outside %s", filepath.Dir(exe))
		}
		mgr := profile.NewManager(paths)
		if account != "" {
			release, err = lockForLink(paths.AccountDir(account))
			if err != nil {
				return nil, release, err
			}
			if ra.relink {
				if _, err := profile.RelinkCodexAccount(paths, account, profileName, true); err != nil {
					return nil, release, err
				}
			} else if _, _, err := profile.AccountInfo(paths.AccountDir(account)); err != nil {
				return nil, release, fmt.Errorf("%w; fix the file or rerun with --relink", err)
			} else if !mgr.Exists(profileName) {
				return nil, release, fmt.Errorf("profile not found: %s", profileName)
			}
			markAccountUsed(paths.AccountDir(account))
		}
		p, err := mgr.Get(profileName)
		if err != nil {
			return nil, release, err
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

	if runH == "opencode" || runH == "omp" || runH == "pi" {
		if account != "" {
			return nil, release, fmt.Errorf("--account is not supported for %s", runH)
		}
		realCmd := resolveOutsideHarnessShims(cmdArgs[0], paths.HarnessBinDir())
		if resolved, lookErr := exec.LookPath(realCmd); lookErr == nil && isCcpShimDir(filepath.Dir(resolved), paths) {
			return nil, release, fmt.Errorf("%s not found outside %s", runH, filepath.Dir(resolved))
		}
		p, err := profile.NewManager(paths).Get(profileName)
		if err != nil {
			return nil, release, err
		}
		var flags, launchEnv, unsetEnv []string
		switch runH {
		case "opencode":
			flags, launchEnv, _, err = profile.OpencodeSessionLaunch(paths, p, ra.style, cmdArgs[1:], os.Environ())
		case "omp":
			flags, launchEnv, unsetEnv, _, err = profile.OmpSessionLaunch(paths, p, ra.style, cmdArgs[1:], os.Environ())
		case "pi":
			flags, launchEnv, _, err = profile.PiSessionLaunch(paths, p, ra.style, cmdArgs[1:], os.Environ())
		}
		if err != nil {
			return nil, release, err
		}
		env := os.Environ()
		for _, k := range unsetEnv {
			env = withoutEnv(env, k)
		}
		launchArgs := append(slices.Clone(flags), cmdArgs[1:]...)
		execCmd := exec.Command(realCmd, launchArgs...)
		execCmd.Env = profile.WithEnv(env, launchEnv...)
		return execCmd, release, nil
	}

	var configDir string
	var tr *tokenRun
	switch {
	case pooledLock && pooledToken != nil:
		// The pooled pick holds this account's lock and built its token run.
		tr, configDir = pooledToken, pooledToken.dir
	case pooledLock:
		// The pooled pick holds this account's lock and has linked it.
		configDir, err = filepath.Abs(paths.AccountDir(account))
	case account != "" && !isAuto && !ra.relink:
		configDir, tr, release, err = namedClaudeRunDir(paths, profileName, account)
	default:
		configDir, release, err = lockedActivationDir(paths, profileName, account, ra.accountSet, ra.relink)
	}
	if err != nil {
		return nil, release, err
	}
	env := os.Environ()
	if account != "" {
		// An inherited token (a session started as a token run, or a
		// shell export) would override the account's login.
		env = withoutEnv(env, oauthTokenEnv)
		if tr != nil {
			markAccountUsed(paths.AccountDir(account))
			env = profile.WithEnv(env, oauthTokenEnv+"="+tr.token)
		} else {
			markAccountUsed(configDir)
			reportAccountOnlyMCP(paths, profileName, account, configDir)
		}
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
		return nil, fmt.Errorf("do not pass --settings with --style; ccp sets --settings for the style override")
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
	profile, account   string
	style              string
	accountSet, relink bool
	orProfile          bool
	// profileRule: the account comes from the loaded profile's rule
	// (--profile-rule, passed by the global shim).
	profileRule bool
	// plainFallback: with no usable account, run the command with the
	// environment unchanged instead of on the profile folder.
	plainFallback   bool
	help            bool
	commandExplicit bool
	command         []string
}

// parseRunArgs reads "[<profile>] [--account <name>] [--relink] [-- <command>]".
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
		case arg == "--relink":
			ra.relink = true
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
		if ra.profile != "" || ra.accountSet || ra.relink || ra.orProfile || ra.style != "" {
			return ra, fmt.Errorf("%s takes no profile, --account, --style, --relink or --or-profile: the loaded profile's rule decides", profileRuleFlag)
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
		if envVar := profile.HarnessProfileEnvVar(h); envVar != "" && strings.TrimSpace(os.Getenv(envVar)) != "" {
			hasOverride = true
		} else if h != "" {
			if p, err := config.ResolvePaths(); err == nil && workspaceProfileFromEnv(p) != "" {
				hasOverride = true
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
	if ra.relink && ra.account == "" {
		return ra, fmt.Errorf("--relink needs --account")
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
func activationDir(paths *config.Paths, profileName, account string, accountSet, relink bool) (string, error) {
	if accountSet && account == "" {
		return "", profile.ValidateAccountName(account)
	}
	if account == "" {
		if relink {
			return "", fmt.Errorf("--relink needs --account")
		}
		return paths.ProfileDir(profileName), nil
	}
	dir, warnings, err := profile.LinkAccount(paths, account, profileName, relink)
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	return dir, err
}

// detectAutoHarness returns "agy" or "codex" when every readable candidate
// account of pool (or profileName when pool is empty) shares that harness.
func detectAutoHarness(paths *config.Paths, profileName, pool string) (string, error) {
	candidates, err := autoCandidates(paths, profileName, pool)
	if err != nil {
		return "", err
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
	dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR"))
	if dir == "" || paths == nil {
		return ""
	}
	if name, ok := profile.CcpConfigDirProfile(paths, dir); ok {
		return name
	}
	return ""
}

func resolveEffectiveHarnessProfile(paths *config.Paths, harness string) (profileName, source string) {
	if harness == "" {
		return "", ""
	}
	if harness != profile.HarnessClaude {
		if envVar := profile.HarnessProfileEnvVar(harness); envVar != "" {
			if v := strings.TrimSpace(os.Getenv(envVar)); v != "" {
				return v, envVar
			}
		}
	}
	if ws := workspaceProfileFromEnv(paths); ws != "" {
		return ws, "CLAUDE_CONFIG_DIR"
	}
	return "", ""
}

func isCcpShimDir(dir string, paths *config.Paths) bool {
	if profile.IsCcpShimDir(dir) {
		return true
	}
	if paths != nil {
		if profile.SameDir(dir, paths.HarnessBinDir()) || profile.SameDir(dir, globalBinDir(paths)) {
			return true
		}
	}
	return false
}

// addAccountFlags registers --account and --relink on a command that sets
// CLAUDE_CONFIG_DIR.
func addAccountFlags(c *cobra.Command, account *string, relink *bool) {
	c.Flags().StringVar(account, "account", "", "Run the profile under an account folder (~/.ccp/accounts/<name>) with its own Claude login; auto picks among the profile's accounts, auto:<pool> among a pool's (in 'ccp run' with no command, starts agy when every candidate is agy)")
	c.Flags().BoolVar(relink, "relink", false, "With --account: link an account that is linked to another profile")
}
