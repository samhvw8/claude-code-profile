package cmd

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/accountusage"
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/migration"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

// TestMain keeps every test of this package off the real Keychain for
// account tokens: a test that needs tokens installs its own store.
func TestMain(m *testing.M) {
	newTokenStore = func(string) migration.CredentialStore { return &fakeCredStore{} }
	os.Exit(m.Run())
}

const testToken = "sk-ant-oat01-SECRET-test-token-value"

var tokenToday = time.Date(2026, 11, 28, 12, 0, 0, 0, time.Local)

// installTokens gives the test one in-memory token store on goos and a clock
// fixed at now.
func installTokens(t *testing.T, goos string, now time.Time) *fakeCredStore {
	t.Helper()
	store := &fakeCredStore{items: map[string]fakeCredItem{}}
	origGOOS, origStore, origNow, origStdin, origTTY := tokenGOOS, newTokenStore, tokenNow, tokenStdin, stdinIsTerminal
	tokenGOOS = func() string { return goos }
	newTokenStore = func(string) migration.CredentialStore { return store }
	tokenNow = func() time.Time { return now }
	t.Cleanup(func() {
		tokenGOOS, newTokenStore, tokenNow, tokenStdin, stdinIsTerminal = origGOOS, origStore, origNow, origStdin, origTTY
		accountTokenClear = false
	})
	t.Setenv(oauthTokenEnv, "")
	return store
}

// storeToken runs 'ccp account token <name>' with input piped on stdin.
func storeToken(t *testing.T, name, input string) (string, error) {
	t.Helper()
	stdinIsTerminal = func() bool { return false }
	tokenStdin = func() io.Reader { return strings.NewReader(input) }
	var out string
	stderr, err := stderrOf(t, func() error {
		o, err := captureStdout(t, func() error { return runCcp(t, "account", "token", name) })
		out = o
		return err
	})
	return out + stderr, err
}

func prepRun(t *testing.T, paths *config.Paths, args ...string) (*exec.Cmd, string, error) {
	t.Helper()
	ra, err := parseRunArgs(args)
	if err != nil {
		t.Fatalf("parseRunArgs(%v): %v", args, err)
	}
	var c *exec.Cmd
	stderr, err := stderrOf(t, func() error {
		cmd, rel, err := prepareRunCmd(paths, ra)
		rel()
		c = cmd
		return err
	})
	return c, stderr, err
}

func envOf(env []string, key string) (string, bool) {
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, key+"="); ok {
			return v, true
		}
	}
	return "", false
}

// tokenAccountEnv: profiles a and b, Claude account c1 linked to a with a
// stored token.
func tokenAccountEnv(t *testing.T, now time.Time) (*config.Paths, *fakeCredStore) {
	t.Helper()
	paths := accountCmdEnv(t, "a", "b")
	if _, _, err := profile.LinkAccount(paths, "c1", "a", false); err != nil {
		t.Fatal(err)
	}
	store := installTokens(t, "darwin", tokenToday)
	if out, err := storeToken(t, "c1", "  "+testToken+"\n"); err != nil {
		t.Fatalf("store token: %v %s", err, out)
	}
	tokenNow = func() time.Time { return now }
	return paths, store
}

func TestAccountToken_StoresFromStdin(t *testing.T) {
	paths := accountCmdEnv(t, "a")
	if _, _, err := profile.LinkAccount(paths, "c1", "a", false); err != nil {
		t.Fatal(err)
	}
	store := installTokens(t, "darwin", tokenToday)
	out, err := storeToken(t, "c1", testToken+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := store.items["ccp-account-token-c1"]; string(got.secret) != testToken || got.acct != tokenKeychainAcct {
		t.Errorf("stored %+v", got)
	}
	if a := profile.ReadAccount(paths, "c1"); a.TokenCreated != "2026-11-28" {
		t.Errorf("token_created = %q", a.TokenCreated)
	}
	if strings.Contains(out, testToken) {
		t.Errorf("output shows the token: %s", out)
	}
	if !strings.Contains(out, "claude setup-token") || !strings.Contains(out, "expires 2027-11-28") {
		t.Errorf("output: %s", out)
	}
	data, _ := os.ReadFile(filepath.Join(paths.AccountDir("c1"), profile.AccountFile))
	if strings.Contains(string(data), "sk-ant") {
		t.Errorf("binding holds the token: %s", data)
	}

	// --clear deletes the token and the field.
	accountTokenClear = true
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "token", "c1", "--clear") }); err != nil {
		t.Fatal(err)
	}
	accountTokenClear = false
	if _, ok := store.items["ccp-account-token-c1"]; ok {
		t.Error("token kept after --clear")
	}
	if a := profile.ReadAccount(paths, "c1"); a.TokenCreated != "" {
		t.Errorf("token_created kept: %q", a.TokenCreated)
	}
}

