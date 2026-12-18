package accountusage

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/migration"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

var now = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func snap(five, week float64, fetched time.Time) *Snapshot {
	return &Snapshot{FetchedAt: fetched, FiveHour: &Window{Utilization: five}, SevenDay: &Window{Utilization: week}}
}

func TestPick(t *testing.T) {
	old := now.Add(-2 * time.Hour)
	tests := []struct {
		name   string
		in     []Status
		want   string
		reason string
	}{
		{"lowest 5h wins", []Status{
			{Name: "a", LoggedIn: true, Live: true, Usage: snap(60, 10, now)},
			{Name: "b", LoggedIn: true, Live: true, Usage: snap(20, 90, now)},
		}, "b", "5h 20%, 7d 90%"},
		{"7d breaks a 5h tie", []Status{
			{Name: "a", LoggedIn: true, Live: true, Usage: snap(20, 50, now)},
			{Name: "b", LoggedIn: true, Live: true, Usage: snap(20, 30, now)},
		}, "b", ""},
		{"unknown beats busy", []Status{
			{Name: "busy", LoggedIn: true, Live: true, Usage: snap(85, 10, now)},
			{Name: "unknown", LoggedIn: true},
		}, "unknown", "no usage data; least recently used"},
		{"known and free beats unknown", []Status{
			{Name: "unknown", LoggedIn: true},
			{Name: "free", LoggedIn: true, Live: true, Usage: snap(40, 10, now)},
		}, "free", ""},
		{"busy beats used up", []Status{
			{Name: "out", LoggedIn: true, Live: true, Usage: snap(100, 10, now)},
			{Name: "busy", LoggedIn: true, Live: true, Usage: snap(90, 96, now)},
		}, "busy", ""},
		{"no data: least recently used", []Status{
			{Name: "a", LoggedIn: true, LastUsed: now.Add(-time.Minute)},
			{Name: "b", LoggedIn: true, LastUsed: now.Add(-time.Hour)},
			{Name: "c", LoggedIn: true, LastUsed: now.Add(-10 * time.Minute)},
		}, "b", "no usage data; least recently used"},
		{"never used goes first", []Status{
			{Name: "a", LoggedIn: true, LastUsed: now.Add(-time.Hour)},
			{Name: "b", LoggedIn: true},
		}, "b", ""},
		{"logged-out accounts never picked", []Status{
			{Name: "a", Usage: snap(0, 0, now)},
			{Name: "b", LoggedIn: true, Live: true, Usage: snap(99, 99, now)},
		}, "b", ""},
		{"a reset window counts as 0", []Status{
			{Name: "a", LoggedIn: true, Live: true, Usage: snap(30, 10, now)},
			{Name: "b", LoggedIn: true, Usage: &Snapshot{FetchedAt: old,
				FiveHour: &Window{Utilization: 95, ResetsAt: now.Add(-time.Minute)},
				SevenDay: &Window{Utilization: 5}}},
		}, "b", "5h 0%, 7d 5%, as of 2h ago"},
		{"all used up still picks", []Status{
			{Name: "a", LoggedIn: true, Live: true, Usage: snap(100, 100, now)},
		}, "a", "5h 100%, 7d 100%; every account has used up a limit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason, err := Pick(tt.in, now)
			if err != nil {
				t.Fatal(err)
			}
			if got.Name != tt.want {
				t.Errorf("picked %s, want %s", got.Name, tt.want)
			}
			if tt.reason != "" && reason != tt.reason {
				t.Errorf("reason %q, want %q", reason, tt.reason)
			}
		})
	}
	if _, _, err := Pick([]Status{{Name: "a"}}, now); err == nil {
		t.Error("a pool with no login must fail")
	}
}

const token = "sk-ant-oat01-SECRET"

func cred(expires time.Time) []byte {
	b, _ := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": token, "refreshToken": "r", "expiresAt": expires.UnixMilli(),
	}})
	return b
}

// setup makes one account folder holding secret as its Linux login.
func setup(t *testing.T, secret []byte) (profile.Account, *Reader, *int32, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	if secret != nil {
		os.WriteFile(filepath.Join(dir, ".credentials.json"), secret, 0600)
	}
	os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"a@example.invalid"}}`), 0600)
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("anthropic-beta") != "oauth-2025-04-20" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"five_hour":{"utilization":42.4,"resets_at":"2026-11-18T12:00:00.123+00:00"},"seven_day":{"utilization":7,"resets_at":null},"seven_day_opus":null}`))
	}))
	t.Cleanup(srv.Close)
	r := &Reader{Store: migration.FileStore{}, GOOS: "linux", URL: srv.URL, HTTP: srv.Client(),
		UserAgent: "ccp/test", Now: func() time.Time { return now }, FreshFor: FreshFor}
	return profile.Account{Name: "w1", Profile: "dev", Dir: dir}, r, &calls, srv
}

