package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hookadapt"
)

var hookAdaptCmd = &cobra.Command{
	Use:    "hook-adapt agy <event> [hooks-file]",
	Short:  "Run a profile's Claude Code hooks for another harness's hook event",
	Hidden: true,
	Long: `Run by a harness, not by hand. 'ccp agy sync' registers it in agy's hooks: it
reads agy's hook payload on stdin, runs the Claude Code hooks in <hooks-file>
that match the event with the payload they expect, and prints their answer in
agy's format.`,
	Args: cobra.RangeArgs(2, 3),
	RunE: func(cmd *cobra.Command, args []string) error {
		if args[0] != "agy" {
			return fmt.Errorf("unknown harness %q: only agy has an adapter", args[0])
		}
		if args[1] == "block-custom-agents" {
			if len(args) != 2 {
				return fmt.Errorf("hook-adapt agy block-custom-agents takes no hooks-file argument")
			}
			return blockAgyCustomAgents(os.Stdin, os.Stdout)
		}
		if len(args) != 3 {
			return fmt.Errorf("hook-adapt agy %s requires <hooks-file>", args[1])
		}
		paths, err := config.ResolvePaths()
		if err != nil {
			return err
		}
		return adaptAgyHook(args[1], args[2], filepath.Join(paths.CcpDir, "state", "agy-hooks"), os.Stdin, os.Stdout, os.Stderr)
	},
}

func init() {
	rootCmd.AddCommand(hookAdaptCmd)
}

var conversationIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

// adaptAgyHook handles one agy hook event. stateDir holds, per conversation,
// the context that tool hooks produced: agy's tool events cannot add context,
// so it is handed over on the next PreInvocation.
func adaptAgyHook(agyEvent, hooksFile, stateDir string, stdin io.Reader, stdout, stderr io.Writer) error {
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("agy's %s payload is not JSON: %w", agyEvent, err)
	}
	data, err := os.ReadFile(hooksFile)
	if err != nil {
		return err
	}
	var hooks config.HooksJSON
	if err := json.Unmarshal(data, &hooks); err != nil {
		return fmt.Errorf("failed to parse %s: %w", hooksFile, err)
	}

	stashPath := ""
	if id, _ := payload["conversationId"].(string); conversationIDPattern.MatchString(id) {
		stashPath = filepath.Join(stateDir, id+".ctx")
	}

	event, input, subject := hookadapt.AgyInput(agyEvent, payload)
	var results []hookadapt.Result
	if event != "" {
		inputJSON, err := json.Marshal(input)
		if err != nil {
			return err
		}
		cwd, _ := input["cwd"].(string)
		results = runClaudeHooks(hooks.Hooks[event], subject, inputJSON, cwd, stderr)
	}

	pending := ""
	if agyEvent == "PreInvocation" && stashPath != "" {
		if b, err := os.ReadFile(stashPath); err == nil {
			pending = string(bytes.TrimSpace(b))
			if err := os.Remove(stashPath); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	agyToolName := ""
	if call, ok := payload["toolCall"].(map[string]any); ok {
		agyToolName, _ = call["name"].(string)
	}
	out, stash := hookadapt.AgyOutputForTool(agyEvent, event, results, pending, agyToolName)
	if stash != "" {
		if stashPath == "" {
			fmt.Fprintf(stderr, "ccp: hook context dropped: agy gave no conversation id to hold it for\n")
		} else if err := appendStash(stashPath, stash); err != nil {
			return err
		}
	}
	return json.NewEncoder(stdout).Encode(out)
}

func appendStash(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(text + "\n\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// runClaudeHooks runs, at the same time, every command of the entries whose
// matcher selects subject, the way Claude Code does. A command that fails or
// runs out of time is reported on stderr and counts as having said nothing.
func runClaudeHooks(entries []config.HookEntry, subject string, input []byte, cwd string, stderr io.Writer) []hookadapt.Result {
	var commands []config.HookCommand
	for _, e := range entries {
		if !hookadapt.Matches(e.Matcher, subject) {
			continue
		}
		for _, c := range e.Hooks {
			if c.Type == "" || c.Type == "command" {
				commands = append(commands, c)
			}
		}
	}
	results := make([]hookadapt.Result, len(commands))
	notes := make([]string, len(commands))
	var wg sync.WaitGroup
	for i, c := range commands {
		wg.Add(1)
		go func() {
			defer wg.Done()
			timeout := c.Timeout
			if timeout <= 0 {
				timeout = config.DefaultHookTimeout()
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "sh", "-c", c.Command)
			cmd.Stdin = bytes.NewReader(input)
			var out, errOut bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errOut
			cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+cwd, "CCP_HARNESS=agy")
			if info, err := os.Stat(cwd); err == nil && info.IsDir() {
				cmd.Dir = cwd
			}
			err := cmd.Run()
			r := hookadapt.Result{Stdout: out.String(), Stderr: errOut.String()}
			var exit *exec.ExitError
			switch {
			case ctx.Err() != nil:
				r.ExitCode = 1
				notes[i] = fmt.Sprintf("ccp: hook ran over its %d s limit: %s", timeout, c.Command)
			case errors.As(err, &exit):
				r.ExitCode = exit.ExitCode()
				if r.ExitCode != 2 {
					notes[i] = fmt.Sprintf("ccp: hook exited %d: %s\n%s", r.ExitCode, c.Command, r.Stderr)
				}
			case err != nil:
				r.ExitCode = 1
				notes[i] = fmt.Sprintf("ccp: hook did not start: %s: %v", c.Command, err)
			}
			results[i] = r
		}()
	}
	wg.Wait()
	for _, n := range notes {
		if n != "" {
			fmt.Fprintln(stderr, n)
		}
	}
	return results
}

func blockAgyCustomAgents(stdin io.Reader, stdout io.Writer) error {
	writeDecision := func(decision, reason string) error {
		out := map[string]string{"decision": decision}
		if reason != "" {
			out["reason"] = reason
		}
		return json.NewEncoder(stdout).Encode(out)
	}

	raw, err := io.ReadAll(stdin)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return writeDecision("deny", "ccp: invalid PreToolUse payload")
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return writeDecision("deny", "ccp: invalid PreToolUse payload")
	}
	call, _ := payload["toolCall"].(map[string]any)
	toolName, _ := call["name"].(string)
	switch toolName {
	case "define_subagent":
		return writeDecision("deny", "Custom subagents are disabled by profile.toml [agy] custom_agents = false; use built-in invoke_subagent with TypeName self, research, or image-generator.")
	case "invoke_subagent":
		args, _ := call["args"].(map[string]any)
		typeName, _ := args["TypeName"].(string)
		switch typeName {
		case "self", "research", "image-generator":
			return writeDecision("allow", "")
		default:
			return writeDecision("deny", fmt.Sprintf("Custom subagent '%s' is disabled by profile.toml [agy] custom_agents = false; use built-in TypeName self, research, or image-generator.", typeName))
		}
	default:
		return writeDecision("allow", "")
	}
}
