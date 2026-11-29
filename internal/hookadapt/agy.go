// Package hookadapt runs hooks written for Claude Code's hook contract under
// another harness's hook events. Claude Code's contract is the shared form:
// the hub's hooks are written against it, and an adapter translates the other
// harness's payload into it and the hook's answer back.
package hookadapt

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

// Result is what one hook command did.
type Result struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

// agyTools maps agy's tool names to Claude Code's, with the argument keys a
// Claude Code hook reads (Claude key -> agy key).
var agyTools = map[string]struct {
	claude string
	args   map[string]string
}{
	"run_command":                {"Bash", map[string]string{"command": "CommandLine"}},
	"grep_search":                {"Grep", map[string]string{"pattern": "Query", "path": "SearchPath"}},
	"view_file":                  {"Read", map[string]string{"file_path": "AbsolutePath"}},
	"write_to_file":              {"Write", map[string]string{"file_path": "TargetFile", "content": "CodeContent"}},
	"replace_file_content":       {"Edit", map[string]string{"file_path": "TargetFile", "old_string": "TargetContent", "new_string": "ReplacementContent"}},
	"multi_replace_file_content": {"MultiEdit", map[string]string{"file_path": "TargetFile"}},
	"find_by_name":               {"Glob", map[string]string{"pattern": "Pattern", "path": "SearchDirectory"}},
	"list_dir":                   {"LS", map[string]string{"path": "DirectoryPath"}},
	"search_web":                 {"WebSearch", map[string]string{"query": "query"}},
	"read_url_content":           {"WebFetch", map[string]string{"url": "Url"}},
	"invoke_subagent":            {"Task", nil},
}

// claudeToAgyTools is the reverse of agyTools, for matchers.
var claudeToAgyTools = func() map[string][]string {
	out := map[string][]string{}
	for agy, t := range agyTools {
		out[t.claude] = append(out[t.claude], agy)
	}
	out["Edit"] = append(out["Edit"], "multi_replace_file_content")
	for _, names := range out {
		sort.Strings(names)
	}
	return out
}()

// AgyEvents are the agy events an adapter handler can be registered on.
var AgyEvents = []string{"SessionStart", "PreInvocation", "PreToolUse", "PostToolUse", "Stop"}

// AgyInput turns the payload agy gives a hook into the stdin a Claude Code hook
// expects. event is "" when the agy event has no Claude Code counterpart for
// this payload: PreInvocation is UserPromptSubmit only on the first model call
// of a user turn. subject is what a hook matcher is tested against.
func AgyInput(agyEvent string, payload map[string]any) (event config.HookType, input map[string]any, subject string) {
	cwd := str(payload["cwd"])
	if cwd == "" {
		if ws, ok := payload["workspacePaths"].([]any); ok && len(ws) > 0 {
			cwd = str(ws[0])
		}
	}
	input = map[string]any{
		"session_id": str(payload["conversationId"]),
		// A Claude Code hook that reads the transcript expects Claude Code's
		// format; agy's differs, so its path travels under its own key.
		"transcript_path":     "",
		"agy_transcript_path": str(payload["transcriptPath"]),
		"cwd":                 cwd,
		"harness":             "agy",
		"model":               str(payload["modelName"]),
	}
	switch agyEvent {
	case "SessionStart":
		event, subject = config.HookSessionStart, "startup"
		input["source"] = subject
	case "PreInvocation":
		if n, ok := payload["invocationNum"].(float64); !ok || n != 0 {
			return "", nil, ""
		}
		event = config.HookUserPromptSubmit
		input["prompt"] = str(payload["lastUserInput"])
	case "PreToolUse", "PostToolUse":
		event = config.HookType(agyEvent)
		call, _ := payload["toolCall"].(map[string]any)
		args, _ := call["args"].(map[string]any)
		name, toolInput := agyToolCall(str(call["name"]), args)
		subject = name
		input["tool_name"], input["tool_input"], input["tool_use_id"] = name, toolInput, str(call["id"])
		if agyEvent == "PostToolUse" {
			input["tool_response"] = map[string]any{"error": str(payload["error"])}
		}
	case "Stop":
		event = config.HookStop
		// agy counts the times it re-entered the loop after a Stop hook asked.
		n, _ := payload["executionNum"].(float64)
		input["stop_hook_active"] = n > 0
	default:
		return "", nil, ""
	}
	input["hook_event_name"] = string(event)
	return event, input, subject
}

// agyToolCall names an agy tool call the Claude Code way. agy's own arguments
// are kept; the keys a Claude Code hook reads are added beside them.
func agyToolCall(name string, args map[string]any) (string, map[string]any) {
	input := map[string]any{}
	for k, v := range args {
		input[k] = v
	}
	if name == "call_mcp_tool" {
		if server, tool := str(args["ServerName"]), str(args["ToolName"]); server != "" && tool != "" {
			// Claude Code gives an MCP hook the tool's own arguments as tool_input;
			// agy nests them under Arguments (verified on agy 1.5.20).
			if inner, ok := args["Arguments"].(map[string]any); ok {
				for k, v := range inner {
					if _, taken := input[k]; !taken {
						input[k] = v
					}
				}
			}
			return "mcp__" + server + "__" + tool, input
		}
	}
	t, ok := agyTools[name]
	if !ok {
		return name, input
	}
	for claudeKey, agyKey := range t.args {
		if v, ok := args[agyKey]; ok {
			input[claudeKey] = v
		}
	}
	return t.claude, input
}