func TestReader_LiveReadIsSaved(t *testing.T) {
	a, r, calls, _ := setup(t, cred(now.Add(time.Hour)))
	s := r.Read([]profile.Account{a})[0]
	if !s.LoggedIn || !s.Live || s.Email != "a@example.invalid" || *calls != 1 {
		t.Fatalf("status %+v, calls %d", s, *calls)
	}
	if v, _ := s.Usage.FiveHour.At(now); v != 42.4 {
		t.Errorf("five hour %v", v)
	}
	if !s.Usage.FiveHour.ResetsAt.Equal(time.Date(2026, 11, 18, 12, 0, 0, 123e6, time.UTC)) {
		t.Errorf("resets_at %v", s.Usage.FiveHour.ResetsAt)
	}
	if !s.Usage.SevenDay.ResetsAt.IsZero() {
		t.Errorf("null resets_at gave %v", s.Usage.SevenDay.ResetsAt)
	}
	saved := loadUsageFile(a.Dir).Last
	if saved == nil || saved.FiveHour.Utilization != 42.4 || !saved.FetchedAt.Equal(now) {
		t.Fatalf("saved %+v", saved)
	}
	data, _ := os.ReadFile(filepath.Join(a.Dir, UsageFile))
	if strings.Contains(string(data), token) {
		t.Error("the usage file holds the token")
	}

	// Within FreshFor the saved read is used, without a request.
	s = r.Read([]profile.Account{a})[0]
	if s.Live || *calls != 1 || s.Usage == nil {
		t.Errorf("fresh read: live %v calls %d", s.Live, *calls)
	}
	// After it, a new request.
	r.Now = func() time.Time { return now.Add(6 * time.Minute) }
	if s = r.Read([]profile.Account{a})[0]; !s.Live || *calls != 2 {
		t.Errorf("stale read: live %v calls %d", s.Live, *calls)
	}
}

func TestReader_FailuresKeepSavedUsage(t *testing.T) {
	a, r, _, srv := setup(t, cred(now.Add(time.Hour)))
	saveUsageFile(a.Dir, usageFile{Last: snap(10, 20, now.Add(-time.Hour))})
	r.FreshFor = 0 // retry at once, to see each failure

	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(token)) // a body echoing the token must never reach a message
	})
	s := r.Read([]profile.Account{a})[0]
	if s.Live || s.Usage == nil || s.Usage.FiveHour.Utilization != 10 || !strings.Contains(s.Note, "429") {
		t.Errorf("429: %+v", s)
	}
	if strings.Contains(s.Note, token) {
		t.Error("note quotes the token")
	}

	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{"unexpected":1}`)) })
	if s = r.Read([]profile.Account{a})[0]; s.Live || s.Usage == nil || !strings.Contains(s.Note, "no five_hour") {
		t.Errorf("changed shape: %+v", s)
	}

	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.invalid/steal", http.StatusFound)
	})
	r.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if s = r.Read([]profile.Account{a})[0]; s.Live || !strings.Contains(s.Note, "HTTP 302") {
		t.Errorf("redirect: %+v", s)
	}
}

// The shape the endpoint returned for a team plan in November 2026: no
// 5-hour window, the week in seven_day and in limits, a model-scoped week.
const teamBody = `{"five_hour":null,"seven_day":{"utilization":96,"resets_at":"2026-11-21T18:59:59.963511+00:00","used_dollars":null},
"limits":[{"kind":"weekly_all","percent":96,"resets_at":"2026-11-21T18:59:59.963511+00:00","scope":null},
{"kind":"weekly_scoped","percent":40,"resets_at":"2026-11-21T19:00:00+00:00","scope":{"model":{"display_name":"Fable","id":null},"surface":null}}],
"extra_usage":{"utilization":null},"seven_day_opus":null}`

func TestReader_TeamPlanShape(t *testing.T) {
	a, r, _, srv := setup(t, cred(now.Add(time.Hour)))
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(teamBody)) })
	s := r.Read([]profile.Account{a})[0]
	if !s.Live || s.Usage.FiveHour != nil || s.Usage.SevenDay == nil || s.Usage.SevenDay.Utilization != 96 {
		t.Fatalf("status %+v usage %+v", s, s.Usage)
	}
	if len(s.Usage.Scoped) != 1 || s.Usage.Scoped[0].Name != "Fable" || s.Usage.Scoped[0].Utilization != 40 {
		t.Errorf("scoped %+v", s.Usage.Scoped)
	}
	if d := Describe(s.Usage, now); d != "7d 96%" {
		t.Errorf("describe %q", d)
	}
	// seven_day missing: the weekly_all limit stands in.
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"limits":[{"kind":"weekly_all","percent":12,"resets_at":null}]}`))
	})
	r.FreshFor = 0
	if s = r.Read([]profile.Account{a})[0]; s.Usage == nil || s.Usage.SevenDay == nil || s.Usage.SevenDay.Utilization != 12 {
		t.Errorf("weekly_all fallback: %+v", s)
	}
	// A busy week loses to a free one even with no 5-hour data.
	free := Status{Name: "free", LoggedIn: true, Live: true, Usage: &Snapshot{FetchedAt: now, SevenDay: &Window{Utilization: 30}}}
	busy := Status{Name: "busy", LoggedIn: true, Live: true, Usage: &Snapshot{FetchedAt: now, SevenDay: &Window{Utilization: 96}}}
	if got, reason, _ := Pick([]Status{busy, free}, now); got.Name != "free" || reason != "7d 30%" {
		t.Errorf("picked %s (%s)", got.Name, reason)
	}
}

