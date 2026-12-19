package profile

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	reDoubleSpace   = regexp.MustCompile(`\s{2,}`)
	reFlagToken     = regexp.MustCompile(`--([A-Za-z0-9_-]+)|-([A-Za-z0-9_-]+)`)
	reAngleOrSquare = regexp.MustCompile(`<[^>]+>|\[[^\]]+\]`)
	reOpencodeVal   = regexp.MustCompile(`(<[^>]+>|\bstring)$`)
)

func splitDeclDesc(line string) string {
	return strings.TrimSpace(reDoubleSpace.Split(line, 2)[0])
}

func extractFlagTokens(decl string) []string {
	matches := reFlagToken.FindAllStringSubmatch(decl, -1)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if m[1] != "" {
			out = append(out, m[1])
		} else if m[2] != "" {
			out = append(out, m[2])
		}
	}
	return out
}

func addFlagTokens(dst map[string]bool, decl string) {
	for _, tok := range extractFlagTokens(reAngleOrSquare.ReplaceAllString(decl, "")) {
		dst[tok] = true
	}
}

func diffStringSets(want, got map[string]bool) (missing, extra []string) {
	for k := range want {
		if !got[k] {
			missing = append(missing, k)
		}
	}
	for k := range got {
		if !want[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra
}

func checkSetDrift(label string, want, got map[string]bool) error {
	if missing, extra := diffStringSets(want, got); len(missing) > 0 || len(extra) > 0 {
		return fmt.Errorf("%s drift: missing=%v extra=%v", label, missing, extra)
	}
	return nil
}

func checkSetMissing(label string, want, got map[string]bool) error {
	if missing, _ := diffStringSets(want, got); len(missing) > 0 {
		return fmt.Errorf("%s drift: missing=%v", label, missing)
	}
	return nil
}

func walkHelpSections(helpText string, headers []string, fn func(section, trimmedLine string)) {
	headerSet := make(map[string]bool, len(headers))
	for _, h := range headers {
		headerSet[h] = true
	}
	section := ""
	for _, raw := range strings.Split(helpText, "\n") {
		s := strings.TrimSpace(raw)
		if headerSet[s] {
			section = s
			continue
		}
		if s != "" {
			fn(section, s)
		}
	}
}

func ParseOpencodeHelp(helpText string) (valueFlags, subcmds map[string]bool) {
	valueFlags, subcmds = map[string]bool{}, map[string]bool{}
	walkHelpSections(helpText, []string{"DESCRIPTION", "USAGE", "ARGUMENTS", "FLAGS", "GLOBAL FLAGS", "SUBCOMMANDS"}, func(section, s string) {
		switch section {
		case "FLAGS", "GLOBAL FLAGS":
			if strings.HasPrefix(s, "--") {
				if decl := splitDeclDesc(s); reOpencodeVal.MatchString(decl) {
					addFlagTokens(valueFlags, strings.TrimSuffix(decl, " string"))
				}
			}
		case "SUBCOMMANDS":
			for _, part := range strings.Split(splitDeclDesc(s), ",") {
				if cmd := strings.TrimSpace(part); cmd != "" {
					subcmds[cmd] = true
				}
			}
		}
	})
	return valueFlags, subcmds
}

func VerifyOpencodeHelpContract(helpText string, probeSubcmd func(sub string) error) error {
	wantFlags, subs := ParseOpencodeHelp(helpText)
	if len(subs) == 0 && len(wantFlags) == 0 {
		return nil
	}
	if err := checkSetMissing("opencode value flag", wantFlags, opencodeValueFlags); err != nil {
		return err
	}
	if probeSubcmd != nil && len(subs) > 0 {
		rejecting := map[string]bool{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		concurrency := min(max(runtime.GOMAXPROCS(0)*2, 12), len(subs))
		sem := make(chan struct{}, concurrency)
		for sub := range subs {
			wg.Add(1)
			go func(name string) {
				defer wg.Done()
				sem <- struct{}{}
				err := probeSubcmd(name)
				<-sem
				if err != nil {
					mu.Lock()
					rejecting[name] = true
					mu.Unlock()
				}
			}(sub)
		}
		wg.Wait()
		if err := checkSetDrift("opencode non-standalone subcommand", rejecting, opencodeNonStandaloneSubcmds); err != nil {
			return err
		}
	}
	return nil
}

func ParseOmpHelpValueFlags(helpText string) map[string]bool {
	flags := map[string]bool{}
	walkHelpSections(helpText, []string{"USAGE", "ARGUMENTS", "FLAGS", "EXAMPLES", "COMMANDS", "Environment Variables:", "Plugin Options:", "Useful Commands:"}, func(section, s string) {
		if (section == "FLAGS" || section == "Plugin Options:") && strings.HasPrefix(s, "-") {
			decl := splitDeclDesc(s)
			if strings.Contains(decl, "=<") || strings.Contains(decl, " <path>") || strings.Contains(decl, " <value>") {
				addFlagTokens(flags, decl)
			}
		}
	})
	return flags
}

func VerifyOmpHelpContract(helpText string) error {
	wantFlags := ParseOmpHelpValueFlags(helpText)
	if len(wantFlags) == 0 {
		return nil
	}
	return checkSetMissing("omp value flag", wantFlags, ompValueFlags)
}

func ParsePiHelp(helpText string) (valueFlags, subcmds map[string]bool) {
	valueFlags, subcmds = map[string]bool{}, map[string]bool{}
	walkHelpSections(helpText, []string{"Usage:", "Commands:", "Options:", "Examples:", "Environment Variables:", "Built-in Tool Names:", "Extension CLI Flags:"}, func(section, s string) {
		switch {
		case section == "Commands:" && strings.HasPrefix(s, "pi "):
			if parts := strings.Fields(splitDeclDesc(s)); len(parts) >= 2 && !strings.HasPrefix(parts[1], "<") {
				subcmds[parts[1]] = true
			}
		case section == "Options:" && strings.HasPrefix(s, "--"):
			if decl := splitDeclDesc(s); strings.Contains(decl, "<") || strings.Contains(decl, "[") {
				addFlagTokens(valueFlags, decl)
			}
		}
	})
	return valueFlags, subcmds
}

func VerifyPiHelpContract(helpText string) error {
	wantFlags, wantSubs := ParsePiHelp(helpText)
	if len(wantFlags) == 0 && len(wantSubs) == 0 {
		return nil
	}
	if err := checkSetMissing("pi value flag", wantFlags, piValueFlags); err != nil {
		return err
	}
	return checkSetMissing("pi subcommand", wantSubs, piSubcommands)
}

var (
	agyRequiredFlags    = map[string]bool{"settings": true, "print": true, "model": true, "mode": true, "effort": true}
	agyRequiredSubcmds  = map[string]bool{"acp": true, "plugin": true, "usage": true}
	agyACPRequiredFlags = map[string]bool{"gemini_dir": true, "app_data_dir": true}
)

func ParseAgyHelp(helpText string) (flags, subcmds map[string]bool) {
	flags, subcmds = map[string]bool{}, map[string]bool{}
	walkHelpSections(helpText, []string{"Usage of agy:", "Available subcommands:", "Flags:"}, func(section, s string) {
		switch {
		case (section == "Usage of agy:" || section == "Flags:" || section == "") && strings.HasPrefix(s, "--"):
			addFlagTokens(flags, splitDeclDesc(s))
		case section == "Available subcommands:" && !strings.HasPrefix(s, "-"):
			if parts := strings.Fields(splitDeclDesc(s)); len(parts) > 0 {
				subcmds[parts[0]] = true
			}
		}
	})
	return flags, subcmds
}

func VerifyAgyHelpContract(mainHelp, acpHelp string) error {
	mainFlags, mainSubs := ParseAgyHelp(mainHelp)
	if len(mainFlags) == 0 && len(mainSubs) == 0 {
		return nil
	}
	if err := checkSetMissing("agy flag", agyRequiredFlags, mainFlags); err != nil {
		return err
	}
	if err := checkSetMissing("agy subcommand", agyRequiredSubcmds, mainSubs); err != nil {
		return err
	}
	acpFlags, _ := ParseAgyHelp(acpHelp)
	if len(acpFlags) > 0 {
		if err := checkSetMissing("agy acp flag", agyACPRequiredFlags, acpFlags); err != nil {
			return err
		}
	}
	return nil
}

var (
	codexRequiredFlags   = map[string]bool{"config": true, "profile": true, "model": true}
	codexRequiredSubcmds = map[string]bool{"exec": true, "login": true, "mcp": true, "doctor": true, "debug": true}
)

func ParseCodexHelp(helpText string) (flags, subcmds map[string]bool) {
	flags, subcmds = map[string]bool{}, map[string]bool{}
	walkHelpSections(helpText, []string{"Usage:", "Commands:", "Arguments:", "Options:"}, func(section, s string) {
		switch {
		case section == "Commands:" && !strings.HasPrefix(s, "-"):
			if parts := strings.Fields(splitDeclDesc(s)); len(parts) > 0 {
				subcmds[parts[0]] = true
			}
		case section == "Options:" && strings.HasPrefix(s, "-"):
			addFlagTokens(flags, splitDeclDesc(s))
		}
	})
	return flags, subcmds
}

func VerifyCodexHelpContract(helpText string) error {
	flags, subcmds := ParseCodexHelp(helpText)
	if len(flags) == 0 && len(subcmds) == 0 {
		return nil
	}
	if err := checkSetMissing("codex flag", codexRequiredFlags, flags); err != nil {
		return err
	}
	return checkSetMissing("codex subcommand", codexRequiredSubcmds, subcmds)
}

func ProbeCodexNoLeak(exe, scratchDir string) error {
	home := filepath.Join(scratchDir, "codex-probe-home")
	for _, sub := range []string{"skills/probe-skill", "agents"} {
		if err := os.MkdirAll(filepath.Join(home, sub), 0o700); err != nil {
			return err
		}
	}
	const ctxMarker = "CCP_PROBE_CODEX_CTX_OK"
	files := map[string]string{
		"AGENTS.md":                   ctxMarker + "\n",
		"skills/probe-skill/SKILL.md": "---\nname: probe-skill\ndescription: probe skill\n---\nBody\n",
		"agents/probe-agent.toml":     "name = \"probe-agent\"\ndescription = \"probe agent\"\ndeveloper_instructions = \"Be concise.\"\n",
		"config.toml":                 "[mcp_servers.probe_srv]\ncommand = \"/bin/echo\"\nargs = [\"ok\"]\n",
	}
	for rel, body := range files {
		if err := os.WriteFile(filepath.Join(home, rel), []byte(body), 0o600); err != nil {
			return err
		}
	}
	env := WithEnv(withoutEnvSlice(os.Environ(), "CODEX_HOME", "HORDO_RENDER", "CCP_RENDER"),
		"CODEX_HOME="+home, "HORDO_BYPASS=1", "CCP_BYPASS=1")
	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Env = env
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Run(); err != nil {
			return out.String(), fmt.Errorf("codex %s failed: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
		}
		return out.String(), nil
	}
	promptOut, err := run("debug", "prompt-input", "probe")
	if err != nil {
		return err
	}
	for _, want := range []string{ctxMarker, "probe-skill", "probe-agent"} {
		if !strings.Contains(promptOut, want) {
			return fmt.Errorf("codex debug prompt-input missing %s", want)
		}
	}
	mcpOut, err := run("mcp", "list", "--json")
	if err != nil {
		return err
	}
	if !strings.Contains(mcpOut, "probe_srv") {
		return fmt.Errorf("codex mcp list --json missing probe_srv")
	}
	return nil
}

func ProbeOmpNoLeak(exe, scratchDir string) error {
	globalDir := filepath.Join(scratchDir, "omp-noleak-global")
	renderDir := filepath.Join(scratchDir, "omp-noleak-render")
	if err := os.MkdirAll(filepath.Join(renderDir, "rules"), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(globalDir, 0o700); err != nil {
		return err
	}
	sentinels := map[string]string{
		"AGENTS.md":        "CCP_PROBE_GLOBAL_CTX_LEAK\n",
		"RULES.md":         "CCP_PROBE_GLOBAL_RULE_LEAK\n",
		"APPEND_SYSTEM.md": "CCP_PROBE_GLOBAL_STYLE_LEAK\n",
	}
	for name, body := range sentinels {
		if err := os.WriteFile(filepath.Join(globalDir, name), []byte(body), 0o600); err != nil {
			return err
		}
	}
	const renderMarker = "CCP_PROBE_RENDER_CTX_OK"
	if err := os.WriteFile(filepath.Join(renderDir, "rules", "00-ccp-context.md"), []byte("---\nalwaysApply: true\n---\n\n"+renderMarker+"\n"), 0o600); err != nil {
		return err
	}
	appendPath := filepath.Join(renderDir, "APPEND_SYSTEM.md")
	if err := os.WriteFile(appendPath, nil, 0o600); err != nil {
		return err
	}
	overlayPath := filepath.Join(renderDir, "overlay.yml")
	if err := os.WriteFile(overlayPath, []byte(fmt.Sprintf("disabledProviders:\n  - native\nextensions:\n  - %s\n", renderDir)), 0o600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--append-system-prompt="+appendPath, "--mode", "rpc", "--no-session")
	cmd.Stdin = strings.NewReader("{\"id\":\"probe\",\"type\":\"get_state\"}\n")
	cmd.Env = WithEnv(withoutEnvSlice(os.Environ(), "CLAUDE_CONFIG_DIR", "OMP_PROFILE", "PI_PROFILE"),
		"PI_CODING_AGENT_DIR="+globalDir, "PI_CONFIG_FILES="+overlayPath, "HORDO_BYPASS=1", "CCP_BYPASS=1")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("omp rpc probe failed: %w (%s)", err, strings.TrimSpace(out.String()))
	}
	got := out.String()
	for name, body := range sentinels {
		if marker := strings.TrimSpace(body); strings.Contains(got, marker) {
			return fmt.Errorf("global %s leaked into isolated omp prompt (%s)", name, marker)
		}
	}
	if !strings.Contains(got, renderMarker) {
		return fmt.Errorf("isolated render context missing from omp rpc get_state")
	}
	return nil
}

func withoutEnvSlice(env []string, names ...string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		skip := false
		for _, n := range names {
			if strings.HasPrefix(kv, n+"=") {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, kv)
		}
	}
	return out
}
