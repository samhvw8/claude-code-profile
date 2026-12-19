package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAdversarial_AgyStashConcurrentAppendAndDrain(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	// PreToolUse returns a unique token passed in via toolCall.args.CommandLine.
	hooks := adaptHooksFile(t, dir, map[string]any{
		"PreToolUse": []any{
			entry("Bash", `python3 -c 'import json,sys; d=json.load(sys.stdin); print(json.dumps({"hookSpecificOutput":{"additionalContext":d["tool_input"]["command"]}}))'`),
		},
	})

	const writers = 12
	const perWriter = 4
	var wg sync.WaitGroup
	var mu sync.Mutex
	collected := make([]string, 0, writers*perWriter)
	tokenRe := regexp.MustCompile(`TOK-[0-9]+-[0-9]+`)

	drainIntoCollected := func() {
		var out, errOut bytes.Buffer
		if err := adaptAgyHook("PreInvocation", hooks, stateDir, strings.NewReader(`{"conversationId":"conv-race","invocationNum":1}`), &out, &errOut); err != nil {
			t.Errorf("PreInvocation drain failed: %v (stderr=%s)", err, errOut.String())
			return
		}
		mu.Lock()
		for _, m := range tokenRe.FindAllString(out.String(), -1) {
			collected = append(collected, m)
		}
		mu.Unlock()
	}

	// Launch concurrent PreToolUse writers and PreInvocation drainers simultaneously.
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < perWriter; j++ {
				tok := fmt.Sprintf("TOK-%d-%d", id, j)
				payload := fmt.Sprintf(`{"conversationId":"conv-race","cwd":%q,"toolCall":{"name":"run_command","args":{"CommandLine":%q}}}`, dir, tok)
				var out, errOut bytes.Buffer
				if err := adaptAgyHook("PreToolUse", hooks, stateDir, strings.NewReader(payload), &out, &errOut); err != nil {
					t.Errorf("PreToolUse %s failed: %v", tok, err)
					return
				}
				if j%2 == 1 {
					drainIntoCollected()
				}
			}
		}(w)
	}
	wg.Wait()
	// Final drain catches remaining stashed items.
	drainIntoCollected()

	wantCount := writers * perWriter
	seen := map[string]int{}
	for _, tok := range collected {
		seen[tok]++
	}
	if len(collected) != wantCount || len(seen) != wantCount {
		t.Fatalf("stash lost or duplicated entries: total=%d unique=%d want=%d", len(collected), len(seen), wantCount)
	}
}

func TestAdversarial_HookTimeoutAndNoiseResilience(t *testing.T) {
	dir := t.TempDir()
	hooks := adaptHooksFile(t, dir, map[string]any{
		"PreToolUse": []any{
			map[string]any{
				"matcher": "Bash",
				"hooks": []any{
					map[string]any{"type": "command", "command": "sleep 5 & wait", "timeout": 1},
					map[string]any{"type": "command", "command": "echo 'garbage non json line'; exit 0", "timeout": 2},
				},
			},
		},
	})
	start := time.Now()
	out, errOut := runAdaptFor(t, "codex", "PreToolUse", hooks, dir, `{"session_id":"t1","cwd":"`+dir+`","tool_name":"Bash","tool_input":{"command":"ls"}}`)
	if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
		t.Fatalf("timeout took too long (%v)", elapsed)
	}
	if !strings.Contains(errOut, "ran over its 1 s limit") {
		t.Fatalf("missing timeout diagnostic: %q", errOut)
	}
	if len(out) != 0 {
		t.Fatalf("timed out / noisy PreToolUse should fail open cleanly with {}, got %v", out)
	}
}