func TestAccountToken_FileStoreOnLinux(t *testing.T) {
	paths := accountCmdEnv(t, "a")
	if _, _, err := profile.LinkAccount(paths, "c1", "a", false); err != nil {
		t.Fatal(err)
	}
	installTokens(t, "linux", tokenToday)
	newTokenStore = func(string) migration.CredentialStore { return migration.FileStore{} }
	if out, err := storeToken(t, "c1", testToken); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	p := filepath.Join(paths.AccountDir("c1"), tokenFile)
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("token file %v %v", info, err)
	}
	if tok, err := loadAccountToken("c1", paths.AccountDir("c1")); err != nil || tok != testToken {
		t.Errorf("load = %q %v", tok, err)
	}
}

func TestAccountToken_Refusals(t *testing.T) {
	paths := accountCmdEnv(t, "a")
	if _, _, err := profile.LinkAccount(paths, "c1", "a", false); err != nil {
		t.Fatal(err)
	}
	setupAgyAccount(t, paths, "g1", "a", "", false)
	store := installTokens(t, "darwin", tokenToday)

	_, err := storeToken(t, "c1", "sk-ant-api03-notatoken")
	if err == nil || !strings.Contains(err.Error(), "must start with sk-ant-oat") || strings.Contains(err.Error(), "notatoken") {
		t.Errorf("bad prefix: %v", err)
	}
	if _, err := storeToken(t, "c1", testToken+"\n"+testToken); err == nil {
		t.Error("two tokens accepted")
	}
	if _, err := storeToken(t, "g1", testToken); err == nil || !strings.Contains(err.Error(), "Claude accounts only") {
		t.Errorf("agy account: %v", err)
	}
	// Never taken as an argument.
	err = runCcp(t, "account", "token", "c1", testToken)
	if err == nil || strings.Contains(err.Error(), testToken) {
		t.Errorf("argument token: %v", err)
	}
	if len(store.items) != 0 {
		t.Errorf("a refused token was stored: %v", store.items)
	}
}

