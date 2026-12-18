package hookadapt

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

// Result holds the process outcome of one executed Claude hook command.
type Result struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

// Handler is the canonical command specification of one Claude hook action.
type Handler struct {
	Type    string
	Command string
	Timeout int
}

// Rule is one normalized hook rule in the intermediate representation.
type Rule struct {
	Event   config.HookType
	Matcher string
	Handler Handler
}

// Spec is a target-independent collection of hook rules in deterministic order.
type Spec struct {
	Rules []Rule
}

// FromSettingsHooks converts generated settings hooks into a canonical Spec.
func FromSettingsHooks(generated map[config.HookType][]config.SettingsHookEntry) Spec {
	events := make([]string, 0, len(generated))
	for t := range generated {
		events = append(events, string(t))
	}
	sort.Strings(events)

	var spec Spec
	for _, ts := range events {
		ht := config.HookType(ts)
		for _, entry := range generated[ht] {
			for _, h := range entry.Hooks {
				spec.Rules = append(spec.Rules, Rule{
					Event:   ht,
					Matcher: entry.Matcher,
					Handler: Handler{
						Type:    h.Type,
						Command: h.Command,
						Timeout: h.Timeout,
					},
				})
			}
		}
	}
	return spec
}

// FromHooksJSON converts a HooksJSON document into a canonical Spec.
func FromHooksJSON(h *config.HooksJSON) Spec {
	if h == nil {
		return Spec{}
	}
	events := make([]string, 0, len(h.Hooks))
	for t := range h.Hooks {
		events = append(events, string(t))
	}
	sort.Strings(events)

	var spec Spec
	for _, ts := range events {
		ht := config.HookType(ts)
		for _, entry := range h.Hooks[ht] {
			for _, c := range entry.Hooks {
				spec.Rules = append(spec.Rules, Rule{
					Event:   ht,
					Matcher: entry.Matcher,
					Handler: Handler{
						Type:    c.Type,
						Command: c.Command,
						Timeout: c.Timeout,
					},
				})
			}
		}
	}
	return spec
}

// CompatStatus classifies how cleanly a Rule translates onto a target harness.
type CompatStatus string

const (
	StatusNative      CompatStatus = "native"
	StatusAdapted     CompatStatus = "adapted"
	StatusDegraded    CompatStatus = "degraded"
	StatusUnsupported CompatStatus = "unsupported"
)

// Capabilities declares what a harness codec supports statically.
type Capabilities struct {
	Harness        string
	NativeEvents   map[config.HookType]string
	HandlerTypes   map[string]bool
	Matchers       map[config.HookType]bool
	DegradedEvents map[config.HookType]string
	UnhookedTools  map[string]string
}

// CompileOptions parameterizes static compilation against host-local checks.
type CompileOptions struct {
	// SkipRule, if non-nil, returns a non-empty reason to exclude a rule.
	SkipRule func(Rule) string
}

// RuleReport describes how one IR Rule lowered onto a harness.
type RuleReport struct {
	Rule   Rule
	Status CompatStatus
	Reason string
}

// CompileResult holds the portable Claude hooks plus per-rule diagnostics.
type CompileResult struct {
	Ported  *config.HooksJSON
	Reports []RuleReport
	Notes   []string
}

// Event is the canonical runtime representation decoded from a harness payload.
type Event struct {
	CanonicalEvent config.HookType
	NativeEvent    string
	Harness        string
	SessionID      string
	Cwd            string
	Subject        string
	AltSubjects    []string
	NativeToolName string
	ClaudeInput    map[string]any
	DrainStash     bool
}

// Verdict is the canonical merged decision parsed from Claude hook outputs.
type Verdict struct {
	Context       string
	SystemMessage string
	Block         bool
	BlockReasons  []string
	StopContinue  bool
	StopReason    string
	Reason        string
	Permission    string // "", "allow", "ask", "deny"
	UpdatedInput  map[string]any
}

// Codec translates between a specific harness's hook wire format and the IR.
type Codec interface {
	Harness() string
	Capabilities() Capabilities
	Decode(nativeEvent string, payload map[string]any) Event
	Encode(ev Event, v Verdict, pendingStash string) (out map[string]any, nextStash string)
	RenderHandlers(ported *config.HooksJSON, hooksFile, adapterCmd string) map[string]any
}

var codecs = map[string]Codec{}

