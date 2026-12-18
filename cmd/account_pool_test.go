package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/accountusage"
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

// installFakeUsage makes every account logged in, with the given 5-hour use
// (accounts not named have no usage data); read records which were asked.
func installFakeUsage(t *testing.T, five map[string]float64, read *[]string) {
	t.Helper()
	orig := readAccountUsage
	origLogin := accountHasLogin
	accountHasLogin = func(*config.Paths, string, string) (bool, error) { return true, nil }
	readAccountUsage = func(accts []profile.Account) ([]accountusage.Status, error) {
		out := make([]accountusage.Status, len(accts))
		for i, a := range accts {
			if read != nil {
				*read = append(*read, a.Name)
			}
			s := accountusage.Status{Name: a.Name, Profile: a.Profile, Harness: a.Harness, Dir: a.Dir, Pool: a.Pool, LoggedIn: true, Live: true}
			if v, ok := five[a.Name]; ok {
				s.Usage = &accountusage.Snapshot{FetchedAt: time.Now(), FiveHour: &accountusage.Window{Utilization: v}}
			}
			out[i] = s
		}
		return out, nil
	}
	t.Cleanup(func() {
		readAccountUsage = orig
		accountHasLogin = origLogin
	})
}

// stderrOf runs fn and returns what it printed to os.Stderr.
func stderrOf(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	t.Cleanup(func() { os.Stderr = stderr })
	done := make(chan string)
	go func() {
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		done <- b.String()
	}()
	runErr := fn()
	os.Stderr = stderr
	w.Close()
	return <-done, runErr
}

// poolEnv: profiles a and b; c1 in pool p on a, c2 in pool p on b, c3 on b
// with no pool.
func poolEnv(t *testing.T) (paths *config.Paths, out string) {
	t.Helper()
	p := accountCmdEnv(t, "a", "b")
	for _, acc := range [][3]string{{"c1", "a", "p"}, {"c2", "b", "p"}, {"c3", "b", ""}} {
		if _, _, err := profile.LinkAccount(p, acc[0], acc[1]); err != nil {
			t.Fatal(err)
		}
		if acc[2] != "" {
			if err := profile.SetAccountPool(p.AccountDir(acc[0]), acc[2]); err != nil {
				t.Fatal(err)
			}
		}
	}
	return p, filepath.Join(t.TempDir(), "dir")
}

// runPooled runs 'ccp run <args> -- sh -c' recording CLAUDE_CONFIG_DIR, and
// returns that folder and stderr.
func runPooled(t *testing.T, out string, args ...string) (dir, stderr string, err error) {
	t.Helper()
	os.Remove(out)
	full := append(append([]string{"run"}, args...), "--", "sh", "-c", "printf %s \"$CLAUDE_CONFIG_DIR\" > "+out)
	stderr, err = stderrOf(t, func() error { return runCcp(t, full...) })
	data, _ := os.ReadFile(out)
	return string(data), stderr, err
}

func boundTo(t *testing.T, paths *config.Paths, name string) (string, string) {
	t.Helper()
	a := profile.ReadAccount(paths, name)
	if a.Err != nil {
		t.Fatalf("%s: %v", name, a.Err)
	}
	return a.Profile, a.Pool
}

func TestParseRunArgs_AutoPool(t *testing.T) {
	ra, err := parseRunArgs([]string{"--account", "auto:company", "--or-profile"})
	if err != nil || ra.account != "auto:company" || !ra.orProfile {
		t.Errorf("auto:company --or-profile: %+v %v", ra, err)
	}
	if _, err := parseRunArgs([]string{"--account", "auto:", "--", "claude"}); err == nil {
		t.Error("auto: with no pool accepted")
	}
	if _, err := parseRunArgs([]string{"--account", "auto:a/b"}); err == nil {
		t.Error("invalid pool accepted")
	}
}

