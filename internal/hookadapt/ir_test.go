package hookadapt

import (
	"slices"
	"strings"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func TestIR_CodecRegistryAndMatchesAny(t *testing.T) {
	harnesses := SupportedHarnesses()
	if !slices.Equal(harnesses, []string{"agy", "codex"}) {
		t.Fatalf("SupportedHarnesses = %v, want [agy codex]", harnesses)
	}
	for _, name := range []string{"agy", "CODEX", " agy "} {
		if _, ok := CodecFor(name); !ok {
			t.Errorf("CodecFor(%q) = false", name)
		}
	}
	if _, ok := CodecFor("unknown"); ok {
		t.Error("CodecFor(unknown) = true")
	}
	if !MatchesAny("Write|Bash", "Edit", "apply_patch", "Write") {
		t.Error("MatchesAny should match AltSubjects alias Write")
	}
	if MatchesAny("Bash", "Edit", "apply_patch") {
		t.Error("MatchesAny matched unrelated Bash")
	}
}

func TestIR_CompileCompatibilityReports(t *testing.T) {
	spec := FromSettingsHooks(map[config.HookType][]config.SettingsHookEntry{
		config.HookPreToolUse: {
			{Matcher: "Bash", Hooks: []config.SettingsHookCommand{{Type: "command", Command: "echo ok", Timeout: 10}}},
			{Matcher: "WebSearch", Hooks: []config.SettingsHookCommand{{Type: "command", Command: "echo web"}}},
			{Matcher: "Read", Hooks: []config.SettingsHookCommand{{Type: "prompt", Command: "judge"}}},
		},
		config.HookType("TeammateIdle"): {
			{Hooks: []config.SettingsHookCommand{{Type: "command", Command: "echo idle"}}},
		},
	})

	comp := Compile(spec, CodexCodec{}, CompileOptions{})
	if len(comp.Ported.Hooks[config.HookPreToolUse]) != 2 {
		t.Fatalf("ported PreToolUse = %+v, want 2 command entries", comp.Ported.Hooks[config.HookPreToolUse])
	}
	if len(comp.Ported.Hooks[config.HookType("TeammateIdle")]) != 0 {
		t.Fatalf("unexpected TeammateIdle ported")
	}
	var statuses []CompatStatus
	for _, rep := range comp.Reports {
		statuses = append(statuses, rep.Status)
	}
	if !slices.Contains(statuses, StatusAdapted) || !slices.Contains(statuses, StatusDegraded) || !slices.Contains(statuses, StatusUnsupported) {
		t.Fatalf("expected Adapted, Degraded, Unsupported in reports, got %v", statuses)
	}
	notesJoined := strings.Join(comp.Notes, "\n")
	for _, want := range []string{"TeammateIdle", "only command hooks run in codex", "WebSearch"} {
		if !strings.Contains(notesJoined, want) {
			t.Errorf("notes missing %q:\n%s", want, notesJoined)
		}
	}
}

func TestIR_MergeVerdictsPrecedenceAndStopContinue(t *testing.T) {
	v := MergeVerdicts(config.HookPreToolUse, []Result{
		{ExitCode: 0, Stdout: `{"hookSpecificOutput":{"permissionDecision":"allow","additionalContext":"ctx1","updatedInput":{"command":"safe"}}}`},
		{ExitCode: 0, Stdout: `{"systemMessage":"warn","hookSpecificOutput":{"permissionDecision":"ask","permissionDecisionReason":"check"}}`},
		{ExitCode: 2, Stderr: "blocked hard"},
	})
	if v.Permission != "deny" || !v.Block || !strings.Contains(v.Reason, "blocked hard") || v.Context != "ctx1" || v.SystemMessage != "warn" {
		t.Fatalf("unexpected merged PreToolUse verdict: %+v", v)
	}

	stopV := MergeVerdicts(config.HookStop, []Result{
		{ExitCode: 0, Stdout: `{"decision":"block","reason":"keep going"}`},
		{ExitCode: 0, Stdout: `{"continue":false,"stopReason":"user halted"}`},
	})
	if !stopV.StopContinue || stopV.StopReason != "user halted" || !stopV.Block {
		t.Fatalf("unexpected merged Stop verdict: %+v", stopV)
	}
}