func TestReader_ExpiredTokenIsNotSent(t *testing.T) {
	a, r, calls, _ := setup(t, cred(now.Add(-time.Minute)))
	s := r.Read([]profile.Account{a})[0]
	if !s.LoggedIn || s.Live || *calls != 0 || !strings.Contains(s.Note, "expired") {
		t.Errorf("status %+v, calls %d", s, *calls)
	}
}

func TestReader_NotLoggedIn(t *testing.T) {
	for name, secret := range map[string][]byte{
		"no file":  nil,
		"mcp only": []byte(`{"mcpOAuth":{"srv":{"accessToken":"x"}}}`),
	} {
		t.Run(name, func(t *testing.T) {
			a, r, calls, _ := setup(t, secret)
			s := r.Read([]profile.Account{a})[0]
			if s.LoggedIn || *calls != 0 || s.Note != "not logged in" {
				t.Errorf("status %+v, calls %d", s, *calls)
			}
		})
	}
}

func TestTouch(t *testing.T) {
	dir := t.TempDir()
	if err := Touch(dir, now); err != nil {
		t.Fatal(err)
	}
	r := &Reader{Store: migration.FileStore{}, GOOS: "linux", Now: func() time.Time { return now }}
	s := r.Read([]profile.Account{{Name: "a", Dir: dir}})[0]
	if !s.LastUsed.Equal(now) {
		t.Errorf("last used %v", s.LastUsed)
	}
}

func TestReader_FailedReadWaits(t *testing.T) {
	a, r, calls, srv := setup(t, cred(now.Add(time.Hour)))
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(calls, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	})
	r.Read([]profile.Account{a})
	s := r.Read([]profile.Account{a})[0]
	if *calls != 1 || !strings.Contains(s.Note, "429") || !strings.Contains(s.Note, "just now") {
		t.Errorf("second read within FreshFor: calls %d, note %q", *calls, s.Note)
	}
	r.Now = func() time.Time { return now.Add(6 * time.Minute) }
	r.Read([]profile.Account{a})
	if *calls != 2 {
		t.Errorf("after FreshFor: calls %d, want a retry", *calls)
	}
}

const agyAcctCSample = `{"conversation_id":"","status":"SUCCESS","response":"","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.6148027181625366,"reset_time":"2026-11-24T23:40:35Z"},{"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.8139199018478394,"reset_time":"2026-11-20T01:40:35Z"}]},{"name":"Claude and GPT models","buckets":[{"id":"3p-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.030352680012583733,"reset_time":"2026-11-25T03:27:02Z"},{"id":"3p-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":1,"reset_time":"2026-11-20T05:47:01Z"}]}]}}}`

func setupAgy(t *testing.T, name string, tokenContent []byte, runner AgyRunner) (profile.Account, *Reader, string) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	acctDir := filepath.Join(root, "ccp", "accounts", name)
	if err := os.MkdirAll(acctDir, 0755); err != nil {
		t.Fatal(err)
	}
	if tokenContent != nil {
		tokPath := profile.AgyTokenPathIn(home, name)
		if err := os.MkdirAll(filepath.Dir(tokPath), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tokPath, tokenContent, 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := &Reader{
		Store:      migration.FileStore{},
		GOOS:       "linux",
		Now:        func() time.Time { return now },
		FreshFor:   FreshFor,
		HomeDir:    home,
		RunAgy:     runner,
		AgyTimeout: time.Second,
	}
	return profile.Account{Name: name, Profile: "dev", Harness: profile.HarnessAgy, Dir: acctDir}, r, home
}

func TestReader_AgyNotLoggedIn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		token []byte
	}{
		{"missing token file", nil},
		{"empty token file", []byte{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int32
			a, r, _ := setupAgy(t, "agy1", tc.token, func(context.Context, string, []string, []string) ([]byte, error) {
				atomic.AddInt32(&calls, 1)
				return []byte(agyAcctCSample), nil
			})
			s := r.Read([]profile.Account{a})[0]
			if s.LoggedIn || calls != 0 || s.Note != "not logged in" {
				t.Errorf("status %+v, calls %d", s, calls)
			}
		})
	}
}