// A pooled run picks the lowest-usage account of that profile in the pool,
// never relinking an account from another profile.
func TestRunPool_SameProfilePoolRanksLowestUsage(t *testing.T) {
	paths, out := poolEnv(t)
	// Put c1 on a (pool p) and add c4 on a (pool p); c2 stays on b (pool p), c3 on b (no pool).
	if _, _, err := profile.LinkAccount(paths, "c4", "a"); err != nil {
		t.Fatal(err)
	}
	if err := profile.SetAccountPool(paths.AccountDir("c4"), "p"); err != nil {
		t.Fatal(err)
	}
	var read []string
	installFakeUsage(t, map[string]float64{"c1": 50, "c4": 10, "c2": 5, "c3": 0}, &read)
	dir, stderr, err := runPooled(t, out, "a", "--account", "auto:p")
	if err != nil {
		t.Fatal(err)
	}
	if dir != paths.AccountDir("c4") {
		t.Errorf("ran in %q, want c4", dir)
	}
	if prof, pool := boundTo(t, paths, "c2"); prof != "b" || pool != "p" {
		t.Errorf("cross-profile c2 changed: %q %q", prof, pool)
	}
	if !strings.Contains(stderr, "ccp: account c4 (pool p, 5h 10%)") {
		t.Errorf("pick line: %q", stderr)
	}
	if strings.Contains(strings.Join(read, ","), "c2") || strings.Contains(strings.Join(read, ","), "c3") {
		t.Errorf("accounts outside profile a or pool were read: %v", read)
	}
}

// No member on the requested profile: --or-profile falls back to the profile.
func TestRunPool_NoSameProfileMemberOrProfile(t *testing.T) {
	paths, out := poolEnv(t)
	if err := profile.SetAccountPool(paths.AccountDir("c1"), ""); err != nil {
		t.Fatal(err)
	}
	installFakeUsage(t, map[string]float64{"c2": 10}, nil)
	if _, _, err := runPooled(t, out, "a", "--account", "auto:p"); err == nil || !errors.Is(err, errNoUsableAccount) || !strings.Contains(err.Error(), `linked to profile "a"`) {
		t.Errorf("no same-profile member: %v", err)
	}
	dir, stderr, err := runPooled(t, out, "a", "--account", "auto:p", "--or-profile")
	if err != nil || dir != paths.ProfileDir("a") || !strings.Contains(stderr, "no account of pool p") {
		t.Errorf("--or-profile: %q %v %q", dir, err, stderr)
	}
	if _, _, err := runPooled(t, out, "a", "--account", "auto:empty", "--or-profile"); err != nil {
		t.Errorf("--or-profile on an empty pool: %v", err)
	}
}

