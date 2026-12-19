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
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/hookadapt"
	"github.com/samhvw8/harness-ordo/internal/store"
)

var hookAdaptCmd = &cobra.Command{
	Use:    "hook-adapt <harness> <event> [hooks-file]",
	Short:  "Run a profile's Claude Code hooks for another harness's hook event",
	Hidden: true,
	Long: `Run by a harness, not by hand. 'hordo agy sync' and 'hordo codex sync' register
it in their hooks.json: it reads the harness hook payload on stdin, translates
it through the canonical Hook IR, runs matching Claude Code command hooks from
<hooks-file>, and prints the translated decision in the harness's JSON format.`,
	Args: cobra.RangeArgs(2, 3),
	RunE: func(cmd *cobra.Command, args []string) error {
		codec, ok := hookadapt.CodecFor(args[0])
		if !ok {
			return fmt.Errorf("unknown harness %q (supported: %s)", args[0], strings.Join(hookadapt.SupportedHarnesses(), ", "))
		}
		if args[0] == "agy" && args[1] == "block-custom-agents" {
			if len(args) != 2 {
				return fmt.Errorf("hook-adapt agy block-custom-agents takes no hooks-file argument")
			}
			return blockAgyCustomAgents(os.Stdin, os.Stdout)
		}
		if len(args) != 3 {
			return fmt.Errorf("hook-adapt %s %s requires <hooks-file>", args[0], args[1])
		}
		paths, err := config.ResolvePaths()
		if err != nil {
			return err
		}
		stateDir := filepath.Join(paths.HordoDir, "state", codec.Harness()+"-hooks")
		return adaptHook(codec, args[1], args[2], stateDir, os.Stdin, os.Stdout, os.Stderr)
	},
}

func init() {
	rootCmd.AddCommand(hookAdaptCmd)
}

var conversationIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

// adaptAgyHook handles one agy hook event for unit tests.
func adaptAgyHook(agyEvent, hooksFile, stateDir string, stdin io.Reader, stdout, stderr io.Writer) error {
	return adaptHook(hookadapt.AgyCodec{}, agyEvent, hooksFile, stateDir, stdin, stdout, stderr)
}

// adaptHook handles one native harness hook event using codec and writes the
// harness-formatted JSON decision to stdout.
func adaptHook(codec hookadapt.Codec, nativeEvent, hooksFile, stateDir string, stdin io.Reader, stdout, stderr io.Writer) error {
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("%s's %s payload is not JSON: %w", codec.Harness(), nativeEvent, err)
	}
	data, err := os.ReadFile(hooksFile)
	if err != nil {
		return err
	}
	var hooks config.HooksJSON
	if err := json.Unmarshal(data, &hooks); err != nil {
		return fmt.Errorf("failed to parse %s: %w", hooksFile, err)
	}

	ev := codec.Decode(nativeEvent, payload)
	stashPath := ""
	if conversationIDPattern.MatchString(ev.SessionID) {
		stashPath = filepath.Join(stateDir, ev.SessionID+".ctx")
	}

	var results []hookadapt.Result
	if ev.CanonicalEvent != "" {
		inputJSON, err := json.Marshal(ev.ClaudeInput)
		if err != nil {
			return err
		}
		results = runClaudeHooks(codec.Harness(), hooks.Hooks[ev.CanonicalEvent], ev.Subject, ev.AltSubjects, inputJSON, ev.Cwd, stderr)
	}

	pending := ""
	if ev.DrainStash && stashPath != "" {
		pending, err = drainStash(stashPath)
		if err != nil {
			return err
		}
	}

	verdict := hookadapt.MergeVerdicts(ev.CanonicalEvent, results)
	out, stash := codec.Encode(ev, verdict, pending)
	if stash != "" {
		if stashPath == "" {
			fmt.Fprintf(stderr, "hordo: hook context dropped: %s gave no conversation id to hold it for\n", codec.Harness())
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
	unlock, err := store.AcquireLock(store.SiblingLockPath(path))
	if err != nil {
		return err
	}
	defer unlock()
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

func drainStash(path string) (string, error) {
	if _, err := os.Stat(filepath.Dir(path)); os.IsNotExist(err) {
		return "", nil
	}
	unlock, err := store.AcquireLock(store.SiblingLockPath(path))
	if err != nil {
		return "", err
	}
	defer unlock()
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return string(bytes.TrimSpace(b)), nil
}

// runClaudeHooks runs, at the same time, every command of the entries whose
// matcher selects subject (or altSubjects), the way Claude Code does.
func runClaudeHooks(harnessName string, entries []config.HookEntry, subject string, altSubjects []string, input []byte, cwd string, stderr io.Writer) []hookadapt.Result {
	var commands []config.HookCommand
	for _, e := range entries {
		if !hookadapt.MatchesAny(e.Matcher, subject, altSubjects...) {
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
			configureHookProcessGroup(cmd)
			cmd.Stdin = bytes.NewReader(input)
			var out, errOut bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errOut
			cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+cwd, "HORDO_HARNESS="+harnessName, "CCP_HARNESS="+harnessName)
			if info, err := os.Stat(cwd); err == nil && info.IsDir() {
				cmd.Dir = cwd
			}
			err := cmd.Run()
			r := hookadapt.Result{Stdout: out.String(), Stderr: errOut.String()}
			var exit *exec.ExitError
			switch {
			case ctx.Err() != nil:
				r.ExitCode = 1
				notes[i] = fmt.Sprintf("hordo: hook ran over its %d s limit: %s", timeout, c.Command)
			case errors.As(err, &exit):
				r.ExitCode = exit.ExitCode()
				if r.ExitCode != 2 {
					notes[i] = fmt.Sprintf("hordo: hook exited %d: %s\n%s", r.ExitCode, c.Command, r.Stderr)
				}
			case err != nil:
				r.ExitCode = 1
				notes[i] = fmt.Sprintf("hordo: hook did not start: %s: %v", c.Command, err)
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
		return writeDecision("deny", "hordo: invalid PreToolUse payload")
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return writeDecision("deny", "hordo: invalid PreToolUse payload")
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