func TestReader_AgySampleAcctCAndCaching(t *testing.T) {
	var calls int32
	var gotDir string
	var gotArgs, gotEnv []string
	a, r, home := setupAgy(t, "acctC", []byte("secret-never-read"), func(_ context.Context, dir string, args, env []string) ([]byte, error) {
		atomic.AddInt32(&calls, 1)
		gotDir, gotArgs, gotEnv = dir, args, env
		return []byte(agyAcctCSample), nil
	})
	tokPath := profile.AgyTokenPathIn(home, "acctC")
	if err := os.Chmod(tokPath, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(tokPath, 0600) })

	s := r.Read([]profile.Account{a})[0]
	if !s.LoggedIn || !s.Live || s.Email != "" || s.Harness != profile.HarnessAgy || calls != 1 {
		t.Fatalf("status %+v, calls %d", s, calls)
	}
	if gotDir != home {
		t.Errorf("cwd = %q, want home %q", gotDir, home)
	}
	wantArgs := []string{"--app_data_dir=antigravity-cli-ccp-acctC", "usage", "--json"}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Errorf("args = %v, want %v", gotArgs, wantArgs)
	}
	if !slices.Contains(gotEnv, "SSH_CLIENT=ccp 0 0") || !slices.Contains(gotEnv, profile.AgyForceFileTokenEnv+"=1") {
		t.Errorf("env lacks SSH_CLIENT or %s: %v", profile.AgyForceFileTokenEnv, gotEnv)
	}
	if v, ok := s.Usage.SevenDay.At(now); !ok || math.Abs(v-38.519728) > 0.01 {
		t.Errorf("acctC 7d = %v (%v), want ~38.52", v, ok)
	}
	if v, ok := s.Usage.FiveHour.At(now); !ok || math.Abs(v-18.608010) > 0.01 {
		t.Errorf("acctC 5h = %v (%v), want ~18.61", v, ok)
	}
	if len(s.Usage.Scoped) != 1 || s.Usage.Scoped[0].Name != "Claude and GPT models" || math.Abs(s.Usage.Scoped[0].Utilization-96.964732) > 0.01 {
		t.Errorf("scoped = %+v", s.Usage.Scoped)
	}

	// Second read within 5 minutes reuses cache without invoking agy.
	s = r.Read([]profile.Account{a})[0]
	if s.Live || calls != 1 || s.Usage == nil {
		t.Errorf("cached read: live=%v calls=%d usage=%v", s.Live, calls, s.Usage)
	}

	// Signed-out plain error line surfaces cleanly.
	if _, err := parseAgyUsage([]byte("Error: Please sign in to view account usage.\n")); err == nil || !strings.Contains(err.Error(), "Please sign in") {
		t.Errorf("parseAgyUsage signed out error = %v", err)
	}
}

// With no agy usage, Pick takes the signed-in agy account ccp started least
// recently.
func TestPick_AgyAccountsByLeastRecentUse(t *testing.T) {
	statuses := []Status{
		{Name: "agy-recent", Harness: profile.HarnessAgy, LoggedIn: true, LastUsed: now.Add(-time.Minute)},
		{Name: "agy-old", Harness: profile.HarnessAgy, LoggedIn: true, LastUsed: now.Add(-time.Hour)},
		{Name: "agy-out", Harness: profile.HarnessAgy, LoggedIn: false},
	}
	picked, _, err := Pick(statuses, now)
	if err != nil || picked.Name != "agy-old" {
		t.Errorf("picked = %+v, err = %v", picked, err)
	}
	if _, _, err := Pick(statuses[2:], now); err == nil {
		t.Error("picked an agy account that is not signed in")
	}
}

