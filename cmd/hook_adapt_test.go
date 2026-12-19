package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samhvw8/harness-ordo/internal/hookadapt"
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

func runAdaptFor(t *testing.T, harness, event, hooksFile, stateDir, payload string) (map[string]any, string) {
	t.Helper()
	codec, ok := hookadapt.CodecFor(harness)
	if !ok {
		t.Fatalf("CodecFor(%q) failed", harness)
	}
	var out, errOut bytes.Buffer
	if err := adaptHook(codec, event, hooksFile, stateDir, strings.NewReader(payload), &out, &errOut); err != nil {
		t.Fatalf("adaptHook(%s, %s): %v", harness, event, err)
	}
	var m map[string]any
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		t.Fatalf("stdout is not JSON: %q", out.String())
	}
	return m, errOut.String()
}

func TestAdaptCodexHook_ApplyPatchAndSafety(t *testing.T) {
	dir := t.TempDir()
	seen := filepath.Join(dir, "seen.json")
	envSeen := filepath.Join(dir, "harness.env")
	hooks := adaptHooksFile(t, dir, map[string]any{
		"PreToolUse": []any{
			entry("Write|Edit", "cat > "+seen+"; printf '%s|%s' \"$HORDO_HARNESS\" \"$CLAUDE_PROJECT_DIR\" > "+envSeen+"; echo 'blocked patch' >&2; exit 2"),
			entry("Bash", "echo '{\"hookSpecificOutput\":{\"permissionDecision\":\"ask\"}}'"),
		},
		"Stop": []any{
			entry("", "echo '{\"decision\":\"block\",\"reason\":\"more work\"}'"),
			entry("", "echo '{\"continue\":false,\"stopReason\":\"halted\"}'"),
		},
	})
	work := t.TempDir()
	state := filepath.Join(dir, "state")

	// 1. apply_patch with Add File matches Write|Edit, sees file_path, CCP_HARNESS=codex, and exit 2 -> permissionDecision deny.
	out, _ := runAdaptFor(t, "codex", "PreToolUse", hooks, state, `{"session_id":"s1","cwd":"`+work+`","tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Add File: app/main.go\n+ok\n*** End Patch"}}`)
	hso, _ := out["hookSpecificOutput"].(map[string]any)
	if hso["permissionDecision"] != "deny" || hso["permissionDecisionReason"] != "blocked patch" {
		t.Fatalf("apply_patch deny out = %v", out)
	}
	var gotInput map[string]any
	rawSeen, _ := os.ReadFile(seen)
	if err := json.Unmarshal(rawSeen, &gotInput); err != nil {
		t.Fatalf("hook stdin invalid JSON: %q", rawSeen)
	}
	if gotInput["tool_name"] != "Write" || gotInput["codex_tool_name"] != "apply_patch" || gotInput["harness"] != "codex" {
		t.Errorf("hook received wrong payload: %v", gotInput)
	}
	if gotInput["tool_input"].(map[string]any)["file_path"] != "app/main.go" {
		t.Errorf("missing extracted file_path: %v", gotInput["tool_input"])
	}
	if envData, _ := os.ReadFile(envSeen); string(envData) != "codex|"+work {
		t.Errorf("env = %q, want %q", envData, "codex|"+work)
	}

	// 2. Bash returning permissionDecision=ask must be safely omitted (never emit "ask" to Codex).
	outBash, _ := runAdaptFor(t, "codex", "PreToolUse", hooks, state, `{"session_id":"s1","cwd":"`+work+`","tool_name":"Bash","tool_input":{"command":"ls"}}`)
	if _, hasHSO := outBash["hookSpecificOutput"]; hasHSO {
		t.Errorf("Codex PreToolUse must not forward permissionDecision=ask: %v", outBash)
	}

	// 3. Stop: continue=false must win over decision=block.
	outStop, _ := runAdaptFor(t, "codex", "Stop", hooks, state, `{"session_id":"s1","cwd":"`+work+`","stop_hook_active":false}`)
	if outStop["continue"] != false || outStop["stopReason"] != "halted" {
		t.Errorf("Stop out = %v", outStop)
	}
	if _, hasDec := outStop["decision"]; hasDec {
		t.Errorf("Stop emitted decision alongside continue=false: %v", outStop)
	}
}

func TestAdaptCodexHook_RealBinaryCLI(t *testing.T) {
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "hordo")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/hordo").CombinedOutput(); err != nil {
		t.Fatalf("go build hordo: %v\n%s", err, out)
	}
	hooks := adaptHooksFile(t, tmp, map[string]any{
		"PreToolUse": []any{
			entry("Edit", "cat >/dev/null; echo '{\"hookSpecificOutput\":{\"permissionDecision\":\"deny\",\"permissionDecisionReason\":\"cli blocked\"}}'"),
		},
	})
	cmd := exec.Command(bin, "hook-adapt", "codex", "PreToolUse", hooks)
	cmd.Env = append(os.Environ(), "HOME="+tmp, "HORDO_DIR="+filepath.Join(tmp, "hordo"))
	cmd.Stdin = strings.NewReader(`{"session_id":"cli-1","cwd":"` + tmp + `","tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Update File: foo.go\n*** End Patch"}}`)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("hordo hook-adapt codex failed: %v\n%s", err, out)
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("invalid CLI JSON stdout %q: %v", out, err)
	}
	hso := doc["hookSpecificOutput"].(map[string]any)
	if hso["permissionDecision"] != "deny" || hso["permissionDecisionReason"] != "cli blocked" {
		t.Fatalf("unexpected CLI output: %v", doc)
	}
}
