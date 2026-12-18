package plan

import (
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func TestResolvePrecedence(t *testing.T) {
	base := Input{
		Harness:          profile.HarnessCodex,
		EnvVarName:       "CCP_CODEX_PROFILE",
		EnvVarProfile:    "env-prof",
		WorkspaceProfile: "ws-prof",
		GlobalProfile:    "glob-prof",
		ProfileRule:      "acct-prof",
		GlobalRule:       "acct-glob",
		Style:            "concise",
	}

	got := Resolve(base)
	if got.Profile != "env-prof" || got.OverrideSource != "CCP_CODEX_PROFILE" {
		t.Fatalf("env override lost: %+v", got)
	}
	if got.Account != "acct-prof" || got.AccountRuleScope != RuleProfile {
		t.Fatalf("profile rule lost: %+v", got)
	}

	noEnv := base
	noEnv.EnvVarProfile = ""
	got = Resolve(noEnv)
	if got.Profile != "ws-prof" || got.OverrideSource != "CLAUDE_CONFIG_DIR" {
		t.Fatalf("workspace fallback lost: %+v", got)
	}

	explicit := base
	explicit.ExplicitProfile = "cli-prof"
	explicit.ExplicitAccount = "cli-acct"
	got = Resolve(explicit)
	if got.Profile != "cli-prof" || got.ProfileSource != "explicit" || got.Account != "cli-acct" || got.AccountRuleScope != RuleExplicit {
		t.Fatalf("explicit override lost: %+v", got)
	}

	bypass := base
	bypass.Bypass = true
	got = Resolve(bypass)
	if got.OverrideProfile != "" || got.Profile != "glob-prof" || got.ProfileSource != "global" || got.Account != "" || got.AccountRuleScope != RuleNone {
		t.Fatalf("bypass leaked workspace or rules: %+v", got)
	}
}

func TestResolveClaudeIgnoresHarnessEnvVar(t *testing.T) {
	got := Resolve(Input{
		Harness:          profile.HarnessClaude,
		EnvVarName:       "CCP_CLAUDE_PROFILE",
		EnvVarProfile:    "ignored",
		WorkspaceProfile: "ws",
		GlobalProfile:    "glob",
		GlobalRule:       "glob-acct",
	})
	if got.Profile != "ws" || got.OverrideSource != "CLAUDE_CONFIG_DIR" {
		t.Fatalf("claude resolved %+v, want ws/CLAUDE_CONFIG_DIR", got)
	}
	if got.Account != "glob-acct" || got.AccountRuleScope != RuleGlobal {
		t.Fatalf("global rule fallback = %+v", got)
	}
}

func TestEffectiveHarnessOverrideAndRule(t *testing.T) {
	home := t.TempDir()
	paths := &config.Paths{
		CcpDir:          home + "/.ccp",
		ProfilesDir:     home + "/.ccp/profiles",
		ClaudeDir:       home + "/.claude",
		GlobalClaudeDir: home + "/.claude",
	}
	env := map[string]string{
		"CCP_CODEX_PROFILE": "p1",
		"CLAUDE_CONFIG_DIR": paths.ProfileDir("p2"),
	}
	prof, src := EffectiveHarnessOverride(paths, profile.HarnessCodex, func(k string) string { return env[k] })
	if prof != "p1" || src != "CCP_CODEX_PROFILE" {
		t.Fatalf("got (%q, %q), want (p1, CCP_CODEX_PROFILE)", prof, src)
	}

	m := &profile.Manifest{AccountCodex: "cx1"}
	rule, isGlobal := EffectiveAccountRule(paths, m, profile.HarnessCodex)
	if rule != "cx1" || isGlobal {
		t.Fatalf("got (%q, %v), want (cx1, false)", rule, isGlobal)
	}
}