func TestReader_CodexSignInAndLRU(t *testing.T) {
	base := t.TempDir()
	mk := func(name string, auth []byte) profile.Account {
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Join(dir, "codex-home"), 0o700); err != nil {
			t.Fatal(err)
		}
		if auth != nil {
			if err := os.WriteFile(filepath.Join(dir, "codex-home", "auth.json"), auth, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return profile.Account{Name: name, Profile: "dev", Harness: profile.HarnessCodex, Dir: dir}
	}
	in := mk("cx-in", []byte(`{"auth_mode":"apikey"}`))
	empty := mk("cx-empty", []byte{})
	out := mk("cx-out", nil)
	r := &Reader{Store: migration.FileStore{}, GOOS: "linux", Now: func() time.Time { return now }, FreshFor: FreshFor}
	got := r.Read([]profile.Account{in, empty, out})
	if !got[0].LoggedIn || got[0].Note != NoCodexUsage {
		t.Errorf("codex logged-in status = %+v", got[0])
	}
	for _, s := range got[1:] {
		if s.LoggedIn || s.Note != "not logged in" {
			t.Errorf("codex logged-out %s = %+v", s.Name, s)
		}
	}
}

type fakeCredKeychain struct {
	mu       sync.Mutex
	secrets  map[string][]byte
	services map[[2]string]bool
	existsFn func(service, acct string) (bool, error)
}

func (f *fakeCredKeychain) Get(key string) ([]byte, string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.secrets[key]
	return v, "", ok, nil
}

func (f *fakeCredKeychain) Set(string, string, []byte) error      { return nil }
func (f *fakeCredKeychain) Delete(string, string) (string, error) { return "", nil }

func (f *fakeCredKeychain) Exists(service, acct string) (bool, error) {
	if f.existsFn != nil {
		return f.existsFn(service, acct)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.services[[2]string{service, acct}], nil
}

func (f *fakeCredKeychain) ListServices(string) ([]string, error) { return nil, nil }

func otherTestPaths(t *testing.T) (*config.Paths, string) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	ccpDir := filepath.Join(root, "ccp")
	os.MkdirAll(home, 0755)
	paths := &config.Paths{
		CcpDir:          ccpDir,
		ClaudeDir:       filepath.Join(home, ".claude"),
		GlobalClaudeDir: filepath.Join(home, ".claude"),
		HubDir:          filepath.Join(ccpDir, "hub"),
		ProfilesDir:     filepath.Join(ccpDir, "profiles"),
		SharedDir:       filepath.Join(ccpDir, "profiles", "shared"),
		StoreDir:        filepath.Join(ccpDir, "store"),
	}
	os.MkdirAll(paths.HubDir, 0755)
	os.MkdirAll(paths.SharedDir, 0755)
	return paths, home
}

func TestReader_ReadOtherLogins_ClaudeDarwinAndCache(t *testing.T) {
	paths, home := otherTestPaths(t)
	defDir := paths.ProfileDir("default")
	gtDir := paths.ProfileDir("companyA")
	emptyDir := paths.ProfileDir("empty")
	for _, d := range []string{defDir, gtDir, emptyDir} {
		os.MkdirAll(d, 0755)
	}
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"global@example.invalid"}}`), 0600)
	os.WriteFile(filepath.Join(defDir, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"default@example.invalid"}}`), 0600)

	absDef, _ := filepath.Abs(defDir)
	absGt, _ := filepath.Abs(gtDir)
	store := &fakeCredKeychain{
		secrets: map[string][]byte{
			migration.KeychainServiceFor("", true):               cred(now.Add(time.Hour)),
			migration.LoginKey("darwin", filepath.Clean(absDef)): cred(now.Add(time.Hour)),
			migration.LoginKey("darwin", filepath.Clean(absGt)):  []byte(`{"mcpOAuth":{"s":{"accessToken":"x"}}}`),
		},
	}

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Write([]byte(`{"five_hour":{"utilization":15},"seven_day":{"utilization":40}}`))
	}))
	t.Cleanup(srv.Close)

	cur := now
	r := &Reader{
		Store:     store,
		GOOS:      "darwin",
		URL:       srv.URL,
		HTTP:      srv.Client(),
		UserAgent: "ccp/test",
		Now:       func() time.Time { return cur },
		FreshFor:  FreshFor,
		HomeDir:   home,
	}

	got := r.ReadOtherLogins(paths)
	if len(got) != 2 {
		t.Fatalf("got %d other logins, want 2: %+v", len(got), got)
	}
	if got[0].Kind != OtherKindClaudeGlobal || got[0].Email != "global@example.invalid" || !got[0].Live {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[1].Kind != OtherKindClaudeProfile || got[1].Profile != "default" || got[1].Email != "default@example.invalid" || !got[1].Live {
		t.Errorf("got[1] = %+v", got[1])
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Errorf("HTTP calls = %d, want 2", calls)
	}

	// Cache files live in ~/.ccp/state/usage/<key>.json (0600), never in profile folders.
	for _, key := range []string{"claude-global", "claude-profile-default"} {
		p := filepath.Join(paths.CcpDir, "state", "usage", key+".json")
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("missing cache %s: %v", p, err)
		}
		if info.Mode().Perm() != 0600 {
			t.Errorf("%s mode = %o, want 0600", p, info.Mode().Perm())
		}
	}
	if _, err := os.Stat(filepath.Join(defDir, UsageFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("wrote usage file inside profile dir: %v", err)
	}

	// Within 5m fresh window, no extra HTTP requests are made.
	got = r.ReadOtherLogins(paths)
	if atomic.LoadInt32(&calls) != 2 || got[0].Live || got[1].Live {
		t.Errorf("fresh cache failed: calls=%d got=%+v", calls, got)
	}

	// After 5m, a 429 is cached for FreshFor as well.
	cur = cur.Add(6 * time.Minute)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	})
	got = r.ReadOtherLogins(paths)
	if atomic.LoadInt32(&calls) != 4 || !strings.Contains(got[0].Note, "429") {
		t.Errorf("429 refresh: calls=%d got=%+v", calls, got)
	}
	got = r.ReadOtherLogins(paths)
	if atomic.LoadInt32(&calls) != 4 || !strings.Contains(got[0].Note, "429") {
		t.Errorf("cached failure retried early: calls=%d got=%+v", calls, got)
	}
}

func TestReader_ReadOtherLogins_LinuxDeduplicatesGlobalSymlink(t *testing.T) {
	paths, home := otherTestPaths(t)
	defDir := paths.ProfileDir("default")
	workDir := paths.ProfileDir("work")
	os.MkdirAll(defDir, 0755)
	os.MkdirAll(workDir, 0755)
	if err := os.Symlink(defDir, paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(defDir, ".credentials.json"), cred(now.Add(-time.Minute)), 0600)
	os.WriteFile(filepath.Join(workDir, ".credentials.json"), cred(now.Add(-time.Minute)), 0600)
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"g@example.invalid"}}`), 0600)
	os.WriteFile(filepath.Join(workDir, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"w@example.invalid"}}`), 0600)

	r := &Reader{
		Store:    migration.FileStore{},
		GOOS:     "linux",
		Now:      func() time.Time { return now },
		FreshFor: FreshFor,
		HomeDir:  home,
	}
	got := r.ReadOtherLogins(paths)
	if len(got) != 2 {
		t.Fatalf("got %d logins, want 2 (global + work, no duplicate default): %+v", len(got), got)
	}
	if got[0].Kind != OtherKindClaudeGlobal || got[1].Profile != "work" {
		t.Errorf("got = %+v", got)
	}
}

