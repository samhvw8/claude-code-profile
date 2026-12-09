package migration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

// AccountMigrator moves each profile's Claude Code login into the account folder of the same name.
type AccountMigrator struct {
	paths *config.Paths
	goos  string
	store CredentialStore
	procs ProcessLister
}

func NewAccountMigrator(paths *config.Paths) (*AccountMigrator, error) {
	m := &AccountMigrator{paths: paths, goos: runtime.GOOS}
	switch runtime.GOOS {
	case "darwin":
		m.store, m.procs = NewKeychainStore(), NewProcessLister()
	case "linux":
		m.store, m.procs = FileStore{}, NewProcessLister()
	default:
		return nil, fmt.Errorf("moving logins is not supported on %s", runtime.GOOS)
	}
	return m, nil
}

func NewAccountMigratorWith(paths *config.Paths, goos string, store CredentialStore, procs ProcessLister) *AccountMigrator {
	return &AccountMigrator{paths: paths, goos: goos, store: store, procs: procs}
}

const (
	AccountMoved     = "moved"
	AccountWouldMove = "would move"
	AccountSkipped   = "skipped"
	AccountRefused   = "refused"
	AccountFailed    = "failed"
)

type AccountMigrationResult struct {
	Profile  string
	Status   string
	Reason   string
	Global   bool
	Warnings []string
}

type loginSource struct {
	key, stateFile string
	global         bool
}

func (m *AccountMigrator) Migrate(dryRun bool) ([]AccountMigrationResult, error) {
	profiles, err := profile.NewManager(m.paths).List()
	if err != nil {
		return nil, err
	}
	var procs []ClaudeProcess
	var procsErr error
	listed := false
	listProcs := func() ([]ClaudeProcess, error) {
		if !listed {
			procs, procsErr = m.procs.ClaudeProcesses()
			listed = true
		}
		return procs, procsErr
	}
	var results []AccountMigrationResult
	for _, p := range profiles {
		r, err := m.migrateOne(p.Name, dryRun, listProcs)
		if err != nil {
			return nil, err
		}
		results = append(results, r)
	}
	return results, nil
}

func (m *AccountMigrator) migrateOne(name string, dryRun bool, listProcs func() ([]ClaudeProcess, error)) (AccountMigrationResult, error) {
	r := AccountMigrationResult{Profile: name}
	done := func(status, reason string) (AccountMigrationResult, error) {
		r.Status, r.Reason = status, reason
		return r, nil
	}
	if err := profile.ValidateAccountName(name); err != nil {
		return done(AccountSkipped, err.Error())
	}
	dir, err := filepath.Abs(m.paths.AccountDir(name))
	if err != nil {
		return r, err
	}
	dir = filepath.Clean(dir)

	recorded := ""
	switch bound, harness, err := profile.AccountInfo(dir); {
	case err == nil && harness == profile.HarnessAgy:
		return done(AccountRefused, fmt.Sprintf("account %q uses harness %s", name, harness))
	case err == nil && bound != name:
		return done(AccountRefused, fmt.Sprintf("account %q is linked to profile %q", name, bound))
	case err == nil:
		recorded, _ = profile.AccountMigratedFrom(dir)
	case !errors.Is(err, os.ErrNotExist):
		if profile.IsAgyAccountDir(name, dir) {
			return done(AccountRefused, fmt.Sprintf("account %q uses harness %s", name, profile.HarnessAgy))
		}
		return done(AccountFailed, fmt.Sprintf("%v; fix the file or relink it with 'ccp env %s --account %s --relink'", err, name, name))
	}

	target := m.credentialKey(dir, false)
	targetSecret, _, targetFound, err := m.store.Get(target)
	if err != nil {
		return done(AccountFailed, err.Error())
	}
	targetFound = targetFound && HasLogin(targetSecret)

	logins, err := m.logins(name)
	if err != nil {
		return done(AccountFailed, err.Error())
	}
	leave := func(src *loginSource) {
		for _, l := range logins {
			if l != src {
				r.Warnings = append(r.Warnings, fmt.Sprintf("profile %q also has the login %s; it is left untouched", name, m.describe(l.key)))
			}
		}
	}

	var src *loginSource
	resume := false
	switch {
	case targetFound && recorded != "":
		for _, l := range logins {
			if l.key == recorded {
				src = l
			}
		}
		leave(src)
		if src == nil {
			return done(AccountSkipped, "already migrated")
		}
		srcSecret, _, found, err := m.store.Get(src.key)
		if err != nil {
			return done(AccountFailed, err.Error())
		}
		if !found || !sameLogin(srcSecret, targetSecret) {
			if found {
				r.Warnings = append(r.Warnings, fmt.Sprintf("%s now holds a different login; it is left untouched", m.describe(src.key)))
			}
			return done(AccountSkipped, "already migrated")
		}
		resume = true
	case targetFound:
		if len(logins) == 0 {
			return done(AccountSkipped, "already migrated")
		}
		src = logins[0]
		leave(src)
		srcSecret, _, found, err := m.store.Get(src.key)
		if err != nil {
			return done(AccountFailed, err.Error())
		}
		if !found {
			return done(AccountSkipped, "already migrated (the source login is gone; the account holds the only copy)")
		}
		if !sameLogin(srcSecret, targetSecret) {
			return done(AccountRefused, fmt.Sprintf("both %s and %s hold a login; remove one by hand", m.describe(src.key), m.describe(target)))
		}
		resume = true
	default:
		if len(logins) == 0 {
			return done(AccountSkipped, "no login")
		}
		src = logins[0]
		leave(src)
	}
	r.Global = src.global

	if cfg := filepath.Join(filepath.Dir(src.stateFile), ".config.json"); profile.NonEmptyConfigJSON(cfg) {
		return done(AccountRefused, fmt.Sprintf("%s holds Claude Code state that Claude reads instead of %s, which ccp does not handle; merge it into %s or remove it, then rerun", cfg, src.stateFile, src.stateFile))
	}
	if _, _, err := readJSONKey(src.stateFile, "oauthAccount"); err != nil {
		return done(AccountFailed, err.Error())
	}
	procs, err := listProcs()
	if err != nil {
		return r, fmt.Errorf("cannot list Claude Code processes: %w", err)
	}
	if pids := m.usingSource(procs, name, src, dir); len(pids) > 0 {
		return done(AccountRefused, fmt.Sprintf("Claude Code is running on this login or account (PID %s); close those sessions and rerun", strings.Join(pids, ", ")))
	}

	plan := fmt.Sprintf("%s -> %s", m.describe(src.key), m.describe(target))
	if dryRun {
		if resume {
			plan += " (finish an interrupted move)"
		}
		return done(AccountWouldMove, plan)
	}
	if resume {
		plan += " (finished an interrupted move)"
	}

	linked, warnings, err := profile.LinkAccount(m.paths, name, name, false)
	r.Warnings = append(r.Warnings, warnings...)
	if err == nil && linked != dir {
		err = fmt.Errorf("account folder %s, expected %s", linked, dir)
	}
	if err != nil {
		return done(AccountFailed, err.Error())
	}
	moveWarn, err := m.move(src, target, dir, resume)
	r.Warnings = append(r.Warnings, moveWarn...)
	if err != nil {
		return done(AccountFailed, err.Error())
	}
	return done(AccountMoved, plan)
}