func TestE2E_SimulatedCodexAndAgyFullTurnLifecycle(t *testing.T) {
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	home := filepath.Join(tmp, "home")
	hordoDir := filepath.Join(tmp, "hordo")
	codexHome := filepath.Join(home, ".codex")
	agyDir := filepath.Join(home, ".gemini", "config")
	xdgCfg := filepath.Join(home, ".config")
	for _, d := range []string{binDir, home, filepath.Join(home, ".claude"), codexHome, agyDir, xdgCfg} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	binPath := filepath.Join(binDir, "hordo")
	if out, err := exec.Command("go", "build", "-o", binPath, "../cmd/hordo").CombinedOutput(); err != nil {
		t.Fatalf("go build hordo: %v\n%s", err, out)
	}

	baseEnv := []string{
		"PATH=" + binDir + ":" + os.Getenv("PATH"),
		"HOME=" + home,
		"HORDO_DIR=" + hordoDir,
		"CODEX_HOME=" + codexHome,
		"XDG_CONFIG_HOME=" + xdgCfg,
		"TERM=dumb",
	}
	runCLI := func(args ...string) string {
		t.Helper()
		c := exec.Command(binPath, args...)
		c.Env = baseEnv
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("hordo %v failed: %v\n%s", args, err, out)
		}
		return string(out)
	}
	execHookCmd := func(command, stdinJSON string) map[string]any {
		t.Helper()
		c := exec.Command("/bin/sh", "-c", command)
		c.Env = baseEnv
		c.Stdin = strings.NewReader(stdinJSON)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("generated hook command %q failed: %v\n%s", command, err, out)
		}
		var doc map[string]any
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatalf("generated hook command %q returned non-JSON %q: %v", command, out, err)
		}
		return doc
	}

	runCLI("init")

	// Install a multi-event hook pack into hub and link to default profile.
	hookDir := filepath.Join(hordoDir, "hub", "hooks", "e2e-suite")
	if err := os.MkdirAll(hookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(hookDir, "check.sh")
	hookScript := `#!/bin/sh
INPUT=$(cat)
EV=$(printf '%s' "$INPUT" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("hook_event_name",""))')
TOOL=$(printf '%s' "$INPUT" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("tool_name",""))')
if [ "$EV" = "SessionStart" ]; then
  echo '{"hookSpecificOutput":{"additionalContext":"session-bootstrapped"}}'
elif [ "$EV" = "PreToolUse" ] && [ "$TOOL" = "Write" ]; then
  echo '{"hookSpecificOutput":{"permissionDecision":"deny","permissionDecisionReason":"write-blocked-v1","additionalContext":"use existing file"}}'
elif [ "$EV" = "PreToolUse" ] && [ "$TOOL" = "Bash" ]; then
  echo '{"hookSpecificOutput":{"permissionDecision":"ask"}}'
elif [ "$EV" = "PostToolUse" ]; then
  echo '{"decision":"block","reason":"post-lint-v1","hookSpecificOutput":{"additionalContext":"post-ctx"}}'
elif [ "$EV" = "Stop" ]; then
  echo '{"decision":"block","reason":"keep-running"}'
fi
`
	if err := os.WriteFile(scriptPath, []byte(hookScript), 0o755); err != nil {
		t.Fatal(err)
	}
	hooksJSON := fmt.Sprintf(`{"hooks":{
		"SessionStart":[{"hooks":[{"type":"command","command":%q,"timeout":5}]}],
		"PreToolUse":[
			{"matcher":"Write|Edit","hooks":[{"type":"command","command":%q,"timeout":5}]},
			{"matcher":"Bash","hooks":[{"type":"command","command":%q,"timeout":5}]}
		],
		"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":%q,"timeout":5}]}],
		"Stop":[{"hooks":[{"type":"command","command":%q,"timeout":5}]}]
	}}`, scriptPath, scriptPath, scriptPath, scriptPath, scriptPath)
	if err := os.WriteFile(filepath.Join(hookDir, "hooks.json"), []byte(hooksJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	runCLI("link", "default", "hooks/e2e-suite")

	// Sync BOTH codex and agy through the real built CLI binary.
	runCLI("codex", "sync", "default")
	runCLI("agy", "sync", "default")

	// 1. Simulate full Codex turn directly executing commands generated in ~/.codex/hooks.json.
	codexRaw, err := os.ReadFile(filepath.Join(codexHome, "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var codexDoc struct {
		Hooks map[string][]struct {
			Matcher *string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(codexRaw, &codexDoc); err != nil {
		t.Fatal(err)
	}
	if codexDoc.Hooks["Stop"][0].Matcher != nil {
		t.Fatalf("Codex Stop should omit matcher key: %s", codexRaw)
	}
	if *codexDoc.Hooks["PreToolUse"][0].Matcher != "Bash|apply_patch" {
		t.Fatalf("Codex PreToolUse matcher = %q, want Bash|apply_patch", *codexDoc.Hooks["PreToolUse"][0].Matcher)
	}

	ssOut := execHookCmd(codexDoc.Hooks["SessionStart"][0].Hooks[0].Command, `{"session_id":"cdx-1","cwd":"`+tmp+`","source":"startup"}`)
	if ssOut["hookSpecificOutput"].(map[string]any)["additionalContext"] != "session-bootstrapped" {
		t.Fatalf("Codex SessionStart out = %v", ssOut)
	}
	preWriteOut := execHookCmd(codexDoc.Hooks["PreToolUse"][0].Hooks[0].Command, `{"session_id":"cdx-1","cwd":"`+tmp+`","tool_name":"apply_patch","tool_input":{"command":"*** Add File: a.go"}}`)
	hsoWrite := preWriteOut["hookSpecificOutput"].(map[string]any)
	if hsoWrite["permissionDecision"] != "deny" || hsoWrite["additionalContext"] != "use existing file" {
		t.Fatalf("Codex apply_patch Add File out = %v", preWriteOut)
	}
	preBashOut := execHookCmd(codexDoc.Hooks["PreToolUse"][0].Hooks[0].Command, `{"session_id":"cdx-1","cwd":"`+tmp+`","tool_name":"Bash","tool_input":{"command":"ls"}}`)
	if _, has := preBashOut["hookSpecificOutput"]; has {
		t.Fatalf("Codex PreToolUse Bash must safely omit permissionDecision=ask: %v", preBashOut)
	}
	postOut := execHookCmd(codexDoc.Hooks["PostToolUse"][0].Hooks[0].Command, `{"session_id":"cdx-1","cwd":"`+tmp+`","tool_name":"Bash","tool_input":{"command":"ls"}}`)
	if postOut["decision"] != "block" || postOut["reason"] != "post-lint-v1" || postOut["hookSpecificOutput"].(map[string]any)["additionalContext"] != "post-ctx" {
		t.Fatalf("Codex PostToolUse out = %v", postOut)
	}
	stopOut := execHookCmd(codexDoc.Hooks["Stop"][0].Hooks[0].Command, `{"session_id":"cdx-1","cwd":"`+tmp+`"}`)
	if stopOut["decision"] != "block" || stopOut["reason"] != "keep-running" {
		t.Fatalf("Codex Stop out = %v", stopOut)
	}

	// 2. Simulate full Agy turn executing commands generated in ~/.gemini/config/plugins/hordo/hooks.json.
	agyRaw, err := os.ReadFile(filepath.Join(agyDir, "plugins", "hordo", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var agyDoc struct {
		Hordo map[string][]map[string]any `json:"hordo"`
	}
	if err := json.Unmarshal(agyRaw, &agyDoc); err != nil {
		t.Fatal(err)
	}
	agyPreToolCmd := agyDoc.Hordo["PreToolUse"][0]["hooks"].([]any)[0].(map[string]any)["command"].(string)
	agyPreInvCmd := agyDoc.Hordo["PreInvocation"][0]["command"].(string)
	agyPreRes := execHookCmd(agyPreToolCmd, `{"conversationId":"agy-1","cwd":"`+tmp+`","toolCall":{"name":"write_file","args":{"Path":"a.go","Content":"x"}}}`)
	if agyPreRes["decision"] != "deny" {
		t.Fatalf("Agy PreToolUse out = %v", agyPreRes)
	}
	agyInvRes := execHookCmd(agyPreInvCmd, `{"conversationId":"agy-1","invocationNum":1}`)
	invJSON, _ := json.Marshal(agyInvRes)
	if !strings.Contains(string(invJSON), "use existing file") {
		t.Fatalf("Agy PreInvocation missed stashed PreToolUse context: %s", invJSON)
	}

	// 3. Unlink hooks + re-sync removes Codex hooks cleanly.
	runCLI("unlink", "default", "hooks/e2e-suite")
	runCLI("codex", "sync", "default")
	if _, err := os.Stat(filepath.Join(codexHome, "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("Codex hooks.json still exists after unlink + sync: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(codexHome, "claude-hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("Codex claude-hooks.json still exists after unlink + sync: err=%v", err)
	}
}
