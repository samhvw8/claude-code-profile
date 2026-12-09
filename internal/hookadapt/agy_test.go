package hookadapt

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func payload(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// The payloads are the ones agy 1.5.19 sent to a probe hook.
func TestAgyInput_ToolCallBecomesClaudeTool(t *testing.T) {
	event, in, subject := AgyInput("PreToolUse", payload(t, `{"conversationId":"c1","cwd":"/w","toolCall":{"args":{"CommandLine":"echo hi","WaitMsBeforeAsync":5000},"id":"call_1","name":"run_command"},"workspacePaths":["/w"],"transcriptPath":"/t.jsonl"}`))
	if event != config.HookPreToolUse || subject != "Bash" {
		t.Fatalf("event, subject = %q, %q", event, subject)
	}
	ti := in["tool_input"].(map[string]any)
	if in["tool_name"] != "Bash" || ti["command"] != "echo hi" || ti["CommandLine"] != "echo hi" {
		t.Errorf("tool = %v %v", in["tool_name"], ti)
	}
	if in["session_id"] != "c1" || in["cwd"] != "/w" || in["hook_event_name"] != "PreToolUse" || in["harness"] != "agy" {
		t.Errorf("common fields = %v", in)
	}
	if in["transcript_path"] != "" || in["agy_transcript_path"] != "/t.jsonl" {
		t.Errorf("agy's transcript must not pass as Claude Code's: %v", in)
	}
}

func TestAgyInput_GrepAndMCP(t *testing.T) {
	_, in, subject := AgyInput("PostToolUse", payload(t, `{"error":"boom","toolCall":{"name":"grep_search","args":{"Query":"Foo","SearchPath":"/src"}}}`))
	ti := in["tool_input"].(map[string]any)
	if subject != "Grep" || ti["pattern"] != "Foo" || ti["path"] != "/src" {
		t.Errorf("grep = %q %v", subject, ti)
	}
	if in["tool_response"].(map[string]any)["error"] != "boom" {
		t.Errorf("tool_response = %v", in["tool_response"])
	}
	// The payload shape agy 1.5.20 sends for an MCP call.
	_, in, subject = AgyInput("PreToolUse", payload(t, `{"toolCall":{"name":"call_mcp_tool","args":{"ServerName":"codegraph","ToolName":"codegraph_explore","Arguments":{"query":"agySync","projectPath":"/w"}}}}`))
	if subject != "mcp__codegraph__codegraph_explore" {
		t.Errorf("mcp subject = %q", subject)
	}
	if ti := in["tool_input"].(map[string]any); ti["query"] != "agySync" || ti["projectPath"] != "/w" {
		t.Errorf("mcp tool_input = %v, want the Arguments keys at the top", ti)
	}
	_, _, subject = AgyInput("PreToolUse", payload(t, `{"toolCall":{"name":"generate_image","args":{}}}`))
	if subject != "generate_image" {
		t.Errorf("unknown tool keeps its name, got %q", subject)
	}
	for _, tc := range []struct {
		raw, wantSubj, wantKey, wantVal string
	}{
		{`{"toolCall":{"name":"read_file","args":{"Path":"/a.go"}}}`, "Read", "file_path", "/a.go"},
		{`{"toolCall":{"name":"write_file","args":{"Path":"/b.go","Content":"hi"}}}`, "Write", "content", "hi"},
		{`{"toolCall":{"name":"edit_file","args":{"Path":"/c.go","Target":"old","Replacement":"new"}}}`, "Edit", "new_string", "new"},
		{`{"toolCall":{"name":"manage_task","args":{"Action":"list"}}}`, "Bash", "Action", "list"},
	} {
		_, in, subj := AgyInput("PreToolUse", payload(t, tc.raw))
		ti := in["tool_input"].(map[string]any)
		if subj != tc.wantSubj || ti[tc.wantKey] != tc.wantVal {
			t.Errorf("%s: got (%q, %v)", tc.raw, subj, ti)
		}
	}
}

func TestAgyInput_PromptOnlyOnFirstInvocationOfATurn(t *testing.T) {
	event, in, _ := AgyInput("PreInvocation", payload(t, `{"invocationNum":0,"lastUserInput":"fix it","workspacePaths":["/w"]}`))
	if event != config.HookUserPromptSubmit || in["prompt"] != "fix it" || in["cwd"] != "/w" {
		t.Errorf("first invocation = %q %v", event, in)
	}
	if event, _, _ := AgyInput("PreInvocation", payload(t, `{"invocationNum":1,"lastUserInput":"fix it"}`)); event != "" {
		t.Errorf("later invocations are not a prompt, got %q", event)
	}
	if event, _, _ := AgyInput("PostInvocation", payload(t, `{"invocationNum":0}`)); event != "" {
		t.Errorf("PostInvocation has no counterpart, got %q", event)
	}
}

func TestAgyInput_StopAndSessionStart(t *testing.T) {
	_, in, _ := AgyInput("Stop", payload(t, `{"executionNum":0,"continuationActive":false}`))
	if in["stop_hook_active"] != false {
		t.Errorf("first stop: %v", in)
	}
	// agy 1.5.19 keeps continuationActive false after a hook continued; the count tells.
	_, in, _ = AgyInput("Stop", payload(t, `{"executionNum":1,"continuationActive":false}`))
	if in["stop_hook_active"] != true {
		t.Errorf("stop after a continue: %v", in)
	}
	// agy 1.5.27 sets continuationActive true when a hook continued.
	_, in, _ = AgyInput("Stop", payload(t, `{"executionNum":0,"continuationActive":true}`))
	if in["stop_hook_active"] != true {
		t.Errorf("stop with continuationActive=true: %v", in)
	}
	event, in, subject := AgyInput("SessionStart", payload(t, `{}`))
	if event != config.HookSessionStart || subject != "startup" || in["source"] != "startup" {
		t.Errorf("session start = %q %q %v", event, subject, in)
	}
}

func TestMatches(t *testing.T) {
	for _, c := range []struct {
		matcher, subject string
		want             bool
	}{
		{"", "Bash", true}, {"*", "Bash", true}, {"Grep|Bash", "Bash", true}, {"Grep|Bash", "BashOutput", false},
		{"Edit|Write", "Read", false}, {"mcp__.*", "mcp__a__b", true}, {"^(startup|resume)$", "startup", true}, {"(", "(", true},
	} {
		if got := Matches(c.matcher, c.subject); got != c.want {
			t.Errorf("Matches(%q, %q) = %v", c.matcher, c.subject, got)
		}
	}
}

func TestAgyMatcher(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{
		{[]string{"Grep|Bash"}, "grep_search|manage_task|run_command"},
		{[]string{"Edit|Write", "Bash"}, "edit_file|manage_task|multi_replace_file_content|replace_file_content|run_command|write_file|write_to_file"},
		{[]string{"Read"}, "read_file|view_file"},
		{[]string{"Bash", ""}, ""},
		{[]string{"mcp__.*"}, ""},
		{[]string{"Skill"}, ""},
	} {
		if got := AgyMatcher(c.in); got != c.want {
			t.Errorf("AgyMatcher(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func steps(out map[string]any) []string {
	var texts []string
	raw, _ := out["injectSteps"].([]any)
	for _, s := range raw {
		m := s.(map[string]any)
		if sm, ok := m["systemMessage"].(map[string]any); ok {
			texts = append(texts, "sys:"+sm["systemMessage"].(string))
		}
		if em, ok := m["errorMessage"].(map[string]any); ok {
			texts = append(texts, "err:"+em["userMessage"].(string))
		}
	}
	return texts
}

func TestAgyOutput_PromptContextAndPending(t *testing.T) {
	out, stash := AgyOutput("PreInvocation", config.HookUserPromptSubmit, []Result{
		{Stdout: "plain reminder\n"},
		{Stdout: `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"json reminder"}}`},
		{ExitCode: 1, Stdout: "ignored", Stderr: "broken"},
	}, "from a tool hook")
	if got, want := steps(out), []string{"sys:from a tool hook", "sys:plain reminder\n\njson reminder"}; !reflect.DeepEqual(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
	if stash != "" || out["terminationBehavior"] != nil {
		t.Errorf("stash %q out %v", stash, out)
	}
}

func TestAgyOutput_PromptBlocked(t *testing.T) {
	out, _ := AgyOutput("PreInvocation", config.HookUserPromptSubmit, []Result{{ExitCode: 2, Stderr: "no secrets"}}, "")
	if out["terminationBehavior"] != "terminate" || !reflect.DeepEqual(steps(out), []string{"err:no secrets"}) {
		t.Errorf("out = %v", out)
	}
}

func TestAgyOutput_PreToolUse(t *testing.T) {
	out, stash := AgyOutput("PreToolUse", config.HookPreToolUse, []Result{
		{Stdout: `{"hookSpecificOutput":{"additionalContext":"use codegraph"}}`},
	}, "")
	if out["decision"] != "allow" || stash != "use codegraph" || out["injectSteps"] != nil {
		t.Errorf("context only: out %v stash %q", out, stash)
	}
	out, _ = AgyOutput("PreToolUse", config.HookPreToolUse, []Result{
		{Stdout: `{"hookSpecificOutput":{"permissionDecision":"allow"}}`},
		{Stdout: `{"hookSpecificOutput":{"permissionDecision":"ask","permissionDecisionReason":"check it"}}`},
	}, "")
	if out["decision"] != "ask" || out["reason"] != "check it" {
		t.Errorf("the stricter answer wins: %v", out)
	}
	out, _ = AgyOutput("PreToolUse", config.HookPreToolUse, []Result{{ExitCode: 2, Stderr: "never rm -rf"}}, "")
	if out["decision"] != "deny" || out["reason"] != "never rm -rf" {
		t.Errorf("exit 2 denies: %v", out)
	}
	out, _ = AgyOutput("PreToolUse", config.HookPreToolUse, []Result{{Stdout: `{"hookSpecificOutput":{"permissionDecision":"allow"}}`}}, "")
	if out["decision"] != "allow" {
		t.Errorf("Claude Code's allow maps to agy allow: %v", out)
	}
	out, _ = AgyOutputForTool("PreToolUse", config.HookPreToolUse, []Result{{Stdout: `{"hookSpecificOutput":{"permissionDecision":"allow","updatedInput":{"command":"ls -la"}}}`}}, "", "run_command")
	if ov, _ := out["overwrite"].(map[string]any); out["decision"] != "allow" || ov["CommandLine"] != "ls -la" {
		t.Errorf("updatedInput on run_command: %v", out)
	}
	out, _ = AgyOutputForTool("PreToolUse", config.HookPreToolUse, []Result{{Stdout: `{"hookSpecificOutput":{"permissionDecision":"allow","updatedInput":{"file_path":"/tmp/b","old_string":"x","new_string":"y"}}}`}}, "", "edit_file")
	if ov, _ := out["overwrite"].(map[string]any); ov["Path"] != "/tmp/b" || ov["Target"] != "x" || ov["Replacement"] != "y" {
		t.Errorf("updatedInput on edit_file: %v", out)
	}
	out, _ = AgyOutput("PreToolUse", config.HookPreToolUse, nil, "")
	if out["decision"] != "allow" {
		t.Errorf("no hook ran: %v", out)
	}
}

func TestAgyOutput_PostToolUseStashes(t *testing.T) {
	out, stash := AgyOutput("PostToolUse", config.HookPostToolUse, []Result{
		{Stdout: `{"decision":"block","reason":"lint failed"}`},
		{ExitCode: 2, Stderr: "types failed"},
	}, "")
	if len(out) != 0 || stash != "lint failed\n\ntypes failed" {
		t.Errorf("out %v stash %q", out, stash)
	}
}

func TestAgyOutput_Stop(t *testing.T) {
	out, _ := AgyOutput("Stop", config.HookStop, []Result{{Stdout: `{"decision":"block","reason":"run the tests"}`}}, "")
	if out["decision"] != "continue" || out["reason"] != "run the tests" {
		t.Errorf("block continues: %v", out)
	}
	out, _ = AgyOutput("Stop", config.HookStop, []Result{{}}, "")
	if out["decision"] != "allow" {
		t.Errorf("no block allows the stop: %v", out)
	}
}
