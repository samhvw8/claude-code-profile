// Package accountusage reads plan usage for Claude accounts and picks the account
// with the most limit left (ccp run --account auto).
package accountusage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/migration"
	"github.com/samhvw8/harness-ordo/internal/profile"
)

const (
	UsageFile         = ".ccp-usage.json"
	LastUsedFile      = ".ccp-last-used"
	DefaultURL        = "https://api.anthropic.com/api/oauth/usage"
	DefaultProfileURL = "https://api.anthropic.com/api/oauth/profile"
	FreshFor          = 5 * time.Minute

	defaultAgyTimeout = 30 * time.Second

	busyFiveHour = 80
	busySevenDay = 95
	maxBody      = 256 << 10

	OtherKindClaudeGlobal  = "claude global"
	OtherKindClaudeProfile = "claude profile"
	OtherKindAgyPlain      = "agy plain"
	NoAgyUsage             = "no usage read for agy; picked by least recent use"
	NoCodexUsage           = "no usage read for codex; picked by least recent use"
)

var ErrNoActiveSubscription = errors.New("no account has an active subscription")

type Window struct {
	Utilization float64   `json:"utilization"`
	ResetsAt    time.Time `json:"resets_at,omitzero"`
}

func (w *Window) hasReset(now time.Time) bool {
	return w != nil && !w.ResetsAt.IsZero() && !now.Before(w.ResetsAt)
}

func (w *Window) At(now time.Time) (float64, bool) {
	if w == nil {
		return 0, false
	}
	if w.hasReset(now) {
		return 0, true
	}
	return w.Utilization, true
}

type Snapshot struct {
	FetchedAt time.Time `json:"fetched_at"`
	FiveHour  *Window   `json:"five_hour,omitempty"`
	SevenDay  *Window   `json:"seven_day,omitempty"`
	Scoped    []Scoped  `json:"scoped,omitempty"`
}

func (s *Snapshot) HasReset(now time.Time) bool {
	return s != nil && (s.FiveHour.hasReset(now) || s.SevenDay.hasReset(now))
}

type Scoped struct {
	Name string `json:"name"`
	Window
}

type Status struct {
	Name, Profile, Harness, Dir string
	Pool, Email                 string
	LoggedIn                    bool
	SubscriptionStatus          string
	Usage                       *Snapshot
	Live, UsageFailed           bool
	Note                        string
	LastUsed                    time.Time
}

func SubscriptionInactive(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "past_due", "canceled", "cancelled", "unpaid",
		"incomplete", "incomplete_expired", "paused",
		"expired", "inactive", "ended", "revoked",
		"none", "free":
		return true
	}
	return false
}

func (s Status) SubscriptionEnded() bool { return SubscriptionInactive(s.SubscriptionStatus) }

func subscriptionNote(status string) string {
	st := strings.ToLower(strings.TrimSpace(status))
	if st == "free" {
		return "no active subscription (free); skipped by auto"
	}
	return fmt.Sprintf("subscription %s; skipped by auto", st)
}

type OtherLogin struct {
	Kind, Where, CacheKey, Harness, Profile, Email, SubscriptionStatus, Note string
	Usage                                                                    *Snapshot
	Live                                                                     bool
}

// AgyRunner runs `agy <args>` in dir with env and returns stdout.
type AgyRunner func(ctx context.Context, dir string, args, env []string) ([]byte, error)

type Reader struct {
	Store      migration.CredentialStore
	Keychain   migration.KeychainInspector
	GOOS       string
	URL        string
	ProfileURL string
	HTTP       *http.Client
	UserAgent  string
	Now        func() time.Time
	FreshFor   time.Duration
	RunAgy     AgyRunner
	HomeDir    string
	AgyTimeout time.Duration
	Env        []string
}

func NewReader(version string) (*Reader, error) {
	store, err := migration.NewCredentialStore(runtime.GOOS)
	if err != nil {
		return nil, err
	}
	var kc migration.KeychainInspector
	if inspector, ok := store.(migration.KeychainInspector); ok {
		kc = inspector
	}
	home, _ := os.UserHomeDir()
	return &Reader{
		Store:      store,
		Keychain:   kc,
		GOOS:       runtime.GOOS,
		URL:        DefaultURL,
		ProfileURL: DefaultProfileURL,
		HTTP: &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		UserAgent:  "hordo/" + version,
		Now:        time.Now,
		FreshFor:   FreshFor,
		RunAgy:     defaultAgyRunner,
		HomeDir:    home,
		AgyTimeout: defaultAgyTimeout,
	}, nil
}