// An agy account runs on any profile without a binding, named or picked from a pool.
func TestRun_AgyAnyProfileKeepsBinding(t *testing.T) {
	paths := accountCmdEnv(t, "work", "other")
	binDir := filepath.Join(t.TempDir(), "bin")
	record := filepath.Join(t.TempDir(), "ran")
	installFakeAgy(t, binDir, record)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
	if _, err := profile.CreateAgyAccount(paths, "agy1"); err != nil {
		t.Fatal(err)
	}
	if err := profile.SetAccountPool(paths.AccountDir("agy1"), "gp"); err != nil {
		t.Fatal(err)
	}
	installFakeUsage(t, map[string]float64{"agy1": 5}, nil)
	for _, args := range [][]string{
		{"run", "other", "--account", "agy1"},
		{"run", "other", "--account", "auto:gp", "--", "agy"},
	} {
		os.Remove(record)
		if _, err := stderrOf(t, func() error { return runCcp(t, args...) }); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		got, _ := os.ReadFile(record)
		if !strings.Contains(string(got), "CCD="+paths.ProfileDir("other")+"\n") {
			t.Errorf("%v ran:\n%s", args, got)
		}
		if prof, pool := boundTo(t, paths, "agy1"); prof != "" || pool != "gp" {
			t.Errorf("%v changed the binding: %q %q", args, prof, pool)
		}
	}
	// With no current profile, a named agy account runs profileless; with a current profile, it uses it.
	if got, err := activationProfile(paths, "", "agy1"); err != nil || got != "" {
		t.Errorf("no current profile: %q %v", got, err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", paths.ProfileDir("work"))
	if got, err := activationProfile(must(config.ResolvePaths()), "", "agy1"); err != nil || got != "work" {
		t.Errorf("current profile: %q %v", got, err)
	}
}

func TestAccountPoolCommand(t *testing.T) {
	paths := accountCmdEnv(t, "dev")
	t.Cleanup(func() {
		accountPoolClear, accountAddPool, accountListJSON = false, "", false
		accountPoolCmd.Flags().Lookup("clear").Changed = false
		accountAddCmd.Flags().Lookup("pool").Changed = false
	})
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "add", "w1", "dev", "--pool", "company") }); err != nil {
		t.Fatal(err)
	}
	accountAddPool = ""
	if _, pool := boundTo(t, paths, "w1"); pool != "company" {
		t.Errorf("add --pool: %q", pool)
	}
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "add", "w2", "dev", "--pool", "auto") }); err == nil {
		t.Error("add --pool auto accepted")
	}
	accountAddPool = ""
	if _, err := os.Stat(paths.AccountDir("w2")); err == nil {
		t.Error("a refused --pool left a folder")
	}
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "pool", "w1", "other") }); err != nil {
		t.Fatal(err)
	}
	if prof, pool := boundTo(t, paths, "w1"); pool != "other" || prof != "dev" {
		t.Errorf("pool set: %q %q", prof, pool)
	}
	installFakeAccountReader(t, paths, &fakeAccountStore{})
	out, err := captureStdout(t, func() error { return runCcp(t, "account", "--json") })
	if err != nil || !strings.Contains(out, `"pool": "other"`) {
		t.Errorf("json: %v\n%s", err, out)
	}
	accountListJSON = false
	out, err = captureStdout(t, func() error { return runCcp(t, "account") })
	if err != nil || !strings.Contains(out, "POOL") || !strings.Contains(out, " other ") {
		t.Errorf("table: %v\n%s", err, out)
	}
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "pool", "w1", "--clear") }); err != nil {
		t.Fatal(err)
	}
	accountPoolClear = false
	if _, pool := boundTo(t, paths, "w1"); pool != "" {
		t.Errorf("clear: %q", pool)
	}
	out, _ = captureStdout(t, func() error { return runCcp(t, "account", "--json") })
	accountListJSON = false
	if strings.Contains(out, `"pool"`) {
		t.Errorf("json has an empty pool:\n%s", out)
	}
	if err := runCcp(t, "account", "pool", "w1"); err == nil {
		t.Error("pool with neither a name nor --clear accepted")
	}
	if err := runCcp(t, "account", "pool", "nope", "x"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("unknown account: %v", err)
	}
}

// A lock failure on one member is a lost candidate: the next is tried, and
// with every member lost the error is errNoUsableAccount (so --or-profile
// falls back).
func TestRunPool_LockFailureTriesNext(t *testing.T) {
	paths, out := poolEnv(t)
	if _, _, err := profile.LinkAccount(paths, "c4", "a"); err != nil {
		t.Fatal(err)
	}
	if err := profile.SetAccountPool(paths.AccountDir("c4"), "p"); err != nil {
		t.Fatal(err)
	}
	installFakeUsage(t, map[string]float64{"c1": 50, "c4": 10}, nil)
	orig := lockAccount
	failFor := map[string]bool{paths.AccountDir("c4"): true}
	lockAccount = func(dir string) (func(), error) {
		if failFor[filepath.Clean(dir)] {
			return nil, errors.New("injected lock failure")
		}
		return orig(dir)
	}
	t.Cleanup(func() { lockAccount = orig })
	dir, _, err := runPooled(t, out, "a", "--account", "auto:p")
	if err != nil || dir != paths.AccountDir("c1") {
		t.Fatalf("ran in %q (%v), want c1", dir, err)
	}
	failFor[paths.AccountDir("c1")] = true
	if _, _, err := runPooled(t, out, "a", "--account", "auto:p"); !errors.Is(err, errNoUsableAccount) || !strings.Contains(err.Error(), "injected lock failure") {
		t.Errorf("every lock failing: %v", err)
	}
	dir, _, err = runPooled(t, out, "a", "--account", "auto:p", "--or-profile")
	if err != nil || dir != paths.ProfileDir("a") {
		t.Errorf("--or-profile: %q %v", dir, err)
	}
}

