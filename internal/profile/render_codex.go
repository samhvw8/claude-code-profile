package profile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/tree"
)

var (
	codexAuthFiles        = []string{"auth.json", "history.jsonl", "models_cache.json", "state_5.sqlite"}
	codexAuthDirs         = []string{"sessions", "log", "memories"}
	codexSharedEntries    = []string{"plugins", "skills_cache"}
	codexAllowlistEntries = append(append(append([]string(nil), codexAuthFiles...), codexAuthDirs...), codexSharedEntries...)
)

func RenderCodexSession(paths *config.Paths, p *Profile, styleOverride string) (string, error) {
	return RenderCodexSessionForAccount(paths, p, "", styleOverride)
}

func RenderCodexSessionAt(paths *config.Paths, p *Profile, styleOverride, renderRoot string) (string, error) {
	return RenderCodexSessionWithAccountAt(paths, p, styleOverride, renderRoot, "")
}

func RenderCodexSessionForAccount(paths *config.Paths, p *Profile, account, styleOverride string) (string, error) {
	key, canonicalOverride, err := resolveRenderStyleKey(p, styleOverride)
	if err != nil {
		return "", err
	}
	accountHome := ""
	if account != "" {
		if err := ValidateAccountName(account); err != nil {
			return "", err
		}
		key += "--acct-" + account
		accountHome = CodexAccountHomeDir(paths, account)
	}
	fpOverride := canonicalOverride
	if accountHome != "" {
		fpOverride += "|acct:" + accountHome
	}
	fp := computeRenderFingerprint(harnessCodex, paths, p, fpOverride)
	baseDir := filepath.Dir(paths.RenderDir(harnessCodex, key))
	snapName := key + "--" + fp[:12]
	finalDir := filepath.Join(baseDir, snapName)
	dir, _, err := tree.Materialize(baseDir, snapName, func(stageDir string) error {
		_, err := renderCodexSessionWithAccountStage(paths, p, canonicalOverride, stageDir, finalDir, accountHome)
		return err
	})
	return dir, err
}

func linkCodexAccountState(root, accountHome string) error {
	if err := os.MkdirAll(accountHome, 0o700); err != nil {
		return err
	}
	for _, sub := range codexAuthDirs {
		if err := os.MkdirAll(filepath.Join(accountHome, sub), 0o700); err != nil {
			return err
		}
	}
	if err := ensureCodexAccountAuthLink(filepath.Join(accountHome, "auth.json"), filepath.Join(root, "auth.json")); err != nil {
		return err
	}
	acctAllow := []string{"sessions", "log", "memories", "history.jsonl", "models_cache.json", "state_5.sqlite"}
	return syncAllowlistLinks(accountHome, root, acctAllow)
}

func RenderCodexSessionWithAccountAt(paths *config.Paths, p *Profile, styleOverride, renderRoot, accountHome string) (string, error) {
	return renderCodexSessionWithAccountStage(paths, p, styleOverride, renderRoot, renderRoot, accountHome)
}

func renderCodexSessionWithAccountStage(paths *config.Paths, p *Profile, styleOverride, renderRoot, finalRoot, accountHome string) (string, error) {
	if finalRoot == "" {
		finalRoot = renderRoot
	} else if abs, err := filepath.Abs(finalRoot); err == nil {
		finalRoot = abs
	}
	fpOverride := styleOverride
	if accountHome != "" {
		fpOverride += "|acct:" + accountHome
	}
	return renderWithCache(harnessCodex, paths, p, fpOverride, renderRoot, "", []string{".ccp-state.json", "config.toml"}, func(root string) error {
		if _, err := codexSyncTo(paths, p, root, finalRoot, filepath.Join(root, ".ccp-state.json"), styleOverride, true); err != nil {
			return err
		}
		globalDir := CodexHomeDir()
		if accountHome != "" {
			if err := linkCodexAccountState(root, accountHome); err != nil {
				return err
			}
			if globalDir != "" {
				if err := syncAllowlistLinks(globalDir, root, codexSharedEntries); err != nil {
					return err
				}
			}
		} else if globalDir != "" {
			if err := syncAllowlistLinks(globalDir, root, codexAllowlistEntries); err != nil {
				return err
			}
		}
		return writeCodexRenderConfig(root, globalDir, p, accountHome != "")
	})
}