func (r *Reader) Read(accounts []profile.Account) []Status {
	out := make([]Status, len(accounts))
	var wg sync.WaitGroup
	for i, a := range accounts {
		out[i] = Status{Name: a.Name, Profile: a.Profile, Harness: a.Harness, Dir: a.Dir, Pool: a.Pool}
		wg.Add(1)
		go func(s *Status) {
			defer wg.Done()
			r.readOne(s)
		}(&out[i])
	}
	wg.Wait()
	return out
}

type usageTarget struct {
	usage       **Snapshot
	live        *bool
	note        *string
	sub         *string
	usageFailed *bool
}

func (r *Reader) readOne(s *Status) {
	if info, err := os.Stat(filepath.Join(s.Dir, LastUsedFile)); err == nil {
		s.LastUsed = info.ModTime()
	}
	if profile.DefaultHarness(s.Harness) == profile.HarnessAgy {
		r.readAgy(s)
		return
	}
	if profile.DefaultHarness(s.Harness) == profile.HarnessCodex {
		r.readCodex(s)
		return
	}
	t := usageTarget{usage: &s.Usage, live: &s.Live, note: &s.Note, sub: &s.SubscriptionStatus, usageFailed: &s.UsageFailed}
	s.Email, s.LoggedIn, _ = r.readClaudeLogin(migration.LoginKey(r.GOOS, s.Dir), s.Dir, filepath.Join(s.Dir, UsageFile), t)
}

func (r *Reader) readClaudeLogin(credKey, stateDir, cachePath string, t usageTarget) (email string, loggedIn bool, err error) {
	saved := loadUsageFileAt(cachePath)
	*t.usage = saved.Last
	if t.sub != nil {
		*t.sub = saved.SubscriptionStatus
	}
	email = accountEmail(stateDir)
	secret, _, found, err := r.Store.Get(credKey)
	if err != nil {
		*t.note = fmt.Sprintf("cannot read the login: %v", err)
		return email, false, err
	}
	login, ok := migration.ParseLogin(secret)
	if !found || !ok {
		*t.note = "not logged in"
		return email, false, nil
	}
	now := r.Now()
	usageCached := *t.usage != nil && now.Sub((*t.usage).FetchedAt) < r.FreshFor
	usageErrCached := saved.Error != "" && now.Sub(saved.TriedAt) < r.FreshFor
	usageFresh := usageCached || usageErrCached
	if !usageCached && usageErrCached {
		if t.usageFailed != nil {
			*t.usageFailed = true
		}
		*t.note = fmt.Sprintf("%s (%s)", saved.Error, Ago(now, saved.TriedAt))
	}
	profileFresh := r.ProfileURL == "" ||
		(!saved.ProfileFetchedAt.IsZero() && now.Sub(saved.ProfileFetchedAt) < r.FreshFor) ||
		(saved.ProfileError != "" && now.Sub(saved.ProfileTriedAt) < r.FreshFor)
	if usageFresh && profileFresh {
		if t.sub != nil && SubscriptionInactive(*t.sub) {
			*t.note = subscriptionNote(*t.sub)
		}
		return email, true, nil
	}
	if login.AccessToken == "" || login.ExpiresAt > 0 && now.UnixMilli() >= login.ExpiresAt {
		if t.usageFailed != nil {
			*t.usageFailed = true
		}
		*t.note = "token expired; Claude Code renews it when it starts"
		if t.sub != nil && SubscriptionInactive(*t.sub) {
			*t.note = subscriptionNote(*t.sub)
		}
		return email, true, nil
	}

	var (
		snap       *Snapshot
		usageErr   error
		subStatus  string
		profileErr error
	)
	switch {
	case !usageFresh && !profileFresh:
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); snap, usageErr = r.fetch(login.AccessToken) }()
		go func() { defer wg.Done(); subStatus, profileErr = r.fetchProfile(login.AccessToken, now) }()
		wg.Wait()
	case !usageFresh:
		snap, usageErr = r.fetch(login.AccessToken)
	default:
		subStatus, profileErr = r.fetchProfile(login.AccessToken, now)
	}

	if !usageFresh {
		if usageErr != nil {
			*t.note = usageErr.Error()
			saved.TriedAt, saved.Error = now, usageErr.Error()
			if t.usageFailed != nil {
				*t.usageFailed = true
			}
		} else {
			snap.FetchedAt = now
			saved.Last, saved.TriedAt, saved.Error = snap, now, ""
			*t.usage, *t.live = snap, true
			if t.usageFailed != nil {
				*t.usageFailed = false
			}
		}
	}
	if !profileFresh {
		if profileErr != nil {
			saved.ProfileTriedAt, saved.ProfileError = now, profileErr.Error()
		} else {
			saved.SubscriptionStatus, saved.ProfileFetchedAt, saved.ProfileTriedAt, saved.ProfileError = subStatus, now, now, ""
			if t.sub != nil {
				*t.sub = subStatus
			}
		}
	}
	if saveErr := saveUsageFileAt(cachePath, saved); saveErr != nil {
		if *t.note != "" {
			*t.note += fmt.Sprintf("; not saved: %v", saveErr)
		} else {
			*t.note = fmt.Sprintf("usage not saved: %v", saveErr)
		}
	}
	if t.sub != nil && SubscriptionInactive(*t.sub) {
		*t.note = subscriptionNote(*t.sub)
	}
	return email, true, nil
}

