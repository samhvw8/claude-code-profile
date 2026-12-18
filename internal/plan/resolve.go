package plan

import (
	"os"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/profile"
)

// RuleScope identifies where an account rule originated.
type RuleScope string

const (
	RuleNone     RuleScope = ""
	RuleExplicit RuleScope = "explicit"
	RuleProfile  RuleScope = "profile"
	RuleGlobal   RuleScope = "global"
)

// Input holds all normalized inputs needed to compute a LaunchPlan without I/O.
type Input struct {
	Harness          string
	ExplicitProfile  string
	ExplicitAccount  string
	Style            string
	Bypass           bool
	EnvVarName       string
	EnvVarProfile    string
	WorkspaceProfile string
	GlobalProfile    string
	ProfileRule      string
	GlobalRule       string
}

// LaunchPlan is the resolved profile, override, account, and style tuple for a harness.
type LaunchPlan struct {
	Harness          string
	Profile          string
	ProfileSource    string
	OverrideProfile  string
	OverrideSource   string
	Account          string
	AccountRuleScope RuleScope
	Style            string
}

// Resolve computes the effective LaunchPlan using the single canonical precedence:
// harness env override (when not Claude) > CLAUDE_CONFIG_DIR workspace > global,
// bypassed when Bypass is true; profile account rule > global account rule.
func Resolve(in Input) LaunchPlan {
	out := LaunchPlan{
		Harness: in.Harness,
		Style:   in.Style,
	}

	if !in.Bypass {
		if in.Harness != "" && in.Harness != profile.HarnessClaude && in.EnvVarProfile != "" && in.EnvVarName != "" {
			out.OverrideProfile = in.EnvVarProfile
			out.OverrideSource = in.EnvVarName
		} else if in.WorkspaceProfile != "" {
			out.OverrideProfile = in.WorkspaceProfile
			out.OverrideSource = "CLAUDE_CONFIG_DIR"
		}
	}

	switch {
	case in.ExplicitProfile != "":
		out.Profile = in.ExplicitProfile
		out.ProfileSource = "explicit"
	case out.OverrideProfile != "":
		out.Profile = out.OverrideProfile
		out.ProfileSource = out.OverrideSource
	case in.GlobalProfile != "":
		out.Profile = in.GlobalProfile
		out.ProfileSource = "global"
	}

	switch {
	case in.ExplicitAccount != "":
		out.Account = in.ExplicitAccount
		out.AccountRuleScope = RuleExplicit
	case !in.Bypass && in.ProfileRule != "":
		out.Account = in.ProfileRule
		out.AccountRuleScope = RuleProfile
	case !in.Bypass && in.GlobalRule != "":
		out.Account = in.GlobalRule
		out.AccountRuleScope = RuleGlobal
	}

	return out
}

// WorkspaceProfile returns the profile name extracted from claudeConfigDir when
// it points inside paths.ProfilesDir or paths.AccountsDir (linked profile).
func WorkspaceProfile(paths *config.Paths, claudeConfigDir string) string {
	dir := strings.TrimSpace(claudeConfigDir)
	if dir == "" || paths == nil {
		return ""
	}
	if name, ok := profile.CcpConfigDirProfile(paths, dir); ok {
		return name
	}
	return ""
}

// EffectiveHarnessOverride returns the workspace override (profileName, source)
// for harness using getenv (or os.Getenv if nil).
func EffectiveHarnessOverride(paths *config.Paths, harness string, getenv func(string) string) (profileName, source string) {
	if harness == "" {
		return "", ""
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	envVar := profile.HarnessProfileEnvVar(harness)
	var envVal string
	if harness != profile.HarnessClaude && envVar != "" {
		envVal = strings.TrimSpace(getenv(envVar))
	}
	res := Resolve(Input{
		Harness:          harness,
		EnvVarName:       envVar,
		EnvVarProfile:    envVal,
		WorkspaceProfile: WorkspaceProfile(paths, getenv("CLAUDE_CONFIG_DIR")),
	})
	return res.OverrideProfile, res.OverrideSource
}

// EffectiveAccountRule returns the active account rule for harness on m (which
// may be nil) and whether it came from global ccp.toml rather than m.
func EffectiveAccountRule(paths *config.Paths, m *profile.Manifest, harness string) (string, bool) {
	var profRule, globRule string
	if m != nil {
		profRule = m.AccountForHarness(harness)
	}
	if paths != nil {
		if cfg, err := config.LoadCcpConfig(paths.CcpDir); err == nil {
			globRule = cfg.GlobalAccountRule(harness)
		}
	}
	res := Resolve(Input{
		Harness:     harness,
		ProfileRule: profRule,
		GlobalRule:  globRule,
	})
	return res.Account, res.AccountRuleScope == RuleGlobal
}
