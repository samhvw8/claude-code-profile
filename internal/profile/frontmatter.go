package profile

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	frontmatterFence        = regexp.MustCompile(`(?m)^---[ \t]*\r?$`)
	ompFrontmatterFieldLine = regexp.MustCompile(`^([A-Za-z0-9_-]+):\s*(.*)$`)
)

func ompFence(line string) bool {
	if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
		return false
	}
	return strings.TrimRight(line, " \t\r") == "---"
}

func cutFrontmatter(data []byte) (block, body string, err error) {
	text := strings.TrimPrefix(string(data), "\ufeff")
	if !strings.HasPrefix(text, "---\n") && !strings.HasPrefix(text, "---\r\n") {
		return "", text, nil
	}
	rest := text[strings.Index(text, "\n")+1:]
	end := frontmatterFence.FindStringIndex(rest)
	if end == nil {
		return "", "", fmt.Errorf("unterminated frontmatter")
	}
	body = strings.TrimPrefix(rest[end[1]:], "\r")
	return rest[:end[0]], strings.TrimPrefix(body, "\n"), nil
}

func splitFrontmatter(data []byte) (map[string]any, string, error) {
	block, body, err := cutFrontmatter(data)
	if err != nil {
		return nil, "", err
	}
	fm := map[string]any{}
	if err := yaml.Unmarshal([]byte(block), &fm); err != nil {
		return nil, "", fmt.Errorf("frontmatter is not valid YAML: %w", err)
	}
	return fm, body, nil
}

func parseFrontmatterLines(block string, trimQuotes bool) map[string]any {
	fm := map[string]any{}
	for _, line := range strings.Split(block, "\n") {
		if m := ompFrontmatterFieldLine.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil {
			val := strings.TrimSpace(m[2])
			if trimQuotes {
				val = unquote(val)
			}
			fm[m[1]] = val
		}
	}
	return fm
}

func splitFrontmatterLenient(data []byte) (map[string]any, string, error) {
	block, body, err := cutFrontmatter(data)
	if err != nil {
		return nil, "", err
	}
	fm := map[string]any{}
	if yaml.Unmarshal([]byte(block), &fm) != nil {
		fm = parseFrontmatterLines(block, true)
	}
	return fm, body, nil
}

func joinFrontmatter(fm any, body string) ([]byte, error) {
	head, err := yaml.Marshal(fm)
	if err != nil {
		return nil, err
	}
	return []byte("---\n" + string(head) + "---\n" + body), nil
}

func stripFrontmatter(text string) string {
	text = strings.TrimPrefix(text, "\ufeff")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && ompFence(lines[0]) {
		for i := 1; i < len(lines); i++ {
			if ompFence(lines[i]) {
				text = strings.Join(lines[i+1:], "\n")
				break
			}
		}
	}
	return strings.TrimSpace(text)
}

func ompFrontmatter(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || !ompFence(lines[0]) {
		return map[string]any{}, nil
	}
	for i := 1; i < len(lines); i++ {
		if !ompFence(lines[i]) {
			continue
		}
		block := strings.Join(lines[1:i], "\n")
		fields := map[string]any{}
		if yaml.Unmarshal([]byte(block), &fields) != nil {
			fields = parseFrontmatterLines(block, false)
		}
		return fields, nil
	}
	return map[string]any{}, nil
}

func stringField(fm map[string]any, key string) string {
	s, _ := fm[key].(string)
	return strings.TrimSpace(s)
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}