func (r *Reader) homeDir() (string, error) {
	if r.HomeDir != "" {
		return r.HomeDir, nil
	}
	return os.UserHomeDir()
}

func (r *Reader) env() []string {
	if r.Env != nil {
		return r.Env
	}
	return os.Environ()
}

func (r *Reader) keychainInspector() migration.KeychainInspector {
	if r.Keychain != nil {
		return r.Keychain
	}
	if kc, ok := r.Store.(migration.KeychainInspector); ok {
		return kc
	}
	return nil
}

func nonEmptyFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func (r *Reader) cachedUsageValid(t usageTarget, saved usageFile, now time.Time) bool {
	if *t.usage != nil && now.Sub((*t.usage).FetchedAt) < r.FreshFor {
		return true
	}
	if saved.Error != "" && now.Sub(saved.TriedAt) < r.FreshFor {
		if t.usageFailed != nil {
			*t.usageFailed = true
		}
		*t.note = fmt.Sprintf("%s (%s)", saved.Error, Ago(now, saved.TriedAt))
		return true
	}
	return false
}

func (r *Reader) saveUsageResultAt(cachePath string, t usageTarget, saved usageFile, now time.Time, snap *Snapshot, err error) {
	if err != nil {
		*t.note = err.Error()
		saved.TriedAt, saved.Error = now, err.Error()
		if t.usageFailed != nil {
			*t.usageFailed = true
		}
	} else {
		snap.FetchedAt = now
		saved.Last, saved.TriedAt, saved.Error = snap, now, ""
		*t.usage, *t.live = snap, true
		if t.usageFailed != nil {
			*t.usageFailed = false
		}
	}
	if saveErr := saveUsageFileAt(cachePath, saved); saveErr != nil {
		if *t.note != "" {
			*t.note += fmt.Sprintf("; not saved: %v", saveErr)
		} else {
			*t.note = fmt.Sprintf("usage not saved: %v", saveErr)
		}
	}
}

func (r *Reader) readAgy(s *Status) {
	home, err := r.homeDir()
	if err != nil {
		s.Note = fmt.Sprintf("cannot find home directory: %v", err)
		return
	}
	info, err := os.Stat(profile.AgyTokenPathIn(home, s.Name))
	if errors.Is(err, os.ErrNotExist) || (err == nil && (info.IsDir() || info.Size() == 0)) {
		s.Note = "not logged in"
		return
	}
	if err != nil {
		s.Note = fmt.Sprintf("cannot check login: %v", err)
		return
	}
	s.LoggedIn = true

	cachePath := filepath.Join(s.Dir, UsageFile)
	saved := loadUsageFileAt(cachePath)
	s.Usage = saved.Last
	t := usageTarget{usage: &s.Usage, live: &s.Live, note: &s.Note, usageFailed: &s.UsageFailed}
	now := r.Now()
	if r.cachedUsageValid(t, saved, now) {
		return
	}
	snap, fetchErr := r.fetchAgy(s.Name, home)
	r.saveUsageResultAt(cachePath, t, saved, now, snap, fetchErr)
}