// Matches reports whether a Claude Code hook matcher selects subject. An empty
// matcher or "*" selects everything; otherwise the matcher is a regular
// expression over the whole subject.
func Matches(matcher, subject string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	re, err := regexp.Compile("^(?:" + matcher + ")$")
	if err != nil {
		return matcher == subject
	}
	return re.MatchString(subject)
}

var plainNames = regexp.MustCompile(`^[A-Za-z_]+(\|[A-Za-z_]+)*$`)

// AgyMatcher is the agy tool matcher that covers every given Claude Code
// matcher, or "" (all tools) when one of them cannot be translated. The adapter
// applies the exact Claude Code matchers itself; this one only saves starts.
func AgyMatcher(matchers []string) string {
	seen := map[string]bool{}
	for _, m := range matchers {
		if !plainNames.MatchString(m) {
			return ""
		}
		for _, name := range strings.Split(m, "|") {
			agy, ok := claudeToAgyTools[name]
			if !ok {
				return ""
			}
			for _, a := range agy {
				seen[a] = true
			}
		}
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, "|")
}

// answer is what one Claude Code hook result asks for.
type answer struct {
	context string // text for the model
	block   bool
	reason  string
	perm    string // PreToolUse: allow, deny or ask
}

func parseResult(event config.HookType, r Result) answer {
	stderr, stdout := strings.TrimSpace(r.Stderr), strings.TrimSpace(r.Stdout)
	if r.ExitCode == 2 {
		if event == config.HookPostToolUse {
			return answer{context: stderr}
		}
		return answer{block: true, reason: stderr, perm: "deny"}
	}
	if r.ExitCode != 0 || stdout == "" {
		return answer{}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		if event == config.HookSessionStart || event == config.HookUserPromptSubmit {
			return answer{context: stdout}
		}
		return answer{}
	}
	var a answer
	hso, _ := out["hookSpecificOutput"].(map[string]any)
	a.context = str(hso["additionalContext"])
	a.reason = str(out["reason"])
	switch str(out["decision"]) {
	case "block":
		if event == config.HookPostToolUse {
			a.context = strings.TrimSpace(a.context + "\n" + a.reason)
		} else {
			a.block, a.perm = true, "deny"
		}
	case "approve":
		a.perm = "allow"
	}
	if p := str(hso["permissionDecision"]); p != "" {
		a.perm = p
		if r := str(hso["permissionDecisionReason"]); r != "" {
			a.reason = r
		}
	}
	if c, ok := out["continue"].(bool); ok && !c && event == config.HookUserPromptSubmit {
		a.block = true
		if r := str(out["stopReason"]); r != "" {
			a.reason = r
		}
	}
	return a
}

// AgyOutput turns the results of the Claude Code hooks that ran for one agy
// event into the stdout agy expects. pending is context that earlier tool hooks
// left for the model. stash is context this event could not hand to agy
// itself: agy's tool events have no way to add context, so it waits for the
// next PreInvocation.
func AgyOutput(agyEvent string, event config.HookType, results []Result, pending string) (out map[string]any, stash string) {
	var contexts, reasons []string
	perm := ""
	blocked := false
	rank := map[string]int{"": 0, "allow": 1, "ask": 2, "deny": 3}
	for _, r := range results {
		a := parseResult(event, r)
		if a.context != "" {
			contexts = append(contexts, a.context)
		}
		if a.block || a.perm == "deny" || a.perm == "ask" {
			if a.reason != "" {
				reasons = append(reasons, a.reason)
			}
		}
		blocked = blocked || a.block
		if rank[a.perm] > rank[perm] {
			perm = a.perm
		}
	}
	reason := strings.Join(reasons, "\n")
	context := strings.Join(contexts, "\n\n")
	out = map[string]any{}
	inject := func(text string) {
		if text == "" {
			return
		}
		steps, _ := out["injectSteps"].([]any)
		out["injectSteps"] = append(steps, map[string]any{"systemMessage": map[string]any{"systemMessage": text}})
	}
	switch agyEvent {
	case "SessionStart":
		inject(context)
	case "PreInvocation":
		inject(pending)
		inject(context)
		if blocked {
			if reason == "" {
				reason = "A hook blocked this prompt."
			}
			steps, _ := out["injectSteps"].([]any)
			out["injectSteps"] = append(steps, map[string]any{"errorMessage": map[string]any{"userMessage": reason}})
			out["terminationBehavior"] = "terminate"
		}
	case "PreToolUse":
		// Claude Code's "allow" skips the permission prompt; agy's word for
		// that is auto_approve, and its "allow" leaves the default policy.
		decision := map[string]string{"": "allow", "allow": "auto_approve", "ask": "ask", "deny": "deny"}[perm]
		out["decision"] = decision
		if reason != "" {
			out["reason"] = reason
		}
		stash = context
	case "PostToolUse":
		stash = context
	case "Stop":
		out["decision"] = "allow"
		if blocked {
			out["decision"] = "continue"
			if reason != "" {
				out["reason"] = reason
			}
		}
	}
	return out, stash
}

func str(v any) string {
	s, _ := v.(string)
	return s
}
