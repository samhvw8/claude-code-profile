package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func adaptHooksFile(t *testing.T, dir string, hooks map[string]any) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"hooks": hooks})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "claude-hooks.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func runAdapt(t *testing.T, event, hooksFile, stateDir, payload string) (map[string]any, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := adaptAgyHook(event, hooksFile, stateDir, strings.NewReader(payload), &out, &errOut); err != nil {
		t.Fatalf("adaptAgyHook: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		t.Fatalf("stdout is not JSON: %q", out.String())
	}
	return m, errOut.String()
}

func entry(matcher, command string) map[string]any {
	return map[string]any{"matcher": matcher, "hooks": []any{map[string]any{"type": "command", "command": command, "timeout": 5}}}
}

// A tool hook's context cannot go to agy at the tool event: it waits for the
// next PreInvocation, once.
func TestAdaptAgyHook_ToolContextReachesTheNextInvocation(t *testing.T) {
	dir := t.TempDir()
	seen := filepath.Join(dir, "seen.json")
	hooks := adaptHooksFile(t, dir, map[string]any{
		"PreToolUse": []any{
			entry("Grep|Bash", "cat > "+seen+"; echo '{\"hookSpecificOutput\":{\"additionalContext\":\"use codegraph\"}}'"),
			entry("Write", "echo '{\"hookSpecificOutput\":{\"additionalContext\":\"wrong matcher\"}}'"),
		},
	})
	state := filepath.Join(dir, "state")
	work := t.TempDir()

	out, _ := runAdapt(t, "PreToolUse", hooks, state, `{"conversationId":"conv-1","cwd":"`+work+`","toolCall":{"name":"run_command","args":{"CommandLine":"rg Foo"}}}`)
	if out["decision"] != "allow" {
		t.Errorf("decision = %v", out)
	}
	var got map[string]any
	data, _ := os.ReadFile(seen)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("hook stdin: %q", data)
	}
	if got["tool_name"] != "Bash" || got["tool_input"].(map[string]any)["command"] != "rg Foo" || got["cwd"] != work {
		t.Errorf("the hook must get Claude Code's payload, got %v", got)
	}

	out, _ = runAdapt(t, "PreInvocation", hooks, state, `{"conversationId":"conv-1","invocationNum":1}`)
	text, _ := json.Marshal(out)
	if !strings.Contains(string(text), "use codegraph") || strings.Contains(string(text), "wrong matcher") {
		t.Errorf("next invocation must carry the context: %s", text)
	}
	out, _ = runAdapt(t, "PreInvocation", hooks, state, `{"conversationId":"conv-1","invocationNum":2}`)
	if len(out) != 0 {
		t.Errorf("the context is handed over once, got %v", out)
	}
}

func TestAdaptAgyHook_PromptHooksRunOnceATurn(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	hooks := adaptHooksFile(t, dir, map[string]any{
		"UserPromptSubmit": []any{entry("", "echo x >> "+count+"; echo reminder")},
	})
	out, _ := runAdapt(t, "PreInvocation", hooks, dir, `{"conversationId":"c","invocationNum":0,"lastUserInput":"hi"}`)
	if text, _ := json.Marshal(out); !strings.Contains(string(text), "reminder") {
		t.Errorf("first invocation: %s", text)
	}
	runAdapt(t, "PreInvocation", hooks, dir, `{"conversationId":"c","invocationNum":1,"lastUserInput":"hi"}`)
	if data, _ := os.ReadFile(count); string(data) != "x\n" {
		t.Errorf("the prompt hook ran %q times, want once", data)
	}
}

