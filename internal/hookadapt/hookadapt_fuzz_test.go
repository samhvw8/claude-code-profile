package hookadapt

import (
	"encoding/json"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func FuzzHookAdaptCodexAndAgy(f *testing.F) {
	f.Add("PreToolUse", "apply_patch", "*** Add File: a.go\n+ok", "cmd", 0, `{"hookSpecificOutput":{"permissionDecision":"ask","additionalContext":"use codegraph"}}`, "")
	f.Add("PreToolUse", "apply_patch", "*** Update File: x.go\n*** Add File: y.go\n*** Move to: z.go", "Write|Edit", 0, `{"hookSpecificOutput":{"additionalContext":"mixed"}}`, "")
	f.Add("PreToolUse", "Bash", "ls", "Edit|Write", 2, "", "blocked!")
	f.Add("PostToolUse", "Bash", "ls", "Bash", 0, `{"decision":"block","reason":"lint"}`, "")
	f.Add("Stop", "", "", "", 0, `{"decision":"block","continue":false,"stopReason":"halt"}`, "")
	f.Add("PermissionRequest", "mcp__cg__explore", "q", "mcp__cg__.*", 0, `{"hookSpecificOutput":{"permissionDecision":"deny"}}`, "")
	f.Add("PreInvocation", "run_command", "echo", "Bash", 0, `{"hookSpecificOutput":{"additionalContext":"ctx"}}`, "")

	f.Fuzz(func(t *testing.T, nativeEvent, toolName, cmdArg, matcher string, exitCode int, stdout, stderr string) {
		payload := map[string]any{
			"session_id":     "sess-1",
			"conversationId": "conv-1",
			"invocationNum":  float64(0),
			"cwd":            "/tmp/ws",
			"tool_name":      toolName,
			"tool_input": map[string]any{
				"command": cmdArg,
			},
			"toolCall": map[string]any{
				"name": toolName,
				"args": map[string]any{"CommandLine": cmdArg},
			},
		}
		results := []Result{{ExitCode: exitCode, Stdout: stdout, Stderr: stderr}}

		codex := CodexCodec{}
		if evName := nativeEvent; evName != "" {
			ev := codex.Decode(evName, payload)
			v := MergeVerdicts(ev.CanonicalEvent, results)
			out, stash := codex.Encode(ev, v, "")
			if stash != "" {
				t.Fatalf("CodexCodec returned non-empty stash %q", stash)
			}
			if _, err := json.Marshal(out); err != nil {
				t.Fatalf("Codex Encode JSON marshal failed: %v", err)
			}
			if ev.CanonicalEvent == config.HookPreToolUse {
				for _, k := range []string{"continue", "stopReason", "suppressOutput", "decision"} {
					if _, exists := out[k]; exists {
						t.Fatalf("Codex PreToolUse leaked forbidden key %q: %v", k, out)
					}
				}
				if hso, ok := out["hookSpecificOutput"].(map[string]any); ok {
					if p := str(hso["permissionDecision"]); p != "" && p != "allow" && p != "deny" {
						t.Fatalf("Codex PreToolUse invalid permissionDecision %q", p)
					}
				}
			}
			if ev.CanonicalEvent == config.HookStop || ev.CanonicalEvent == config.HookSubagentStop {
				if _, hasCont := out["continue"]; hasCont {
					if _, hasDec := out["decision"]; hasDec {
						t.Fatalf("Codex Stop emitted both continue and decision: %v", out)
					}
				}
			}
		}

		// Non-map tool_input must never panic.
		_ = codex.Decode("PreToolUse", map[string]any{"tool_name": toolName, "tool_input": cmdArg})

		agy := AgyCodec{}
		aev := agy.Decode(nativeEvent, payload)
		av := MergeVerdicts(aev.CanonicalEvent, results)
		aout, _ := agy.Encode(aev, av, "pending")
		if _, err := json.Marshal(aout); err != nil {
			t.Fatalf("Agy Encode JSON marshal failed: %v", err)
		}

		// Deterministic Compile + Codex RenderHandlers matcher invariants.
		spec := FromSettingsHooks(map[config.HookType][]config.SettingsHookEntry{
			config.HookPreToolUse:       {{Matcher: matcher, Hooks: []config.SettingsHookCommand{{Type: "command", Command: "echo ok", Timeout: 5}}}},
			config.HookUserPromptSubmit: {{Matcher: matcher, Hooks: []config.SettingsHookCommand{{Type: "command", Command: "echo ok", Timeout: 5}}}},
			config.HookStop:             {{Matcher: matcher, Hooks: []config.SettingsHookCommand{{Type: "command", Command: "echo ok", Timeout: 5}}}},
		})
		c1 := Compile(spec, codex, CompileOptions{})
		c2 := Compile(spec, codex, CompileOptions{})
		if len(c1.Ported.Hooks) != len(c2.Ported.Hooks) || len(c1.Notes) != len(c2.Notes) {
			t.Fatalf("Compile non-deterministic")
		}
		doc := codex.RenderHandlers(c1.Ported, "/tmp/claude-hooks.json", "ccp")
		hooksMap := doc["hooks"].(map[string]any)
		for _, noMatcherEv := range []string{"UserPromptSubmit", "Stop"} {
			if grpList, ok := hooksMap[noMatcherEv].([]any); ok && len(grpList) > 0 {
				grp := grpList[0].(map[string]any)
				if _, has := grp["matcher"]; has {
					t.Fatalf("Codex RenderHandlers emitted matcher on %s: %v", noMatcherEv, grp)
				}
			}
		}
	})
}
