package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func TestAdversarial_SameProfilePoolNeverCrossRelinksRace(t *testing.T) {
	paths, _ := poolEnv(t)
	// c2 belongs to profile b in pool p with lower usage (5%), while c1 belongs to profile a in pool p (80%).
	// Profile a must ALWAYS select c1 and NEVER cross-relink c2 from profile b.
	installFakeUsage(t, map[string]float64{"c1": 80, "c2": 5, "c3": 0}, nil)

	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ra := runArgs{
				profile: "a",
				account: "auto:p",
				command: []string{"claude", "--version"},
			}
			c, rel, err := prepareRunCmd(paths, ra)
			if err != nil {
				errs <- err
				return
			}
			defer rel()

			var cfgDir string
			for _, kv := range c.Env {
				if strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") {
					cfgDir = strings.TrimPrefix(kv, "CLAUDE_CONFIG_DIR=")
					break
				}
			}
			if filepath.Base(cfgDir) != "c1" {
				errs <- fmt.Errorf("expected same-profile c1, got CLAUDE_CONFIG_DIR=%q", cfgDir)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// Verify c2 binding to profile b was untouched.
	profC2, poolC2 := boundTo(t, paths, "c2")
	if profC2 != "b" || poolC2 != "p" {
		t.Fatalf("c2 binding drifted after concurrent pooled prepareRunCmd: (%q, %q)", profC2, poolC2)
	}
}

func TestAdversarial_ConcurrentPrepareRunAndProfileSwitch(t *testing.T) {
	paths := accountCmdEnv(t, "work", "personal")
	home := filepath.Dir(paths.GlobalClaudeDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	fakeBin := t.TempDir()
	for _, bin := range []string{"claude", "agy", "codex", "opencode", "omp", "pi"} {
		if err := os.WriteFile(filepath.Join(fakeBin, bin), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := profile.CreateAgyAccount(paths, "agy-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.CreateCodexAccount(paths, "codex-1"); err != nil {
		t.Fatal(err)
	}

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers*3)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			prof := "work"
			if id%2 == 1 {
				prof = "personal"
			}
			cases := []runArgs{
				{profile: prof, account: "agy-1", style: "none", command: []string{"agy"}},
				{profile: prof, account: "codex-1", command: []string{"codex"}},
				{profile: prof, command: []string{"pi"}},
				{profile: prof, command: []string{"opencode"}},
			}
			for _, ra := range cases {
				c, rel, err := prepareRunCmd(paths, ra)
				if err != nil {
					errs <- fmt.Errorf("profile=%s cmd=%v: %w", prof, ra.command, err)
					return
				}
				rel()
				if len(c.Args) == 0 {
					errs <- fmt.Errorf("empty cmd args for %+v", ra)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}
