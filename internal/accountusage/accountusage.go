// Package accountusage reads how much of its plan limits each Claude account
// has used, and picks the account with the most left (ccp run --account auto).
//
// Usage comes from GET /api/oauth/usage, the endpoint Claude Code's own /usage
// screen reads. It is undocumented, so every failure (429, network, a changed
// shape, an expired token) falls back: to the usage saved at the last good
// read, then to the account used least recently. ccp only reads logins; it
// never refreshes or writes one.
package accountusage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/migration"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

const (
	// UsageFile in an account folder holds the usage of the last good read.
	UsageFile = ".ccp-usage.json"
	// LastUsedFile in an account folder is touched each time ccp starts it.
	LastUsedFile = ".ccp-last-used"
	// DefaultURL is the usage endpoint of Claude subscription logins.
	DefaultURL = "https://api.anthropic.com/api/oauth/usage"
	// DefaultProfileURL is the OAuth profile endpoint of Claude logins.
	DefaultProfileURL = "https://api.anthropic.com/api/oauth/profile"
	// FreshFor is how long a saved read is used without asking again.
	FreshFor = 5 * time.Minute

	// An account at or above these is picked only when every other one is too.
	busyFiveHour = 80
	busySevenDay = 95
	maxBody      = 256 << 10
)

// ErrNoActiveSubscription is returned by Pick when logged-in accounts exist
// but every one of them has an ended or inactive subscription.
var ErrNoActiveSubscription = errors.New("no account has an active subscription")

// Window is one usage limit: the percent used and when it resets.
type Window struct {
	Utilization float64   `json:"utilization"`
	ResetsAt    time.Time `json:"resets_at,omitzero"`
}

func (w *Window) hasReset(now time.Time) bool {
	return w != nil && !w.ResetsAt.IsZero() && !now.Before(w.ResetsAt)
}

// At returns the percent used at now: 0 once the window has reset.
func (w *Window) At(now time.Time) (float64, bool) {
	if w == nil {
		return 0, false
	}
	if w.hasReset(now) {
		return 0, true
	}
	return w.Utilization, true
}

// Snapshot is one read of an account's usage. A plan without a 5-hour
// window has FiveHour nil.
type Snapshot struct {
	FetchedAt time.Time `json:"fetched_at"`
	FiveHour  *Window   `json:"five_hour,omitempty"`
	SevenDay  *Window   `json:"seven_day,omitempty"`
	// Scoped are weekly limits of one model (such as Fable), shown in status
	// but not ranked: whether they matter depends on the model a session uses.
	Scoped []Scoped `json:"scoped,omitempty"`
}

// HasReset reports whether either tracked window in s has passed its reset time.
func (s *Snapshot) HasReset(now time.Time) bool {
	return s != nil && (s.FiveHour.hasReset(now) || s.SevenDay.hasReset(now))
}

// Scoped is a weekly limit of one model.
type Scoped struct {
	Name string `json:"name"`
	Window
}

// Status is what ccp knows about one account.
type Status struct {
	Name, Profile, Harness, Dir string
	Pool                        string // "" when none
	Email                       string
	LoggedIn                    bool
	SubscriptionStatus          string    // e.g. "active", "past_due", "free", "" when unknown
	Usage                       *Snapshot // nil: never read
	Live                        bool      // Usage was read just now
	UsageFailed                 bool      // Latest usage read failed or token was expired
	Note                        string    // why Usage is not live or account is skipped
	LastUsed                    time.Time // zero: never started by ccp
}

// SubscriptionInactive reports whether a subscription status means the plan
// has ended or cannot run included inference. Unknown and empty statuses fail
// open (return false).
func SubscriptionInactive(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "past_due", "canceled", "cancelled", "unpaid",
		"incomplete", "incomplete_expired", "paused",
		"expired", "inactive", "ended", "revoked",
		"none", "free":
		return true
	default:
		return false
	}
}

// SubscriptionEnded reports whether this account's subscription is inactive.
func (s Status) SubscriptionEnded() bool {
	return SubscriptionInactive(s.SubscriptionStatus)
}

func subscriptionNote(status string) string {
	st := strings.ToLower(strings.TrimSpace(status))
	if st == "free" {
		return "no active subscription (free); skipped by auto"
	}
	return fmt.Sprintf("subscription %s; skipped by auto", st)
}

// Other login kinds shown read-only in `ccp account`.
const (
	OtherKindClaudeGlobal  = "claude global"
	OtherKindClaudeProfile = "claude profile"
)

// NoAgyUsage is the note of a signed-in agy account: ccp reads no agy usage
// (Google does not support 'agy -p /usage' from outside clients on consumer
// plans), so --account auto picks agy accounts by least recent use.
const NoAgyUsage = "no usage read for agy; picked by least recent use"

// OtherLogin is an unmanaged Claude Code login outside ~/.ccp/accounts.
// It is shown read-only in `ccp account` and is never picked by --account auto.
type OtherLogin struct {
	Kind               string
	Where              string
	CacheKey           string
	Harness            string
	Profile            string
	Email              string
	SubscriptionStatus string
	Usage              *Snapshot
	Live               bool
	Note               string
}

