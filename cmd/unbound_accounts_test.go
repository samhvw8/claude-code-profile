package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/accountusage"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func resetAccountAddFlags(t *testing.T) {
	t.Helper()
	reset := func() {
		accountAddHarness, accountAddPool = profile.HarnessClaude, ""
		accountAddCmd.Flags().Lookup("harness").Changed = false
		accountAddCmd.Flags().Lookup("pool").Changed = false
	}
	reset()
	t.Cleanup(reset)
}

func installFakeCodex(t *testing.T, binDir, recordFile string) {
	t.Helper()
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n{\n  printf 'ARGV=%s\\n' \"$*\"\n  printf 'CODEX_HOME=%s\\n' \"$CODEX_HOME\"\n  printf 'CCP_PROFILE=%s\\n' \"$CCP_PROFILE\"\n} > " + recordFile + "\n"
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestUnboundAccounts_ZeroProfileMatrix(t *testing.T) {
	paths := accountCmdEnv(t) // zero profiles created!
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(filepath.Dir(paths.GlobalClaudeDir), ".config"))
	resetAccountAddFlags(t)

	binDir := filepath.Join(t.TempDir(), "bin")
	agyRecord := filepath.Join(t.TempDir(), "agy-ran")
	codexRecord := filepath.Join(t.TempDir(), "codex-ran")
	installFakeAgy(t, binDir, agyRecord)
	installFakeCodex(t, binDir, codexRecord)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	// Create unbound agy & codex accounts with zero profiles on disk.
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "add", "g1", "--harness", "agy") }); err != nil {
		t.Fatalf("account add g1: %v", err)
	}
	resetAccountAddFlags(t)
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "add", "cx1", "--harness", "codex") }); err != nil {
		t.Fatalf("account add cx1: %v", err)
	}

	// Binding files omit profile.
	for _, name := range []string{"g1", "cx1"} {
		raw, err := os.ReadFile(filepath.Join(paths.AccountDir(name), profile.AccountFile))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "profile") {
			t.Errorf("%s binding unexpectedly contains profile:\n%s", name, raw)
		}
	}

	// Sign-in markers & usage.
	agyDataDir, err := profile.AgyAccountDataDir("g1")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyDataDir, "antigravity-oauth-token"), []byte("tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	installFakeUsage(t, map[string]float64{"g1": 15}, nil)
	if err := os.WriteFile(profile.CodexTokenPath(paths, "cx1"), []byte(`{"auth_mode":"apikey"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Set global auto rules for agy and codex with no active profile.
	if _, err := accountUse(t, "auto", "-g", "--harness", "agy"); err != nil {
		t.Fatalf("account use auto -g --harness agy: %v", err)
	}
	if _, err := accountUse(t, "auto", "-g", "--harness", "codex"); err != nil {
		t.Fatalf("account use auto -g --harness codex: %v", err)
	}

	// Direct named runs, auto runs, and shim (--profile-rule) runs all succeed profileless.
	for _, tc := range []struct {
		args       []string
		recordFile string
		wantSub    string
	}{
		{[]string{"run", "--account", "g1"}, agyRecord, "antigravity-cli-ccp-g1"},
		{[]string{"run", "--account", "auto", "--", "agy"}, agyRecord, "antigravity-cli-ccp-g1"},
		{[]string{"run", "--profile-rule", "--", "agy"}, agyRecord, "antigravity-cli-ccp-g1"},
		{[]string{"run", "--account", "cx1", "--", "codex"}, codexRecord, "_none--acct-cx1"},
		{[]string{"run", "--account", "auto", "--", "codex"}, codexRecord, "_none--acct-cx1"},
		{[]string{"run", "--profile-rule", "--", "codex"}, codexRecord, "_none--acct-cx1"},
	} {
		os.Remove(tc.recordFile)
		if _, err := stderrOf(t, func() error { return runCcp(t, tc.args...) }); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		got, err := os.ReadFile(tc.recordFile)
		if err != nil || !strings.Contains(string(got), tc.wantSub) {
			t.Errorf("%v output = %q (err=%v), want %q", tc.args, got, err, tc.wantSub)
		}
	}
}

func TestUnboundAccounts_MultiProfileGlobalAndOverrideMatrix(t *testing.T) {
	paths := accountCmdEnv(t, "alpha", "beta", "gamma")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(filepath.Dir(paths.GlobalClaudeDir), ".config"))

	binDir := filepath.Join(t.TempDir(), "bin")
	agyRecord := filepath.Join(t.TempDir(), "agy-ran")
	codexRecord := filepath.Join(t.TempDir(), "codex-ran")
	installFakeAgy(t, binDir, agyRecord)
	installFakeCodex(t, binDir, codexRecord)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	for _, tc := range []struct {
		name string
		pct  string
	}{
		{"g1", "10"},
		{"g2", "80"},
	} {
		if _, err := profile.CreateAgyAccount(paths, tc.name); err != nil {
			t.Fatal(err)
		}
		dataDir, err := profile.AgyAccountDataDir(tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "antigravity-oauth-token"), []byte("tok"), 0o600); err != nil {
			t.Fatal(err)
		}
		usageJSON := `{"last":{"fetched_at":"2099-01-01T00:00:00Z","five_hour":{"utilization":` + tc.pct + `},"seven_day":{"utilization":` + tc.pct + `}}}`
		if err := os.WriteFile(filepath.Join(paths.AccountDir(tc.name), ".ccp-usage.json"), []byte(usageJSON), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := profile.CreateCodexAccount(paths, "cx1"); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.CreateCodexAccount(paths, "cx2"); err != nil {
		t.Fatal(err)
	}
	for _, cx := range []string{"cx1", "cx2"} {
		if err := os.WriteFile(profile.CodexTokenPath(paths, cx), []byte(`{"auth_mode":"apikey"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	if err := accountusage.Touch(paths.AccountDir("cx1"), now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := accountusage.Touch(paths.AccountDir("cx2"), now.Add(-1*time.Hour)); err != nil {
		t.Fatal(err)
	}

	// One global rule serves alpha, beta, and gamma; override beta only for agy.
	if _, err := accountUse(t, "auto", "-g", "--harness", "agy"); err != nil {
		t.Fatal(err)
	}
	if _, err := accountUse(t, "auto", "-g", "--harness", "codex"); err != nil {
		t.Fatal(err)
	}
	if _, err := accountUse(t, "g2", "--profile", "beta", "--harness", "agy"); err != nil {
		t.Fatal(err)
	}

	// agy across alpha (global->g1), beta (override->g2), gamma (global->g1), beta + explicit --account g1 (->g1).
	for _, tc := range []struct {
		prof, wantAcct string
		extra          []string
	}{
		{"alpha", "g1", nil},
		{"beta", "g2", nil},
		{"gamma", "g1", nil},
		{"beta", "g1", []string{"--account", "g1"}},
	} {
		os.Remove(agyRecord)
		t.Setenv("CLAUDE_CONFIG_DIR", paths.ProfileDir(tc.prof))
		var args []string
		if len(tc.extra) > 0 {
			args = append([]string{"run"}, tc.extra...)
		} else {
			args = []string{"run", "--profile-rule"}
		}
		args = append(args, "--", "agy")
		if _, err := stderrOf(t, func() error { return runCcp(t, args...) }); err != nil {
			t.Fatalf("%s (%v): %v", tc.prof, args, err)
		}
		got, _ := os.ReadFile(agyRecord)
		if !strings.Contains(string(got), "antigravity-cli-ccp-"+tc.wantAcct) {
			t.Errorf("%s (%v) ran:\n%s\nwant %s", tc.prof, args, got, tc.wantAcct)
		}
	}

	// codex across alpha, beta, gamma picks LRU cx1 on alpha then rotates cx2 on beta.
	os.Remove(codexRecord)
	t.Setenv("CLAUDE_CONFIG_DIR", paths.ProfileDir("alpha"))
	if _, err := stderrOf(t, func() error { return runCcp(t, "run", "--profile-rule", "--", "codex") }); err != nil {
		t.Fatalf("codex alpha: %v", err)
	}
	if got, _ := os.ReadFile(codexRecord); !strings.Contains(string(got), "alpha--acct-cx1") {
		t.Errorf("codex alpha got:\n%s", got)
	}
	os.Remove(codexRecord)
	t.Setenv("CLAUDE_CONFIG_DIR", paths.ProfileDir("beta"))
	if _, err := stderrOf(t, func() error { return runCcp(t, "run", "--profile-rule", "--", "codex") }); err != nil {
		t.Fatalf("codex beta: %v", err)
	}
	if got, _ := os.ReadFile(codexRecord); !strings.Contains(string(got), "beta--acct-cx2") {
		t.Errorf("codex beta got:\n%s", got)
	}

	// Inspection: ccp account list shows '-' under PROFILE and global rules under Account rules.
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	listOut, err := captureStdout(t, func() error { return runCcp(t, "account", "list") })
	if err != nil {
		t.Fatalf("account list: %v", err)
	}
	for _, want := range []string{"global (agy)", "global (codex)", "beta (agy)"} {
		if !strings.Contains(listOut, want) {
			t.Errorf("account list missing %q:\n%s", want, listOut)
		}
	}

	// ccp which --all --json shows global scope on alpha/default and profile scope on beta.
	t.Setenv("CLAUDE_CONFIG_DIR", paths.ProfileDir("beta"))
	whichBeta, err := runWhichCmd(t, "--all", "--json")
	if err != nil {
		t.Fatalf("which beta: %v", err)
	}
	var betaPayload struct {
		Harnesses []harnessWhichEntry `json:"harnesses"`
	}
	if err := json.Unmarshal([]byte(whichBeta), &betaPayload); err != nil {
		t.Fatal(err)
	}
	foundAgy, foundCodex := false, false
	for _, h := range betaPayload.Harnesses {
		if h.Harness == profile.HarnessAgy {
			foundAgy = true
			if h.AccountRule != "g2" || h.AccountRuleScope != "profile" {
				t.Errorf("beta agy which = %+v", h)
			}
		}
		if h.Harness == profile.HarnessCodex {
			foundCodex = true
			if h.AccountRule != "auto" || h.AccountRuleScope != "global" {
				t.Errorf("beta codex which = %+v", h)
			}
		}
	}
	if !foundAgy || !foundCodex {
		t.Errorf("missing agy/codex in which output: %+v", betaPayload.Harnesses)
	}

	// Profile delete succeeds with zero agy/codex notes.
	t.Cleanup(func() { deleteForce = false })
	delOut, err := captureStdout(t, func() error { return runCcp(t, "profile", "delete", "alpha", "--force") })
	if err != nil {
		t.Fatalf("delete alpha: %v", err)
	}
	if strings.Contains(delOut, "g1") || strings.Contains(delOut, "cx1") {
		t.Errorf("unexpected agy/codex note on profile delete:\n%s", delOut)
	}
}

func TestUnboundAccounts_LegacyCompatAndRefusals(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	resetAccountAddFlags(t)

	binDir := filepath.Join(t.TempDir(), "bin")
	agyRecord := filepath.Join(t.TempDir(), "agy-ran")
	installFakeAgy(t, binDir, agyRecord)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	// Legacy .ccp-account.toml with profile = "deleted-profile" reads cleanly as unbound.
	if _, err := profile.CreateAgyAccount(paths, "legacyAgy"); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.CreateCodexAccount(paths, "legacyCodex"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, harness string }{
		{"legacyAgy", "agy"},
		{"legacyCodex", "codex"},
	} {
		content := "profile = \"deleted-profile\"\nharness = \"" + tc.harness + "\"\n"
		if err := os.WriteFile(filepath.Join(paths.AccountDir(tc.name), profile.AccountFile), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		a := profile.ReadAccount(paths, tc.name)
		if a.Err != nil || a.Profile != "" || a.Harness != tc.harness {
			t.Fatalf("legacy %s ReadAccount = %+v", tc.name, a)
		}
	}
	if problems := checkAccounts(paths); len(problems) != 0 {
		t.Errorf("legacy checkAccounts problems: %v", problems)
	}
	if notes := accountNotes(paths); len(notes) != 0 {
		t.Errorf("legacy accountNotes: %v", notes)
	}
	if err := runCcp(t, "run", "--account", "legacyAgy"); err != nil {
		t.Fatalf("run legacyAgy: %v", err)
	}

	// Refusal guards.
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "add", "gbad", "work", "--harness", "agy") }); err == nil || !strings.Contains(err.Error(), "not bound to a profile") {
		t.Errorf("add agy with profile err = %v", err)
	}
	resetAccountAddFlags(t)
	if _, err := captureStdout(t, func() error { return runCcp(t, "account", "add", "cbad", "work", "--harness", "codex") }); err == nil || !strings.Contains(err.Error(), "not bound to a profile") {
		t.Errorf("add codex with profile err = %v", err)
	}
	if _, _, err := profile.LinkAccount(paths, "w1", "work"); err != nil {
		t.Fatal(err)
	}
	if _, err := accountUse(t, "w1", "-g", "--harness", "claude"); err == nil || !strings.Contains(err.Error(), "auto") {
		t.Errorf("named claude global rule err = %v", err)
	}
	if _, err := accountUse(t, "auto", "-g", "--harness", "claude"); err != nil {
		t.Errorf("auto claude global rule err = %v", err)
	}
	if _, err := accountUse(t, "auto", "-g", "--profile", "work", "--harness", "agy"); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Errorf("-g + --profile err = %v", err)
	}
}
