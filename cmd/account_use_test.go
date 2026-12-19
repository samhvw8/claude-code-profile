package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/profile"
)

// accountUse runs 'ccp account use' and resets its flags afterwards.
func accountUse(t *testing.T, args ...string) (string, error) {
	t.Helper()
	reset := func() {
		accountUseProfile, accountUseHarness, accountUseGlobal, accountUseClear = "", profile.HarnessClaude, false, false
		for _, f := range []string{"profile", "harness", "global", "clear"} {
			accountUseCmd.Flags().Lookup(f).Changed = false
		}
	}
	reset() // cobra keeps flag values between Execute calls
	t.Cleanup(reset)
	return captureStdout(t, func() error { return runCcp(t, append([]string{"account", "use"}, args...)...) })
}

func ruleOf(t *testing.T, paths *config.Paths, name string) string {
	t.Helper()
	m, err := profile.LoadManifest(profile.ManifestPath(paths.ProfileDir(name)))
	if err != nil {
		t.Fatal(err)
	}
	return m.Account
}

func TestAccountUse_SetShowClear(t *testing.T) {
	paths := accountCmdEnv(t, "dev", "other")
	if _, _, err := profile.LinkAccount(paths, "w1", "dev"); err != nil {
		t.Fatal(err)
	}
	out, err := accountUse(t, "w1", "--profile", "dev")
	if err != nil {
		t.Fatal(err)
	}
	if got := ruleOf(t, paths, "dev"); got != "w1" {
		t.Errorf("rule = %q, want w1", got)
	}
	shim := globalShimPath(paths)
	if got := readFile(t, shim); got != globalShimScript() {
		t.Errorf("global shim:\n%s", got)
	}
	if !strings.Contains(out, "_.path") {
		t.Errorf("no PATH hint while claude is not the shim:\n%s", out)
	}
	if out, _ := accountUse(t, "--profile", "dev"); !strings.Contains(out, "account rule w1") {
		t.Errorf("show: %q", out)
	}
	if _, err := accountUse(t, "auto:company", "--profile", "other"); err != nil {
		t.Fatal(err)
	}
	if got := ruleOf(t, paths, "other"); got != "auto:company" {
		t.Errorf("rule = %q", got)
	}
	if _, err := accountUse(t, "--clear", "--profile", "dev"); err != nil {
		t.Fatal(err)
	}
	if got := ruleOf(t, paths, "dev"); got != "" {
		t.Errorf("cleared rule = %q", got)
	}
	// The manifest keeps every other field.
	m, _ := profile.LoadManifest(profile.ManifestPath(paths.ProfileDir("dev")))
	if m.Name != "dev" {
		t.Errorf("manifest name = %q", m.Name)
	}
}