func TestReader_ReadOtherLogins_AgyPlain(t *testing.T) {
	paths, home := otherTestPaths(t)
	store := &fakeCredKeychain{secrets: map[string][]byte{}, services: map[[2]string]bool{{"gemini", "antigravity"}: true}}
	var calls int32
	var gotArgs, gotEnv []string
	r := &Reader{
		Store:      store,
		Keychain:   store,
		GOOS:       "darwin",
		Now:        func() time.Time { return now },
		FreshFor:   FreshFor,
		HomeDir:    home,
		AgyTimeout: time.Second,
		Env:        []string{"PATH=/usr/bin", "SSH_CLIENT=ccp 0 0"},
		RunAgy: func(_ context.Context, _ string, args, env []string) ([]byte, error) {
			atomic.AddInt32(&calls, 1)
			gotArgs, gotEnv = args, env
			return []byte(agyAcctCSample), nil
		},
	}
	got := r.ReadOtherLogins(paths)
	if len(got) != 1 || got[0].Kind != OtherKindAgyPlain || !got[0].Live || got[0].Usage == nil || calls != 1 {
		t.Fatalf("other logins = %+v, calls = %d", got, calls)
	}
	if !slices.Equal(gotArgs, []string{"usage", "--json"}) {
		t.Errorf("args = %v, want [usage --json]", gotArgs)
	}
	if slices.Contains(gotEnv, "SSH_CLIENT=ccp 0 0") {
		t.Errorf("ccp SSH_CLIENT marker should be stripped: %v", gotEnv)
	}
}

func TestPick_SubscriptionEndedExcluded(t *testing.T) {
	tests := []struct {
		name    string
		in      []Status
		want    string
		wantErr error
	}{
		{
			name: "active beats past_due with 0% usage",
			in: []Status{
				{Name: "gt3", LoggedIn: true, SubscriptionStatus: "past_due", Usage: snap(0, 0, now)},
				{Name: "gt2", LoggedIn: true, SubscriptionStatus: "active", Live: true, Usage: snap(50, 22, now)},
			},
			want: "gt2",
		},
		{
			name: "active at 100% beats canceled at 0%",
			in: []Status{
				{Name: "ended", LoggedIn: true, SubscriptionStatus: "canceled", Usage: snap(0, 0, now)},
				{Name: "busy", LoggedIn: true, SubscriptionStatus: "active", Live: true, Usage: snap(100, 100, now)},
			},
			want: "busy",
		},
		{
			name: "free and unpaid excluded",
			in: []Status{
				{Name: "a", LoggedIn: true, SubscriptionStatus: "free", Usage: snap(0, 0, now)},
				{Name: "b", LoggedIn: true, SubscriptionStatus: "unpaid", Usage: snap(0, 0, now)},
				{Name: "c", LoggedIn: true, SubscriptionStatus: "trialing", Live: true, Usage: snap(40, 10, now)},
			},
			want: "c",
		},
		{
			name: "all ended returns ErrNoActiveSubscription",
			in: []Status{
				{Name: "gt3", LoggedIn: true, SubscriptionStatus: "past_due"},
				{Name: "gt4", LoggedIn: true, SubscriptionStatus: "canceled"},
			},
			wantErr: ErrNoActiveSubscription,
		},
		{
			name: "mixed logged-out and ended returns ErrNoActiveSubscription",
			in: []Status{
				{Name: "gt1", LoggedIn: false},
				{Name: "gt3", LoggedIn: true, SubscriptionStatus: "past_due"},
			},
			wantErr: ErrNoActiveSubscription,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := Pick(tt.in, now)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				if !strings.Contains(err.Error(), "gt3 (past_due)") {
					t.Errorf("err = %q, want account+status", err.Error())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Name != tt.want {
				t.Errorf("picked %s, want %s", got.Name, tt.want)
			}
		})
	}
}

