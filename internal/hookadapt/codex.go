package hookadapt

import (
	"maps"
	"sort"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func init() {
	registerCodec(CodexCodec{})
}

const (
	HookPermissionRequest config.HookType = "PermissionRequest"
	HookSubagentStart     config.HookType = "SubagentStart"
	HookPreCompact        config.HookType = "PreCompact"
	HookPostCompact       config.HookType = "PostCompact"
	HookSessionEnd        config.HookType = "SessionEnd"
	HookPreModelRequest   config.HookType = "PreModelRequest"
	HookPostModelRequest  config.HookType = "PostModelRequest"
	HookInterrupt         config.HookType = "Interrupt"
)

var codexOrderedEvents = []config.HookType{
	config.HookSessionStart,
	HookSubagentStart,
	config.HookUserPromptSubmit,
	config.HookPreToolUse,
	HookPermissionRequest,
	config.HookPostToolUse,
	HookPreCompact,
	HookPostCompact,
	config.HookSubagentStop,
	config.HookStop,
	HookSessionEnd,
	HookPreModelRequest,
	HookPostModelRequest,
	HookInterrupt,
}

var codexMatcherEvents = map[config.HookType]bool{
	config.HookSessionStart: true,
	HookSubagentStart:       true,
	config.HookPreToolUse:   true,
	HookPermissionRequest:   true,
	config.HookPostToolUse:  true,
	HookPreCompact:          true,
	HookPostCompact:         true,
	config.HookSubagentStop: true,
	HookSessionEnd:          true,
}

var claudeToCodexTools = map[string][]string{
	"Bash":      {"Bash"},
	"Edit":      {"apply_patch"},
	"Write":     {"apply_patch"},
	"MultiEdit": {"apply_patch"},
	"Task":      {"spawn_agent"},
	"Agent":     {"spawn_agent"},
}

var codexCapabilities = Capabilities{
	Harness: "codex",
	NativeEvents: map[config.HookType]string{
		config.HookSessionStart:     "SessionStart",
		HookSubagentStart:           "SubagentStart",
		config.HookUserPromptSubmit: "UserPromptSubmit",
		config.HookPreToolUse:       "PreToolUse",
		HookPermissionRequest:       "PermissionRequest",
		config.HookPostToolUse:      "PostToolUse",
		HookPreCompact:              "PreCompact",
		HookPostCompact:             "PostCompact",
		config.HookSubagentStop:     "SubagentStop",
		config.HookStop:             "Stop",
		HookSessionEnd:              "SessionEnd",
		HookPreModelRequest:         "PreModelRequest",
		HookPostModelRequest:        "PostModelRequest",
		HookInterrupt:               "Interrupt",
	},
	HandlerTypes: map[string]bool{
		"command": true,
	},
	Matchers: codexMatcherEvents,
	UnhookedTools: map[string]string{
		"WebSearch": "codex does not invoke hooks for hosted tools (WebSearch)",
		"WebFetch":  "codex does not invoke hooks for hosted tools (WebFetch)",
	},
}

// CodexCodec adapts between OpenAI Codex CLI 14-event hooks.json payloads and the IR.
type CodexCodec struct{}

func (CodexCodec) Harness() string            { return "codex" }
func (CodexCodec) Capabilities() Capabilities { return codexCapabilities }

func (CodexCodec) Decode(nativeEvent string, payload map[string]any) Event {
	input := map[string]any{}
	if payload != nil {
		maps.Copy(input, payload)
	}
	cwd := str(payload["cwd"])
	sessionID := str(payload["session_id"])
	input["harness"] = "codex"
	if nativeEvent != "" {
		input["hook_event_name"] = nativeEvent
	}

	ht := config.HookType(nativeEvent)
	ev := Event{
		CanonicalEvent: ht,
		NativeEvent:    nativeEvent,
		Harness:        "codex",
		SessionID:      sessionID,
		Cwd:            cwd,
		ClaudeInput:    input,
	}
	if _, ok := codexCapabilities.NativeEvents[ht]; !ok {
		ev.CanonicalEvent = ""
		ev.ClaudeInput = nil
		return ev
	}

	switch ht {
	case config.HookSessionStart:
		ev.Subject = str(payload["source"])
	case HookSubagentStart, config.HookSubagentStop:
		ev.Subject = str(payload["agent_type"])
	case HookPreCompact, HookPostCompact:
		ev.Subject = str(payload["trigger"])
	case HookSessionEnd:
		ev.Subject = str(payload["reason"])
	case config.HookPreToolUse, config.HookPostToolUse, HookPermissionRequest:
		nativeTool := str(payload["tool_name"])
		ev.NativeToolName = nativeTool
		toolInput := cloneToolInput(payload["tool_input"])
		canonical, alts := translateCodexTool(nativeTool, toolInput)
		ev.Subject = canonical
		ev.AltSubjects = alts
		input["tool_name"] = canonical
		input["tool_input"] = toolInput
		if nativeTool != "" && nativeTool != canonical {
			input["codex_tool_name"] = nativeTool
		}
	}
	return ev
}

func cloneToolInput(raw any) map[string]any {
	out := map[string]any{}
	switch v := raw.(type) {
	case map[string]any:
		maps.Copy(out, v)
	case string:
		if v != "" {
			out["input"] = v
		}
	}
	return out
}

func translateCodexTool(nativeTool string, toolInput map[string]any) (canonical string, alts []string) {
	switch nativeTool {
	case "apply_patch":
		patch := str(toolInput["command"])
		if patch == "" {
			patch = str(toolInput["input"])
		}
		filePath, hasAdd, hasEditOrDel := inspectApplyPatch(patch)
		if filePath != "" && str(toolInput["file_path"]) == "" {
			toolInput["file_path"] = filePath
		}
		switch {
		case hasAdd && hasEditOrDel:
			return "Edit", []string{"Write", "apply_patch"}
		case hasAdd:
			return "Write", []string{"apply_patch"}
		default:
			return "Edit", []string{"apply_patch"}
		}
	case "spawn_agent":
		return "Agent", []string{"Task", "spawn_agent"}
	default:
		return nativeTool, nil
	}
}

// inspectApplyPatch extracts the first modified/created path and whether the
// patch adds files and/or edits/deletes existing files.
func inspectApplyPatch(patch string) (firstPath string, hasAdd, hasEditOrDel bool) {
	if patch == "" {
		return "", false, false
	}
	for _, line := range strings.Split(patch, "\n") {
		line = strings.TrimSpace(line)
		for _, prefix := range []string{"*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move to: "} {
			if strings.HasPrefix(line, prefix) {
				p := strings.TrimSpace(strings.TrimPrefix(line, prefix))
				if firstPath == "" && p != "" {
					firstPath = p
				}
				switch prefix {
				case "*** Add File: ":
					hasAdd = true
				case "*** Update File: ", "*** Delete File: ", "*** Move to: ":
					hasEditOrDel = true
				}
				break
			}
		}
	}
	return firstPath, hasAdd, hasEditOrDel
}

func nonEmptyReason(r, fallback string) string {
	if strings.TrimSpace(r) != "" {
		return r
	}
	return fallback
}

func (CodexCodec) Encode(ev Event, v Verdict, _ string) (out map[string]any, nextStash string) {
	out = map[string]any{}
	switch ev.CanonicalEvent {
	case config.HookPreToolUse:
		if v.SystemMessage != "" {
			out["systemMessage"] = v.SystemMessage
		}
		// Codex marks PreToolUse failed if continue, stopReason, suppressOutput,
		// top-level decision, or permissionDecision="ask" are emitted.
		hso := map[string]any{"hookEventName": "PreToolUse"}
		hasHSO := false
		if v.Context != "" {
			hso["additionalContext"] = v.Context
			hasHSO = true
		}
		switch {
		case v.Block || v.Permission == "deny":
			hso["permissionDecision"] = "deny"
			hso["permissionDecisionReason"] = nonEmptyReason(v.Reason, "Blocked by hook.")
			hasHSO = true
		case len(v.UpdatedInput) > 0:
			if hasValidCodexUpdatedInput(ev.NativeToolName, v.UpdatedInput) {
				hso["permissionDecision"] = "allow"
				hso["updatedInput"] = v.UpdatedInput
				if v.Reason != "" {
					hso["permissionDecisionReason"] = v.Reason
				}
				hasHSO = true
			}
		case v.Permission == "allow":
			hso["permissionDecision"] = "allow"
			if v.Reason != "" {
				hso["permissionDecisionReason"] = v.Reason
			}
			hasHSO = true
		}
		if hasHSO {
			out["hookSpecificOutput"] = hso
		}

	case HookPermissionRequest:
		if v.SystemMessage != "" {
			out["systemMessage"] = v.SystemMessage
		}
		switch {
		case v.Block || v.Permission == "deny":
			out["hookSpecificOutput"] = map[string]any{
				"hookEventName": "PermissionRequest",
				"decision": map[string]any{
					"behavior": "deny",
					"message":  nonEmptyReason(v.Reason, "Blocked by hook."),
				},
			}
		case v.Permission == "allow":
			out["hookSpecificOutput"] = map[string]any{
				"hookEventName": "PermissionRequest",
				"decision":      map[string]any{"behavior": "allow"},
			}
		}

	case config.HookPostToolUse:
		if v.SystemMessage != "" {
			out["systemMessage"] = v.SystemMessage
		}
		if v.StopContinue {
			out["continue"] = false
			out["stopReason"] = nonEmptyReason(v.StopReason, "Stopped by hook.")
		}
		if v.Block || v.Permission == "deny" {
			out["decision"] = "block"
			out["reason"] = nonEmptyReason(v.Reason, "Blocked by hook.")
		}
		if v.Context != "" {
			out["hookSpecificOutput"] = map[string]any{
				"hookEventName":     "PostToolUse",
				"additionalContext": v.Context,
			}
		}

	case config.HookUserPromptSubmit:
		if v.SystemMessage != "" {
			out["systemMessage"] = v.SystemMessage
		}
		if v.StopContinue {
			out["continue"] = false
			out["stopReason"] = nonEmptyReason(v.StopReason, "Stopped by hook.")
		}
		if v.Block || v.Permission == "deny" {
			out["decision"] = "block"
			out["reason"] = nonEmptyReason(v.Reason, "Blocked by hook.")
		}
		if v.Context != "" {
			out["hookSpecificOutput"] = map[string]any{
				"hookEventName":     "UserPromptSubmit",
				"additionalContext": v.Context,
			}
		}

	case config.HookSessionStart:
		if v.SystemMessage != "" {
			out["systemMessage"] = v.SystemMessage
		}
		if v.StopContinue {
			out["continue"] = false
			out["stopReason"] = nonEmptyReason(v.StopReason, "Stopped by hook.")
		}
		if v.Context != "" {
			out["hookSpecificOutput"] = map[string]any{
				"hookEventName":     "SessionStart",
				"additionalContext": v.Context,
			}
		}

	case HookSubagentStart:
		if v.SystemMessage != "" {
			out["systemMessage"] = v.SystemMessage
		}
		if v.Context != "" {
			out["hookSpecificOutput"] = map[string]any{
				"hookEventName":     "SubagentStart",
				"additionalContext": v.Context,
			}
		}

	case config.HookStop, config.HookSubagentStop:
		if v.SystemMessage != "" {
			out["systemMessage"] = v.SystemMessage
		}
		if v.StopContinue {
			out["continue"] = false
			out["stopReason"] = nonEmptyReason(v.StopReason, "Stopped by hook.")
		} else if v.Block {
			out["decision"] = "block"
			out["reason"] = nonEmptyReason(v.Reason, "Continue requested by hook.")
		}

	case HookPreCompact, HookPostCompact:
		if v.SystemMessage != "" {
			out["systemMessage"] = v.SystemMessage
		}
		if v.StopContinue {
			out["continue"] = false
			out["stopReason"] = nonEmptyReason(v.StopReason, "Stopped by hook.")
		}

	case HookSessionEnd, HookPreModelRequest, HookPostModelRequest, HookInterrupt:
		if v.SystemMessage != "" {
			out["systemMessage"] = v.SystemMessage
		}
	}
	return out, ""
}

func hasValidCodexUpdatedInput(nativeTool string, updated map[string]any) bool {
	if len(updated) == 0 {
		return false
	}
	if nativeTool == "Bash" || nativeTool == "apply_patch" {
		cmd, ok := updated["command"].(string)
		return ok && cmd != ""
	}
	return true
}

func (CodexCodec) RenderHandlers(ported *config.HooksJSON, hooksFile, adapterCmd string) map[string]any {
	if ported == nil || len(ported.Hooks) == 0 {
		return map[string]any{}
	}
	defs := map[string]any{}
	for _, ev := range codexOrderedEvents {
		entries := ported.Hooks[ev]
		if len(entries) == 0 {
			continue
		}
		evName := string(ev)
		handler := map[string]any{
			"type":    "command",
			"command": ShellQuote(adapterCmd) + " hook-adapt codex " + evName + " " + ShellQuote(hooksFile),
			"timeout": MaxHookTimeout(ported, ev),
		}
		group := map[string]any{
			"hooks": []any{handler},
		}
		if codexMatcherEvents[ev] {
			matchers := make([]string, 0, len(entries))
			for _, e := range entries {
				matchers = append(matchers, e.Matcher)
			}
			group["matcher"] = CodexMatcher(ev, matchers)
		}
		defs[evName] = []any{group}
	}
	return map[string]any{"hooks": defs}
}

// CodexMatcher collapses Claude matchers into Codex's matcher regex for event.
// Tool aliases are expanded (Edit/Write -> apply_patch, Agent/Task -> spawn_agent);
// wildcard or complex regexes collapse to "" so hook-adapt enforces exact matchers.
func CodexMatcher(event config.HookType, matchers []string) string {
	if !codexMatcherEvents[event] || len(matchers) == 0 {
		return ""
	}
	if !isToolEvent(event) {
		// Non-tool events (SessionStart source, SubagentStart agent_type, PreCompact trigger):
		// preserve simple plain-token matchers; wildcard/regex collapses to catch-all "".
		seen := map[string]bool{}
		for _, m := range matchers {
			tokens := plainMatcherTokens(m)
			if len(tokens) == 0 {
				return ""
			}
			for _, tok := range tokens {
				seen[tok] = true
			}
		}
		out := make([]string, 0, len(seen))
		for k := range seen {
			out = append(out, k)
		}
		sort.Strings(out)
		return strings.Join(out, "|")
	}

	seen := map[string]bool{}
	for _, m := range matchers {
		tokens := plainMatcherTokens(m)
		if len(tokens) == 0 {
			return ""
		}
		for _, tok := range tokens {
			if mapped, ok := claudeToCodexTools[tok]; ok {
				for _, ct := range mapped {
					seen[ct] = true
				}
			} else if strings.HasPrefix(tok, "mcp__") {
				seen[tok] = true
			} else {
				// Codex ignores Claude tool names like Read/Grep/Glob unless matched via
				// a catch-all or explicit Codex local function name. Keep exact token.
				seen[tok] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, "|")
}