// Without --profile the rule goes to the current profile: the project's
// CLAUDE_CONFIG_DIR, else the ~/.claude target.
func TestAccountUse_CurrentProfile(t *testing.T) {
	paths := accountCmdEnv(t, "dev", "proj")
	if err := os.Symlink(paths.ProfileDir("dev"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	if _, err := accountUse(t, "auto"); err != nil {
		t.Fatal(err)
	}
	if got := ruleOf(t, paths, "dev"); got != "auto" {
		t.Errorf("global profile rule = %q", got)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", paths.ProfileDir("proj"))
	if _, err := accountUse(t, "auto:p1"); err != nil {
		t.Fatal(err)
	}
	if got := ruleOf(t, paths, "proj"); got != "auto:p1" {
		t.Errorf("project profile rule = %q", got)
	}
	if got := ruleOf(t, paths, "dev"); got != "auto" {
		t.Errorf("global rule changed to %q", got)
	}
}

func TestAccountUse_Refusals(t *testing.T) {
	paths := accountCmdEnv(t, "dev", "other")
	if _, _, err := profile.LinkAccount(paths, "w2", "other"); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.CreateAgyAccount(paths, "g1"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"nope", "--profile", "dev"}, "does not exist"},
		{[]string{"w2", "--profile", "dev"}, "linked to profile"},
		{[]string{"g1", "--profile", "dev"}, "agy account"},
		{[]string{"auto:", "--profile", "dev"}, "pool name"},
		{[]string{"w2", "--clear", "--profile", "dev"}, "not both"},
		{[]string{"auto", "--profile", "missing"}, "profile not found"},
	} {
		if _, err := accountUse(t, tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: err = %v, want %q", tc.args, err, tc.want)
		}
	}
	if got := ruleOf(t, paths, "dev"); got != "" {
		t.Errorf("a refused rule was saved: %q", got)
	}
}

// ccp run --profile-rule (the global shim) runs on the loaded profile's rule,
// and with no rule or no usable account leaves the environment unchanged.
func TestRunProfileRule(t *testing.T) {
	paths := accountCmdEnv(t, "dev")
	if err := os.Symlink(paths.ProfileDir("dev"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "dir")
	run := func() string {
		t.Helper()
		os.Remove(out)
		if err := runCcp(t, "run", "--profile-rule", "--", "sh", "-c", "printf %s \"$CLAUDE_CONFIG_DIR\" > "+out); err != nil {
			t.Fatal(err)
		}
		return readFile(t, out)
	}
	setRule := func(rule string) {
		t.Helper()
		m, _ := profile.LoadManifest(profile.ManifestPath(paths.ProfileDir("dev")))
		m.Account = rule
		if err := m.Save(profile.ManifestPath(paths.ProfileDir("dev"))); err != nil {
			t.Fatal(err)
		}
	}

	if got := run(); got != "" {
		t.Errorf("no rule: CLAUDE_CONFIG_DIR = %q, want unset", got)
	}
	setRule("auto")
	if got := run(); got != "" {
		t.Errorf("auto, no account: CLAUDE_CONFIG_DIR = %q, want unset (the global login)", got)
	}
	acct, _, err := profile.LinkAccount(paths, "w1", "dev")
	if err != nil {
		t.Fatal(err)
	}
	if got := run(); got != "" {
		t.Errorf("auto, none logged in: CLAUDE_CONFIG_DIR = %q, want unset", got)
	}
	setRule("w1")
	if got := run(); got != acct {
		t.Errorf("named rule: CLAUDE_CONFIG_DIR = %q, want %q", got, acct)
	}
	setRule("gone")
	if got := run(); got != "" {
		t.Errorf("rule naming a missing account: CLAUDE_CONFIG_DIR = %q, want unset", got)
	}

	// A project profile folder stays as it is when no account is usable.
	setRule("auto")
	t.Setenv("CLAUDE_CONFIG_DIR", paths.ProfileDir("dev"))
	if got := run(); got != paths.ProfileDir("dev") {
		t.Errorf("project, none usable: CLAUDE_CONFIG_DIR = %q", got)
	}
	// A session already on an account keeps it.
	t.Setenv("CLAUDE_CONFIG_DIR", acct)
	if got := run(); got != acct {
		t.Errorf("inside an account session: CLAUDE_CONFIG_DIR = %q, want %q", got, acct)
	}

	for _, args := range [][]string{
		{"--profile-rule", "--account", "w1", "--", "x"},
		{"dev", "--profile-rule", "--", "x"},
		{"--profile-rule", "--or-profile", "--", "x"},
	} {
		if _, err := parseRunArgs(args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

// The global shim runs 'hordo run --profile-rule' with the next real claude,
// skipping itself, mise shims and any project .hordo/bin shim.
func TestGlobalShim_Exec(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "hordo", "bin")
	projBin := filepath.Join(dir, "proj", ".hordo", "bin")
	fakeBin := filepath.Join(dir, "fake")
	for _, d := range []string{bin, projBin, fakeBin} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(bin, "claude"), []byte(globalShimScript()), 0o755)
	os.WriteFile(filepath.Join(projBin, "claude"), []byte("#!/bin/sh\necho WRONG project shim\n"), 0o755)
	os.WriteFile(filepath.Join(fakeBin, "claude"), []byte("#!/bin/sh\necho real\n"), 0o755)
	os.WriteFile(filepath.Join(fakeBin, "hordo"), []byte("#!/bin/sh\necho \"hordo $*\"\n"), 0o755)
	cmd := exec.Command(filepath.Join(bin, "claude"), "-c", "hi")
	cmd.Env = []string{"PATH=" + strings.Join([]string{bin, projBin, fakeBin, "/usr/bin", "/bin"}, ":")}
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("shim: %v\n%s", err, got)
	}
	want := "hordo run --profile-rule -- " + filepath.Join(fakeBin, "claude") + " -c hi\n"
	if string(got) != want {
		t.Errorf("shim ran\n%q\nwant\n%q", got, want)
	}
}

func TestAccountUse_AgyHarnessRuleAndShim(t *testing.T) {
	paths := accountCmdEnv(t, "dev", "other")
	if _, err := profile.CreateAgyAccount(paths, "g1"); err != nil {
		t.Fatal(err)
	}
	if _, err := accountUse(t, "g1", "--profile", "dev", "--harness", "agy"); err != nil {
		t.Fatal(err)
	}
	m, err := profile.LoadManifest(profile.ManifestPath(paths.ProfileDir("dev")))
	if err != nil || m.AccountAgy != "g1" || m.Account != "" {
		t.Fatalf("manifest = %+v (err=%v)", m, err)
	}
	shim := globalShimPathFor(paths, profile.HarnessAgy)
	if got := readFile(t, shim); !strings.Contains(got, "command -v agy") || !strings.Contains(got, profileRuleFlag) {
		t.Errorf("agy global shim:\n%s", got)
	}

	// Running 'ccp run dev -- agy' automatically picks g1 from account_agy.
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ra, err := parseRunArgs([]string{"dev", "--", "agy"})
	if err != nil {
		t.Fatal(err)
	}
	cmd, release, err := prepareRunCmd(paths, ra)
	if release != nil {
		release()
	}
	if err != nil {
		t.Fatalf("prepareRunCmd(dev -- agy): %v", err)
	}
	if !strings.Contains(strings.Join(cmd.Args, " "), "antigravity-cli-hordo-g1") {
		t.Errorf("expected agy account g1 applied from account_agy, got args %v", cmd.Args)
	}

	if _, err := accountUse(t, "--clear", "--profile", "dev", "--harness", "agy"); err != nil {
		t.Fatal(err)
	}
	m, _ = profile.LoadManifest(profile.ManifestPath(paths.ProfileDir("dev")))
	if m.AccountAgy != "" {
		t.Errorf("cleared account_agy = %q", m.AccountAgy)
	}
}

func TestWorkspaceProfileInheritance_AllHarnesses(t *testing.T) {
	paths := accountCmdEnv(t, "default", "growtrics", "vlog")
	if err := os.Symlink(paths.ProfileDir("default"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	home := filepath.Dir(paths.HordoDir)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	// Stub all harness binaries outside ~/.ccp/bin.
	binDir := t.TempDir()
	for _, bin := range []string{"claude", "agy", "codex", "opencode", "omp", "pi"} {
		if err := os.WriteFile(filepath.Join(binDir, bin), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Create unbound codex account cx1 + set account_codex on growtrics.
	if _, err := profile.CreateCodexAccount(paths, "cx1"); err != nil {
		t.Fatal(err)
	}
	m, err := profile.LoadManifest(profile.ManifestPath(paths.ProfileDir("growtrics")))
	if err != nil {
		t.Fatal(err)
	}
	m.AccountCodex = "cx1"
	if err := m.Save(profile.ManifestPath(paths.ProfileDir("growtrics"))); err != nil {
		t.Fatal(err)
	}

	envVal := func(cmd *exec.Cmd, key string) string {
		prefix := key + "="
		val := ""
		for _, kv := range cmd.Env {
			if strings.HasPrefix(kv, prefix) {
				val = strings.TrimPrefix(kv, prefix)
			}
		}
		return val
	}

	// 1. Outside workspace (no CLAUDE_CONFIG_DIR, no HORDO_*_PROFILE/CCP_*_PROFILE): plain omp runs untouched.
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("HORDO_BYPASS", "")
	t.Setenv("CCP_BYPASS", "")
	for _, h := range profile.ShimmedHarnesses {
		t.Setenv(harnessProfileEnvVar(h), "")
		t.Setenv(legacyHarnessProfileEnvVar(h), "")
	}
	raPlain, plain, err := applyProfileRule(paths, runArgs{profileRule: true, command: []string{"omp"}})
	if err != nil || !plain {
		t.Fatalf("expected plain outside workspace, got plain=%v err=%v (%+v)", plain, err, raPlain)
	}

	// 2. Inside growtrics workspace (CLAUDE_CONFIG_DIR): agy, codex (with account cx1),
	// opencode, omp, and pi all inherit growtrics.
	t.Setenv("CLAUDE_CONFIG_DIR", paths.ProfileDir("growtrics"))
	for _, tc := range []struct {
		bin     string
		wantEnv string
		wantSub string
	}{
		{"codex", "CODEX_HOME", "growtrics--acct-cx1"},
		{"agy", "CLAUDE_CONFIG_DIR", paths.ProfileDir("growtrics")},
		{"opencode", "HORDO_PROFILE", "growtrics"},
		{"omp", "HORDO_PROFILE", "growtrics"},
		{"pi", "HORDO_PROFILE", "growtrics"},
	} {
		execCmd, rel, err := prepareRunCmd(paths, runArgs{profileRule: true, command: []string{tc.bin}})
		if rel != nil {
			rel()
		}
		if err != nil {
			t.Fatalf("workspace inherit %s: %v", tc.bin, err)
		}
		if got := envVal(execCmd, tc.wantEnv); !strings.Contains(got, tc.wantSub) {
			t.Errorf("%s %s = %q, want substring %q", tc.bin, tc.wantEnv, got, tc.wantSub)
		}
	}

	// 3. Per-harness override (HORDO_CODEX_PROFILE=vlog) overrides growtrics for codex only.
	t.Setenv("HORDO_CODEX_PROFILE", "vlog")
	codexCmd, relC, err := prepareRunCmd(paths, runArgs{profileRule: true, command: []string{"codex"}})
	if relC != nil {
		relC()
	}
	if err != nil {
		t.Fatalf("codex override vlog: %v", err)
	}
	if got := envVal(codexCmd, "CODEX_HOME"); !strings.Contains(got, string(filepath.Separator)+"vlog") || strings.Contains(got, "growtrics") {
		t.Errorf("codex CODEX_HOME = %q, want vlog (not growtrics)", got)
	}
	ompCmd, relO, err := prepareRunCmd(paths, runArgs{profileRule: true, command: []string{"omp"}})
	if relO != nil {
		relO()
	}
	if err != nil {
		t.Fatalf("omp while codex overridden: %v", err)
	}
	if got := envVal(ompCmd, "HORDO_PROFILE"); got != "growtrics" {
		t.Errorf("omp HORDO_PROFILE = %q, want growtrics", got)
	}
}

func TestGlobalShims_AllHarnessesAndBypass(t *testing.T) {
	paths := accountCmdEnv(t, "default")
	written, err := ensureAllGlobalShims(paths)
	if err != nil {
		t.Fatalf("ensureAllGlobalShims: %v", err)
	}
	if len(written) != len(globalShimmedHarnesses) {
		t.Fatalf("written = %v, want %v", written, globalShimmedHarnesses)
	}

	fakeReal := t.TempDir()
	for _, bin := range append([]string{"hordo"}, globalShimmedHarnesses...) {
		script := fmt.Sprintf("#!/bin/sh\necho \"REAL:%s ARGS:$*\"\n", bin)
		if err := os.WriteFile(filepath.Join(fakeReal, bin), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(fakeReal, "hordo"), []byte("#!/bin/sh\necho \"STUB_HORDO ARGS:$*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", globalBinDir(paths)+":"+fakeReal+":/usr/bin:/bin")

	// 1. opencode/omp/pi fast-path straight to real binary when neither env var is set.
	cmdFast := exec.Command(globalShimPathFor(paths, "omp"), "-p", "hi")
	cmdFast.Env = profile.WithEnv(os.Environ(), "CLAUDE_CONFIG_DIR=", "HORDO_OMP_PROFILE=", "CCP_OMP_PROFILE=", "HORDO_BYPASS=", "CCP_BYPASS=")
	if out, err := cmdFast.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "REAL:omp ARGS:-p hi" {
		t.Fatalf("omp fast-path = %q (err=%v)", string(out), err)
	}

	// 2. When CLAUDE_CONFIG_DIR is set, omp global shim routes via hordo run --profile-rule.
	cmdInherit := exec.Command(globalShimPathFor(paths, "omp"), "-p", "hi")
	cmdInherit.Env = profile.WithEnv(os.Environ(), "CLAUDE_CONFIG_DIR="+paths.ProfileDir("default"), "HORDO_OMP_PROFILE=", "CCP_OMP_PROFILE=", "HORDO_BYPASS=", "CCP_BYPASS=")
	wantInherit := fmt.Sprintf("STUB_HORDO ARGS:run --profile-rule -- %s -p hi", filepath.Join(fakeReal, "omp"))
	if out, err := cmdInherit.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != wantInherit {
		t.Fatalf("omp workspace inherit = %q, want %q (err=%v)", string(out), wantInherit, err)
	}

	// 3. codex global shim routes via hordo run --profile-rule, and HORDO_BYPASS=1 skips hordo.
	cmdCodex := exec.Command(globalShimPathFor(paths, "codex"), "exec", "ok")
	cmdCodex.Env = profile.WithEnv(os.Environ(), "HORDO_BYPASS=", "CCP_BYPASS=")
	wantCodex := fmt.Sprintf("STUB_HORDO ARGS:run --profile-rule -- %s exec ok", filepath.Join(fakeReal, "codex"))
	if out, err := cmdCodex.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != wantCodex {
		t.Fatalf("codex global shim = %q, want %q (err=%v)", string(out), wantCodex, err)
	}
	cmdBypass := exec.Command(globalShimPathFor(paths, "codex"), "exec", "ok")
	cmdBypass.Env = profile.WithEnv(os.Environ(), "HORDO_BYPASS=1")
	if out, err := cmdBypass.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "REAL:codex ARGS:exec ok" {
		t.Fatalf("codex HORDO_BYPASS = %q (err=%v)", string(out), err)
	}
}

func TestClearDanglingAccountRules_AndDoctorDetection(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	if _, err := profile.CreateAgyAccount(paths, "agy1"); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultHordoConfig()
	cfg.SetGlobalAccountRule(profile.HarnessAgy, "agy1")
	if err := cfg.Save(paths.HordoDir); err != nil {
		t.Fatal(err)
	}
	mgr := profile.NewManager(paths)
	p, err := mgr.Get("work")
	if err != nil {
		t.Fatal(err)
	}
	p.Manifest.SetAccountForHarness(profile.HarnessAgy, "agy1")
	if err := p.Manifest.Save(profile.ManifestPath(p.Path)); err != nil {
		t.Fatal(err)
	}

	if err := os.RemoveAll(paths.AccountDir("agy1")); err != nil {
		t.Fatal(err)
	}
	probs := checkAccounts(paths)
	if len(probs) < 2 {
		t.Fatalf("expected global and profile dangling rule warnings from doctor, got %v", probs)
	}
	clearDanglingAccountRules(paths, "agy1")
	if after := checkAccounts(paths); len(after) != 0 {
		t.Fatalf("expected 0 problems after clearDanglingAccountRules, got %v", after)
	}
}

func TestApplyProfileRule_AgySyncedProfileAndMissingOverrideError(t *testing.T) {
	paths := accountCmdEnv(t, "work", "synced")
	if _, err := profile.CreateAgyAccount(paths, "agy_s"); err != nil {
		t.Fatal(err)
	}
	mgr := profile.NewManager(paths)
	sp, err := mgr.Get("synced")
	if err != nil {
		t.Fatal(err)
	}
	sp.Manifest.SetAccountForHarness(profile.HarnessAgy, "agy_s")
	if err := sp.Manifest.Save(profile.ManifestPath(sp.Path)); err != nil {
		t.Fatal(err)
	}

	home := filepath.Dir(paths.HordoDir)
	t.Setenv("HORDO_AGY_CONFIG_DIR", filepath.Join(home, ".gemini"))
	t.Setenv("CCP_AGY_CONFIG_DIR", "")
	t.Setenv("HORDO_AGY_PROFILE", "")
	t.Setenv("CCP_AGY_PROFILE", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	_ = os.Remove(filepath.Join(home, ".claude"))
	// Global ~/.claude points to "work" while agy is synced to "synced".
	if err := os.Symlink(paths.ProfileDir("work"), filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.AgySync(paths, sp); err != nil {
		t.Fatal(err)
	}

	ra, plain, err := applyProfileRule(paths, runArgs{profileRule: true, command: []string{"agy"}})
	if err != nil || plain || ra.profile != "synced" || ra.account != "agy_s" {
		t.Fatalf("applyProfileRule agy global sync = (%+v, plain=%v, err=%v), want profile=synced account=agy_s", ra, plain, err)
	}

	t.Setenv("HORDO_AGY_PROFILE", "ghost")
	if _, _, err := applyProfileRule(paths, runArgs{profileRule: true, command: []string{"agy"}}); err == nil || !strings.Contains(err.Error(), "profile not found: ghost") {
		t.Fatalf("nonexistent HORDO_AGY_PROFILE err = %v, want profile not found", err)
	}
}