func registerCodec(c Codec) {
	codecs[c.Harness()] = c
}

// CodecFor returns the registered hook Codec for harness.
func CodecFor(harness string) (Codec, bool) {
	c, ok := codecs[strings.TrimSpace(strings.ToLower(harness))]
	return c, ok
}

// SupportedHarnesses returns the sorted names of registered hook-adapt codecs.
func SupportedHarnesses() []string {
	out := make([]string, 0, len(codecs))
	for k := range codecs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Compile lowers canonical hook rules against codec capabilities into portable
// Claude-format hooks and compatibility diagnostics.
func Compile(spec Spec, codec Codec, opts CompileOptions) CompileResult {
	caps := codec.Capabilities()
	res := CompileResult{
		Ported: config.NewHooksJSON(),
	}
	unsupportedCount := map[config.HookType]int{}
	var unsupportedOrder []config.HookType
	seenWarn := map[string]bool{}
	addNote := func(msg string) {
		if msg != "" && !seenWarn[msg] {
			seenWarn[msg] = true
			res.Notes = append(res.Notes, msg)
		}
	}

	for _, r := range spec.Rules {
		if _, ok := caps.NativeEvents[r.Event]; !ok {
			if unsupportedCount[r.Event] == 0 {
				unsupportedOrder = append(unsupportedOrder, r.Event)
			}
			unsupportedCount[r.Event]++
			res.Reports = append(res.Reports, RuleReport{
				Rule:   r,
				Status: StatusUnsupported,
				Reason: caps.Harness + " has no such event",
			})
			continue
		}
		ht := r.Handler.Type
		if ht == "" {
			ht = "command"
		}
		if !caps.HandlerTypes[ht] {
			msg := fmt.Sprintf("a %s hook of type %s: only command hooks run in %s", r.Event, r.Handler.Type, caps.Harness)
			addNote(msg)
			res.Reports = append(res.Reports, RuleReport{
				Rule:   r,
				Status: StatusUnsupported,
				Reason: msg,
			})
			continue
		}
		if opts.SkipRule != nil {
			if reason := opts.SkipRule(r); reason != "" {
				addNote(reason)
				res.Reports = append(res.Reports, RuleReport{
					Rule:   r,
					Status: StatusUnsupported,
					Reason: reason,
				})
				continue
			}
		}

		status := StatusAdapted
		reason := ""
		if deg := caps.DegradedEvents[r.Event]; deg != "" {
			status = StatusDegraded
			reason = deg
			addNote(fmt.Sprintf("%s: %s", r.Event, deg))
		}
		if len(caps.UnhookedTools) > 0 && isToolEvent(r.Event) {
			for _, tok := range plainMatcherTokens(r.Matcher) {
				if note, unhooked := caps.UnhookedTools[tok]; unhooked {
					status = StatusDegraded
					if reason == "" {
						reason = note
					}
					addNote(fmt.Sprintf("%s matcher %q: %s", r.Event, r.Matcher, note))
				}
			}
		}
		res.Ported.AddHook(r.Event, r.Matcher, r.Handler.Command, r.Handler.Timeout)
		res.Reports = append(res.Reports, RuleReport{
			Rule:   r,
			Status: status,
			Reason: reason,
		})
	}

	// Emit grouped unsupported event counts first in deterministic order.
	if len(unsupportedOrder) > 0 {
		grouped := make([]string, 0, len(unsupportedOrder))
		for _, ev := range unsupportedOrder {
			grouped = append(grouped, fmt.Sprintf("%d on %s: %s has no such event", unsupportedCount[ev], ev, caps.Harness))
		}
		res.Notes = append(grouped, res.Notes...)
	}
	return res
}

func isToolEvent(ev config.HookType) bool {
	return ev == config.HookPreToolUse || ev == config.HookPostToolUse || ev == "PermissionRequest"
}

var plainNames = regexp.MustCompile(`^[A-Za-z_]+(\|[A-Za-z_]+)*$`)

func plainMatcherTokens(matcher string) []string {
	if !plainNames.MatchString(matcher) {
		return nil
	}
	return strings.Split(matcher, "|")
}

// Matches reports whether matcher matches subject as a full-string regex (with
// literal fallback on invalid regexes). Empty or "*" matches any subject.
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

// MatchesAny reports whether matcher matches primary or any alternative subject alias.
func MatchesAny(matcher, primary string, alts ...string) bool {
	if Matches(matcher, primary) {
		return true
	}
	for _, alt := range alts {
		if alt != "" && Matches(matcher, alt) {
			return true
		}
	}
	return false
}

// ParseResult parses one Claude hook execution result into a canonical Verdict.
func ParseResult(event config.HookType, r Result) Verdict {
	stderr, stdout := strings.TrimSpace(r.Stderr), strings.TrimSpace(r.Stdout)
	if r.ExitCode == 2 {
		return Verdict{Block: true, Reason: stderr, Permission: "deny"}
	}
	if r.ExitCode != 0 || stdout == "" {
		return Verdict{}
	}
	var out map[string]any
	if json.Unmarshal([]byte(stdout), &out) != nil {
		if event == config.HookSessionStart || event == config.HookUserPromptSubmit || event == "SubagentStart" {
			return Verdict{Context: stdout}
		}
		return Verdict{}
	}
	var v Verdict
	hso, _ := out["hookSpecificOutput"].(map[string]any)
	v.Context = str(hso["additionalContext"])
	v.SystemMessage = str(out["systemMessage"])
	v.Reason = str(out["reason"])
	switch str(out["decision"]) {
	case "block":
		v.Block, v.Permission = true, "deny"
	case "approve":
		v.Permission = "allow"
	}
	if p := str(hso["permissionDecision"]); p != "" {
		v.Permission = p
		if r := str(hso["permissionDecisionReason"]); r != "" {
			v.Reason = r
		}
	}
	if updated, ok := hso["updatedInput"].(map[string]any); ok && len(updated) > 0 {
		v.UpdatedInput = updated
	}
	if c, ok := out["continue"].(bool); ok && !c {
		v.StopContinue = true
		if r := str(out["stopReason"]); r != "" {
			v.StopReason = r
		}
		if event == config.HookUserPromptSubmit {
			v.Block = true
			if v.StopReason != "" {
				v.Reason = v.StopReason
			}
		}
	}
	return v
}

// MergeVerdicts merges multiple hook Results into a single deterministic Verdict.
func MergeVerdicts(event config.HookType, results []Result) Verdict {
	var contexts, sysMsgs, reasons, stopReasons []string
	var merged Verdict
	rank := map[string]int{"": 0, "allow": 1, "ask": 2, "deny": 3}

	for _, r := range results {
		v := ParseResult(event, r)
		if v.Context != "" {
			contexts = append(contexts, v.Context)
		}
		if v.SystemMessage != "" {
			sysMsgs = append(sysMsgs, v.SystemMessage)
		}
		if (v.Block || v.Permission == "deny" || v.Permission == "ask") && v.Reason != "" {
			reasons = append(reasons, v.Reason)
		}
		if v.Block && v.Reason != "" {
			merged.BlockReasons = append(merged.BlockReasons, v.Reason)
		}
		if v.StopContinue {
			merged.StopContinue = true
			if v.StopReason != "" {
				stopReasons = append(stopReasons, v.StopReason)
			}
		}
		merged.Block = merged.Block || v.Block
		if rank[v.Permission] > rank[merged.Permission] {
			merged.Permission = v.Permission
		}
		if len(v.UpdatedInput) > 0 {
			if merged.UpdatedInput == nil {
				merged.UpdatedInput = map[string]any{}
			}
			for k, val := range v.UpdatedInput {
				merged.UpdatedInput[k] = val
			}
		}
	}
	merged.Context = strings.Join(contexts, "\n\n")
	merged.SystemMessage = strings.Join(sysMsgs, "\n")
	merged.Reason = strings.Join(reasons, "\n")
	merged.StopReason = strings.Join(stopReasons, "\n")
	return merged
}

var plainShellWord = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

// ShellQuote quotes s for POSIX sh when s contains characters outside [A-Za-z0-9_./-].
func ShellQuote(s string) string {
	if plainShellWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// MaxHookTimeout computes the adapter wrapper timeout (max hook timeout + 5s buffer).
func MaxHookTimeout(hooks *config.HooksJSON, types ...config.HookType) int {
	longest := 5
	if hooks != nil {
		for _, t := range types {
			for _, e := range hooks.Hooks[t] {
				for _, c := range e.Hooks {
					if c.Timeout > longest {
						longest = c.Timeout
					}
				}
			}
		}
	}
	return longest + 5
}

func str(v any) string { s, _ := v.(string); return s }