func TestPick_FailedUsageWithResetWindowDoesNotBeatLive(t *testing.T) {
	old := now.Add(-45 * time.Hour)
	failedReset := Status{
		Name:        "gt3",
		LoggedIn:    true,
		UsageFailed: true,
		Usage: &Snapshot{
			FetchedAt: old,
			SevenDay:  &Window{Utilization: 61, ResetsAt: now.Add(-7 * time.Hour)},
		},
	}
	liveBusy := Status{
		Name:     "gt2",
		LoggedIn: true,
		Live:     true,
		Usage:    snap(47, 22, now),
	}
	got, _, err := Pick([]Status{failedReset, liveBusy}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "gt2" {
		t.Errorf("picked %s, want gt2 (failed reset snapshot must not become Tier 0 at 0%%)", got.Name)
	}

	// Failed usage whose window has NOT reset yet still uses its cached utilization.
	failedSameWindow := Status{
		Name:        "cached",
		LoggedIn:    true,
		UsageFailed: true,
		Usage: &Snapshot{
			FetchedAt: now.Add(-10 * time.Minute),
			FiveHour:  &Window{Utilization: 10, ResetsAt: now.Add(2 * time.Hour)},
			SevenDay:  &Window{Utilization: 5, ResetsAt: now.Add(48 * time.Hour)},
		},
	}
	got, _, err = Pick([]Status{liveBusy, failedSameWindow}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "cached" {
		t.Errorf("picked %s, want cached when window has not reset", got.Name)
	}
}

func TestSubscriptionInactive_Table(t *testing.T) {
	inactive := []string{
		"past_due", "PAST_DUE", " canceled ", "cancelled", "unpaid",
		"incomplete", "incomplete_expired", "paused", "expired",
		"inactive", "ended", "revoked", "none", "free",
	}
	for _, st := range inactive {
		if !SubscriptionInactive(st) {
			t.Errorf("SubscriptionInactive(%q) = false, want true", st)
		}
	}
	usable := []string{"", "active", "ACTIVE", "trialing", "enterprise_custom", "future_status"}
	for _, st := range usable {
		if SubscriptionInactive(st) {
			t.Errorf("SubscriptionInactive(%q) = true, want false", st)
		}
	}
}

func TestReader_ProfileSubscriptionStatus(t *testing.T) {
	t.Run("past_due with 429 usage caches and recovers when reactivated", func(t *testing.T) {
		a, r, usageCalls, usageSrv := setup(t, cred(now.Add(time.Hour)))
		usageSrv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			atomic.AddInt32(usageCalls, 1)
			w.WriteHeader(http.StatusTooManyRequests)
		})
		var profileCalls int32
		profileBody := `{"organization":{"organization_type":"claude_max","subscription_status":"past_due"}}`
		profileSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			atomic.AddInt32(&profileCalls, 1)
			if req.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(profileBody))
		}))
		t.Cleanup(profileSrv.Close)

		cur := now
		r.Now = func() time.Time { return cur }
		r.ProfileURL = profileSrv.URL

		s := r.Read([]profile.Account{a})[0]
		if !s.LoggedIn || !s.SubscriptionEnded() || s.SubscriptionStatus != "past_due" || !s.UsageFailed {
			t.Fatalf("unexpected status: %+v", s)
		}
		if s.Note != "subscription past_due; skipped by auto" {
			t.Errorf("note = %q", s.Note)
		}
		if atomic.LoadInt32(usageCalls) != 1 || atomic.LoadInt32(&profileCalls) != 1 {
			t.Errorf("calls: usage=%d profile=%d", *usageCalls, profileCalls)
		}

		// Cached within FreshFor: neither endpoint is called again.
		s = r.Read([]profile.Account{a})[0]
		if !s.SubscriptionEnded() || s.Note != "subscription past_due; skipped by auto" {
			t.Errorf("cached status: %+v", s)
		}
		if atomic.LoadInt32(usageCalls) != 1 || atomic.LoadInt32(&profileCalls) != 1 {
			t.Errorf("cached calls: usage=%d profile=%d", *usageCalls, profileCalls)
		}

		// After FreshFor, profile recovers to active and usage succeeds.
		cur = cur.Add(6 * time.Minute)
		profileBody = `{"organization":{"organization_type":"claude_max","subscription_status":"active"}}`
		usageSrv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			atomic.AddInt32(usageCalls, 1)
			w.Write([]byte(`{"five_hour":{"utilization":12},"seven_day":{"utilization":34}}`))
		})
		s = r.Read([]profile.Account{a})[0]
		if s.SubscriptionEnded() || s.SubscriptionStatus != "active" || !s.Live || s.UsageFailed || s.Note != "" {
			t.Errorf("recovered status: %+v", s)
		}
	})

	t.Run("claude_team active with has_claude_max false and has_claude_pro false", func(t *testing.T) {
		a, r, _, _ := setup(t, cred(now.Add(time.Hour)))
		profileSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(`{"account":{"has_claude_max":false,"has_claude_pro":false},"organization":{"organization_type":"claude_team","subscription_status":"active"}}`))
		}))
		t.Cleanup(profileSrv.Close)
		r.ProfileURL = profileSrv.URL

		s := r.Read([]profile.Account{a})[0]
		if s.SubscriptionEnded() || s.SubscriptionStatus != "active" {
			t.Errorf("team status: %+v", s)
		}
	})

	t.Run("claude_free without and with trial", func(t *testing.T) {
		a, r, _, _ := setup(t, cred(now.Add(time.Hour)))
		body := `{"organization":{"organization_type":"claude_free","subscription_status":null,"claude_code_trial_ends_at":null}}`
		profileSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(body))
		}))
		t.Cleanup(profileSrv.Close)
		r.ProfileURL = profileSrv.URL
		r.FreshFor = 0

		s := r.Read([]profile.Account{a})[0]
		if !s.SubscriptionEnded() || s.SubscriptionStatus != "free" || !strings.Contains(s.Note, "free") {
			t.Errorf("free status: %+v", s)
		}

		body = `{"organization":{"organization_type":"claude_free","subscription_status":null,"claude_code_trial_ends_at":"2026-11-25T00:00:00Z"}}`
		s = r.Read([]profile.Account{a})[0]
		if s.SubscriptionEnded() || s.SubscriptionStatus != "trialing" {
			t.Errorf("trialing status: %+v", s)
		}
	})

	t.Run("profile endpoint failure fails open and never leaks token", func(t *testing.T) {
		a, r, _, _ := setup(t, cred(now.Add(time.Hour)))
		var profileCalls int32
		profileSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			atomic.AddInt32(&profileCalls, 1)
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(token))
		}))
		t.Cleanup(profileSrv.Close)
		r.ProfileURL = profileSrv.URL

		s := r.Read([]profile.Account{a})[0]
		if s.SubscriptionEnded() || !s.Live || s.Note != "" {
			t.Errorf("fail open status: %+v", s)
		}
		data, _ := os.ReadFile(filepath.Join(a.Dir, UsageFile))
		if strings.Contains(string(data), token) {
			t.Error("usage file leaked token")
		}
		// Profile error is also cached for FreshFor.
		r.Read([]profile.Account{a})
		if atomic.LoadInt32(&profileCalls) != 1 {
			t.Errorf("profile calls = %d, want 1", profileCalls)
		}
	})

	t.Run("upgrade from legacy usage cache fetches only profile", func(t *testing.T) {
		a, r, usageCalls, _ := setup(t, cred(now.Add(time.Hour)))
		saveUsageFile(a.Dir, usageFile{
			Last:    snap(15, 25, now.Add(-time.Hour)),
			TriedAt: now.Add(-time.Minute),
			Error:   "usage request rate limited (HTTP 429)",
		})
		var profileCalls int32
		profileSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			atomic.AddInt32(&profileCalls, 1)
			w.Write([]byte(`{"organization":{"organization_type":"claude_max","subscription_status":"past_due"}}`))
		}))
		t.Cleanup(profileSrv.Close)
		r.ProfileURL = profileSrv.URL

		s := r.Read([]profile.Account{a})[0]
		if atomic.LoadInt32(usageCalls) != 0 || atomic.LoadInt32(&profileCalls) != 1 {
			t.Errorf("calls: usage=%d profile=%d; want 0, 1", *usageCalls, profileCalls)
		}
		if !s.SubscriptionEnded() || s.SubscriptionStatus != "past_due" || !s.UsageFailed {
			t.Errorf("upgraded status: %+v", s)
		}
	})
}