func (m *AccountMigrator) credentialKey(dir string, global bool) string {
	if m.goos == "darwin" {
		return KeychainServiceFor(dir, global)
	}
	if global {
		return filepath.Join(m.paths.GlobalClaudeDir, ".credentials.json")
	}
	return filepath.Join(dir, ".credentials.json")
}

func (m *AccountMigrator) describe(key string) string {
	if m.goos == "darwin" {
		return fmt.Sprintf("Keychain %q", key)
	}
	return key
}

func (m *AccountMigrator) logins(name string) ([]*loginSource, error) {
	profileDir, err := filepath.Abs(m.paths.ProfileDir(name))
	if err != nil {
		return nil, err
	}
	profileDir = filepath.Clean(profileDir)
	var out []*loginSource
	check := func(key, stateFile string, global bool) error {
		if _, _, found, err := m.store.Get(key); err != nil {
			return err
		} else if found {
			out = append(out, &loginSource{key: key, stateFile: stateFile, global: global})
		}
		return nil
	}
	global := m.isGlobal(profileDir)
	if global {
		if err := check(m.credentialKey(profileDir, true), filepath.Join(filepath.Dir(m.paths.GlobalClaudeDir), ".claude.json"), true); err != nil {
			return nil, err
		}
	}
	if !global || m.goos == "darwin" {
		if err := check(m.credentialKey(profileDir, false), filepath.Join(profileDir, ".claude.json"), false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (m *AccountMigrator) isGlobal(profileDir string) bool {
	global, err := filepath.EvalSymlinks(m.paths.GlobalClaudeDir)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(profileDir)
	return err == nil && global == real
}

func (m *AccountMigrator) usingSource(procs []ClaudeProcess, name string, src *loginSource, accountDir string) []string {
	profileDir := m.paths.ProfileDir(name)
	var pids []string
	for _, p := range procs {
		match := !p.EnvKnown ||
			(src.global && (p.ConfigDir == "" || profile.SameDir(p.ConfigDir, m.paths.GlobalClaudeDir) || profile.SameDir(p.ConfigDir, profileDir))) ||
			(!src.global && p.ConfigDir != "" && profile.SameDir(p.ConfigDir, profileDir)) ||
			(p.EnvKnown && p.ConfigDir != "" && profile.SameDir(p.ConfigDir, accountDir))
		if match {
			pids = append(pids, fmt.Sprint(p.PID))
		}
	}
	return pids
}

func (m *AccountMigrator) move(src *loginSource, target, dir string, resume bool) (warnings []string, err error) {
	secret, acct, found, err := m.store.Get(src.key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("login %s disappeared", m.describe(src.key))
	}
	prevTarget, prevAcct, prevTargetFound, err := m.store.Get(target)
	if err != nil {
		return nil, err
	}
	want := secret
	if !resume && prevTargetFound {
		if want, err = mergeLogin(prevTarget, secret); err != nil {
			return nil, fmt.Errorf("%s holds data ccp cannot merge: %w", m.describe(target), err)
		}
		warnings = append(warnings, fmt.Sprintf("kept the MCP server tokens already in %s", m.describe(target)))
	}

	targetState := filepath.Join(dir, ".claude.json")
	prevState, prevErr := os.ReadFile(targetState)
	stateChanged, recorded := false, false
	rollback := func(cause error) error {
		var errs []error
		if !resume && prevTargetFound {
			if err := m.store.Set(target, prevAcct, prevTarget); err != nil {
				errs = append(errs, fmt.Errorf("could not restore %s: %w", m.describe(target), err))
			}
		} else if _, err := m.store.Delete(target, acct); err != nil {
			errs = append(errs, fmt.Errorf("could not remove %s: %w", m.describe(target), err))
		}
		if recorded {
			if err := profile.SetAccountMigratedFrom(dir, ""); err != nil {
				errs = append(errs, fmt.Errorf("could not clear the recorded source: %w", err))
			}
		}
		if stateChanged {
			var err error
			if prevErr == nil {
				err = writeFileAtomic(targetState, prevState, 0600)
			} else {
				err = os.Remove(targetState)
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("could not restore %s: %w", targetState, err))
			}
		}
		if resume {
			if err := setJSONKey(targetState, "oauthAccount", nil, 0); err != nil {
				errs = append(errs, fmt.Errorf("could not clear oauthAccount in %s: %w", targetState, err))
			}
		}
		if len(errs) > 0 {
			return fmt.Errorf("%w; rollback incomplete: %w", cause, errors.Join(errs...))
		}
		return fmt.Errorf("%w (rolled back; the login is unchanged)", cause)
	}

	if !resume {
		if err := m.store.Set(target, acct, want); err != nil {
			return nil, rollback(fmt.Errorf("writing %s: %w", m.describe(target), err))
		}
	}
	got, _, found, err := m.store.Get(target)
	verified := found && (resume && sameLogin(got, secret) || !resume && bytes.Equal(got, want))
	if err != nil || !verified {
		if err == nil {
			err = errors.New("read-back differs from the source")
		}
		return nil, rollback(fmt.Errorf("verifying %s: %w", m.describe(target), err))
	}

	oauth, hasOauth, err := readJSONKey(src.stateFile, "oauthAccount")
	if err != nil {
		return nil, rollback(err)
	}
	if hasOauth {
		if err := setJSONKey(targetState, "oauthAccount", oauth, 0600); err != nil {
			return nil, rollback(fmt.Errorf("writing oauthAccount to %s: %w", targetState, err))
		}
		stateChanged = true
	} else {
		warnings = append(warnings, fmt.Sprintf("no oauthAccount in %s; Claude Code fills it in on first run", src.stateFile))
	}

	if err := profile.SetAccountMigratedFrom(dir, src.key); err != nil {
		return nil, rollback(fmt.Errorf("recording the moved login: %w", err))
	}
	recorded = true
	warn, err := m.store.Delete(src.key, acct)
	if err != nil {
		return nil, rollback(fmt.Errorf("removing %s: %w", m.describe(src.key), err))
	}
	if warn != "" {
		warnings = append(warnings, warn)
	}
	if hasOauth {
		if err := setJSONKey(src.stateFile, "oauthAccount", nil, 0); err != nil {
			warnings = append(warnings, fmt.Sprintf("login moved, but oauthAccount is still in %s (%v); remove it by hand", src.stateFile, err))
		}
	}
	return warnings, nil
}

func readJSONKey(path, key string) (json.RawMessage, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, false, fmt.Errorf("%s is not a JSON object: %w", path, err)
	}
	v, ok := obj[key]
	return v, ok, nil
}

func setJSONKey(path, key string, value json.RawMessage, newMode os.FileMode) error {
	obj := map[string]json.RawMessage{}
	mode := newMode
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &obj); err != nil {
			return fmt.Errorf("%s is not a JSON object: %w", path, err)
		}
		if obj == nil {
			obj = map[string]json.RawMessage{}
		}
		if info, err := os.Stat(path); err == nil && newMode == 0 {
			mode = info.Mode().Perm()
		}
	case errors.Is(err, os.ErrNotExist):
		if value == nil {
			return nil
		}
	default:
		return err
	}
	if value == nil {
		delete(obj, key)
	} else {
		obj[key] = value
	}
	out, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(out, '\n'), mode)
}
