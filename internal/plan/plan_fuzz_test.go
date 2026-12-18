package plan

import "testing"

func FuzzResolvePrecedence(f *testing.F) {
	f.Add("claude", "work", "acct1", "Concise", false, "CCP_PROFILE", "envp", "wsp", "globp", "prule", "grule")
	f.Add("agy", "", "", "", true, "CCP_PROFILE", "envp", "wsp", "globp", "", "grule")
	f.Add("codex", "", "auto:pool1", "default", false, "", "", "wsp", "globp", "prule", "")
	f.Add("pi", "dev", "auto", "", false, "CCP_PROFILE", "envp", "", "globp", "", "")
	f.Add("opencode", "", "", "none", false, "CCP_PROFILE", "", "", "", "", "")
	f.Add("omp", "", "a1", "", true, "CCP_PROFILE", "envp", "wsp", "globp", "prule", "grule")

	f.Fuzz(func(t *testing.T, harness, expProf, expAcct, style string, bypass bool, envVar, envProf, wsProf, globProf, profRule, globRule string) {
		in := Input{
			Harness:          harness,
			ExplicitProfile:  expProf,
			ExplicitAccount:  expAcct,
			Style:            style,
			Bypass:           bypass,
			EnvVarName:       envVar,
			EnvVarProfile:    envProf,
			WorkspaceProfile: wsProf,
			GlobalProfile:    globProf,
			ProfileRule:      profRule,
			GlobalRule:       globRule,
		}

		got := Resolve(in)
		again := Resolve(in)
		if got != again {
			t.Fatalf("Resolve is non-deterministic: %+v vs %+v", got, again)
		}

		if got.Harness != harness {
			t.Fatalf("Harness mutated: got %q want %q", got.Harness, harness)
		}
		if got.Style != style {
			t.Fatalf("Style mutated: got %q want %q", got.Style, style)
		}

		// Compute expected override (env applies only for non-claude harnesses when EnvVarName != "").
		var expOv, expOvSrc string
		if !bypass {
			if harness != "" && harness != "claude" && envProf != "" && envVar != "" {
				expOv = envProf
				expOvSrc = envVar
			} else if wsProf != "" {
				expOv = wsProf
				expOvSrc = "CLAUDE_CONFIG_DIR"
			}
		}
		if got.OverrideProfile != expOv || got.OverrideSource != expOvSrc {
			t.Fatalf("Override mismatch: got (%q, %q) want (%q, %q)", got.OverrideProfile, got.OverrideSource, expOv, expOvSrc)
		}

		// Bypass must always eliminate env and workspace sources.
		if bypass && (got.OverrideProfile != "" || (got.ProfileSource != "" && got.ProfileSource != "explicit" && got.ProfileSource != "global")) {
			t.Fatalf("bypass leaked override source: %+v", got)
		}

		// Profile precedence: explicit > override > global.
		switch {
		case expProf != "":
			if got.Profile != expProf || got.ProfileSource != "explicit" {
				t.Fatalf("explicit profile should win: %+v", got)
			}
		case expOv != "":
			if got.Profile != expOv || got.ProfileSource != expOvSrc {
				t.Fatalf("override profile should win over global: %+v", got)
			}
		case globProf != "":
			if got.Profile != globProf || got.ProfileSource != "global" {
				t.Fatalf("global profile should apply: %+v", got)
			}
		default:
			if got.Profile != "" || got.ProfileSource != "" {
				t.Fatalf("empty inputs yielded profile: %+v", got)
			}
		}

		// Account precedence: explicit > (!bypass && profile rule) > (!bypass && global rule).
		switch {
		case expAcct != "":
			if got.Account != expAcct || got.AccountRuleScope != RuleExplicit {
				t.Fatalf("explicit account violated: %+v", got)
			}
		case !bypass && profRule != "":
			if got.Account != profRule || got.AccountRuleScope != RuleProfile {
				t.Fatalf("profile account rule violated: %+v", got)
			}
		case !bypass && globRule != "":
			if got.Account != globRule || got.AccountRuleScope != RuleGlobal {
				t.Fatalf("global account rule violated: %+v", got)
			}
		default:
			if got.Account != "" || got.AccountRuleScope != RuleNone {
				t.Fatalf("expected empty account and RuleNone: %+v", got)
			}
		}
	})
}
