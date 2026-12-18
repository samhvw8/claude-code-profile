package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func TestCodexSessionLaunch_IsolationMCPAndAccounts(t *testing.T) {
	paths, mgr, globalDir := setupCodexTest(t)
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(globalDir, "config.toml"), "model = \"gpt-5.4\"\n\n[mcp_servers.mine]\ncommand = \"/bin/mine\"\n")
	mustWrite(t, filepath.Join(globalDir, "auth.json"), `{"OPENAI_API_KEY":"global-key"}`)
	mustWrite(t, filepath.Join(paths.ProfileDir("p"), "CLAUDE.md"), "# Profile P\n")
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubOutputStyles, "concise.md")), "---\nname: Concise\n---\n\nBe concise.\n")
	if err := mgr.LinkHubItem("p", config.HubOutputStyles, "concise.md"); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(paths.ProfileDir("p"), "mcp.json"), `{"mcpServers":{
		"mine":{"command":"/bin/override-ignored"},
		"srv":{"command":"/bin/srv","args":["--stdio"],"env":{"TOKEN":"abc"}},
		"remote":{"type":"http","url":"https://mcp.example/v1","headers":{"Authorization":"Bearer X"}},
		"bad":{"command":"/bin/bad","env":{"K":"${SECRET}"}}
	}}`)

	p, _ := mgr.Get("p")
	_, env, usedRender, err := CodexSessionLaunch(paths, p, "", "concise", nil, nil)
	if err != nil {
		t.Fatalf("CodexSessionLaunch: %v", err)
	}
	if usedRender == "" || envValue(env, "CODEX_HOME") != usedRender {
		t.Fatalf("expected isolated render, got usedRender=%q env=%v", usedRender, env)
	}
	agentsMD, err := os.ReadFile(filepath.Join(usedRender, "AGENTS.md"))
	if err != nil || !strings.Contains(string(agentsMD), "# Profile P") || !strings.Contains(string(agentsMD), "Be concise.") {
		t.Errorf("AGENTS.md = %q (%v)", agentsMD, err)
	}
	cfgBytes, err := os.ReadFile(filepath.Join(usedRender, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := toml.Unmarshal(cfgBytes, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["model"] != "gpt-5.4" {
		t.Errorf("global model lost: %v", cfg)
	}
	mcps := cfg["mcp_servers"].(map[string]any)
	if mcps["mine"].(map[string]any)["command"] != "/bin/mine" {
		t.Errorf("existing user MCP server overwritten: %v", mcps["mine"])
	}
	if mcps["srv"].(map[string]any)["command"] != "/bin/srv" || mcps["remote"].(map[string]any)["url"] != "https://mcp.example/v1" || mcps["bad"] != nil {
		t.Errorf("merged mcp_servers = %+v", mcps)
	}

	// Global mcp.json absent + synced allows fast path when no style override.
	os.Remove(filepath.Join(paths.ProfileDir("p"), "mcp.json"))
	p, _ = mgr.Get("p")
	if _, err := CodexSync(paths, p); err != nil {
		t.Fatal(err)
	}
	_, fastEnv, fastRender, err := CodexSessionLaunch(paths, p, "", "", nil, nil)
	if err != nil || fastRender != "" || envValue(fastEnv, "CODEX_HOME") != "" {
		t.Errorf("expected fast path, got render=%q env=%v err=%v", fastRender, fastEnv, err)
	}

	// Account run always isolates into acct-specific render dir with file auth store and dangling auth.json symlink.
	if _, err := CreateCodexAccount(paths, "c1"); err != nil {
		t.Fatal(err)
	}
	_, acctEnv, acctRender, err := CodexSessionLaunch(paths, p, "c1", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	acct, ok := CodexRenderDirAccount(filepath.Base(acctRender))
	if acctRender == "" || !ok || acct != "c1" || envValue(acctEnv, "CODEX_HOME") != acctRender {
		t.Fatalf("account render = %q env=%v", acctRender, acctEnv)
	}
	target, err := os.Readlink(filepath.Join(acctRender, "auth.json"))
	if err != nil || target != CodexTokenPath(paths, "c1") {
		t.Errorf("auth.json symlink = %q (%v), want %q", target, err, CodexTokenPath(paths, "c1"))
	}
	acctCfgBytes, _ := os.ReadFile(filepath.Join(acctRender, "config.toml"))
	if !strings.Contains(string(acctCfgBytes), `cli_auth_credentials_store = 'file'`) && !strings.Contains(string(acctCfgBytes), `cli_auth_credentials_store = "file"`) {
		t.Errorf("expected file credential store in account config.toml:\n%s", acctCfgBytes)
	}
	otherDir := filepath.Join(paths.CcpDir, "state", "render", HarnessCodex, "work--acct-c2")
	if err := os.MkdirAll(otherDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := RemoveCodexAccountRenders(paths, "c1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(acctRender); !os.IsNotExist(err) {
		t.Errorf("c1 render dir still exists: %v", err)
	}
	if _, err := os.Stat(otherDir); err != nil {
		t.Errorf("c2 render dir removed unexpectedly: %v", err)
	}
}