func (r *Reader) readCodex(s *Status) {
	tokenPath := filepath.Join(s.Dir, "codex-home", "auth.json")
	info, err := os.Stat(tokenPath)
	if errors.Is(err, os.ErrNotExist) || (err == nil && (info.IsDir() || info.Size() == 0)) {
		s.Note = "not logged in"
		return
	}
	if err != nil {
		s.Note = fmt.Sprintf("cannot check login: %v", err)
		return
	}
	s.LoggedIn, s.Note = true, NoCodexUsage
}

func (r *Reader) fetchAgy(account, home string) (*Snapshot, error) {
	flagArg, envEntries := profile.AgyLaunch(account)
	args := []string{flagArg, "usage", "--json"}
	env := profile.WithEnv(r.env(), envEntries...)
	if home != "" {
		env = profile.WithEnv(env, "HOME="+home)
	}
	return r.runAgyUsage(home, args, env)
}

func (r *Reader) runAgyUsage(home string, args, env []string) (*Snapshot, error) {
	runner := r.RunAgy
	if runner == nil {
		runner = defaultAgyRunner
	}
	timeout := r.AgyTimeout
	if timeout <= 0 {
		timeout = defaultAgyTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	out, err := runner(ctx, home, args, env)
	if err != nil {
		return nil, err
	}
	return parseAgyUsage(out)
}

func defaultAgyRunner(ctx context.Context, dir string, args, env []string) ([]byte, error) {
	pathEnv := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			pathEnv = v
		}
	}
	exe, err := profile.ResolveRealBinary("agy", pathEnv)
	if err != nil {
		return nil, errors.New("agy not found on PATH; install Antigravity CLI (agy) first")
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = dir
	cmd.Env = profile.WithEnv(env, "HORDO_BYPASS=1", "CCP_BYPASS=1")
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, errors.New("agy usage timed out")
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("agy usage failed (exit %d)", exitErr.ExitCode())
		}
		return nil, fmt.Errorf("agy usage failed: %w", err)
	}
	return out, nil
}