func ensureCodexAccountAuthLink(src, dst string) error {
	if info, err := os.Lstat(dst); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if cur, rerr := os.Readlink(dst); rerr == nil && cur == src {
				return nil
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return atomicSymlink(src, dst)
}

// RemoveCodexAccountRenders removes render directories for account under lock,
// matching strictly by CodexRenderDirAccount so "--acct-" substrings cannot collide.
func RemoveCodexAccountRenders(paths *config.Paths, account string) error {
	codexRenderBase := filepath.Join(paths.HordoDir, "state", "render", harnessCodex)
	entries, err := os.ReadDir(codexRenderBase)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		acct, ok := CodexRenderDirAccount(e.Name())
		if !ok || acct != account {
			continue
		}
		rd := filepath.Join(codexRenderBase, e.Name())
		if rmErr := os.RemoveAll(rd); rmErr != nil {
			return rmErr
		}
		_ = os.Remove(rd + ".lock")
	}
	return nil
}

func CodexSessionLaunch(paths *config.Paths, p *Profile, account, styleOverride string, userArgs, baseEnv []string) (flags []string, env []string, usedRender string, err error) {
	if p == nil {
		if strings.TrimSpace(styleOverride) != "" {
			return nil, nil, "", fmt.Errorf("--style requires a profile")
		}
		if account == "" {
			return nil, nil, "", nil
		}
		if err := ValidateAccountName(account); err != nil {
			return nil, nil, "", err
		}
		accountHome := CodexAccountHomeDir(paths, account)
		globalDir := CodexHomeDir()
		h := sha256.New()
		fmt.Fprintf(h, "codex-none-v1|%s|%s\n", accountHome, globalDir)
		if globalDir != "" {
			hashStatInfo(h, "cdxcfg", filepath.Join(globalDir, "config.toml"), true)
			for _, name := range append([]string{"AGENTS.md", "skills", "rules"}, codexSharedEntries...) {
				hashStatInfo(h, "cdxa", filepath.Join(globalDir, name), false)
			}
		}
		fp := hex.EncodeToString(h.Sum(nil))[:12]
		baseDir := filepath.Dir(paths.RenderDir(harnessCodex, "_none"))
		snapName := "_none--acct-" + account + "--" + fp
		renderRoot, _, err := tree.Materialize(baseDir, snapName, func(stageDir string) error {
			if err := linkCodexAccountState(stageDir, accountHome); err != nil {
				return err
			}
			if globalDir != "" {
				userEntries := append([]string{"AGENTS.md", "skills", "rules"}, codexSharedEntries...)
				if err := syncAllowlistLinks(globalDir, stageDir, userEntries); err != nil {
					return err
				}
			}
			return writeCodexRenderConfig(stageDir, globalDir, nil, true)
		})
		if err != nil {
			return nil, nil, "", err
		}
		env = []string{
			"CODEX_HOME=" + renderRoot,
			"HORDO_RENDER=" + renderRoot,
		}
		return nil, env, renderRoot, nil
	}
	nestedRender := envValue(baseEnv, "CODEX_HOME") != "" || envValue(baseEnv, "HORDO_RENDER") != "" || envValue(baseEnv, "CCP_RENDER") != ""
	if account == "" &&
		strings.TrimSpace(styleOverride) == "" &&
		!nestedRender &&
		CodexSyncedProfile(paths) == p.Name &&
		!codexProfileHasUnmergedMCP(p, CodexHomeDir()) {
		return nil, []string{"HORDO_PROFILE=" + p.Name}, "", nil
	}
	renderRoot, err := RenderCodexSessionForAccount(paths, p, account, styleOverride)
	if err != nil {
		return nil, nil, "", err
	}
	env = []string{
		"CODEX_HOME=" + renderRoot,
		"HORDO_PROFILE=" + p.Name,
		"HORDO_RENDER=" + renderRoot,
	}
	return nil, env, renderRoot, nil
}