// A named account linked to another profile runs there with its token: the
// token is in the child's environment only, never in argv or stderr, and the
// account stays linked.
func TestRunToken_NamedAccountOnOtherProfile(t *testing.T) {
	paths, _ := tokenAccountEnv(t, tokenToday)
	c, stderr, err := prepRun(t, paths, "b", "--account", "c1", "--", "claude", "-p", "hi")
	if err != nil {
		t.Fatal(err)
	}
	pair := profile.TokenRunDir(paths, "c1", "b")
	if dir, _ := envOf(c.Env, "CLAUDE_CONFIG_DIR"); dir != pair {
		t.Errorf("CLAUDE_CONFIG_DIR = %q, want %q", dir, pair)
	}
	if tok, _ := envOf(c.Env, oauthTokenEnv); tok != testToken {
		t.Errorf("token env = %q", tok)
	}
	if slices.ContainsFunc(c.Args, func(a string) bool { return strings.Contains(a, "sk-ant") }) {
		t.Errorf("token in argv: %v", c.Args)
	}
	if strings.Contains(stderr, testToken) {
		t.Errorf("token in stderr: %s", stderr)
	}
	if !strings.Contains(stderr, "ccp: account c1 is linked to profile a; running on profile b with its token (no claude.ai connectors)") {
		t.Errorf("stderr: %q", stderr)
	}
	if p, _ := boundTo(t, paths, "c1"); p != "a" {
		t.Errorf("account relinked to %q", p)
	}
	if _, err := os.Stat(filepath.Join(paths.AccountDir("c1"), accountusage.LastUsedFile)); err != nil {
		t.Errorf("last use not recorded: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pair, accountusage.LastUsedFile)); !os.IsNotExist(err) {
		t.Errorf("last use written into the token-run folder: %v", err)
	}
}

func TestRunToken_Expiry(t *testing.T) {
	paths, _ := tokenAccountEnv(t, tokenToday.AddDate(1, 0, 1))
	_, stderr, err := prepRun(t, paths, "b", "--account", "c1")
	want := "token of account c1 expired on 2027-11-28; create a new one with 'claude setup-token' and store it with 'ccp account token c1'"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(stderr+err.Error(), testToken) {
		t.Error("token leaked")
	}

	tokenNow = func() time.Time { return tokenToday.AddDate(0, 0, 360) }
	c, stderr, err := prepRun(t, paths, "b", "--account", "c1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr, "Warning: token of account c1 expires on 2027-11-28") {
		t.Errorf("no expiry warning: %q", stderr)
	}
	if tok, _ := envOf(c.Env, oauthTokenEnv); tok != testToken {
		t.Errorf("token env = %q", tok)
	}

	tokenNow = func() time.Time { return tokenToday.AddDate(0, 0, 300) }
	if _, stderr, _ := prepRun(t, paths, "b", "--account", "c1"); strings.Contains(stderr, "Warning: token") {
		t.Errorf("early warning: %q", stderr)
	}
}

func TestRunToken_NoTokenSameProfileAndRelink(t *testing.T) {
	paths := accountCmdEnv(t, "a", "b")
	if _, _, err := profile.LinkAccount(paths, "c1", "a", false); err != nil {
		t.Fatal(err)
	}
	installTokens(t, "darwin", tokenToday)
	_, _, err := prepRun(t, paths, "b", "--account", "c1")
	if err == nil || !strings.Contains(err.Error(), "rerun with --relink; or store a token with 'ccp account token c1' to run it on other profiles while it stays linked") {
		t.Fatalf("err = %v", err)
	}

	if out, err := storeToken(t, "c1", testToken); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	// Linked to the profile asked for: a folder run, the token is not used,
	// and an inherited token is dropped.
	t.Setenv(oauthTokenEnv, "sk-ant-oat01-inherited")
	c, _, err := prepRun(t, paths, "a", "--account", "c1")
	if err != nil {
		t.Fatal(err)
	}
	if dir, _ := envOf(c.Env, "CLAUDE_CONFIG_DIR"); dir != paths.AccountDir("c1") {
		t.Errorf("dir = %q", dir)
	}
	if v, ok := envOf(c.Env, oauthTokenEnv); ok {
		t.Errorf("token env set on a folder run: %q", v)
	}
	// --relink keeps today's behavior: the account moves, no token.
	c, _, err = prepRun(t, paths, "b", "--account", "c1", "--relink")
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := envOf(c.Env, oauthTokenEnv); ok {
		t.Errorf("token env set on --relink: %q", v)
	}
	if p, _ := boundTo(t, paths, "c1"); p != "b" {
		t.Errorf("--relink left the account on %q", p)
	}
}

// A session started as a token run keeps its folder and token through the
// shim's --or-profile.
func TestRunToken_OrProfileKeepsTokenSession(t *testing.T) {
	paths, _ := tokenAccountEnv(t, tokenToday)
	pair, _, err := profile.LinkTokenRun(paths, "c1", "b")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", pair)
	t.Setenv(oauthTokenEnv, testToken)
	c, _, err := prepRun(t, paths, "--account", "auto", "--or-profile", "--", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if dir, _ := envOf(c.Env, "CLAUDE_CONFIG_DIR"); dir != pair {
		t.Errorf("dir = %q", dir)
	}
	if tok, _ := envOf(c.Env, oauthTokenEnv); tok != testToken {
		t.Errorf("token = %q", tok)
	}
}

// A busy pool member linked to another profile with a token is picked as a
// token run; it is neither dropped nor relinked.
func TestRunPool_BusyMemberWithTokenRunsOnToken(t *testing.T) {
	paths, _ := poolEnv(t)
	store := installTokens(t, "darwin", tokenToday)
	if out, err := storeToken(t, "c2", testToken); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	installFakeUsage(t, map[string]float64{"c1": 50, "c2": 10}, nil)
	installFakeLister(t, &fakeLister{procs: []migration.ClaudeProcess{{PID: 7, ConfigDir: paths.AccountDir("c2"), EnvKnown: true}}})
	c, stderr, err := prepRun(t, paths, "a", "--account", "auto:p", "--", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr, "ccp: account c2 (pool p, token run, linked to b, 5h 10%)") {
		t.Errorf("pick line: %q", stderr)
	}
	if strings.Count(stderr, "ccp: account ") != 1 {
		t.Errorf("expected one status line on pooled token run, got: %q", stderr)
	}
	if dir, _ := envOf(c.Env, "CLAUDE_CONFIG_DIR"); dir != profile.TokenRunDir(paths, "c2", "a") {
		t.Errorf("dir = %q", dir)
	}
	if tok, _ := envOf(c.Env, oauthTokenEnv); tok != testToken {
		t.Errorf("token = %q", tok)
	}
	if strings.Contains(stderr, testToken) {
		t.Error("token in stderr")
	}
	if p, _ := boundTo(t, paths, "c2"); p != "b" {
		t.Errorf("busy member relinked to %q", p)
	}

	// Expired: the busy member is dropped as before.
	tokenNow = func() time.Time { return tokenToday.AddDate(2, 0, 0) }
	_, stderr, err = prepRun(t, paths, "a", "--account", "auto:p", "--", "claude")
	if err != nil || !strings.Contains(stderr, "ccp: account c1 (pool p") {
		t.Errorf("expired token: %v %q", err, stderr)
	}
	_ = store
}

func TestAccountRemove_CleansTokenAndTokenRuns(t *testing.T) {
	paths := accountCmdEnv(t, "a", "b")
	claude := &fakeCredStore{items: map[string]fakeCredItem{}}
	lister := &fakeLister{}
	installAccountRemoveSeams(t, "darwin", claude, nil, lister, &fakeAgyLister{}, true)
	dir, _ := setupClaudeAccount(t, paths, "c1", "a", "", claude, "darwin", true)
	store := installTokens(t, "darwin", tokenToday)
	if out, err := storeToken(t, "c1", testToken); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	pair, _, err := profile.LinkTokenRun(paths, "c1", "b")
	if err != nil {
		t.Fatal(err)
	}
	// An MCP sign-in Claude Code keyed by the token-run folder.
	claude.items[migration.LoginKey("darwin", pair)] = fakeCredItem{secret: []byte(`{"mcpOAuth":{}}`), acct: "sam"}

	// A session on the token-run folder makes the account busy.
	lister.procs = []migration.ClaudeProcess{{PID: 9, ConfigDir: pair, EnvKnown: true}}
	accountRemoveForce, accountRemoveAll = true, true
	err = runCcp(t, "account", "remove", "c1", "--all", "--force")
	if err == nil || !strings.Contains(err.Error(), "session is running") {
		t.Fatalf("busy token run: %v", err)
	}
	if _, ok := store.items["ccp-account-token-c1"]; !ok {
		t.Fatal("token deleted while busy")
	}

	lister.procs = nil
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "remove", "c1", "--all", "--force") }); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.items["ccp-account-token-c1"]; ok {
		t.Error("token kept")
	}
	if _, err := os.Stat(filepath.Join(paths.TokenRunsDir(), "c1")); !os.IsNotExist(err) {
		t.Errorf("token-run folders kept: %v", err)
	}
	if _, ok := claude.items[migration.LoginKey("darwin", pair)]; ok {
		t.Error("credential of the token-run folder kept")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("account folder kept: %v", err)
	}
}

