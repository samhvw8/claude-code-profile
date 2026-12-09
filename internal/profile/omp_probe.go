package profile

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

const ompProbeTimeout = 60 * time.Second

var ompProbeGetState = ompGetStateFrames

func ompGetStateFrames() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ompProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "omp", "--mode", "rpc", "--no-session")
	cmd.Stdin = strings.NewReader("{\"id\":\"ccp-probe\",\"type\":\"get_state\"}\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("omp probe failed: %s", firstLine(msg))
	}
	return stdout.String(), nil
}

func firstLine(s string) string {
	before, _, _ := strings.Cut(s, "\n")
	return before
}

type OmpLoadCheck struct {
	Item  string
	What  string
	Where string
	Found bool
}

type OmpPromptReport struct {
	Checks   []OmpLoadCheck
	Missing  []string
	Unnamed  []string
	Named    int
	Items    int
	Carriers int
	Chars    int
	Answer   int
}

func (r OmpPromptReport) Verified() bool { return len(r.Missing) == 0 }

func OmpVerifyProfile(paths *config.Paths, p *Profile) (OmpPromptReport, error) {
	frames, err := ompProbeGetState()
	if err != nil {
		return OmpPromptReport{}, err
	}
	prompt, err := ompPromptFromFrames(frames)
	if err != nil {
		return OmpPromptReport{}, err
	}
	return ompCheckPrompt(paths, p, prompt, frames), nil
}

func ompPromptFromFrames(frames string) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(frames))
	scanner.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for scanner.Scan() {
		var frame struct {
			Data struct {
				SystemPrompt []string `json:"systemPrompt"`
			} `json:"data"`
		}
		if json.Unmarshal(scanner.Bytes(), &frame) == nil && len(frame.Data.SystemPrompt) > 0 {
			return strings.Join(frame.Data.SystemPrompt, "\n"), nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("reading omp's answer: %w", err)
	}
	return "", errors.New("omp returned no system prompt (is a model configured?)")
}

func ompCheckPrompt(paths *config.Paths, p *Profile, prompt, answer string) OmpPromptReport {
	report := OmpPromptReport{Chars: len(prompt), Answer: len(answer)}
	check := func(item, needle, where, haystack string, required bool) {
		if needle == "" {
			return
		}
		found := strings.Contains(haystack, needle)
		report.Checks = append(report.Checks, OmpLoadCheck{Item: item, What: needle, Where: where, Found: found})
		if required {
			report.Carriers++
			if !found {
				report.Missing = append(report.Missing, item)
			}
			return
		}
		report.Items++
		if found {
			report.Named++
		} else {
			report.Unnamed = append(report.Unnamed, item)
		}
	}
	for _, rule := range profileRules(paths, p) {
		if content, err := os.ReadFile(rule.Path); err == nil && ruleMatchesHarness(content, "omp") {
			check("rules/"+rule.Name, ompPromptNeedle(string(stripHarnessFrontmatter(content))), "system prompt", prompt, true)
		}
	}
	agentsContent, err := os.ReadFile(filepath.Join(OmpAgentDir(), "AGENTS.md"))
	if err != nil {
		agentsContent, err = os.ReadFile(filepath.Join(p.Path, "CLAUDE.md"))
	}
	if err == nil {
		check("AGENTS.md", ompPromptNeedle(string(agentsContent)), "system prompt", prompt, true)
	}
	items, err := OmpList(paths)
	if err != nil {
		return report
	}
	cfg := ompReadConfig()
	for _, ref := range items {
		needle := ompItemNeedle(paths, ref)
		if strings.HasPrefix(ref, "skills/") && (cfg.isIgnoredSkill(needle) || cfg.isIgnoredSkill(filepath.Base(ref))) {
			continue
		}
		check(ref, needle, "omp's answer", answer, false)
	}
	return report
}

func ompItemNeedle(paths *config.Paths, ref string) string {
	itemType, name, ok := strings.Cut(ref, "/")
	if !ok {
		return ""
	}
	path := paths.HubItemPath(config.HubItemType(itemType), name)
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		path = filepath.Join(path, "SKILL.md")
	}
	if fields, err := ompFrontmatter(path); err == nil {
		if declared, ok := fields["name"]; ok && ompIsText(declared) {
			return strings.TrimSpace(ompText(declared))
		}
	}
	return strings.TrimSuffix(filepath.Base(name), ".md")
}

func ompPromptNeedle(content string) string {
	for _, line := range strings.Split(stripFrontmatter(content), "\n") {
		if trimmed := strings.TrimSpace(line); len([]rune(trimmed)) >= 12 {
			return trimmed
		}
	}
	return ""
}
