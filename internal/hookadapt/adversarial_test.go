package hookadapt

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func TestAdversarial_CodexPreToolUseAdditionalContext(t *testing.T) {
	c := CodexCodec{}
	ev := Event{
		CanonicalEvent: config.HookPreToolUse,
		NativeEvent:    "PreToolUse",
		Harness:        "codex",
		NativeToolName: "Bash",
	}

	// Context-only PreToolUse hook must preserve hookSpecificOutput.additionalContext.
	vCtxOnly := MergeVerdicts(config.HookPreToolUse, []Result{
		{ExitCode: 0, Stdout: `{"hookSpecificOutput":{"additionalContext":"use codegraph first"}}`},
	})
	out, _ := c.Encode(ev, vCtxOnly, "")
	hso, ok := out["hookSpecificOutput"].(map[string]any)
	if !ok {
		t.Fatalf("PreToolUse context-only dropped hookSpecificOutput: %v", out)
	}
	if hso["additionalContext"] != "use codegraph first" || hso["hookEventName"] != "PreToolUse" {
		t.Fatalf("PreToolUse additionalContext mismatch: %v", hso)
	}
	if _, hasPerm := hso["permissionDecision"]; hasPerm {
		t.Fatalf("context-only PreToolUse should not invent permissionDecision: %v", hso)
	}

	// Context + deny must emit BOTH permissionDecision=deny and additionalContext without forbidden keys.
	vCombined := MergeVerdicts(config.HookPreToolUse, []Result{
		{ExitCode: 0, Stdout: `{"hookSpecificOutput":{"additionalContext":"ctx note","permissionDecision":"deny","permissionDecisionReason":"unsafe"}}`},
	})
	outComb, _ := c.Encode(ev, vCombined, "")
	hsoComb := outComb["hookSpecificOutput"].(map[string]any)
	if hsoComb["permissionDecision"] != "deny" || hsoComb["additionalContext"] != "ctx note" || hsoComb["permissionDecisionReason"] != "unsafe" {
		t.Fatalf("PreToolUse deny+context mismatch: %v", hsoComb)
	}
	for _, forbidden := range []string{"continue", "stopReason", "suppressOutput", "decision"} {
		if _, exists := outComb[forbidden]; exists {
			t.Fatalf("PreToolUse emitted forbidden key %q: %v", forbidden, outComb)
		}
	}
}

func TestAdversarial_PostToolUseBlockAcrossCodecs(t *testing.T) {
	results := []Result{
		{ExitCode: 0, Stdout: `{"decision":"block","reason":"lint failed","hookSpecificOutput":{"additionalContext":"extra ctx"}}`},
		{ExitCode: 2, Stderr: "types failed"},
	}
	v := MergeVerdicts(config.HookPostToolUse, results)
	if !v.Block {
		t.Fatalf("PostToolUse exit 2 / decision block must preserve Block=true in IR: %+v", v)
	}

	// Codex receives native decision=block + reason AND additionalContext independently.
	codexOut, _ := (CodexCodec{}).Encode(Event{
		CanonicalEvent: config.HookPostToolUse,
		NativeEvent:    "PostToolUse",
		Harness:        "codex",
	}, v, "")
	if codexOut["decision"] != "block" || !strings.Contains(str(codexOut["reason"]), "lint failed") || !strings.Contains(str(codexOut["reason"]), "types failed") {
		t.Fatalf("Codex PostToolUse did not emit native block/reason: %v", codexOut)
	}
	hso, _ := codexOut["hookSpecificOutput"].(map[string]any)
	if hso["additionalContext"] != "extra ctx" {
		t.Fatalf("Codex PostToolUse lost additionalContext: %v", codexOut)
	}

	// Agy still lowers block reasons + context into nextStash for PreInvocation.
	agyOut, stash := (AgyCodec{}).Encode(Event{
		CanonicalEvent: config.HookPostToolUse,
		NativeEvent:    "PostToolUse",
		Harness:        "agy",
	}, v, "")
	if len(agyOut) != 0 || !strings.Contains(stash, "lint failed") || !strings.Contains(stash, "types failed") || !strings.Contains(stash, "extra ctx") {
		t.Fatalf("Agy PostToolUse stash mismatch: out=%v stash=%q", agyOut, stash)
	}
}