func TestAccountRemove_LoginOnlyDeletesToken(t *testing.T) {
	paths := accountCmdEnv(t, "a")
	claude := &fakeCredStore{items: map[string]fakeCredItem{}}
	installAccountRemoveSeams(t, "darwin", claude, nil, &fakeLister{}, &fakeAgyLister{}, true)
	setupClaudeAccount(t, paths, "c1", "a", "", claude, "darwin", true)
	store := installTokens(t, "darwin", tokenToday)
	if out, err := storeToken(t, "c1", testToken); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	accountRemoveForce = true
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "remove", "c1", "--force") }); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.items["ccp-account-token-c1"]; ok {
		t.Error("token kept")
	}
	if a := profile.ReadAccount(paths, "c1"); a.Err != nil || a.TokenCreated != "" {
		t.Errorf("binding after remove: %+v", a)
	}
}

// env and session never use a token: an account linked to another profile is
// refused as before, and the token appears nowhere.
func TestEnvSession_IgnoreTokens(t *testing.T) {
	paths, _ := tokenAccountEnv(t, tokenToday)
	t.Cleanup(func() { envAccount, envRelink, sessionAccount, sessionRelink = "", false, "", false })
	out, err := captureStdout(t, func() error { return runCcp(t, "env", "b", "--account", "c1") })
	if err == nil || !strings.Contains(err.Error(), "rerun with --relink") || strings.Contains(err.Error(), "token") {
		t.Errorf("env: %v", err)
	}
	if strings.Contains(out, "sk-ant") {
		t.Errorf("env printed the token: %s", out)
	}
	if err := runCcp(t, "session", "b", "--account", "c1"); err == nil || strings.Contains(err.Error(), "sk-ant") {
		t.Errorf("session: %v", err)
	}
	if _, err := os.Stat(profile.TokenRunDir(paths, "c1", "b")); !os.IsNotExist(err) {
		t.Errorf("env or session built a token-run folder: %v", err)
	}
}

