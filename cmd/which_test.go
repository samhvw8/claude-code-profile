package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/profile"
)

func runWhichCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	reset := func() {
		whichPathFlag, whichAllFlag, whichHarnessFlag, whichJSONFlag = false, false, "", false
		for _, f := range []string{"path", "all", "harness", "json"} {
			if fl := whichCmd.Flags().Lookup(f); fl != nil {
				fl.Changed = false
			}
		}
	}
	reset()
	t.Cleanup(reset)
	return captureStdout(t, func() error {
		return runCcp(t, append([]string{"which"}, args...)...)
	})
}

func TestWhich_BackwardsCompatibleAndErrors(t *testing.T) {
	paths := accountCmdEnv(t, "default", "growtrics")
	if err := os.Symlink(paths.ProfileDir("default"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	out, err := runWhichCmd(t)
	if err != nil || strings.TrimSpace(out) != "default" {
		t.Fatalf("bare which = %q, err=%v; want default", out, err)
	}
	outPath, err := runWhichCmd(t, "--path")
	if err != nil || strings.TrimSpace(outPath) != paths.ProfileDir("default") {
		t.Fatalf("which --path = %q, err=%v", outPath, err)
	}

	t.Setenv("CLAUDE_CONFIG_DIR", paths.ProfileDir("growtrics"))
	outEnv, err := runWhichCmd(t)
	if err != nil || strings.TrimSpace(outEnv) != "growtrics (from CLAUDE_CONFIG_DIR)" {
		t.Fatalf("which CLAUDE_CONFIG_DIR = %q, err=%v", outEnv, err)
	}

	for _, args := range [][]string{
		{"--all", "--path"},
		{"--all", "--harness", "codex"},
		{"--json", "--path"},
	} {
		if _, err := runWhichCmd(t, args...); err == nil {
			t.Errorf("expected error for %v", args)
		}
	}
}

func TestWhich_AllAndSingleHarnessStates(t *testing.T) {
	paths := accountCmdEnv(t, "default", "growtrics", "vlog")
	if err := os.Symlink(paths.ProfileDir("default"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	home := os.Getenv("HOME")
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("OPENCODE_CONFIG_DIR", filepath.Join(home, ".config", "opencode"))
	t.Setenv("OMP_AGENT_DIR", filepath.Join(home, ".omp", "agent"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(home, ".pi", "agent"))
	t.Setenv("HORDO_BYPASS", "")
	t.Setenv("CCP_BYPASS", "")
	for _, h := range profile.ShimmedHarnesses {
		t.Setenv(harnessProfileEnvVar(h), "")
		t.Setenv(legacyHarnessProfileEnvVar(h), "")
	}

	// Install global shims + shadow pi with a plain fake binary outside ~/.hordo/bin.
	if _, err := ensureAllGlobalShims(paths); err != nil {
		t.Fatal(err)
	}
	fakeOther := t.TempDir()
	for _, bin := range []string{"claude", "agy", "codex", "opencode", "omp", "pi"} {
		if err := os.WriteFile(filepath.Join(fakeOther, bin), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(globalShimPathFor(paths, "pi")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", globalBinDir(paths)+string(os.PathListSeparator)+fakeOther)

	// Globally sync codex to vlog while claude global symlink is default.
	mgr := profile.NewManager(paths)
	pVlog, err := mgr.Get("vlog")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profile.CodexSync(paths, pVlog); err != nil {
		t.Fatal(err)
	}

	// Bind codex account cx1 to growtrics for account_rule column verification.
	if _, err := profile.CreateCodexAccount(paths, "cx1"); err != nil {
		t.Fatal(err)
	}
	mGrow, err := profile.LoadManifest(profile.ManifestPath(paths.ProfileDir("growtrics")))
	if err != nil {
		t.Fatal(err)
	}
	mGrow.AccountCodex = "cx1"
	if err := mGrow.Save(profile.ManifestPath(paths.ProfileDir("growtrics"))); err != nil {
		t.Fatal(err)
	}

	// State 1: Outside workspace -> claude=default, codex=vlog (global ~/.codex), pi=not synced shadowed.
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	out1, err := runWhichCmd(t, "--all", "--json")
	if err != nil {
		t.Fatalf("which --all --json (outside): %v", err)
	}
	var res1 struct {
		GlobalProfile    string              `json:"global_profile"`
		WorkspaceProfile string              `json:"workspace_profile"`
		Harnesses        []harnessWhichEntry `json:"harnesses"`
	}
	if err := json.Unmarshal([]byte(out1), &res1); err != nil {
		t.Fatalf("unmarshal state 1: %v\n%s", err, out1)
	}
	byHarness := func(list []harnessWhichEntry) map[string]harnessWhichEntry {
		m := make(map[string]harnessWhichEntry, len(list))
		for _, e := range list {
			m[e.Harness] = e
		}
		return m
	}
	m1 := byHarness(res1.Harnesses)
	if m1["claude"].Profile != "default" || !strings.Contains(m1["claude"].Source, "global") {
		t.Errorf("state 1 claude = %+v", m1["claude"])
	}
	if m1["codex"].Profile != "vlog" || !strings.Contains(m1["codex"].Source, "global") || m1["codex"].ShimStatus != "global" {
		t.Errorf("state 1 codex = %+v", m1["codex"])
	}
	if m1["pi"].Profile != "-" || m1["pi"].ShimStatus != "shadowed" {
		t.Errorf("state 1 pi = %+v", m1["pi"])
	}

	// State 2: Inside growtrics workspace -> all 6 inherit growtrics; codex carries account_rule cx1.
	t.Setenv("CLAUDE_CONFIG_DIR", paths.ProfileDir("growtrics"))
	var out2 string
	err2 := captureStderr(t, func() {
		out2, err = runWhichCmd(t, "--all")
	})
	if err != nil {
		t.Fatalf("which --all (growtrics): %v", err)
	}
	if !strings.Contains(err2, "pi have active overrides") {
		t.Errorf("expected shadowed note for pi on stderr, got %q", err2)
	}
	for _, want := range []string{"HARNESS", "growtrics", "CLAUDE_CONFIG_DIR", "cx1", "global"} {
		if !strings.Contains(out2, want) {
			t.Errorf("which --all missing %q:\n%s", want, out2)
		}
	}

	// State 3: HORDO_CODEX_PROFILE=vlog overrides growtrics for codex only; test --harness codex [--path].
	t.Setenv("HORDO_CODEX_PROFILE", "vlog")
	outCodex, err := runWhichCmd(t, "--harness", "codex")
	if err != nil || !strings.Contains(outCodex, "vlog (HORDO_CODEX_PROFILE)") {
		t.Fatalf("which --harness codex = %q (err=%v)", outCodex, err)
	}
	outCodexPath, err := runWhichCmd(t, "--harness", "codex", "--path")
	if err != nil || strings.TrimSpace(outCodexPath) != paths.ProfileDir("vlog") {
		t.Fatalf("which --harness codex --path = %q (err=%v)", outCodexPath, err)
	}
	outOmp, err := runWhichCmd(t, "--harness", "omp", "--json")
	if err != nil {
		t.Fatalf("which --harness omp --json: %v", err)
	}
	var ompEntry harnessWhichEntry
	if err := json.Unmarshal([]byte(outOmp), &ompEntry); err != nil {
		t.Fatal(err)
	}
	if ompEntry.Profile != "growtrics" || ompEntry.Source != "CLAUDE_CONFIG_DIR" {
		t.Errorf("omp while codex overridden = %+v", ompEntry)
	}

	// State 4: HORDO_BYPASS=1 reverts codex to its global synced profile (vlog).
	t.Setenv("HORDO_CODEX_PROFILE", "")
	t.Setenv("CCP_CODEX_PROFILE", "")
	t.Setenv("HORDO_BYPASS", "1")
	outBypass, err := runWhichCmd(t, "-H", "codex", "-j")
	if err != nil {
		t.Fatal(err)
	}
	var bypassEntry harnessWhichEntry
	if err := json.Unmarshal([]byte(outBypass), &bypassEntry); err != nil {
		t.Fatal(err)
	}
	if bypassEntry.Profile != "vlog" || !strings.Contains(bypassEntry.ShimStatus, "bypassed") {
		t.Errorf("bypass codex entry = %+v", bypassEntry)
	}
	_ = config.ResolvePaths
}

func TestWhich_BypassClearsRuleAndMissingEnvSourceAndTrimmedEnv(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	cfg := config.DefaultHordoConfig()
	cfg.SetGlobalAccountRule(profile.HarnessCodex, "cx1")
	if err := cfg.Save(paths.HordoDir); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.CreateCodexAccount(paths, "cx1"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HORDO_BYPASS", "1")
	t.Setenv("CCP_BYPASS", "")
	t.Setenv("HORDO_CODEX_PROFILE", "work")
	t.Setenv("CCP_CODEX_PROFILE", "")
	bypassEntry := resolveHarnessWhich(paths, profile.HarnessCodex, "work")
	if bypassEntry.AccountRule != "" {
		t.Errorf("bypass entry still has AccountRule=%q", bypassEntry.AccountRule)
	}
	t.Setenv("HORDO_BYPASS", "")
	t.Setenv("HORDO_AGY_PROFILE", "ghost")
	t.Setenv("CCP_AGY_PROFILE", "")
	missingEntry := resolveHarnessWhich(paths, profile.HarnessAgy, "work")
	if !strings.Contains(missingEntry.Source, "not found") || missingEntry.ProfilePath != "" {
		t.Errorf("missing profile entry = %+v, want (not found) source and empty path", missingEntry)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "  "+paths.ProfileDir("work")+"  ")
	out, err := runWhichCmd(t)
	if err != nil || !strings.Contains(out, "work") {
		t.Fatalf("trimmed CLAUDE_CONFIG_DIR output = %q, err=%v", out, err)
	}
}