// Pool errors name accounts whose binding cannot be read (their pool is
// unknown), instead of only saying the pool is empty.
func TestRunPool_ErrorNamesUnreadable(t *testing.T) {
	paths, out := poolEnv(t)
	installFakeUsage(t, nil, nil)
	for _, n := range []string{"c1", "c2"} {
		os.WriteFile(filepath.Join(paths.AccountDir(n), profile.AccountFile), []byte("profile = \"a\"\npool = \"bad pool\"\n"), 0o644)
	}
	_, _, err := runPooled(t, out, "a", "--account", "auto:p")
	if err == nil || !strings.Contains(err.Error(), "c1") || !strings.Contains(err.Error(), "c2") || !errors.Is(err, errNoUsableAccount) {
		t.Errorf("err = %v", err)
	}
	// 'ccp account pool --clear' repairs it.
	t.Cleanup(func() { accountPoolClear = false; accountPoolCmd.Flags().Lookup("clear").Changed = false })
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "pool", "c1", "--clear") }); err != nil {
		t.Fatalf("pool --clear on an invalid pool: %v", err)
	}
	if a := profile.ReadAccount(paths, "c1"); a.Err != nil {
		t.Errorf("not repaired: %v", a.Err)
	}
}

// Legacy agy bindings with a missing profile are read as unbound: zero doctor
// problems and zero missing-profile notes.
func TestCheckAccounts_AgyMissingDefaultIsANote(t *testing.T) {
	paths := accountCmdEnv(t, "a", "gone")
	if _, err := profile.CreateAgyAccount(paths, "agy1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.AccountDir("agy1"), profile.AccountFile), []byte("profile = \"gone\"\nharness = \"agy\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(paths.ProfileDir("gone"))
	if problems := checkAccounts(paths); len(problems) != 0 {
		t.Errorf("problems: %v", problems)
	}
	if notes := strings.Join(accountNotes(paths), "\n"); notes != "" {
		t.Errorf("unexpected missing-profile notes: %q", notes)
	}
}

// 'ccp account pool <name> ""' is an empty pool name, not a hidden --clear.
func TestAccountPoolCommand_EmptyNameRefused(t *testing.T) {
	paths := accountCmdEnv(t, "dev")
	t.Cleanup(func() { accountAddPool = ""; accountAddCmd.Flags().Lookup("pool").Changed = false })
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "add", "w1", "dev", "--pool", "company") }); err != nil {
		t.Fatal(err)
	}
	accountAddPool = ""
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "pool", "w1", "") }); err == nil {
		t.Error("empty pool name accepted")
	}
	if _, pool := boundTo(t, paths, "w1"); pool != "company" {
		t.Errorf("pool after a refused empty name: %q", pool)
	}
}

// A binding whose only fault is its pool gets the pool --clear repair in doctor.
func TestCheckAccounts_InvalidPoolHint(t *testing.T) {
	paths, _ := poolEnv(t)
	os.WriteFile(filepath.Join(paths.AccountDir("c1"), profile.AccountFile), []byte("profile = \"a\"\npool = \"bad pool\"\n"), 0o644)
	got := strings.Join(checkAccounts(paths), "\n")
	if !strings.Contains(got, "ccp account pool c1 --clear") || strings.Contains(got, "c1 --relink") {
		t.Errorf("doctor:\n%s", got)
	}
}