func TestTokenStateAndJSON(t *testing.T) {
	cases := map[string]string{"": "-", "2026-11-28": "expires 2027-11-28", "2025-01-01": "expired 2026-01-01", "bad": "invalid"}
	for created, want := range cases {
		if got := tokenState(created, tokenToday); got != want {
			t.Errorf("tokenState(%q) = %q, want %q", created, got, want)
		}
	}
	paths, _ := tokenAccountEnv(t, tokenToday)
	tokenNow = time.Now
	j := accountJSON([]accountusage.Status{{Name: "c1", Dir: paths.AccountDir("c1")}})
	if !strings.HasPrefix(j[0].Token, "expires ") {
		t.Errorf("json token = %q", j[0].Token)
	}
}

func TestAccountRemove_DeletesTokenWithoutGetAndLinuxSymlink(t *testing.T) {
	// macOS: remove must delete via Delete directly without calling Get.
	paths := accountCmdEnv(t, "a")
	claude := &fakeCredStore{items: map[string]fakeCredItem{}}
	installAccountRemoveSeams(t, "darwin", claude, nil, &fakeLister{}, &fakeAgyLister{}, true)
	setupClaudeAccount(t, paths, "c1", "a", "", claude, "darwin", true)
	store := installTokens(t, "darwin", tokenToday)
	if out, err := storeToken(t, "c1", testToken); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	store.getErr = os.ErrPermission // any call to tokenStore.Get fails the test
	accountRemoveForce, accountRemoveAll = true, false
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "remove", "c1", "--force") }); err != nil {
		t.Fatalf("remove called Get or failed: %v", err)
	}
	if _, ok := store.items["ccp-account-token-c1"]; ok {
		t.Error("token kept after remove")
	}

	// Linux: a symlink at .ccp-token is unlinked without following or deleting target.
	paths2 := accountCmdEnv(t, "a")
	claude2 := &fakeCredStore{items: map[string]fakeCredItem{}}
	installAccountRemoveSeams(t, "linux", claude2, nil, &fakeLister{}, &fakeAgyLister{}, true)
	dir2, _ := setupClaudeAccount(t, paths2, "c1", "a", "", claude2, "linux", false)
	installTokens(t, "linux", tokenToday)
	newTokenStore = func(string) migration.CredentialStore { return migration.FileStore{} }
	target := filepath.Join(t.TempDir(), "secret-target")
	if err := os.WriteFile(target, []byte("keep-me"), 0600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir2, tokenFile)
	if err := os.Symlink(target, linkPath); err != nil {
		t.Fatal(err)
	}
	accountRemoveForce, accountRemoveAll = true, false
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "remove", "c1", "--force") }); err != nil {
		t.Fatalf("linux remove failed on symlink: %v", err)
	}
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Errorf("symlink kept: %v", err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep-me" {
		t.Errorf("symlink target altered: %q %v", data, err)
	}
}

