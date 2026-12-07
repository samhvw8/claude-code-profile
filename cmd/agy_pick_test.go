package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/accountusage"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

// An agy pool is picked by least recent use, through the real usage reader,
// and no usage read ever starts agy (the fake agy on PATH records any start).
func TestRunPool_AgyPicksLeastRecentlyUsedWithoutRunningAgy(t *testing.T) {
	paths := accountCmdEnv(t, "a", "b")
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "agy-ran")
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte("#!/bin/sh\necho ran >> "+marker+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	setupAgyAccount(t, paths, "g1", "a", "p", true)
	setupAgyAccount(t, paths, "g2", "b", "p", true)
	setupAgyAccount(t, paths, "g3", "b", "p", false)
	now := time.Now()
	if err := accountusage.Touch(paths.AccountDir("g1"), now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := accountusage.Touch(paths.AccountDir("g2"), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	// g2 has a usage read saved by an older ccp that would rank it last.
	old := `{"last":{"fetched_at":"` + now.Format(time.RFC3339) + `","five_hour":{"utilization":99}}}`
	if err := os.WriteFile(filepath.Join(paths.AccountDir("g2"), accountusage.UsageFile), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	home := filepath.Dir(paths.GlobalClaudeDir)
	orig := newAccountUsageReader
	newAccountUsageReader = func() (*accountusage.Reader, error) {
		return &accountusage.Reader{Store: &fakeAccountStore{}, GOOS: "linux", Now: time.Now, FreshFor: accountusage.FreshFor, HomeDir: home}, nil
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
	if !strings.Contains(joined, "--gemini_dir="+paths.RenderDir(profile.HarnessAgy, "a")) ||
		!strings.Contains(joined, "/"+profile.AgyAppDataDirName("g2")) {
		t.Errorf("args = %v", c.Args)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a usage read started agy")
	}
}
