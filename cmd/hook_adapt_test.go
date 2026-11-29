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