func TestAccountRemove_LoginOnlyClearsTokenWithInvalidPool(t *testing.T) {
	paths := accountCmdEnv(t, "a")
	claude := &fakeCredStore{items: map[string]fakeCredItem{}}
	installAccountRemoveSeams(t, "darwin", claude, nil, &fakeLister{}, &fakeAgyLister{}, true)
	dir, _ := setupClaudeAccount(t, paths, "c1", "a", "", claude, "darwin", true)
	store := installTokens(t, "darwin", tokenToday)
	if out, err := storeToken(t, "c1", testToken); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	// Corrupt only the pool field in .ccp-account.toml.
	bindingPath := filepath.Join(dir, profile.AccountFile)
	if err := os.WriteFile(bindingPath, []byte("profile = \"a\"\npool = \"../bad\"\ntoken_created = \"2026-11-28\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	accountRemoveForce, accountRemoveAll = true, false
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "remove", "c1", "--force") }); err != nil {
		t.Fatalf("remove failed: %v", err)
	}
	if _, ok := store.items["ccp-account-token-c1"]; ok {
		t.Error("token kept in store")
	}
	if got := profile.AccountTokenCreated(dir); got != "" {
		t.Errorf("token_created kept after remove with invalid pool: %q", got)
	}
}

func TestApplyProfileRule_KeepsTokenRunSession(t *testing.T) {
	paths, _ := tokenAccountEnv(t, tokenToday)
	if _, _, err := profile.LinkAccount(paths, "c2", "b", false); err != nil {
		t.Fatal(err)
	}
	pair, _, err := profile.LinkTokenRun(paths, "c1", "b")
	if err != nil {
		t.Fatal(err)
	}
	// Profile b has an mcp.json and a named account rule pointing to c2.
	mcpPath := filepath.Join(paths.ProfileDir("b"), "mcp.json")
	if err := os.WriteFile(mcpPath, []byte(`{"mcpServers":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	mgr := profile.NewManager(paths)
	p, err := mgr.Get("b")
	if err != nil {
		t.Fatal(err)
	}
	p.Manifest.Account = "c2"
	if err := p.Manifest.Save(profile.ManifestPath(p.Path)); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CLAUDE_CONFIG_DIR", pair)
	t.Setenv(oauthTokenEnv, testToken)

	// With a named account rule on profile b, --profile-rule keeps the token run.
	c, _, err := prepRun(t, paths, "--profile-rule", "--", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if dir, _ := envOf(c.Env, "CLAUDE_CONFIG_DIR"); dir != pair {
		t.Errorf("named rule: CLAUDE_CONFIG_DIR = %q, want %q", dir, pair)
	}
	if tok, _ := envOf(c.Env, oauthTokenEnv); tok != testToken {
		t.Errorf("named rule: token = %q, want %q", tok, testToken)
	}
	if !slices.Contains(c.Args, "--mcp-config="+mcpPath) {
		t.Errorf("named rule: missing --mcp-config in %v", c.Args)
	}

	// With no account rule on profile b, --profile-rule still keeps token run + MCP.
	p.Manifest.Account = ""
	if err := p.Manifest.Save(profile.ManifestPath(p.Path)); err != nil {
		t.Fatal(err)
	}
	c, _, err = prepRun(t, paths, "--profile-rule", "--", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if dir, _ := envOf(c.Env, "CLAUDE_CONFIG_DIR"); dir != pair {
		t.Errorf("no rule: CLAUDE_CONFIG_DIR = %q, want %q", dir, pair)
	}
	if tok, _ := envOf(c.Env, oauthTokenEnv); tok != testToken {
		t.Errorf("no rule: token = %q, want %q", tok, testToken)
	}
	if !slices.Contains(c.Args, "--mcp-config="+mcpPath) {
		t.Errorf("no rule: missing --mcp-config in %v", c.Args)
	}
}

func TestFollowHarnesses_RefreshesTokenRuns(t *testing.T) {
	paths, _ := tokenAccountEnv(t, tokenToday)
	pair, _, err := profile.LinkTokenRun(paths, "c1", "b")
	if err != nil {
		t.Fatal(err)
	}
	newFile := filepath.Join(paths.ProfileDir("b"), "CLAUDE.md")
	if err := os.WriteFile(newFile, []byte("# hi\n"), 0644); err != nil {
		t.Fatal(err)
	}
	followHarnesses(paths, "b")
	got, err := os.Readlink(filepath.Join(pair, "CLAUDE.md"))
	if err != nil {
		t.Fatalf("token-run folder not refreshed by followHarnesses: %v", err)
	}
	want, _ := filepath.Abs(newFile)
	if got != want {
		t.Errorf("symlink target = %q, want %q", got, want)
	}
}

func TestRunPool_TokenEdgeCases(t *testing.T) {
	// 1. Idle cross-profile pool member with unexpired token still relinks instead of token run.
	paths, _ := poolEnv(t)
	store := installTokens(t, "darwin", tokenToday)
	if out, err := storeToken(t, "c2", testToken); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	installFakeUsage(t, map[string]float64{"c1": 50, "c2": 10}, nil)
	installFakeLister(t, &fakeLister{}) // nobody busy
	c, stderr, err := prepRun(t, paths, "a", "--account", "auto:p", "--", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if dir, _ := envOf(c.Env, "CLAUDE_CONFIG_DIR"); dir != paths.AccountDir("c2") {
		t.Errorf("idle member with token used dir %q, want account dir %q", dir, paths.AccountDir("c2"))
	}
	if v, ok := envOf(c.Env, oauthTokenEnv); ok {
		t.Errorf("idle member relink set token env: %q", v)
	}
	if !strings.Contains(stderr, "relinked from b") {
		t.Errorf("idle member stderr = %q", stderr)
	}

	// 2. Busy pool member whose token is missing from store falls back to next candidate.
	paths2, _ := poolEnv(t)
	store2 := installTokens(t, "darwin", tokenToday)
	if out, err := storeToken(t, "c2", testToken); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	delete(store2.items, "ccp-account-token-c2") // binding still has token_created, secret missing
	installFakeUsage(t, map[string]float64{"c1": 50, "c2": 10}, nil)
	installFakeLister(t, &fakeLister{procs: []migration.ClaudeProcess{{PID: 7, ConfigDir: paths2.AccountDir("c2"), EnvKnown: true}}})
	c, stderr, err = prepRun(t, paths2, "a", "--account", "auto:p", "--", "claude")
	if err != nil {
		t.Fatalf("missing token should fall back to c1: %v", err)
	}
	if dir, _ := envOf(c.Env, "CLAUDE_CONFIG_DIR"); dir != paths2.AccountDir("c1") {
		t.Errorf("fallback dir = %q, want c1 %q", dir, paths2.AccountDir("c1"))
	}
	if !strings.Contains(stderr, "ccp: account c1 (pool p") {
		t.Errorf("fallback stderr = %q", stderr)
	}

	// 3. All cross-profile pool members busy with no unexpired token -> updated error message.
	paths3 := accountCmdEnv(t, "a", "b")
	if _, _, err := profile.LinkAccount(paths3, "c2", "b", false); err != nil {
		t.Fatal(err)
	}
	if err := profile.SetAccountPool(paths3.AccountDir("c2"), "p"); err != nil {
		t.Fatal(err)
	}
	installTokens(t, "darwin", tokenToday)
	installFakeLister(t, &fakeLister{procs: []migration.ClaudeProcess{{PID: 8, ConfigDir: paths3.AccountDir("c2"), EnvKnown: true}}})
	_, _, err = prepRun(t, paths3, "a", "--account", "auto:p", "--", "claude")
	if err == nil || !strings.Contains(err.Error(), "with no unexpired token ('ccp account token')") {
		t.Errorf("all busy err = %v", err)
	}
	_ = store
}

func TestAccountToken_SymlinkRollbackLoadAndPrompt(t *testing.T) {
	// 1. Non-darwin symlink refusal on both store and load.
	paths := accountCmdEnv(t, "a")
	if _, _, err := profile.LinkAccount(paths, "c1", "a", false); err != nil {
		t.Fatal(err)
	}
	installTokens(t, "linux", tokenToday)
	newTokenStore = func(string) migration.CredentialStore { return migration.FileStore{} }
	target := filepath.Join(t.TempDir(), "real-tok")
	if err := os.WriteFile(target, []byte(testToken), 0600); err != nil {
		t.Fatal(err)
	}
	tokPath := filepath.Join(paths.AccountDir("c1"), tokenFile)
	if err := os.Symlink(target, tokPath); err != nil {
		t.Fatal(err)
	}
	if _, err := storeToken(t, "c1", testToken); err == nil || !strings.Contains(err.Error(), "is a symlink") {
		t.Errorf("store symlink err = %v", err)
	}
	if _, err := loadAccountToken("c1", paths.AccountDir("c1")); err == nil || !strings.Contains(err.Error(), "is a symlink") {
		t.Errorf("load symlink err = %v", err)
	}

	// 2. Rollback deletes stored token when binding write fails.
	t.Run("rollback", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores directory permissions, so the binding write cannot be made to fail")
		}
		paths2 := accountCmdEnv(t, "a")
		if _, _, err := profile.LinkAccount(paths2, "c1", "a", false); err != nil {
			t.Fatal(err)
		}
		store := installTokens(t, "darwin", tokenToday)
		// Make account dir read-only so writeAccountBinding's CreateTemp fails.
		acctDir := paths2.AccountDir("c1")
		if err := os.Chmod(acctDir, 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(acctDir, 0755) })
		if _, err := storeToken(t, "c1", testToken); err == nil {
			t.Fatal("expected binding write failure")
		}
		os.Chmod(acctDir, 0755)
		if _, ok := store.items["ccp-account-token-c1"]; ok {
			t.Error("stored token was not rolled back after binding write failure")
		}
	})

	// 3. loadAccountToken errors when stored secret is missing or invalid.
	paths3, store3 := tokenAccountEnv(t, tokenToday)
	delete(store3.items, "ccp-account-token-c1")
	if _, err := loadAccountToken("c1", paths3.AccountDir("c1")); err == nil || !strings.Contains(err.Error(), "is missing") {
		t.Errorf("missing secret err = %v", err)
	}
	store3.items["ccp-account-token-c1"] = fakeCredItem{secret: []byte("not-a-token"), acct: tokenKeychainAcct}
	if _, err := loadAccountToken("c1", paths3.AccountDir("c1")); err == nil || !strings.Contains(err.Error(), "unusable") {
		t.Errorf("corrupt secret err = %v", err)
	}

	// 4. Interactive terminal prompt calls readTokenPrompt.
	paths4 := accountCmdEnv(t, "a")
	if _, _, err := profile.LinkAccount(paths4, "c1", "a", false); err != nil {
		t.Fatal(err)
	}
	store4 := installTokens(t, "darwin", tokenToday)
	oldTTY, oldPrompt := stdinIsTerminal, readTokenPrompt
	t.Cleanup(func() { stdinIsTerminal, readTokenPrompt = oldTTY, oldPrompt })
	prompted := false
	stdinIsTerminal = func() bool { return true }
	readTokenPrompt = func() ([]byte, error) {
		prompted = true
		return []byte(testToken), nil
	}
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "token", "c1") }); err != nil {
		t.Fatalf("prompt store failed: %v", err)
	}
	if !prompted {
		t.Error("readTokenPrompt was not called when stdinIsTerminal() == true")
	}
	if got := string(store4.items["ccp-account-token-c1"].secret); got != testToken {
		t.Errorf("stored token = %q", got)
	}
}

func TestRunToken_DropsInheritedTokenOnAutoPoolAndOrProfile(t *testing.T) {
	paths, _ := poolEnv(t)
	installTokens(t, "darwin", tokenToday)
	installFakeUsage(t, map[string]float64{"c1": 20, "c2": 60}, nil)
	installFakeLister(t, &fakeLister{})
	t.Setenv(oauthTokenEnv, "sk-ant-oat01-inherited")

	// --or-profile inside an account folder drops inherited CLAUDE_CODE_OAUTH_TOKEN.
	t.Setenv("CLAUDE_CONFIG_DIR", paths.AccountDir("c1"))
	c, _, err := prepRun(t, paths, "--account", "auto", "--or-profile", "--", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := envOf(c.Env, oauthTokenEnv); ok {
		t.Errorf("--or-profile account folder kept inherited token: %q", v)
	}

	// --account auto folder run drops inherited CLAUDE_CODE_OAUTH_TOKEN.
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	c, _, err = prepRun(t, paths, "a", "--account", "auto", "--", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := envOf(c.Env, oauthTokenEnv); ok {
		t.Errorf("--account auto kept inherited token: %q", v)
	}

	// --account auto:<pool> folder run drops inherited CLAUDE_CODE_OAUTH_TOKEN.
	c, _, err = prepRun(t, paths, "a", "--account", "auto:p", "--", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := envOf(c.Env, oauthTokenEnv); ok {
		t.Errorf("--account auto:p kept inherited token: %q", v)
	}
}