func TestAdaptAgyHook_StopBlockAndFailingHook(t *testing.T) {
	dir := t.TempDir()
	hooks := adaptHooksFile(t, dir, map[string]any{
		"Stop": []any{
			entry("", "echo 'run the tests' >&2; exit 2"),
			entry("", "echo boom >&2; exit 7"),
		},
	})
	out, errOut := runAdapt(t, "Stop", hooks, dir, `{"conversationId":"c","executionNum":0}`)
	if out["decision"] != "continue" || out["reason"] != "run the tests" {
		t.Errorf("out = %v", out)
	}
	if !strings.Contains(errOut, "exited 7") || !strings.Contains(errOut, "boom") {
		t.Errorf("a failing hook must be reported, got %q", errOut)
	}
}

func TestAdaptAgyHook_BadInputFails(t *testing.T) {
	dir := t.TempDir()
	hooks := adaptHooksFile(t, dir, map[string]any{})
	var out, errOut bytes.Buffer
	if err := adaptAgyHook("Stop", hooks, dir, strings.NewReader("not json"), &out, &errOut); err == nil {
		t.Error("a payload that is not JSON must fail")
	}
	if err := adaptAgyHook("Stop", filepath.Join(dir, "missing.json"), dir, strings.NewReader("{}"), &out, &errOut); err == nil {
		t.Error("a missing hooks file must fail")
	}
}

func TestBlockAgyCustomAgents(t *testing.T) {
	cases := []struct {
		name         string
		payload      string
		wantDecision string
		wantReason   string
	}{
		{
			name:         "define_subagent denied",
			payload:      `{"toolCall":{"name":"define_subagent","args":{"Name":"foo"}}}`,
			wantDecision: "deny",
			wantReason:   "custom_agents = false",
		},
		{
			name:         "invoke custom code-reviewer denied",
			payload:      `{"toolCall":{"name":"invoke_subagent","args":{"TypeName":"code-reviewer"}}}`,
			wantDecision: "deny",
			wantReason:   "code-reviewer",
		},
		{
			name:         "invoke custom gatherer denied",
			payload:      `{"toolCall":{"name":"invoke_subagent","args":{"TypeName":"gatherer"}}}`,
			wantDecision: "deny",
			wantReason:   "gatherer",
		},
		{
			name:         "invoke empty TypeName denied",
			payload:      `{"toolCall":{"name":"invoke_subagent","args":{"TypeName":""}}}`,
			wantDecision: "deny",
			wantReason:   "custom_agents = false",
		},
		{
			name:         "invoke self allowed",
			payload:      `{"toolCall":{"name":"invoke_subagent","args":{"TypeName":"self"}}}`,
			wantDecision: "allow",
		},
		{
			name:         "invoke research allowed",
			payload:      `{"toolCall":{"name":"invoke_subagent","args":{"TypeName":"research"}}}`,
			wantDecision: "allow",
		},
		{
			name:         "invoke image-generator allowed",
			payload:      `{"toolCall":{"name":"invoke_subagent","args":{"TypeName":"image-generator"}}}`,
			wantDecision: "allow",
		},
		{
			name:         "unrelated tool allowed",
			payload:      `{"toolCall":{"name":"read_file","args":{"Path":"/tmp/x"}}}`,
			wantDecision: "allow",
		},
		{
			name:         "malformed json fail-closed deny",
			payload:      `not json`,
			wantDecision: "deny",
			wantReason:   "invalid PreToolUse payload",
		},
		{
			name:         "empty payload fail-closed deny",
			payload:      `   `,
			wantDecision: "deny",
			wantReason:   "invalid PreToolUse payload",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := blockAgyCustomAgents(strings.NewReader(tc.payload), &out); err != nil {
				t.Fatalf("blockAgyCustomAgents returned error (must exit 0 / fail-closed): %v", err)
			}
			var got map[string]string
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("stdout is not JSON: %q (%v)", out.String(), err)
			}
			if got["decision"] != tc.wantDecision {
				t.Errorf("decision = %q, want %q (full: %v)", got["decision"], tc.wantDecision, got)
			}
			if tc.wantReason != "" && !strings.Contains(got["reason"], tc.wantReason) {
				t.Errorf("reason = %q, want substring %q", got["reason"], tc.wantReason)
			}
		})
	}
}
