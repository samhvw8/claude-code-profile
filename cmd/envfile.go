package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/samhvw8/claude-code-profile/internal/profile"
)

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func commandExists(cmd string) bool {
	_, err := exec.LookPath(cmd)
	return err == nil
}

func readLinesTrim(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	content := string(data)
	if content == "" {
		return nil, nil
	}
	lines := strings.Split(content, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, nil
}

func writeLines(path string, lines []string) error {
	content := strings.Join(lines, "\n")
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func isTOMLSectionHeader(trimmed string) bool {
	return strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "[[") &&
		strings.HasSuffix(trimmed, "]") && !strings.Contains(trimmed, "=")
}

func lineEnvKey(line string, isEnvrc bool) string {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") {
		return ""
	}
	if isEnvrc {
		t = strings.TrimSpace(strings.TrimPrefix(t, "export "))
	}
	eq := strings.Index(t, "=")
	if eq < 0 {
		return ""
	}
	return strings.TrimSpace(t[:eq])
}

func sortedEnvKeys(envVars map[string]string) []string {
	keys := make([]string, 0, len(envVars))
	for k := range envVars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func splitTOMLArrayItems(inner string) []string {
	var items []string
	var cur strings.Builder
	var quote rune
	escaped := false
	for _, r := range inner {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && quote == '"':
			cur.WriteRune(r)
			escaped = true
		case quote != 0:
			cur.WriteRune(r)
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
			cur.WriteRune(r)
		case r == ',':
			if s := strings.TrimSpace(cur.String()); s != "" {
				items = append(items, s)
			}
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		items = append(items, s)
	}
	return items
}

func unquoteTOMLString(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func lineIndent(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

func updateMiseTomlMulti(envVars map[string]string) error {
	if err := updateMiseTomlFile("mise.toml", envVars); err != nil {
		return err
	}
	fmt.Println("Updated mise.toml with Claude env vars")
	return nil
}

func updateMiseTomlFile(miseFile string, envVars map[string]string) error {
	lines, _ := readLinesTrim(miseFile)
	var missing []string
	for _, key := range sortedEnvKeys(envVars) {
		envLine := fmt.Sprintf("%s = %q", key, envVars[key])
		found, section := false, ""
		for i, line := range lines {
			t := strings.TrimSpace(line)
			if isTOMLSectionHeader(t) {
				section = t
				continue
			}
			if section == "[env]" && lineEnvKey(t, false) == key {
				lines[i] = lineIndent(line) + envLine
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, envLine)
		}
	}
	if len(missing) > 0 {
		envIdx := -1
		for i, line := range lines {
			if strings.TrimSpace(line) == "[env]" {
				envIdx = i
				break
			}
		}
		if envIdx >= 0 {
			updated := make([]string, 0, len(lines)+len(missing))
			updated = append(updated, lines[:envIdx+1]...)
			updated = append(updated, missing...)
			updated = append(updated, lines[envIdx+1:]...)
			lines = updated
		} else {
			if len(lines) > 0 && lines[len(lines)-1] != "" {
				lines = append(lines, "")
			}
			lines = append(append(lines, "[env]"), missing...)
		}
	}
	if err := writeLines(miseFile, lines); err != nil {
		return fmt.Errorf("failed to write %s: %w", miseFile, err)
	}
	return nil
}

func updateEnvrcMulti(envVars map[string]string) error {
	if err := updateEnvrcFile(".envrc", envVars); err != nil {
		return err
	}
	fmt.Println("Updated .envrc with Claude env vars")
	fmt.Println("Run 'direnv allow' to apply changes")
	return nil
}

func updateEnvrcFile(envrcFile string, envVars map[string]string) error {
	lines, _ := readLinesTrim(envrcFile)
	for _, key := range sortedEnvKeys(envVars) {
		envLine := fmt.Sprintf("export %s=%q", key, envVars[key])
		found := false
		for i, line := range lines {
			if lineEnvKey(line, true) == key {
				lines[i] = envLine
				found = true
				break
			}
		}
		if !found {
			lines = append(lines, envLine)
		}
	}
	if err := writeLines(envrcFile, lines); err != nil {
		return fmt.Errorf("failed to write %s: %w", envrcFile, err)
	}
	return nil
}

const misePathEntry = `"{{config_root}}/.ccp/bin"`

func ensureMisePath(path string) error {
	return ensureMisePathEntry(path, misePathEntry)
}

func ensureMisePathEntry(path, quotedEntry string) error {
	lines, err := readLinesTrim(path)
	if err != nil {
		return err
	}
	targetVal := unquoteTOMLString(quotedEntry)
	section, envAt := "", -1
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if isTOMLSectionHeader(t) {
			section = t
			if t == "[env]" {
				envAt = i
			}
			continue
		}
		if section != "[env]" || lineEnvKey(t, false) != "_.path" {
			continue
		}
		value := strings.TrimSpace(t[strings.Index(t, "=")+1:])
		var updated string
		switch {
		case strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]"):
			inner := strings.TrimSpace(value[1 : len(value)-1])
			if inner == "" {
				updated = "[" + quotedEntry + "]"
			} else {
				for _, item := range splitTOMLArrayItems(inner) {
					if unquoteTOMLString(item) == targetVal {
						return nil
					}
				}
				updated = "[" + quotedEntry + ", " + inner + "]"
			}
		case strings.HasPrefix(value, `"`) || strings.HasPrefix(value, "'"):
			if unquoteTOMLString(value) == targetVal {
				return nil
			}
			updated = "[" + quotedEntry + ", " + value + "]"
		default:
			return fmt.Errorf("%s: cannot add %s to this _.path; add %s to it by hand", path, targetVal, quotedEntry)
		}
		lines[i] = lineIndent(line) + "_.path = " + updated
		return writeLines(path, lines)
	}
	entry := "_.path = [" + quotedEntry + "]"
	if envAt < 0 {
		if len(lines) > 0 && lines[len(lines)-1] != "" {
			lines = append(lines, "")
		}
		lines = append(lines, "[env]", entry)
	} else {
		lines = append(lines[:envAt+1], append([]string{entry}, lines[envAt+1:]...)...)
	}
	return writeLines(path, lines)
}

func ensureEnvrcPath(path string) error {
	return ensureEnvrcPathEntry(path, accountShimDir)
}

func ensureEnvrcPathEntry(path, dir string) error {
	lines, err := readLinesTrim(path)
	if err != nil {
		return err
	}
	line := "PATH_add " + dir
	for _, l := range lines {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	if err := writeLines(path, append(lines, line)); err != nil {
		return err
	}
	fmt.Println("Run 'direnv allow' to apply changes")
	return nil
}

func filterFileLines(path string, drop func(line, section string) bool) (bool, error) {
	lines, err := readLinesTrim(path)
	if err != nil {
		return false, err
	}
	kept := make([]string, 0, len(lines))
	section, changed := "", false
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if isTOMLSectionHeader(t) {
			section = t
		}
		if drop(line, section) {
			changed = true
			continue
		}
		kept = append(kept, line)
	}
	if !changed {
		return false, nil
	}
	return true, writeLines(path, kept)
}

func removeEnvKey(path, key string, isEnvrc bool) (bool, error) {
	return filterFileLines(path, func(line, section string) bool {
		if isEnvrc {
			return lineEnvKey(line, true) == key
		}
		return section == "[env]" && lineEnvKey(line, false) == key
	})
}

func removeMisePathEntry(path, quotedEntry string) error {
	lines, err := readLinesTrim(path)
	if err != nil {
		return err
	}
	targetVal := unquoteTOMLString(quotedEntry)
	kept := make([]string, 0, len(lines))
	section, changed := "", false
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if isTOMLSectionHeader(t) {
			section = t
			kept = append(kept, line)
			continue
		}
		if section != "[env]" || lineEnvKey(t, false) != "_.path" {
			kept = append(kept, line)
			continue
		}
		value := strings.TrimSpace(t[strings.Index(t, "=")+1:])
		switch {
		case strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]"):
			var remain []string
			for _, item := range splitTOMLArrayItems(strings.TrimSpace(value[1 : len(value)-1])) {
				if unquoteTOMLString(item) == targetVal {
					changed = true
					continue
				}
				remain = append(remain, item)
			}
			if len(remain) > 0 {
				kept = append(kept, lineIndent(line)+"_.path = ["+strings.Join(remain, ", ")+"]")
			}
		case (strings.HasPrefix(value, `"`) || strings.HasPrefix(value, "'")) && unquoteTOMLString(value) == targetVal:
			changed = true
		default:
			kept = append(kept, line)
		}
	}
	if !changed {
		return nil
	}
	return writeLines(path, kept)
}