func parseAgyUsage(data []byte) (*Snapshot, error) {
	trimmed := bytes.TrimSpace(data)
	if bytes.HasPrefix(trimmed, []byte("Error:")) {
		return nil, errors.New(strings.TrimSpace(strings.TrimPrefix(string(trimmed), "Error:")))
	}
	var resp struct {
		Status  string `json:"status"`
		Command struct {
			Data struct {
				Groups []struct {
					Name    string `json:"name"`
					Buckets []struct {
						Window            string     `json:"window"`
						RemainingFraction *float64   `json:"remaining_fraction"`
						ResetTime         *time.Time `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return nil, errors.New("agy usage output is not the expected JSON")
	}
	if resp.Status != "" && resp.Status != "SUCCESS" {
		return nil, fmt.Errorf("agy usage returned status %s", resp.Status)
	}
	snap := &Snapshot{}
	for _, g := range resp.Command.Data.Groups {
		for _, b := range g.Buckets {
			if b.RemainingFraction == nil {
				continue
			}
			used := (1 - *b.RemainingFraction) * 100
			if used < 0 {
				used = 0
			} else if used > 100 {
				used = 100
			}
			w := Window{Utilization: used}
			if b.ResetTime != nil {
				w.ResetsAt = *b.ResetTime
			}
			if g.Name == "Gemini Models" {
				switch b.Window {
				case "5h":
					snap.FiveHour = &w
				case "weekly":
					snap.SevenDay = &w
				}
			} else if b.Window == "weekly" && g.Name != "" {
				snap.Scoped = append(snap.Scoped, Scoped{Name: g.Name, Window: w})
			}
		}
	}
	if snap.FiveHour == nil && snap.SevenDay == nil {
		return nil, errors.New("agy usage response has no Gemini Models 5h or weekly limit")
	}
	return snap, nil
}

func stripCCPSshClient(env []string) (cleaned []string, realSSH bool) {
	cleaned = make([]string, 0, len(env))
	for _, entry := range env {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			cleaned = append(cleaned, entry)
			continue
		}
		switch k {
		case "SSH_CLIENT":
			if v == "ccp 0 0" || v == "hordo 0 0" {
				continue
			}
			if v != "" {
				realSSH = true
			}
		case "SSH_CONNECTION", "SSH_TTY":
			if v != "" {
				realSSH = true
			}
		}
		cleaned = append(cleaned, entry)
	}
	return cleaned, realSSH
}

func (r *Reader) ReadOtherLogins(paths *config.Paths) []OtherLogin {
	cacheDir := filepath.Join(paths.HordoDir, "state", "usage")
	type probe func() *OtherLogin
	newProbe := func(kind, where, cacheKey, prof, credKey, stateDir string) probe {
		return func() *OtherLogin {
			out := OtherLogin{Kind: kind, Where: where, CacheKey: cacheKey, Harness: profile.HarnessClaude, Profile: prof}
			t := usageTarget{usage: &out.Usage, live: &out.Live, note: &out.Note, sub: &out.SubscriptionStatus}
			email, loggedIn, err := r.readClaudeLogin(credKey, stateDir, filepath.Join(cacheDir, cacheKey+".json"), t)
			if err != nil || !loggedIn {
				return nil
			}
			out.Email = email
			return &out
		}
	}

	globalCredKey := filepath.Join(paths.GlobalClaudeDir, ".credentials.json")
	if r.GOOS == "darwin" {
		globalCredKey = migration.KeychainServiceFor("", true)
	}
	probes := []probe{newProbe(OtherKindClaudeGlobal, "~/.claude", "claude-global", "", globalCredKey, filepath.Dir(paths.GlobalClaudeDir))}

	if entries, err := os.ReadDir(paths.ProfilesDir); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if name == "shared" {
				continue
			}
			pDir := paths.ProfileDir(name)
			if info, err := os.Stat(pDir); err != nil || !info.IsDir() {
				continue
			}
			absDir := absCleanPath(pDir)
			if r.GOOS != "darwin" && sameResolvedDir(paths.GlobalClaudeDir, absDir) {
				continue
			}
			probes = append(probes, newProbe(OtherKindClaudeProfile, "profile "+name, "claude-profile-"+name, name, migration.LoginKey(r.GOOS, absDir), absDir))
		}
	}

	if r.GOOS == "darwin" {
		if inspector := r.keychainInspector(); inspector != nil {
			probes = append(probes, func() *OtherLogin {
				found, err := inspector.Exists("gemini", "antigravity")
				if err != nil || !found {
					return nil
				}
				out := OtherLogin{
					Kind:     OtherKindAgyPlain,
					Where:    "~/.gemini/antigravity-cli",
					CacheKey: "agy-global",
					Harness:  profile.HarnessAgy,
				}
				cachePath := filepath.Join(cacheDir, out.CacheKey+".json")
				saved := loadUsageFileAt(cachePath)
				out.Usage = saved.Last
				t := usageTarget{usage: &out.Usage, live: &out.Live, note: &out.Note}
				now := r.Now()
				if r.cachedUsageValid(t, saved, now) {
					return &out
				}
				home, homeErr := r.homeDir()
				if homeErr != nil {
					out.Usage = nil
					out.Note = fmt.Sprintf("cannot find home directory: %v", homeErr)
					return &out
				}
				childEnv, realSSH := stripCCPSshClient(r.env())
				if realSSH {
					tokenPath := filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token")
					if !nonEmptyFile(tokenPath) {
						out.Usage = nil
						out.Note = "SSH session without file token (~/.gemini/antigravity-cli/antigravity-oauth-token)"
						return &out
					}
				}
				if home != "" {
					childEnv = profile.WithEnv(childEnv, "HOME="+home)
				}
				snap, fetchErr := r.runAgyUsage(home, []string{"usage", "--json"}, childEnv)
				r.saveUsageResultAt(cachePath, t, saved, now, snap, fetchErr)
				return &out
			})
		}
	}

	results := make([]*OtherLogin, len(probes))
	var wg sync.WaitGroup
	for i, fn := range probes {
		wg.Add(1)
		go func(idx int, run probe) { defer wg.Done(); results[idx] = run() }(i, fn)
	}
	wg.Wait()

	var out []OtherLogin
	for _, r := range results {
		if r != nil {
			out = append(out, *r)
		}
	}
	return out
}

func absCleanPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(p)
}

func sameResolvedDir(a, b string) bool {
	if profile.SamePath(a, b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

type apiWindow struct {
	Utilization *float64   `json:"utilization"`
	ResetsAt    *time.Time `json:"resets_at"`
}

func (r *Reader) fetchJSON(rawURL, token, kind string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", r.UserAgent)
	resp, err := r.HTTP.Do(req)
	if err != nil {
		var uerr interface{ Timeout() bool }
		if errors.As(err, &uerr) && uerr.Timeout() {
			return nil, fmt.Errorf("%s request timed out", kind)
		}
		return nil, fmt.Errorf("%s request failed (network)", kind)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("%s request rate limited (HTTP 429)", kind)
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, fmt.Errorf("%s request refused the token (HTTP 401); Claude Code renews it when it starts", kind)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%s request failed (HTTP %d)", kind, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("%s response could not be read", kind)
	}
	return body, nil
}

func (r *Reader) fetchProfile(token string, now time.Time) (string, error) {
	body, err := r.fetchJSON(r.ProfileURL, token, "profile")
	if err != nil {
		return "", err
	}
	var api struct {
		Organization *struct {
			Type               string     `json:"organization_type"`
			SubscriptionStatus string     `json:"subscription_status"`
			TrialEndsAt        *time.Time `json:"claude_code_trial_ends_at"`
		} `json:"organization"`
	}
	if json.Unmarshal(body, &api) != nil {
		return "", errors.New("profile response is not the expected JSON")
	}
	if api.Organization == nil {
		return "", errors.New("profile response has no organization")
	}
	if st := strings.ToLower(strings.TrimSpace(api.Organization.SubscriptionStatus)); st != "" {
		return st, nil
	}
	if strings.ToLower(strings.TrimSpace(api.Organization.Type)) == "claude_free" {
		if api.Organization.TrialEndsAt != nil && now.Before(*api.Organization.TrialEndsAt) {
			return "trialing", nil
		}
		return "free", nil
	}
	return "", nil
}

func (r *Reader) fetch(token string) (*Snapshot, error) {
	body, err := r.fetchJSON(r.URL, token, "usage")
	if err != nil {
		return nil, err
	}
	var api struct {
		FiveHour *apiWindow `json:"five_hour"`
		SevenDay *apiWindow `json:"seven_day"`
		Limits   []struct {
			Kind     string     `json:"kind"`
			Percent  *float64   `json:"percent"`
			ResetsAt *time.Time `json:"resets_at"`
			Scope    *struct {
				Model *struct {
					DisplayName string `json:"display_name"`
				} `json:"model"`
			} `json:"scope"`
		} `json:"limits"`
	}
	if json.Unmarshal(body, &api) != nil {
		return nil, errors.New("usage response is not the expected JSON")
	}
	snap := &Snapshot{FiveHour: api.FiveHour.window(), SevenDay: api.SevenDay.window()}
	for _, l := range api.Limits {
		w := (&apiWindow{Utilization: l.Percent, ResetsAt: l.ResetsAt}).window()
		switch {
		case w == nil:
		case l.Kind == "weekly_all" && snap.SevenDay == nil:
			snap.SevenDay = w
		case l.Kind == "weekly_scoped" && l.Scope != nil && l.Scope.Model != nil && l.Scope.Model.DisplayName != "":
			snap.Scoped = append(snap.Scoped, Scoped{Name: l.Scope.Model.DisplayName, Window: *w})
		}
	}
	if snap.FiveHour == nil && snap.SevenDay == nil {
		return nil, errors.New("usage response has no five_hour or seven_day limit")
	}
	return snap, nil
}

func (w *apiWindow) window() *Window {
	if w == nil || w.Utilization == nil {
		return nil
	}
	out := &Window{Utilization: *w.Utilization}
	if w.ResetsAt != nil {
		out.ResetsAt = *w.ResetsAt
	}
	return out
}

type usageFile struct {
	Last               *Snapshot `json:"last,omitempty"`
	TriedAt            time.Time `json:"tried_at,omitzero"`
	Error              string    `json:"error,omitempty"`
	SubscriptionStatus string    `json:"subscription_status,omitempty"`
	ProfileFetchedAt   time.Time `json:"profile_fetched_at,omitzero"`
	ProfileTriedAt     time.Time `json:"profile_tried_at,omitzero"`
	ProfileError       string    `json:"profile_error,omitempty"`
}

func loadUsageFile(dir string) usageFile { return loadUsageFileAt(filepath.Join(dir, UsageFile)) }

func loadUsageFileAt(path string) usageFile {
	var f usageFile
	if data, err := os.ReadFile(path); err != nil || json.Unmarshal(data, &f) != nil {
		return usageFile{}
	}
	if f.Last != nil && f.Last.FetchedAt.IsZero() {
		f.Last = nil
	}
	return f
}

func saveUsageFile(dir string, f usageFile) error {
	return saveUsageFileAt(filepath.Join(dir, UsageFile), f)
}

func saveUsageFileAt(path string, f usageFile) error {
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func accountEmail(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, ".claude.json"))
	if err != nil {
		return ""
	}
	var state struct {
		OauthAccount *struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(data, &state) != nil || state.OauthAccount == nil {
		return ""
	}
	return state.OauthAccount.EmailAddress
}

func Touch(dir string, now time.Time) error {
	path := filepath.Join(dir, LastUsedFile)
	if err := os.WriteFile(path, []byte(now.UTC().Format(time.RFC3339)+"\n"), 0644); err != nil {
		return err
	}
	return os.Chtimes(path, now, now)
}

func Pick(statuses []Status, now time.Time) (Status, string, error) {
	var pool []Status
	var ended []string
	for _, s := range statuses {
		if !s.LoggedIn {
			continue
		}
		if s.SubscriptionEnded() {
			ended = append(ended, fmt.Sprintf("%s (%s)", s.Name, strings.ToLower(strings.TrimSpace(s.SubscriptionStatus))))
			continue
		}
		pool = append(pool, s)
	}
	if len(pool) == 0 {
		if len(ended) > 0 {
			return Status{}, "", fmt.Errorf("%w (%s)", ErrNoActiveSubscription, strings.Join(ended, ", "))
		}
		return Status{}, "", errors.New("none of these accounts is logged in")
	}

	type ranked struct {
		s          Status
		tier       int
		okF, okW   bool
		five, week float64
	}
	rs := make([]ranked, len(pool))
	for i, s := range pool {
		r := ranked{s: s, tier: 1}
		if s.Usage != nil {
			five, okF := windowAt(s.Usage.FiveHour, now, s.UsageFailed)
			week, okW := windowAt(s.Usage.SevenDay, now, s.UsageFailed)
			if okF || okW {
				r.okF, r.okW = okF, okW
				r.five, r.week = five, week
				switch {
				case (okF && five >= 100) || (okW && week >= 100):
					r.tier = 3
				case (okF && five >= busyFiveHour) || (okW && week >= busySevenDay):
					r.tier = 2
				default:
					r.tier = 0
				}
			}
		}
		rs[i] = r
	}
	sort.SliceStable(rs, func(i, j int) bool {
		a, b := rs[i], rs[j]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if a.tier != 1 {
			if a.okF != b.okF {
				return a.okF
			}
			if a.okF {
				if fa, fb := int(a.five), int(b.five); fa != fb {
					return fa < fb
				}
			}
			if a.okW != b.okW {
				return a.okW
			}
			if a.okW {
				if wa, wb := int(a.week), int(b.week); wa != wb {
					return wa < wb
				}
			}
		}
		if !a.s.LastUsed.Equal(b.s.LastUsed) {
			return a.s.LastUsed.Before(b.s.LastUsed)
		}
		return a.s.Name < b.s.Name
	})

	best := rs[0]
	if best.tier == 1 {
		return best.s, "no usage data; least recently used", nil
	}
	reason := describeFor(best.s.Usage, now, best.s.UsageFailed)
	if !best.s.Live {
		reason += ", as of " + Ago(now, best.s.Usage.FetchedAt)
	}
	if best.tier == 3 {
		reason += "; every account has used up a limit"
	}
	return best.s, reason, nil
}

func windowAt(w *Window, now time.Time, usageFailed bool) (float64, bool) {
	if w == nil {
		return 0, false
	}
	if w.hasReset(now) {
		if usageFailed {
			return 0, false
		}
		return 0, true
	}
	return w.Utilization, true
}

func describeFor(s *Snapshot, now time.Time, usageFailed bool) string {
	if s == nil {
		return ""
	}
	var parts []string
	if v, ok := windowAt(s.FiveHour, now, usageFailed); ok {
		parts = append(parts, fmt.Sprintf("5h %.0f%%", v))
	}
	if v, ok := windowAt(s.SevenDay, now, usageFailed); ok {
		parts = append(parts, fmt.Sprintf("7d %.0f%%", v))
	}
	return strings.Join(parts, ", ")
}

func Describe(s *Snapshot, now time.Time) string {
	return describeFor(s, now, false)
}

func Ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}