func TestPick_PerWindowFreshnessAndMissingFiveHourOrdering(t *testing.T) {
	now := time.Now()
	// Case 1: UsageFailed with expired FiveHour and live SevenDay=100% still treats SevenDay as exhausted (Tier 3)
	// and omits the stale FiveHour window from the pick reason.
	exhausted := Status{
		Name:        "exhausted",
		LoggedIn:    true,
		UsageFailed: true,
		Usage: &Snapshot{
			FetchedAt: now.Add(-10 * time.Minute),
			FiveHour:  &Window{Utilization: 10, ResetsAt: now.Add(-time.Minute)},
			SevenDay:  &Window{Utilization: 100, ResetsAt: now.Add(24 * time.Hour)},
		},
	}
	healthy := Status{
		Name:     "healthy",
		LoggedIn: true,
		Live:     true,
		Usage: &Snapshot{
			FetchedAt: now,
			FiveHour:  &Window{Utilization: 20, ResetsAt: now.Add(time.Hour)},
			SevenDay:  &Window{Utilization: 20, ResetsAt: now.Add(24 * time.Hour)},
		},
	}
	picked, _, err := Pick([]Status{exhausted, healthy}, now)
	if err != nil || picked.Name != "healthy" {
		t.Fatalf("Pick([exhausted healthy]) = (%q, %v), want healthy", picked.Name, err)
	}
	_, reason, err := Pick([]Status{exhausted}, now)
	if err != nil || strings.Contains(reason, "5h") || !strings.Contains(reason, "7d 100%") {
		t.Fatalf("exhausted reason = %q (err=%v), want 7d 100%% without stale 5h", reason, err)
	}

	// Case 2: Missing FiveHour window with 7d=50% must not beat known 5h=10%.
	missing5h := Status{
		Name:     "missing5h",
		LoggedIn: true,
		Live:     true,
		Usage: &Snapshot{
			FetchedAt: now,
			SevenDay:  &Window{Utilization: 50, ResetsAt: now.Add(24 * time.Hour)},
		},
	}
	known5h := Status{
		Name:     "known5h",
		LoggedIn: true,
		Live:     true,
		Usage: &Snapshot{
			FetchedAt: now,
			FiveHour:  &Window{Utilization: 10, ResetsAt: now.Add(time.Hour)},
			SevenDay:  &Window{Utilization: 50, ResetsAt: now.Add(24 * time.Hour)},
		},
	}
	picked2, _, err := Pick([]Status{missing5h, known5h}, now)
	if err != nil || picked2.Name != "known5h" {
		t.Fatalf("Pick([missing5h known5h]) = (%q, %v), want known5h", picked2.Name, err)
	}
}
