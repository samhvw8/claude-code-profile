package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/samhvw8/harness-ordo/internal/config"
)

const (
	AccountFile           = ".ccp-account.toml"
	claudeStateFile       = ".claude.json"
	claudeCredentialsFile = ".credentials.json"

	HarnessClaude = "claude"
	HarnessAgy    = "agy"
	HarnessCodex  = "codex"
	AutoAccount   = "auto"
)

func DefaultHarness(h string) string {
	if h == "" {
		return HarnessClaude
	}
	return h
}

// IsProfilelessHarness reports whether accounts for harness run on any
// profile without profile-folder symlinks or a profile binding.
func IsProfilelessHarness(h string) bool {
	h = DefaultHarness(h)
	return h == HarnessAgy || h == HarnessCodex
}

func NormalizeHarness(h string) (string, error) {
	switch h {
	case "", HarnessClaude:
		return HarnessClaude, nil
	case HarnessAgy:
		return HarnessAgy, nil
	case HarnessCodex:
		return HarnessCodex, nil
	default:
		return "", fmt.Errorf("unknown harness %q (valid: %s, %s, %s)", h, HarnessClaude, HarnessAgy, HarnessCodex)
	}
}

var accountNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

func ValidateProfileName(name string) error {
	if name == "" || name == "shared" || name == "." || name == ".." ||
		strings.HasPrefix(name, ".") || strings.HasPrefix(name, "-") ||
		strings.ContainsAny(name, `/\:;`+" \t\r\n") ||
		filepath.Base(name) != name {
		return fmt.Errorf("invalid profile name %q", name)
	}
	for i := 0; i < len(name); i++ {
		if name[i] < 0x20 || name[i] == 0x7f {
			return fmt.Errorf("invalid profile name %q", name)
		}
	}
	return nil
}

func validateBoundProfile(name string) error {
	if err := ValidateProfileName(name); err != nil {
		return fmt.Errorf("invalid profile name %q for an account", name)
	}
	return nil
}

func ValidateAccountName(name string) error {
	if !accountNameRe.MatchString(name) {
		return fmt.Errorf("invalid account name %q: use letters, digits, '-' and '_', starting with a letter or digit", name)
	}
	if name == AutoAccount {
		return fmt.Errorf("account name %q is reserved: --account auto picks an account", name)
	}
	if strings.Contains(name, "--acct-") {
		return fmt.Errorf("invalid account name %q: cannot contain \"--acct-\"", name)
	}
	return nil
}