func removeEnvrcPathEntry(path, dir string) error {
	target := "PATH_add " + dir
	_, err := filterFileLines(path, func(line, _ string) bool { return strings.TrimSpace(line) == target })
	return err
}

func fileHasAnyHarnessEnv(path string) bool {
	lines, err := readLinesTrim(path)
	if err != nil {
		return false
	}
	isEnvrc, section := filepath.Base(path) == ".envrc", ""
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if !isEnvrc && isTOMLSectionHeader(t) {
			section = t
			continue
		}
		if !isEnvrc && section != "[env]" {
			continue
		}
		key := lineEnvKey(line, isEnvrc)
		for _, h := range profile.ShimmedHarnesses {
			if key == profile.HarnessProfileEnvVar(h) {
				return true
			}
		}
	}
	return false
}

const staleAddDirEnv = "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD"

func removeStaleAddDirEnv(path string) error {
	removed, err := filterFileLines(path, func(line, _ string) bool {
		t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		return strings.HasPrefix(t, staleAddDirEnv+"=") || strings.HasPrefix(t, staleAddDirEnv+" ")
	})
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", path, err)
	}
	if removed {
		fmt.Printf("Removed %s from %s (no longer needed)\n", staleAddDirEnv, path)
	}
	return nil
}

func excludeFromGit(pattern string) error {
	return appendGitExcludeLines("", []string{pattern}, "", "")
}

