package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/accountusage"
	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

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

// An agy pool picks by live/cached 'agy usage --json' quota and falls back to
// least recent use when usage is unavailable; a codex pool picks by LRU.
func TestRunPool_AgyQuotaAndCodexLRU(t *testing.T) {
	paths := accountCmdEnv(t, "a", "b")
	bin := t.TempDir()
	agyScript := `#!/bin/sh
case "$*" in
  *"antigravity-cli-ccp-g1 usage --json"*)
    echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.10},{"window":"weekly","remaining_fraction":0.50}]}]}}}'
    ;;
  *"antigravity-cli-ccp-g2 usage --json"*)
    echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.85},{"window":"weekly","remaining_fraction":0.90}]}]}}}'
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(agyScript), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	setupAgyAccount(t, paths, "g1", "a", "p", true)
	setupAgyAccount(t, paths, "g2", "b", "p", true)
	setupAgyAccount(t, paths, "g3", "b", "p", false)

	home := filepath.Dir(paths.GlobalClaudeDir)
	orig := newAccountUsageReader
	newAccountUsageReader = func() (*accountusage.Reader, error) {
		return &accountusage.Reader{Store: &fakeAccountStore{}, GOOS: "linux", Now: time.Now, FreshFor: accountusage.FreshFor, HomeDir: home, AgyTimeout: 2 * time.Second}, nil
	}
	t.Cleanup(func() { newAccountUsageReader = orig })

	c, stderr, err := prepRun(t, paths, "a", "--account", "auto:p")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr, "ccp: account g2 (pool p,") {
		t.Errorf("pick: %q", stderr)
	}
	joined := strings.Join(c.Args, " ")
	if !strings.Contains(joined, "--gemini_dir="+paths.RenderDir(profile.HarnessAgy, "a")+"--") ||
		!strings.Contains(joined, "/"+profile.AgyAppDataDirName("g2")) {
		t.Errorf("args = %v", c.Args)
	}

	// Codex pool picks by LRU and starts codex automatically.
	for _, cx := range []struct {
		name, prof string
		used       time.Duration
		loggedIn   bool
	}{
		{"cx1", "a", -time.Minute, true},
		{"cx2", "b", -time.Hour, true},
		{"cx3", "b", 0, false},
	} {
		dir, err := profile.CreateCodexAccount(paths, cx.name)
		if err != nil {
			t.Fatal(err)
		}
		if err := profile.SetAccountPool(dir, "cpool"); err != nil {
			t.Fatal(err)
		}
		if cx.loggedIn {
			if err := os.WriteFile(profile.CodexTokenPath(paths, cx.name), []byte(`{"auth_mode":"apikey"}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if cx.used != 0 {
			if err := accountusage.Touch(dir, time.Now().Add(cx.used)); err != nil {
				t.Fatal(err)
			}
		}
	}
	c2, stderr2, err := prepRun(t, paths, "a", "--account", "auto:cpool")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr2, "every account of pool cpool is codex; starting codex") || !strings.Contains(stderr2, "ccp: account cx2 (pool cpool,") {
		t.Errorf("codex pool pick stderr = %q", stderr2)
	}
	if filepath.Base(c2.Path) != "codex" {
		t.Errorf("expected codex binary, got %v", c2.Path)
	}
}