// CodexRenderDirAccount extracts the account name from a codex render directory
// basename formatted as "<profile>--acct-<account>" using the first "--acct-" separator
// so even legacy account names containing "--acct-" never collide with another account.
func CodexRenderDirAccount(base string) (string, bool) {
	if i := strings.LastIndex(base, "--"); i > 0 {
		tail := base[i+2:]
		if len(tail) == 12 && isLowerHex(tail) {
			base = base[:i]
		}
	}
	idx := strings.Index(base, "--acct-")
	if idx <= 0 {
		return "", false
	}
	acct := base[idx+len("--acct-"):]
	if acct == "" {
		return "", false
	}
	return acct, true
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func ValidatePoolName(name string) error {
	if !accountNameRe.MatchString(name) {
		return fmt.Errorf("invalid pool name %q: use letters, digits, '-' and '_', starting with a letter or digit", name)
	}
	if name == AutoAccount {
		return fmt.Errorf("pool name %q is reserved", name)
	}
	return nil
}

func ParseAutoAccount(v string) (isAuto bool, pool string, err error) {
	if v == AutoAccount {
		return true, "", nil
	}
	rest, ok := strings.CutPrefix(v, AutoAccount+":")
	if !ok {
		return false, "", nil
	}
	if rest == "" {
		return true, "", fmt.Errorf("--account auto: needs a pool name, as in auto:<pool>")
	}
	if err := ValidatePoolName(rest); err != nil {
		return true, "", err
	}
	return true, rest, nil
}

func resolveValidAccountTarget(paths *config.Paths, account, profileName string) (profileDir, accountDir string, err error) {
	if err := ValidateAccountName(account); err != nil {
		return "", "", err
	}
	if err := validateBoundProfile(profileName); err != nil {
		return "", "", err
	}
	profileDir, err = filepath.Abs(paths.ProfileDir(profileName))
	if err != nil {
		return "", "", err
	}
	if info, err := os.Stat(profileDir); err != nil || !info.IsDir() {
		return "", "", fmt.Errorf("profile not found: %s", profileName)
	}
	return profileDir, absClean(paths.AccountDir(account)), nil
}

type accountBinding struct {
	Profile      string `toml:"profile,omitempty"`
	Harness      string `toml:"harness,omitempty"`
	MigratedFrom string `toml:"migrated_from,omitempty"`
	Pool         string `toml:"pool,omitempty"`
}

func readBinding(accountDir string) (accountBinding, error) {
	return readBindingPool(accountDir, true)
}

func readBindingPool(accountDir string, checkPool bool) (accountBinding, error) {
	var b accountBinding
	path := filepath.Join(accountDir, AccountFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return b, err
	}
	if err := toml.Unmarshal(data, &b); err != nil {
		return b, fmt.Errorf("invalid %s: %w", path, err)
	}
	harness, err := NormalizeHarness(b.Harness)
	if err != nil {
		return b, fmt.Errorf("%s: %w", path, err)
	}
	b.Harness = harness
	if IsProfilelessHarness(b.Harness) {
		// Unbound harnesses ignore any legacy profile field cleanly.
		b.Profile = ""
	} else {
		if b.Profile == "" {
			return b, fmt.Errorf("%s names no profile", path)
		}
		if err := validateBoundProfile(b.Profile); err != nil {
			return b, fmt.Errorf("%s: %w", path, err)
		}
	}
	if b.Pool != "" && checkPool {
		if err := ValidatePoolName(b.Pool); err != nil {
			return b, fmt.Errorf("%s: %w", path, err)
		}
	}
	return b, nil
}

func OnlyPoolInvalid(accountDir string) bool {
	if _, err := readBinding(accountDir); err == nil {
		return false
	}
	_, err := readBindingPool(accountDir, false)
	return err == nil
}

func rebound(existing accountBinding, profileName, harness string) accountBinding {
	b := existing
	b.Profile, b.Harness = profileName, harness
	if b.Pool != "" && ValidatePoolName(b.Pool) != nil {
		b.Pool = ""
	}
	return b
}

func writeAccountBinding(accountDir string, b accountBinding) error {
	if b.Harness == HarnessClaude {
		b.Harness = ""
	}
	data, err := toml.Marshal(b)
	if err != nil {
		return err
	}
	return writeFileAtomicMode(filepath.Join(accountDir, AccountFile), data, 0o644)
}

func updateBinding(accountDir string, checkPool bool, fn func(*accountBinding)) error {
	b, err := readBindingPool(accountDir, checkPool)
	if err != nil {
		return err
	}
	fn(&b)
	return writeAccountBinding(accountDir, b)
}

func AccountProfile(accountDir string) (string, error) {
	b, err := readBinding(accountDir)
	return b.Profile, err
}

func AccountHarness(accountDir string) (string, error) {
	b, err := readBinding(accountDir)
	return b.Harness, err
}

func AccountInfo(accountDir string) (profileName, harness string, err error) {
	b, err := readBinding(accountDir)
	return b.Profile, b.Harness, err
}

func SetAccountPool(accountDir, pool string) error {
	if pool != "" {
		if err := ValidatePoolName(pool); err != nil {
			return err
		}
	}
	return updateBinding(accountDir, false, func(b *accountBinding) { b.Pool = pool })
}

func AccountMigratedFrom(accountDir string) (string, error) {
	b, err := readBinding(accountDir)
	return b.MigratedFrom, err
}

func SetAccountMigratedFrom(accountDir, key string) error {
	return updateBinding(accountDir, true, func(b *accountBinding) { b.MigratedFrom = key })
}

func ConfigDirProfile(paths *config.Paths, dir string) (profileName, account string) {
	clean := absClean(dir)
	if filepath.Dir(clean) == absClean(paths.AccountsDir()) {
		acct := filepath.Base(clean)
		prof, _ := AccountProfile(clean)
		return prof, acct
	}
	return filepath.Base(clean), ""
}

func CcpConfigDirProfile(paths *config.Paths, dir string) (profileName string, ok bool) {
	clean := absClean(dir)
	switch filepath.Dir(clean) {
	case absClean(paths.AccountsDir()):
		name, err := AccountProfile(clean)
		return name, err == nil && name != ""
	case absClean(paths.ProfilesDir):
		if name := filepath.Base(clean); name != "shared" {
			return name, true
		}
	}
	return "", false
}

func InsideCcp(paths *config.Paths, dir string) bool {
	roots := []string{
		absClean(paths.HordoDir), resolveDeepestPath(absClean(paths.HordoDir)),
		resolveDeepestPath(absClean(paths.ProfilesDir)), resolveDeepestPath(absClean(paths.AccountsDir())),
	}
	for _, d := range []string{absClean(dir), resolveDeepestPath(absClean(dir))} {
		for _, root := range roots {
			if underDir(d, root) {
				return true
			}
		}
	}
	return false
}

type Account struct {
	Name    string
	Dir     string
	Profile string
	Harness string
	Pool    string
	Err     error
}

func ReadAccount(paths *config.Paths, name string) Account {
	a := ReadAccountDir(paths.AccountDir(name))
	a.Name = name
	return a
}

func ReadAccountDir(dir string) Account {
	a := Account{Name: filepath.Base(dir), Dir: absClean(dir)}
	b, err := readBinding(a.Dir)
	if err != nil {
		a.Err = err
		return a
	}
	a.Profile, a.Harness, a.Pool = b.Profile, b.Harness, b.Pool
	return a
}

func ListAccounts(paths *config.Paths) ([]Account, error) {
	entries, err := os.ReadDir(paths.AccountsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Account
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, ReadAccount(paths, e.Name()))
		}
	}
	return out, nil
}