func codexProfileHasUnmergedMCP(p *Profile, globalDir string) bool {
	servers := mcpServersOf(filepath.Join(p.Path, MCPFile))
	if len(servers) == 0 {
		return false
	}
	existing := codexGlobalMCPNames(globalDir)
	for name, rawVal := range servers {
		if existing[name] {
			continue
		}
		if _, ok := codexConvertMCPServer(rawVal); ok {
			return true
		}
	}
	return false
}

func writeCodexRenderConfig(renderRoot, globalDir string, p *Profile, forceFileAuth bool) error {
	cfg := map[string]any{}
	if globalDir != "" {
		cfgPath := filepath.Join(globalDir, "config.toml")
		data, err := os.ReadFile(cfgPath)
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("cannot read %s: %w", cfgPath, err)
		}
		if len(strings.TrimSpace(string(stripBOM(data)))) > 0 {
			if err := toml.Unmarshal(stripBOM(data), &cfg); err != nil {
				return fmt.Errorf("cannot parse %s: %w", cfgPath, err)
			}
		}
	}

	if p != nil {
		if servers := mcpServersOf(filepath.Join(p.Path, MCPFile)); len(servers) > 0 {
			mcpMap, _ := cfg["mcp_servers"].(map[string]any)
			if mcpMap == nil {
				mcpMap = map[string]any{}
			}
			for _, name := range sortedKeys(servers) {
				if _, taken := mcpMap[name]; taken {
					continue
				}
				if converted, ok := codexConvertMCPServer(servers[name]); ok {
					mcpMap[name] = converted
				}
			}
			if len(mcpMap) > 0 {
				cfg["mcp_servers"] = mcpMap
			}
		}
	}

	if forceFileAuth {
		cfg["cli_auth_credentials_store"] = "file"
	}

	data, err := toml.Marshal(cfg)
	if err != nil {
		return err
	}
	return writeRenderFileIfChanged(filepath.Join(renderRoot, "config.toml"), data, 0o600)
}

func codexConvertMCPServer(rawVal any) (map[string]any, bool) {
	server, ok := rawVal.(map[string]any)
	if !ok {
		return nil, false
	}
	raw, _ := json.Marshal(server)
	if strings.Contains(string(raw), "${") {
		return nil, false
	}
	out := map[string]any{}
	switch {
	case stringField(server, "url") != "":
		out["url"] = stringField(server, "url")
		if h, ok := server["headers"].(map[string]any); ok && len(h) > 0 {
			headers := map[string]string{}
			for k, v := range h {
				if s, ok := v.(string); ok {
					headers[k] = s
				}
			}
			if len(headers) > 0 {
				out["http_headers"] = headers
			}
		}
		return out, true
	case stringField(server, "command") != "":
		out["command"] = stringField(server, "command")
		if args, ok := server["args"].([]any); ok && len(args) > 0 {
			var strArgs []string
			for _, a := range args {
				if s, ok := a.(string); ok {
					strArgs = append(strArgs, s)
				}
			}
			if len(strArgs) > 0 {
				out["args"] = strArgs
			}
		}
		if envMap, ok := server["env"].(map[string]any); ok && len(envMap) > 0 {
			envStr := map[string]string{}
			for k, v := range envMap {
				if s, ok := v.(string); ok {
					envStr[k] = s
				}
			}
			if len(envStr) > 0 {
				out["env"] = envStr
			}
		}
		return out, true
	default:
		return nil, false
	}
}