func excludeIfUnignored(pattern string) error {
	if exec.Command("git", "rev-parse", "--is-inside-work-tree").Run() != nil {
		return nil
	}
	if exec.Command("git", "check-ignore", "-q", pattern).Run() == nil {
		return nil
	}
	return excludeFromGit(pattern)
}

func appendGitExcludeLines(repoDir string, patterns []string, header, warnTrackedFile string) error {
	gitArgs := func(args ...string) *exec.Cmd {
		if repoDir != "" {
			args = append([]string{"-C", repoDir}, args...)
		}
		return exec.Command("git", args...)
	}
	out, err := gitArgs("rev-parse", "--git-path", "info/exclude").Output()
	if err != nil {
		return nil
	}
	path := strings.TrimSpace(string(out))
	if repoDir != "" && !filepath.IsAbs(path) {
		path = filepath.Join(repoDir, path)
	}
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(data), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	var add []string
	if header != "" && !have[header] {
		add = append(add, header)
	}
	for _, p := range patterns {
		if !have[p] {
			add = append(add, p)
		}
	}
	if len(add) == 0 || (header != "" && len(add) == 1 && add[0] == header) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	text := string(data)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if err := os.WriteFile(path, []byte(text+strings.Join(add, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	if warnTrackedFile != "" && gitArgs("ls-files", "--error-unmatch", "--", warnTrackedFile).Run() == nil {
		fmt.Printf("WARN: %s is tracked by git; .git/info/exclude does not hide a tracked file\n", warnTrackedFile)
	}
	return nil
}
