package hookadapt

import (
	"sort"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func init() {
	registerCodec(AgyCodec{})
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

// AgyEvents lists the hook event names supported by agy.
var AgyEvents = []string{"SessionStart", "PreInvocation", "PreToolUse", "PostToolUse", "Stop"}

var agyCapabilities = Capabilities{
	Harness: "agy",
	NativeEvents: map[config.HookType]string{
		config.HookSessionStart:     "SessionStart",
		config.HookUserPromptSubmit: "PreInvocation",
		config.HookPreToolUse:       "PreToolUse",
		config.HookPostToolUse:      "PostToolUse",
		config.HookStop:             "Stop",
	},
	HandlerTypes: map[string]bool{
		"command": true,
	},
	Matchers: map[config.HookType]bool{
		config.HookPreToolUse:  true,
		config.HookPostToolUse: true,
	},
}

// AgyCodec adapts between agy plugin hook payloads and the canonical Hook IR.
type AgyCodec struct{}

func (AgyCodec) Harness() string            { return "agy" }
func (AgyCodec) Capabilities() Capabilities { return agyCapabilities }

func (AgyCodec) Decode(agyEvent string, payload map[string]any) Event {
	cwd := str(payload["cwd"])
	if cwd == "" {
		if ws, ok := payload["workspacePaths"].([]any); ok && len(ws) > 0 {
			cwd = str(ws[0])
		}
	}
	sessionID := str(payload["conversationId"])
	input := map[string]any{
		"session_id":          sessionID,
		"transcript_path":     "",
		"agy_transcript_path": str(payload["transcriptPath"]),
		"cwd":                 cwd,
		"harness":             "agy",
		"model":               str(payload["modelName"]),
	}
	ev := Event{
		NativeEvent: agyEvent,
		Harness:     "agy",
		SessionID:   sessionID,
		Cwd:         cwd,
		DrainStash:  agyEvent == "PreInvocation",
	}
	switch agyEvent {
	case "SessionStart":
		ev.CanonicalEvent = config.HookSessionStart
		ev.Subject = "startup"
		input["source"] = ev.Subject
	case "PreInvocation":
		if n, ok := payload["invocationNum"].(float64); !ok || n != 0 {
			return ev
		}
		ev.CanonicalEvent = config.HookUserPromptSubmit
		input["prompt"] = str(payload["lastUserInput"])
	case "PreToolUse", "PostToolUse":
		ev.CanonicalEvent = config.HookType(agyEvent)
		call, _ := payload["toolCall"].(map[string]any)
		args, _ := call["args"].(map[string]any)
		nativeTool := str(call["name"])
		name, toolInput := agyToolCall(nativeTool, args)
		ev.Subject = name
		ev.NativeToolName = nativeTool
		input["tool_name"], input["tool_input"], input["tool_use_id"] = name, toolInput, str(call["id"])
		if agyEvent == "PostToolUse" {
			input["tool_response"] = map[string]any{"error": str(payload["error"])}
		}
	case "Stop":
		ev.CanonicalEvent = config.HookStop
		n, _ := payload["executionNum"].(float64)
		cont, _ := payload["continuationActive"].(bool)
		input["stop_hook_active"] = cont || n > 0
	default:
		return ev
	}
	input["hook_event_name"] = string(ev.CanonicalEvent)
	ev.ClaudeInput = input
	return ev
}

func (AgyCodec) Encode(ev Event, v Verdict, pendingStash string) (out map[string]any, nextStash string) {
	out = map[string]any{}
	inject := func(key, inner, text string) {
		if text != "" {
			steps, _ := out["injectSteps"].([]any)
			out["injectSteps"] = append(steps, map[string]any{key: map[string]any{inner: text}})
		}
	}
	context := v.Context
	if v.SystemMessage != "" && context != "" {
		context = context + "\n\n" + v.SystemMessage
	} else if v.SystemMessage != "" {
		context = v.SystemMessage
	}
	switch ev.NativeEvent {
	case "SessionStart":
		inject("systemMessage", "systemMessage", context)
	case "PreInvocation":
		inject("systemMessage", "systemMessage", pendingStash)
		inject("systemMessage", "systemMessage", context)
		if v.Block {
			reason := v.Reason
			if reason == "" {
				reason = "A hook blocked this prompt."
			}
			inject("errorMessage", "userMessage", reason)
			out["terminationBehavior"] = "terminate"
		}
	case "PreToolUse":
		out["decision"] = map[string]string{"": "allow", "allow": "allow", "ask": "ask", "deny": "deny"}[v.Permission]
		if v.Reason != "" {
			out["reason"] = v.Reason
		}
		if len(v.UpdatedInput) > 0 && v.Permission != "deny" {
			overwrite := map[string]any{}
			for k, val := range v.UpdatedInput {
				overwrite[mapClaudeArgToAgy(ev.NativeToolName, k)] = val
			}
			out["overwrite"] = overwrite
		}
		nextStash = context
	case "PostToolUse":
		var parts []string
		if v.Context != "" {
			parts = append(parts, v.Context)
		}
		if v.SystemMessage != "" {
			parts = append(parts, v.SystemMessage)
		}
		if len(v.BlockReasons) > 0 {
			parts = append(parts, v.BlockReasons...)
		} else if v.Block && v.Reason != "" {
			parts = append(parts, v.Reason)
		}
		nextStash = strings.Join(parts, "\n\n")
	case "Stop":
		out["decision"] = "allow"
		if v.Block && !v.StopContinue {
			out["decision"] = "continue"
			if v.Reason != "" {
				out["reason"] = v.Reason
			}
		}
	}
	return out, nextStash
}

func (AgyCodec) RenderHandlers(ported *config.HooksJSON, hooksFile, adapterCmd string) map[string]any {
	handler := func(event string, types ...config.HookType) map[string]any {
		return map[string]any{
			"type":    "command",
			"command": ShellQuote(adapterCmd) + " hook-adapt agy " + event + " " + ShellQuote(hooksFile),
			"timeout": MaxHookTimeout(ported, types...),
		}
	}
	has := func(t config.HookType) bool { return ported != nil && len(ported.Hooks[t]) > 0 }
	def := map[string]any{}
	if has(config.HookSessionStart) {
		def["SessionStart"] = []any{handler("SessionStart", config.HookSessionStart)}
	}
	if has(config.HookUserPromptSubmit) || has(config.HookPreToolUse) || has(config.HookPostToolUse) {
		def["PreInvocation"] = []any{handler("PreInvocation", config.HookUserPromptSubmit)}
	}
	for _, t := range []config.HookType{config.HookPreToolUse, config.HookPostToolUse} {
		if !has(t) {
			continue
		}
		var matchers []string
		for _, e := range ported.Hooks[t] {
			matchers = append(matchers, e.Matcher)
		}
		def[string(t)] = []any{map[string]any{"matcher": AgyMatcher(matchers), "hooks": []any{handler(string(t), t)}}}
	}
	if has(config.HookStop) {
		def["Stop"] = []any{handler("Stop", config.HookStop)}
	}
	return map[string]any{"ccp": def}
}

// AgyInput translates an agy payload into a Claude Code hook event and payload.
func AgyInput(agyEvent string, payload map[string]any) (event config.HookType, input map[string]any, subject string) {
	ev := (AgyCodec{}).Decode(agyEvent, payload)
	return ev.CanonicalEvent, ev.ClaudeInput, ev.Subject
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

// AgyMatcher collapses plain Claude tool matchers into a single agy tool matcher regex.
func AgyMatcher(matchers []string) string {
	seen := map[string]bool{}
	for _, m := range matchers {
		tokens := plainMatcherTokens(m)
		if len(tokens) == 0 {
			return ""
		}
		for _, name := range tokens {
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

// AgyOutput translates Claude hook results into an agy response payload.
func AgyOutput(agyEvent string, event config.HookType, results []Result, pending string) (out map[string]any, stash string) {
	return AgyOutputForTool(agyEvent, event, results, pending, "")
}

// AgyOutputForTool translates Claude hook results into an agy response payload
// for a specific agy tool invocation so updatedInput keys remap cleanly.
func AgyOutputForTool(agyEvent string, event config.HookType, results []Result, pending, agyToolName string) (out map[string]any, stash string) {
	v := MergeVerdicts(event, results)
	return (AgyCodec{}).Encode(Event{
		CanonicalEvent: event,
		NativeEvent:    agyEvent,
		Harness:        "agy",
		NativeToolName: agyToolName,
	}, v, pending)
}

func mapClaudeArgToAgy(agyToolName, claudeKey string) string {
	if t, ok := agyTools[agyToolName]; ok && len(t.args) > 0 {
		if agyKey, mapped := t.args[claudeKey]; mapped {
			return agyKey
		}
	}
	return claudeKey
}
