package hookadapt

import (
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func TestCodexDecode_ApplyPatchAndSpawnAgent(t *testing.T) {
	c := CodexCodec{}

	addEv := c.Decode("PreToolUse", map[string]any{
		"session_id": "s1",
		"cwd":        "/repo",
		"tool_name":  "apply_patch",
		"tool_input": map[string]any{
			"command": "*** Begin Patch\n*** Add File: internal/new.go\n+package p\n*** End Patch\n",
		},
	})
	if addEv.Subject != "Write" || len(addEv.AltSubjects) == 0 || addEv.AltSubjects[0] != "apply_patch" {
		t.Fatalf("add patch subject = %q alt=%v", addEv.Subject, addEv.AltSubjects)
	}
	ti := addEv.ClaudeInput["tool_input"].(map[string]any)
	if addEv.ClaudeInput["tool_name"] != "Write" || addEv.ClaudeInput["codex_tool_name"] != "apply_patch" || ti["file_path"] != "internal/new.go" {
		t.Fatalf("decoded add patch claude input = %v", addEv.ClaudeInput)
	}

	updEv := c.Decode("PreToolUse", map[string]any{
		"session_id": "s1",
		"cwd":        "/repo",
		"tool_name":  "apply_patch",
		"tool_input": map[string]any{
			"command": "*** Begin Patch\n*** Update File: main.go\n@@\n*** End Patch\n",
		},
	})
	if updEv.Subject != "Edit" {
		t.Fatalf("update patch subject = %q, want Edit", updEv.Subject)
	}
	if updEv.ClaudeInput["tool_input"].(map[string]any)["file_path"] != "main.go" {
		t.Fatalf("update patch missing file_path: %v", updEv.ClaudeInput)
	}

	agentEv := c.Decode("PreToolUse", map[string]any{
		"session_id": "s1",
		"cwd":        "/repo",
		"tool_name":  "spawn_agent",
		"tool_input": map[string]any{"prompt": "scan"},
	})
	if agentEv.Subject != "Agent" || !MatchesAny("Task", agentEv.Subject, agentEv.AltSubjects...) {
		t.Fatalf("spawn_agent should match Agent & Task, got %q alt=%v", agentEv.Subject, agentEv.AltSubjects)
	}
}

func TestCodexEncode_PreToolUseSpecSafety(t *testing.T) {
	c := CodexCodec{}
	ev := Event{
		CanonicalEvent: config.HookPreToolUse,
		NativeEvent:    "PreToolUse",
		Harness:        "codex",
		NativeToolName: "apply_patch",
	}

	// "ask" + StopContinue + updatedInput without string command must NEVER emit forbidden PreToolUse fields.
	out, stash := c.Encode(ev, Verdict{
		Permission:    "ask",
		StopContinue:  true,
		StopReason:    "nope",
		SystemMessage: "heads up",
		UpdatedInput:  map[string]any{"file_path": "only-path-no-command"},
	}, "ignored")
	if stash != "" {
		t.Fatalf("codex should not emit stash, got %q", stash)
	}
	for _, forbidden := range []string{"continue", "stopReason", "suppressOutput", "decision"} {
		if _, exists := out[forbidden]; exists {
			t.Errorf("PreToolUse emitted forbidden key %q: %v", forbidden, out)
		}
	}
	if _, hasHSO := out["hookSpecificOutput"]; hasHSO {
		t.Errorf("PreToolUse must omit hookSpecificOutput for ask / invalid updatedInput: %v", out)
	}
	if out["systemMessage"] != "heads up" {
		t.Errorf("expected systemMessage preserved: %v", out)
	}

	// Valid rewrite with string command + allow succeeds.
	allowOut, _ := c.Encode(ev, Verdict{
		Permission:   "allow",
		Reason:       "normalized",
		UpdatedInput: map[string]any{"command": "*** Begin Patch\n*** End Patch"},
	}, "")
	hso := allowOut["hookSpecificOutput"].(map[string]any)
	if hso["permissionDecision"] != "allow" || hso["updatedInput"].(map[string]any)["command"] == "" {
		t.Fatalf("expected valid updatedInput allow on PreToolUse, got %v", allowOut)
	}
}

func TestCodexEncode_PermissionRequestStopAndMatchers(t *testing.T) {
	c := CodexCodec{}

	permOut, _ := c.Encode(Event{CanonicalEvent: HookPermissionRequest, NativeEvent: "PermissionRequest"}, Verdict{Permission: "deny", Reason: "unsafe"}, "")
	permDec := permOut["hookSpecificOutput"].(map[string]any)["decision"].(map[string]any)
	if permDec["behavior"] != "deny" || permDec["message"] != "unsafe" {
		t.Fatalf("PermissionRequest out = %v", permOut)
	}

	// Stop: continue=false must win over block.
	stopOut, _ := c.Encode(Event{CanonicalEvent: config.HookStop, NativeEvent: "Stop"}, Verdict{Block: true, Reason: "again", StopContinue: true, StopReason: "abort"}, "")
	if stopOut["continue"] != false || stopOut["stopReason"] != "abort" {
		t.Fatalf("Stop continue:false failed to take precedence: %v", stopOut)
	}
	if _, hasDec := stopOut["decision"]; hasDec {
		t.Fatalf("Stop emitted decision alongside continue=false: %v", stopOut)
	}

	// RenderHandlers must omit matcher on matcherless events (UserPromptSubmit, Stop, Interrupt)
	// and translate tool matchers (Edit|Write -> apply_patch, Bash -> Bash).
	ported := config.NewHooksJSON()
	ported.AddHook(config.HookPreToolUse, "Edit|Write", "echo edit", 5)
	ported.AddHook(config.HookPreToolUse, "Bash", "echo bash", 12)
	ported.AddHook(config.HookUserPromptSubmit, "", "echo prompt", 5)
	ported.AddHook(config.HookStop, "ignored", "echo stop", 5)
	ported.AddHook(HookInterrupt, "", "echo int", 1)

	doc := c.RenderHandlers(ported, "/path/to/claude-hooks.json", "/usr/local/bin/ccp")
	hooksMap := doc["hooks"].(map[string]any)

	pre := hooksMap["PreToolUse"].([]any)[0].(map[string]any)
	if pre["matcher"] != "Bash|apply_patch" {
		t.Errorf("PreToolUse matcher = %v, want Bash|apply_patch", pre["matcher"])
	}
	preH := pre["hooks"].([]any)[0].(map[string]any)
	if preH["timeout"] != 17 || preH["command"] != "/usr/local/bin/ccp hook-adapt codex PreToolUse /path/to/claude-hooks.json" {
		t.Errorf("PreToolUse handler = %v", preH)
	}
	for _, evName := range []string{"UserPromptSubmit", "Stop", "Interrupt"} {
		grp := hooksMap[evName].([]any)[0].(map[string]any)
		if _, has := grp["matcher"]; has {
			t.Errorf("%s must omit matcher key in codex hooks.json: %v", evName, grp)
		}
	}
}