func filterAccounts(paths *config.Paths, match func(Account) bool) ([]Account, error) {
	all, err := ListAccounts(paths)
	if err != nil {
		return nil, err
	}
	var out []Account
	for _, a := range all {
		if a.Err == nil && match(a) {
			out = append(out, a)
		}
	}
	return out, nil
}

func AccountsBoundTo(paths *config.Paths, profileName string) ([]Account, error) {
	return filterAccounts(paths, func(a Account) bool { return a.Profile == profileName })
}

// AccountsByHarness returns all readable accounts whose harness matches target.
func AccountsByHarness(paths *config.Paths, harness string) ([]Account, error) {
	want := DefaultHarness(harness)
	return filterAccounts(paths, func(a Account) bool { return DefaultHarness(a.Harness) == want })
}

func AccountsInPool(paths *config.Paths, pool string) ([]Account, error) {
	return filterAccounts(paths, func(a Account) bool { return pool != "" && a.Pool == pool })
}

func RefreshAccounts(paths *config.Paths, profileName string) {
	if _, err := RefreshProfileAccounts(paths, profileName); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not refresh accounts of '%s': %v\n", profileName, err)
	}
}

func RefreshProfileAccounts(paths *config.Paths, profileName string) (warnings []string, err error) {
	accounts, err := AccountsBoundTo(paths, profileName)
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, a := range accounts {
		if IsProfilelessHarness(a.Harness) {
			continue
		}
		_, w, err := LinkAccount(paths, a.Name, profileName)
		warnings = append(warnings, w...)
		if err != nil {
			errs = append(errs, fmt.Errorf("account %q: %w", a.Name, err))
		}
	}
	return warnings, errors.Join(errs...)
}

func LinkAccount(paths *config.Paths, account, profileName string) (dir string, warnings []string, err error) {
	profileDir, dir, err := resolveValidAccountTarget(paths, account, profileName)
	if err != nil {
		return "", nil, err
	}
	writeBinding := false
	existing, err := readBinding(dir)
	switch {
	case IsProfilelessHarness(existing.Harness):
		return "", nil, fmt.Errorf("%s account %q is not linked to a profile; run it with 'hordo run --account %s'", existing.Harness, account, account)
	case err != nil && !errors.Is(err, os.ErrNotExist) && IsAgyAccountDir(account, dir):
		return "", nil, fmt.Errorf("agy account %q is not linked to a profile; run it with 'hordo run --account %s'", account, account)
	case err != nil && !errors.Is(err, os.ErrNotExist) && IsCodexAccountDir(dir):
		return "", nil, fmt.Errorf("codex account %q is not linked to a profile; run it with 'hordo run --account %s'", account, account)
	}
	switch {
	case err == nil && existing.Profile == profileName:
	case err == nil:
		return "", nil, &LinkedElsewhereError{Account: account, Profile: existing.Profile}
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return "", nil, err
	default:
		writeBinding = true
	}
	seed, seedWarning, err := accountSeed(paths, dir, profileDir)
	if err != nil {
		return "", nil, err
	}
	if seedWarning != "" {
		warnings = append(warnings, seedWarning)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", nil, fmt.Errorf("failed to create account folder: %w", err)
	}
	if writeBinding {
		if err := writeAccountBinding(dir, rebound(existing, profileName, HarnessClaude)); err != nil {
			return "", nil, fmt.Errorf("failed to record account binding: %w", err)
		}
	}
	w, err := linkProfileEntries(paths, dir, profileDir, profileName, seed, fmt.Sprintf("account %q", account))
	warnings = append(warnings, w...)
	if err != nil {
		return "", nil, err
	}
	return dir, warnings, nil
}

type LinkedElsewhereError struct{ Account, Profile string }