// 'account add --pool' says the account was created before naming its pool.
func TestAccountAdd_PoolLineAfterCreated(t *testing.T) {
	accountCmdEnv(t, "dev")
	t.Cleanup(func() { accountAddPool = ""; accountAddCmd.Flags().Lookup("pool").Changed = false })
	out, err := captureStdout(t, func() error { return runCcp(t, "account", "add", "w1", "dev", "--pool", "company") })
	if err != nil {
		t.Fatal(err)
	}
	c, p := strings.Index(out, "created"), strings.Index(out, "In pool company")
	if c < 0 || p < 0 || p < c {
		t.Errorf("order:\n%s", out)
	}
}

func TestRunPool_SkipsEndedSubscriptionAndFallsBackWithMessage(t *testing.T) {
	paths, out := poolEnv(t)
	if _, _, err := profile.LinkAccount(paths, "c4", "a"); err != nil {
		t.Fatal(err)
	}
	if err := profile.SetAccountPool(paths.AccountDir("c4"), "p"); err != nil {
		t.Fatal(err)
	}
	orig := readAccountUsage
	t.Cleanup(func() { readAccountUsage = orig })

	// c1 has ended subscription with stale 0% reset window; c2 is active at 50%.
	readAccountUsage = func(accts []profile.Account) ([]accountusage.Status, error) {
		out := make([]accountusage.Status, len(accts))
		for i, a := range accts {
			s := accountusage.Status{Name: a.Name, Profile: a.Profile, Harness: a.Harness, Dir: a.Dir, Pool: a.Pool, LoggedIn: true}
			if a.Name == "c1" {
				s.SubscriptionStatus = "past_due"
				s.UsageFailed = true
				s.Usage = &accountusage.Snapshot{
					FetchedAt: time.Now().Add(-48 * time.Hour),
					SevenDay:  &accountusage.Window{Utilization: 60, ResetsAt: time.Now().Add(-time.Hour)},
				}
			} else {
				s.SubscriptionStatus = "active"
				s.Live = true
				s.Usage = &accountusage.Snapshot{FetchedAt: time.Now(), FiveHour: &accountusage.Window{Utilization: 50}}
			}
			out[i] = s
		}
		return out, nil
	}

	dir, stderr, err := runPooled(t, out, "a", "--account", "auto:p")
	if err != nil {
		t.Fatalf("run: %v\n%s", err, stderr)
	}
	if dir != paths.AccountDir("c4") {
		t.Errorf("picked dir %s, want c4 (%s)", dir, paths.AccountDir("c4"))
	}

	// When every account in the profile is past_due, --or-profile falls back with a billing note.
	readAccountUsage = func(accts []profile.Account) ([]accountusage.Status, error) {
		out := make([]accountusage.Status, len(accts))
		for i, a := range accts {
			out[i] = accountusage.Status{
				Name:               a.Name,
				Profile:            a.Profile,
				Harness:            a.Harness,
				Dir:                a.Dir,
				Pool:               a.Pool,
				LoggedIn:           true,
				SubscriptionStatus: "past_due",
			}
		}
		return out, nil
	}
	dir, stderr, err = runPooled(t, out, "a", "--account", "auto", "--or-profile")
	if err != nil {
		t.Fatalf("or-profile fallback: %v\n%s", err, stderr)
	}
	if dir != paths.ProfileDir("a") {
		t.Errorf("fallback dir %s, want profile a (%s)", dir, paths.ProfileDir("a"))
	}
	if !strings.Contains(stderr, "has an active subscription") {
		t.Errorf("stderr = %q, want subscription fallback message", stderr)
	}
}
