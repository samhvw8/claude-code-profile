package hookadapt

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

type Result struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

var agyTools = map[string]struct {
	claude string
	args   map[string]string
}{
	"run_command":                {"Bash", map[string]string{"command": "CommandLine"}},
	"manage_task":                {"Bash", nil},
	"grep_search":                {"Grep", map[string]string{"pattern": "Query", "path": "SearchPath"}},
	"read_file":                  {"Read", map[string]string{"file_path": "Path"}},
	"view_file":                  {"Read", map[string]string{"file_path": "AbsolutePath"}},
	"write_file":                 {"Write", map[string]string{"file_path": "Path", "content": "Content"}},
	"write_to_file":              {"Write", map[string]string{"file_path": "TargetFile", "content": "CodeContent"}},
	"edit_file":                  {"Edit", map[string]string{"file_path": "Path", "old_string": "Target", "new_string": "Replacement"}},
	"replace_file_content":       {"Edit", map[string]string{"file_path": "TargetFile", "old_string": "TargetContent", "new_string": "ReplacementContent"}},
	"multi_replace_file_content": {"MultiEdit", map[string]string{"file_path": "TargetFile"}},
	"find_by_name":               {"Glob", map[string]string{"pattern": "Pattern", "path": "SearchDirectory"}},
	"list_dir":                   {"LS", map[string]string{"path": "DirectoryPath"}},
	"search_web":                 {"WebSearch", map[string]string{"query": "query"}},
	"read_url_content":           {"WebFetch", map[string]string{"url": "Url"}},
	"invoke_subagent":            {"Task", nil},
}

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

var AgyEvents = []string{"SessionStart", "PreInvocation", "PreToolUse", "PostToolUse", "Stop"}

func AgyInput(agyEvent string, payload map[string]any) (event config.HookType, input map[string]any, subject string) {
	cwd := str(payload["cwd"])
	if cwd == "" {
		if ws, ok := payload["workspacePaths"].([]any); ok && len(ws) > 0 {
			cwd = str(ws[0])
		}
	}
	input = map[string]any{
		"session_id":          str(payload["conversationId"]),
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
		n, _ := payload["executionNum"].(float64)
		cont, _ := payload["continuationActive"].(bool)
		input["stop_hook_active"] = cont || n > 0
	default:
		return "", nil, ""
	}
	input["hook_event_name"] = string(event)
	return event, input, subject
}

func agyToolCall(name string, args map[string]any) (string, map[string]any) {
	input := map[string]any{}
	for k, v := range args {
		input[k] = v
	}
	if name == "call_mcp_tool" {
		if server, tool := str(args["ServerName"]), str(args["ToolName"]); server != "" && tool != "" {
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

type answer struct {
	context   string
	block     bool
	reason    string
	perm      string
	overwrite map[string]any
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
	if json.Unmarshal([]byte(stdout), &out) != nil {
		if event == config.HookSessionStart || event == config.HookUserPromptSubmit {
			return answer{context: stdout}
		}
		return answer{}
	}
	var a answer
	hso, _ := out["hookSpecificOutput"].(map[string]any)
	a.context, a.reason = str(hso["additionalContext"]), str(out["reason"])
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
	if updated, ok := hso["updatedInput"].(map[string]any); ok && len(updated) > 0 {
		a.overwrite = updated
	}
	if c, ok := out["continue"].(bool); ok && !c && event == config.HookUserPromptSubmit {
		a.block = true
		if r := str(out["stopReason"]); r != "" {
			a.reason = r
		}
	}
	return a
}

func AgyOutput(agyEvent string, event config.HookType, results []Result, pending string) (out map[string]any, stash string) {
	return AgyOutputForTool(agyEvent, event, results, pending, "")
}

func AgyOutputForTool(agyEvent string, event config.HookType, results []Result, pending, agyToolName string) (out map[string]any, stash string) {
	var contexts, reasons []string
	perm, blocked := "", false
	overwrite := map[string]any{}
	rank := map[string]int{"": 0, "allow": 1, "ask": 2, "deny": 3}
	for _, r := range results {
		a := parseResult(event, r)
		if a.context != "" {
			contexts = append(contexts, a.context)
		}
		if (a.block || a.perm == "deny" || a.perm == "ask") && a.reason != "" {
			reasons = append(reasons, a.reason)
		}
		blocked = blocked || a.block
		if rank[a.perm] > rank[perm] {
			perm = a.perm
		}
		for k, v := range a.overwrite {
			overwrite[mapClaudeArgToAgy(agyToolName, k)] = v
		}
	}
	reason, context := strings.Join(reasons, "\n"), strings.Join(contexts, "\n\n")
	out = map[string]any{}
	inject := func(key, inner, text string) {
		if text != "" {
			steps, _ := out["injectSteps"].([]any)
			out["injectSteps"] = append(steps, map[string]any{key: map[string]any{inner: text}})
		}
	}
	switch agyEvent {
	case "SessionStart":
		inject("systemMessage", "systemMessage", context)
	case "PreInvocation":
		inject("systemMessage", "systemMessage", pending)
		inject("systemMessage", "systemMessage", context)
		if blocked {
			if reason == "" {
				reason = "A hook blocked this prompt."
			}
			inject("errorMessage", "userMessage", reason)
			out["terminationBehavior"] = "terminate"
		}
	case "PreToolUse":
		out["decision"] = map[string]string{"": "allow", "allow": "allow", "ask": "ask", "deny": "deny"}[perm]
		if reason != "" {
			out["reason"] = reason
		}
		if len(overwrite) > 0 && perm != "deny" {
			out["overwrite"] = overwrite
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

func mapClaudeArgToAgy(agyToolName, claudeKey string) string {
	if t, ok := agyTools[agyToolName]; ok && len(t.args) > 0 {
		if agyKey, mapped := t.args[claudeKey]; mapped {
			return agyKey
		}
	}
	return claudeKey
}

func str(v any) string { s, _ := v.(string); return s }