func TestAdversarial_MixedApplyPatchAndNonMapToolInput(t *testing.T) {
	c := CodexCodec{}

	// Mixed patch (Update + Add + Move) must match BOTH Edit and Write matchers.
	mixedEv := c.Decode("PreToolUse", map[string]any{
		"session_id": "s1",
		"cwd":        "/repo",
		"tool_name":  "apply_patch",
		"tool_input": map[string]any{
			"command": "*** Begin Patch\n*** Update File: a.go\n@@\n*** Add File: b.go\n+hi\n*** Move to: c.go\n*** End Patch\n",
		},
	})
	if !MatchesAny("Write", mixedEv.Subject, mixedEv.AltSubjects...) {
		t.Fatalf("mixed apply_patch missed Write-only matcher: subj=%q alts=%v", mixedEv.Subject, mixedEv.AltSubjects)
	}
	if !MatchesAny("Edit", mixedEv.Subject, mixedEv.AltSubjects...) {
		t.Fatalf("mixed apply_patch missed Edit-only matcher: subj=%q alts=%v", mixedEv.Subject, mixedEv.AltSubjects)
	}
	if !MatchesAny("apply_patch", mixedEv.Subject, mixedEv.AltSubjects...) {
		t.Fatalf("mixed apply_patch missed apply_patch matcher: subj=%q alts=%v", mixedEv.Subject, mixedEv.AltSubjects)
	}

	// Non-map tool_input variants (string, array, number, nil) must never panic, and string input preserves patch detection.
	strEv := c.Decode("PreToolUse", map[string]any{
		"session_id": "s2",
		"tool_name":  "apply_patch",
		"tool_input": "*** Begin Patch\n*** Add File: str.txt\n+x\n*** End Patch",
	})
	if ti, ok := strEv.ClaudeInput["tool_input"].(map[string]any); !ok || ti["input"] == "" || ti["file_path"] != "str.txt" || strEv.Subject != "Write" {
		t.Fatalf("string tool_input not preserved: subj=%q ti=%v", strEv.Subject, strEv.ClaudeInput["tool_input"])
	}
	for _, odd := range []any{nil, 42, []any{"a", "b"}, true} {
		ev := c.Decode("PreToolUse", map[string]any{"tool_name": "Bash", "tool_input": odd})
		if ev.CanonicalEvent != config.HookPreToolUse || ev.ClaudeInput == nil {
			t.Fatalf("odd tool_input %#v broke Decode: %+v", odd, ev)
		}
	}
}

func TestAdversarial_EmptyReasonFallbacksAndConcurrentRace(t *testing.T) {
	c := CodexCodec{}
	for _, tc := range []struct {
		ev      config.HookType
		wantKey string
		v       Verdict
	}{
		{config.HookPreToolUse, "permissionDecisionReason", Verdict{Block: true, Permission: "deny"}},
		{HookPermissionRequest, "message", Verdict{Block: true, Permission: "deny"}},
		{config.HookPostToolUse, "reason", Verdict{Block: true}},
		{config.HookUserPromptSubmit, "reason", Verdict{Block: true}},
		{config.HookStop, "reason", Verdict{Block: true}},
		{config.HookStop, "stopReason", Verdict{StopContinue: true}},
	} {
		out, _ := c.Encode(Event{CanonicalEvent: tc.ev, NativeEvent: string(tc.ev), Harness: "codex"}, tc.v, "")
		raw, _ := json.Marshal(out)
		if !strings.Contains(string(raw), tc.wantKey) {
			t.Fatalf("%s empty-reason fallback missing %s: %s", tc.ev, tc.wantKey, raw)
		}
	}

	// Concurrent Compile + Decode + MergeVerdicts + Encode race torture.
	spec := FromSettingsHooks(map[config.HookType][]config.SettingsHookEntry{
		config.HookPreToolUse: {
			{Matcher: "Edit|Write", Hooks: []config.SettingsHookCommand{{Type: "command", Command: "echo ok", Timeout: 5}}},
		},
		config.HookStop: {
			{Hooks: []config.SettingsHookCommand{{Type: "command", Command: "echo stop", Timeout: 5}}},
		},
	})
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				_ = Compile(spec, c, CompileOptions{})
				ev := c.Decode("PreToolUse", map[string]any{
					"session_id": "race",
					"tool_name":  "apply_patch",
					"tool_input": map[string]any{"command": "*** Update File: f.go"},
				})
				v := MergeVerdicts(ev.CanonicalEvent, []Result{{Stdout: `{"hookSpecificOutput":{"additionalContext":"c"}}`}})
				_, _ = c.Encode(ev, v, "")
			}
		}(g)
	}
	wg.Wait()
}
