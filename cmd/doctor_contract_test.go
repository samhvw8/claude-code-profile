package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func TestDoctorHarnessShimsCheck(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	t.Cleanup(func() {
		doctorFix = false
		doctorProbe = ""
	})
	if err := ensureHarnessShims(paths); err != nil {
		t.Fatal(err)
	}

	var issues, fixed int
	out, err := captureStdout(t, func() error {
		checkHarnessShims(paths, &issues, &fixed)
		return nil
	})
	if err != nil || issues != 0 || !strings.Contains(out, "Checking harness shims... OK (4)") {
		t.Fatalf("healthy checkHarnessShims: issues=%d out=%q err=%v", issues, out, err)
	}

	// Corrupt one shim and verify check catches it, then repairs with --fix.
	agyShim := filepath.Join(paths.HarnessBinDir(), "agy")
	if err := os.WriteFile(agyShim, []byte("#!/bin/sh\necho stale\n"), 0644); err != nil {
		t.Fatal(err)
	}
	issues, fixed = 0, 0
	outBad, _ := captureStdout(t, func() error {
		checkHarnessShims(paths, &issues, &fixed)
		return nil
	})
	if issues == 0 || !strings.Contains(outBad, "FAIL") || !strings.Contains(outBad, "agy") {
		t.Errorf("expected FAIL on stale shim, got issues=%d out=%q", issues, outBad)
	}

	doctorFix = true
	issues, fixed = 0, 0
	outFix, _ := captureStdout(t, func() error {
		checkHarnessShims(paths, &issues, &fixed)
		return nil
	})
	if issues != 0 || fixed != 1 || !strings.Contains(outFix, "FIXED") {
		t.Errorf("expected FIXED with --fix, got issues=%d fixed=%d out=%q", issues, fixed, outFix)
	}
}

func TestOpencodeMiniStandaloneAndOmpNoLeakProbe(t *testing.T) {
	paths, mgr, _ := setupStyleAndHarnessEnv(t)
	p2, err := mgr.Get("other")
	if err != nil {
		t.Fatal(err)
	}

	flags, _, _, err := profile.OpencodeSessionLaunch(paths, p2, "", []string{"mini"}, nil)
	if err != nil || !slices.Contains(flags, "--standalone") {
		t.Errorf("opencode mini = flags:%v err:%v, want --standalone", flags, err)
	}

	// ProbeOmpNoLeak rejects a simulated binary that leaks the global sentinel.
	tmp := t.TempDir()
	leakyExe := filepath.Join(tmp, "omp-leaky")
	if err := os.WriteFile(leakyExe, []byte("#!/bin/sh\necho '{\"id\":\"probe\",\"data\":{\"systemPrompt\":\"CCP_PROBE_GLOBAL_STYLE_LEAK\"}}'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := profile.ProbeOmpNoLeak(leakyExe, tmp); err == nil || !strings.Contains(err.Error(), "leaked") {
		t.Errorf("expected ProbeOmpNoLeak failure on leaky stub, got %v", err)
	}

	// ProbeOmpNoLeak passes when only the render marker is emitted.
	cleanExe := filepath.Join(tmp, "omp-clean")
	if err := os.WriteFile(cleanExe, []byte("#!/bin/sh\necho '{\"id\":\"probe\",\"data\":{\"systemPrompt\":\"CCP_PROBE_RENDER_CTX_OK\"}}'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := profile.ProbeOmpNoLeak(cleanExe, tmp); err != nil {
		t.Errorf("expected ProbeOmpNoLeak success on clean stub, got %v", err)
	}
}

func TestRunProfileStyleAndClaudeStyleFlag_MissingProfile(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	styleProfile = "nonexistent"
	t.Cleanup(func() { styleProfile = "" })

	err := runProfileStyle(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "profile not found") {
		t.Errorf("runProfileStyle nonexistent = %v, want 'profile not found'", err)
	}

	_, err = applyClaudeStyleFlag(paths, "nonexistent", "concise", []string{"claude"})
	if err == nil || !strings.Contains(err.Error(), "profile not found") {
		t.Errorf("applyClaudeStyleFlag nonexistent = %v, want 'profile not found'", err)
	}
}

func TestCLIFlagContracts(t *testing.T) {
	topExpected := []string{
		"account", "agy", "bundle", "config", "doctor", "env", "find",
		"harness", "hub", "init", "install", "link", "migrate", "omp",
		"opencode", "pi", "plugin", "profile", "project", "reset", "run",
		"session", "source", "status", "template", "unlink", "usage",
		"use", "which",
	}
	for _, name := range topExpected {
		if cmd, _, err := rootCmd.Find([]string{name}); err != nil || cmd == nil || cmd == rootCmd {
			t.Errorf("missing expected top-level command/alias %q (cmd=%v err=%v)", name, cmd, err)
		}
	}

	flagContracts := []struct {
		path  []string
		flags []string
	}{
		{[]string{"hub", "add"}, []string{"from-profile", "replace"}},
		{[]string{"use"}, []string{"harness", "local", "clear", "global", "show"}},
		{[]string{"doctor"}, []string{"probe", "fix"}},
		{[]string{"profile", "style"}, []string{"profile"}},
	}
	for _, fc := range flagContracts {
		cmd, _, err := rootCmd.Find(fc.path)
		if err != nil || cmd == nil {
			t.Fatalf("command path %v not found: %v", fc.path, err)
		}
		for _, fl := range fc.flags {
			if cmd.Flags().Lookup(fl) == nil {
				t.Errorf("command %q missing required flag --%s", cmd.CommandPath(), fl)
			}
		}
	}
	// 'ccp run' uses DisableFlagParsing + parseRunArgs for --style / --account.
	ra, err := parseRunArgs([]string{"dev", "--style", "concise", "--", "agy"})
	if err != nil || ra.style != "concise" || ra.profile != "dev" {
		t.Errorf("parseRunArgs --style contract failed: ra=%+v err=%v", ra, err)
	}
	_ = cobra.Command{}
}