func (e *LinkedElsewhereError) Error() string {
	return fmt.Sprintf("account %q is linked to profile %q", e.Account, e.Profile)
}

func linkProfileEntries(paths *config.Paths, dir, profileDir, profileName string, seed []byte, owner string) (warnings []string, err error) {
	for _, name := range []string{claudeStateFile, claudeCredentialsFile} {
		p := filepath.Join(dir, name)
		if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink != 0 {
			if err := os.Remove(p); err != nil {
				return warnings, fmt.Errorf("failed to remove link %s: %w", p, err)
			}
			warnings = append(warnings, fmt.Sprintf("removed link %s in %s: an account keeps its own login files", name, owner))
		}
	}
	if seed != nil {
		if err := writeSeed(filepath.Join(dir, claudeStateFile), seed); err != nil {
			return warnings, err
		}
	}
	if err := pruneAccountLinks(paths, dir, profileDir); err != nil {
		return warnings, err
	}
	entries, err := os.ReadDir(profileDir)
	if err != nil {
		return warnings, fmt.Errorf("failed to read profile: %w", err)
	}
	for _, e := range entries {
		name := e.Name()
		if skipAccountEntry(name) {
			continue
		}
		target, link := filepath.Join(profileDir, name), filepath.Join(dir, name)
		info, err := os.Lstat(link)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return warnings, err
		case info.Mode()&os.ModeSymlink == 0:
			warnings = append(warnings, fmt.Sprintf("%s is a real file in %s, not a link to profile %q; left as is", name, owner, profileName))
			continue
		default:
			if cur, _ := os.Readlink(link); cur == target {
				continue
			}
			if err := os.Remove(link); err != nil {
				return warnings, err
			}
		}
		if err := os.Symlink(target, link); err != nil {
			return warnings, fmt.Errorf("failed to link %s: %w", name, err)
		}
	}
	return warnings, nil
}

func skipAccountEntry(name string) bool {
	switch name {
	case "backups", "jobs", ".config.json", AccountFile, claudeCredentialsFile:
		return true
	}
	return strings.HasPrefix(name, claudeStateFile) || strings.HasPrefix(name, "daemon") || strings.HasPrefix(name, ".ccp-") ||
		strings.HasPrefix(name, ".storage-write") || strings.HasSuffix(name, ".lock")
}

func accountSeed(paths *config.Paths, dir, profileDir string) ([]byte, string, error) {
	if info, err := os.Lstat(filepath.Join(dir, claudeStateFile)); err == nil && info.Mode()&os.ModeSymlink == 0 {
		return nil, "", nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}
	src := ProfileStatePath(paths, profileDir)
	warning := ""
	if cfg := filepath.Join(filepath.Dir(src), ".config.json"); NonEmptyConfigJSON(cfg) {
		warning = fmt.Sprintf("%s holds Claude Code state that hordo does not copy; the account is seeded from %s only", cfg, src)
	}
	data, err := os.ReadFile(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil, warning, nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("failed to read %s: %w", src, err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, "", fmt.Errorf("cannot seed account state from %s: %w", src, err)
	}
	if state == nil {
		state = map[string]json.RawMessage{}
	}
	delete(state, "oauthAccount")
	out, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return nil, "", err
	}
	return append(out, '\n'), warning, nil
}

func NonEmptyConfigJSON(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	switch strings.Join(strings.Fields(string(data)), "") {
	case "", "{}", "null":
		return false
	}
	return true
}

func writeSeed(dst string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".claude.json.ccp-seed-*")
	if err != nil {
		return fmt.Errorf("failed to seed %s: %w", dst, err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("failed to seed %s: %w", dst, err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), dst); err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("failed to seed %s: %w", dst, err)
	}
	return nil
}

func pruneAccountLinks(paths *config.Paths, dir, profileDir string) error {
	if h, err := AccountHarness(dir); err == nil && h == HarnessAgy {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	profilesDir, _ := filepath.Abs(paths.ProfilesDir)
	for _, e := range entries {
		if e.Type()&os.ModeSymlink == 0 {
			continue
		}
		link := filepath.Join(dir, e.Name())
		stale := skipAccountEntry(e.Name()) && e.Name() != AccountFile
		if !stale {
			if _, err := os.Stat(link); err != nil {
				stale = true
			} else if target, err := os.Readlink(link); err == nil && filepath.IsAbs(target) {
				parent := filepath.Dir(target)
				stale = filepath.Dir(parent) == profilesDir && parent != profileDir
			}
		}
		if stale {
			if err := os.Remove(link); err != nil {
				return fmt.Errorf("failed to remove stale link %s: %w", link, err)
			}
		}
	}
	return nil
}