// Reader reads account logins and their usage.
type Reader struct {
	Store      migration.CredentialStore
	GOOS       string
	URL        string
	ProfileURL string
	HTTP       *http.Client
	UserAgent  string
	Now        func() time.Time
	FreshFor   time.Duration
	// HomeDir locates agy account tokens (the sign-in check); "" means the
	// user's home.
	HomeDir string
}

// NewReader returns a reader for this machine's credential store.
func NewReader(version string) (*Reader, error) {
	store, err := migration.NewCredentialStore(runtime.GOOS)
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	return &Reader{
		Store:      store,
		GOOS:       runtime.GOOS,
		URL:        DefaultURL,
		ProfileURL: DefaultProfileURL,
		HTTP: &http.Client{
			Timeout: 5 * time.Second,
			// The token must never follow a redirect to another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		UserAgent: "ccp/" + version,
		Now:       time.Now,
		FreshFor:  FreshFor,
		HomeDir:   home,
	}, nil
}

// Read returns the status of each account, in the given order. Accounts whose
// saved usage is older than FreshFor are read again, in parallel.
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
	t := usageTarget{
		usage:       &s.Usage,
		live:        &s.Live,
		note:        &s.Note,
		sub:         &s.SubscriptionStatus,
		usageFailed: &s.UsageFailed,
	}
	cachePath := filepath.Join(s.Dir, UsageFile)
	if profile.DefaultHarness(s.Harness) == profile.HarnessAgy {
		// No usage: an old .ccp-usage.json is ignored, never shown as live.
		r.readAgy(s)
		return
	}
	email, loggedIn, _ := r.readClaudeLogin(migration.LoginKey(r.GOOS, s.Dir), s.Dir, cachePath, t)
	s.Email = email
	s.LoggedIn = loggedIn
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
		go func() {
			defer wg.Done()
			snap, usageErr = r.fetch(login.AccessToken)
		}()
		go func() {
			defer wg.Done()
			subStatus, profileErr = r.fetchProfile(login.AccessToken, now)
		}()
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
			saved.SubscriptionStatus = subStatus
			saved.ProfileFetchedAt = now
			saved.ProfileTriedAt = now
			saved.ProfileError = ""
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

// readAgy tells whether an agy account is signed in, without running agy:
// the file-mode token exists and is not empty (it is never read). agy usage is
// not read at all.
func (r *Reader) readAgy(s *Status) {
	home, err := r.homeDir()
	if err != nil {
		s.Note = fmt.Sprintf("cannot find home directory: %v", err)
		return
	}
	// Logged in iff the file-mode token exists and is non-empty; never read it.
	tokenPath := profile.AgyTokenPathIn(home, s.Name)
	info, err := os.Stat(tokenPath)
	if errors.Is(err, os.ErrNotExist) || (err == nil && (info.IsDir() || info.Size() == 0)) {
		s.Note = "not logged in"
		return
	}
	if err != nil {
		s.Note = fmt.Sprintf("cannot check login: %v", err)
		return
	}
	s.LoggedIn = true
	s.Note = NoAgyUsage
}

// ReadOtherLogins returns unmanaged Claude Code logins that exist
// outside ~/.ccp/accounts, caching usage in ~/.ccp/state/usage/<key>.json.
func (r *Reader) ReadOtherLogins(paths *config.Paths) []OtherLogin {
	cacheDir := filepath.Join(paths.CcpDir, "state", "usage")

	type probe func() *OtherLogin
	var probes []probe

	// 1. Claude global (plain claude).
	globalCredKey := filepath.Join(paths.GlobalClaudeDir, ".credentials.json")
	if r.GOOS == "darwin" {
		globalCredKey = migration.KeychainServiceFor("", true)
	}
	globalStateDir := filepath.Dir(paths.GlobalClaudeDir)
	probes = append(probes, func() *OtherLogin {
		out := OtherLogin{
			Kind:     OtherKindClaudeGlobal,
			Where:    "~/.claude",
			CacheKey: "claude-global",
			Harness:  profile.HarnessClaude,
		}
		t := usageTarget{usage: &out.Usage, live: &out.Live, note: &out.Note, sub: &out.SubscriptionStatus}
		email, loggedIn, err := r.readClaudeLogin(globalCredKey, globalStateDir, filepath.Join(cacheDir, out.CacheKey+".json"), t)
		if err != nil || !loggedIn {
			return nil
		}
		out.Email = email
		return &out
	})

	// 2. Claude profile logins (each profile dir P except "shared").
	if entries, err := os.ReadDir(paths.ProfilesDir); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if name == "shared" {
				continue
			}
			pDir := paths.ProfileDir(name)
			info, err := os.Stat(pDir)
			if err != nil || !info.IsDir() {
				continue
			}
			absDir := absCleanPath(pDir)
			if r.GOOS != "darwin" && sameResolvedDir(paths.GlobalClaudeDir, absDir) {
				// Off macOS, ~/.claude/.credentials.json and <profile>/.credentials.json
				// name the same file when ~/.claude links to this profile.
				continue
			}
			credKey := migration.LoginKey(r.GOOS, absDir)
			probes = append(probes, func() *OtherLogin {
				out := OtherLogin{
					Kind:     OtherKindClaudeProfile,
					Where:    "profile " + name,
					CacheKey: "claude-profile-" + name,
					Harness:  profile.HarnessClaude,
					Profile:  name,
				}
				t := usageTarget{usage: &out.Usage, live: &out.Live, note: &out.Note, sub: &out.SubscriptionStatus}
				email, loggedIn, err := r.readClaudeLogin(credKey, absDir, filepath.Join(cacheDir, out.CacheKey+".json"), t)
				if err != nil || !loggedIn {
					return nil
				}
				out.Email = email
				return &out
			})
		}
	}

	results := make([]*OtherLogin, len(probes))
	var wg sync.WaitGroup
	for i, fn := range probes {
		wg.Add(1)
		go func(idx int, run probe) {
			defer wg.Done()
			results[idx] = run()
		}(i, fn)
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

// fetchJSON performs an authenticated OAuth GET request without leaking the
// token or response body in errors.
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

// fetchProfile reads subscription status from /api/oauth/profile. Errors never
// quote the token or the response body.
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
	if err := json.Unmarshal(body, &api); err != nil {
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

// fetch reads usage with an access token. Errors never quote the token or the
// response body.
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
	if err := json.Unmarshal(body, &api); err != nil {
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

// usageFile is UsageFile: the last good read, and the last try when it failed.
type usageFile struct {
	Last               *Snapshot `json:"last,omitempty"`
	TriedAt            time.Time `json:"tried_at,omitzero"`
	Error              string    `json:"error,omitempty"`
	SubscriptionStatus string    `json:"subscription_status,omitempty"`
	ProfileFetchedAt   time.Time `json:"profile_fetched_at,omitzero"`
	ProfileTriedAt     time.Time `json:"profile_tried_at,omitzero"`
	ProfileError       string    `json:"profile_error,omitempty"`
}

func loadUsageFile(dir string) usageFile {
	return loadUsageFileAt(filepath.Join(dir, UsageFile))
}

func loadUsageFileAt(path string) usageFile {
	var f usageFile
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &f) != nil {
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

// accountEmail returns the email of the login Claude Code recorded in the
// account's .claude.json, or "".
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

// Touch records that ccp started the account in dir now.
func Touch(dir string, now time.Time) error {
	path := filepath.Join(dir, LastUsedFile)
	if err := os.WriteFile(path, []byte(now.UTC().Format(time.RFC3339)+"\n"), 0644); err != nil {
		return err
	}
	return os.Chtimes(path, now, now)
}

// Pick returns the logged-in account with the most limit left, and a short
// reason. Accounts are ranked:
//  1. usage known, under 80% of the 5-hour and 95% of the 7-day limit, lowest 5-hour use first;
//  2. usage unknown (never read, or the read failed with nothing saved);
//  3. usage known and above those marks, lowest first;
//  4. a limit used up.
//
// Ties go to the account ccp started least recently, so with no usage data at
// all the pick rotates.
func Pick(statuses []Status, now time.Time) (Status, string, error) {
	var pool []Status
	var ended []string
	for _, s := range statuses {
		if !s.LoggedIn {
			continue
		}
		if s.SubscriptionEnded() {
			st := strings.ToLower(strings.TrimSpace(s.SubscriptionStatus))
			ended = append(ended, fmt.Sprintf("%s (%s)", s.Name, st))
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
		five, week float64
	}
	rs := make([]ranked, len(pool))
	for i, s := range pool {
		r := ranked{s: s, tier: 1}
		if s.Usage != nil && !(s.UsageFailed && s.Usage.HasReset(now)) {
			five, okF := s.Usage.FiveHour.At(now)
			week, okW := s.Usage.SevenDay.At(now)
			if okF || okW {
				r.five, r.week = five, week
				switch {
				case five >= 100 || week >= 100:
					r.tier = 3
				case five >= busyFiveHour || week >= busySevenDay:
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
			if fa, fb := int(a.five), int(b.five); fa != fb {
				return fa < fb
			}
			if wa, wb := int(a.week), int(b.week); wa != wb {
				return wa < wb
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
	reason := Describe(best.s.Usage, now)
	if !best.s.Live {
		reason += ", as of " + Ago(now, best.s.Usage.FetchedAt)
	}
	if best.tier == 3 {
		reason += "; every account has used up a limit"
	}
	return best.s, reason, nil
}

// Describe formats the ranked limits of a read: "5h 12%, 7d 40%", leaving
// out a window the plan does not report.
func Describe(s *Snapshot, now time.Time) string {
	var parts []string
	if v, ok := s.FiveHour.At(now); ok {
		parts = append(parts, fmt.Sprintf("5h %.0f%%", v))
	}
	if v, ok := s.SevenDay.At(now); ok {
		parts = append(parts, fmt.Sprintf("7d %.0f%%", v))
	}
	return strings.Join(parts, ", ")
}

// Ago formats how long before now t was, coarsely ("3m ago").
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
