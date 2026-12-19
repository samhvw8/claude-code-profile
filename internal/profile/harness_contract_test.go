package profile

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samhvw8/harness-ordo/internal/config"
)

func TestParseAndVerifyOpencodeHelpContract(t *testing.T) {
	sample := `DESCRIPTION
  OpenCode command line interface

FLAGS
  --standalone            Run with a private server
  --server string         Connect to server
  --session, -s string    Session ID
  --prompt, -p string     Prompt

GLOBAL FLAGS
  --help, -h              Show help
  --completions <bash>    Print completions
  --log-level <debug>     Sets log level

SUBCOMMANDS
  upgrade, update    Upgrade
  uninstall          Uninstall
  acp                ACP
  debug              Debug
  mcp                MCP
  plugin             Plugin
  mini               Minimal UI
  run                Run
  session            Session
  reload             Reload
  machine            Machine
  pair               Pair
  serve              Serve
  service            Service
`
	rejecting := map[string]bool{
		"upgrade": true, "update": true, "uninstall": true,
		"acp": true, "debug": true, "mcp": true, "plugin": true,
		"pair": true, "serve": true, "service": true,
	}
	if err := VerifyOpencodeHelpContract(sample, func(sub string) error {
		if rejecting[sub] {
			return fmt.Errorf("rejected")
		}
		return nil
	}); err != nil {
		t.Fatalf("unexpected contract error: %v", err)
	}

	// Drift in help flag must fail loudly.
	drift := strings.Replace(sample, "GLOBAL FLAGS\n", "GLOBAL FLAGS\n  --new-value-flag <x>    New flag\n", 1)
	if err := VerifyOpencodeHelpContract(drift, nil); err == nil || !strings.Contains(err.Error(), "new-value-flag") {
		t.Errorf("expected drift error for missing flag, got %v", err)
	}

	// False positive in non-standalone probe (e.g. mini rejecting) must fail loudly.
	if err := VerifyOpencodeHelpContract(sample, func(sub string) error {
		if rejecting[sub] || sub == "mini" {
			return fmt.Errorf("rejected")
		}
		return nil
	}); err == nil || !strings.Contains(err.Error(), "mini") {
		t.Errorf("expected subcommand drift error for mini, got %v", err)
	}
}

func TestParseAndVerifyOmpHelpContract(t *testing.T) {
	helpOut := `USAGE
  $ omp [COMMAND]

FLAGS
      --model=<value>                   Model
      --smol=<value>                    Smol
      --slow=<value>                    Slow
      --plan=<value>                    Plan
      --preset=<value>                  Preset
      --goal=<value>                    Goal
      --prewalk-into=<value>            Prewalk
      --plan-yolo-into=<value>          Plan yolo
      --provider=<value>                Provider
      --api-key=<value>                 API key
      --system-prompt=<value>           System prompt
      --system-prompt-template=<value>  Template
      --append-system-prompt=<value>    Append
      --agent-name=<value>              Agent name
      --profile=<value>                 Profile
      --alias=<value>                   Alias
      --cwd=<value>                     CWD
      --mode=<value>                    Mode
      --config=<value>                  Config
      --add-dir=<value>                 Add dir
  -p, --print                           Print
  -r, --resume=<value>                  Resume
      --restore=<value>                 Restore
      --session-dir=<value>             Session dir
      --session-id=<value>              Session id
      --models=<value>                  Models
      --tools=<value>                   Tools
      --thinking=<value>                Thinking
      --service-tier=<value>            Service tier
      --hook=<value>                    Hook
  -e, --extension=<value>               Extension
      --skills=<value>                  Skills
      --skill=<value>                   Skill
      --only-mcp=<value>                Only MCP
      --export=<value>                  Export
      --spinner-interval=<value>        Spinner
      --max-fps=<value>                 Max FPS
      --motion=<value>                  Motion
      --prepaint=<value>                Prepaint
      --max-time=<value>                Max time
      --warn-cost=<value>               Warn cost
      --max-cost=<value>                Max cost
      --approval-mode=<value>           Approval mode

Plugin Options:
  --plugin-dir <path>        Load plugin
`
	if err := VerifyOmpHelpContract(helpOut); err != nil {
		t.Fatalf("unexpected omp contract error: %v", err)
	}
	if err := VerifyOmpHelpContract(helpOut + "      --new-opt=<value>  New\n"); err == nil || !strings.Contains(err.Error(), "new-opt") {
		t.Errorf("expected omp flag drift error, got %v", err)
	}
}

func TestParseAndVerifyPiHelpContract(t *testing.T) {
	helpOut := `Commands:
  pi install <source> [-l]     Install
  pi remove <source> [-l]      Remove
  pi uninstall <source> [-l]   Uninstall
  pi update [source]           Update
  pi list                      List
  pi config [-l]               Config
  pi auth <command>            Auth
  pi mcp <command>             MCP
  pi <command> --help          Help

Options:
  --provider <name>              Provider
  --model <pattern>              Model
  --api-key <key>                Key
  --system-prompt <text>         Prompt
  --append-system-prompt <text>  Append
  --mode <mode>                  Mode
  --print, -p                    Print
  --continue, -c                 Continue
  --resume, -r                   Resume
  --session <path|id>            Session
  --session-id <id>              Session ID
  --fork <path|id>               Fork
  --session-dir <dir>            Session dir
  --agent-dir <dir>              Agent dir
  --name, -n <name>              Name
  --models <patterns>            Models
  --tools, -t <tools>            Tools
  --exclude-tools, -xt <tools>   Exclude
  --thinking <level>             Thinking
  --extension, -e <path>         Ext
  --skill <path>                 Skill
  --prompt-template <path>       Template
  --theme <path>                 Theme
  --use-theme <name>             Use theme
  --export <file> [output]       Export
  --list-models [search]         List models
  --tui-mode <mode>              TUI
`
	if err := VerifyPiHelpContract(helpOut); err != nil {
		t.Fatalf("unexpected pi contract error: %v", err)
	}
	if err := VerifyPiHelpContract(helpOut + "  --new-pi-opt <v>  New\n"); err == nil || !strings.Contains(err.Error(), "new-pi-opt") {
		t.Errorf("expected pi flag drift error, got %v", err)
	}
}

func TestInstalledHarnessCLIContractParity(t *testing.T) {
	tmp := t.TempDir()
	xdgCfg := filepath.Join(tmp, "xdg-cfg")
	xdgData := filepath.Join(tmp, "xdg-data")
	_ = os.MkdirAll(xdgCfg, 0755)
	_ = os.MkdirAll(xdgData, 0755)

	cleanEnv := WithEnv(os.Environ(),
		"HOME="+tmp,
		"XDG_CONFIG_HOME="+xdgCfg,
		"XDG_DATA_HOME="+xdgData,
		"HORDO_BYPASS=1",
		"CCP_BYPASS=1",
	)

	if oc, err := exec.LookPath("opencode"); err == nil {
		cmd := exec.Command(oc, "--help")
		cmd.Env = cleanEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("opencode --help: %v\n%s", err, out)
		}
		if err := VerifyOpencodeHelpContract(string(out), func(sub string) error {
			c := exec.Command(oc, "--standalone", sub, "--help")
			c.Env = cleanEnv
			return c.Run()
		}); err != nil {
			t.Errorf("installed opencode contract mismatch: %v", err)
		}
	}

	if ompBin, err := exec.LookPath("omp"); err == nil {
		cmd := exec.Command(ompBin, "--help")
		cmd.Env = cleanEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("omp --help: %v\n%s", err, out)
		}
		if err := VerifyOmpHelpContract(string(out)); err != nil {
			t.Errorf("installed omp contract mismatch: %v", err)
		}
	}

	if piBin, err := exec.LookPath("pi"); err == nil {
		cmd := exec.Command(piBin, "--help")
		cmd.Env = cleanEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("pi --help: %v\n%s", err, out)
		}
		if err := VerifyPiHelpContract(string(out)); err != nil {
			t.Errorf("installed pi contract mismatch: %v", err)
		}
	}
}

func TestAgySessionLaunch_SymlinkedParentNonExistentAppData(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	deepReal := filepath.Join(tmp, "deep", "nested", "real-gemini")
	for _, d := range []string{filepath.Join(home, ".claude"), deepReal} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(deepReal, filepath.Join(home, ".gemini")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", filepath.Join(home, ".hordo"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(paths)
	p2, err := mgr.Create("p2", NewManifest("p2", ""))
	if err != nil {
		t.Fatal(err)
	}

	// antigravity-cli intentionally does not exist yet inside deepReal.
	flags, _, usedRender, err := AgySessionLaunch(paths, p2, "", "", "", nil)
	if err != nil {
		t.Fatalf("AgySessionLaunch failed: %v", err)
	}
	var appFlag string
	for _, f := range flags {
		if v, ok := strings.CutPrefix(f, "--app_data_dir="); ok {
			appFlag = v
		}
	}
	if appFlag == "" {
		t.Fatalf("missing --app_data_dir in %v", flags)
	}
	realRender, err := filepath.EvalSymlinks(usedRender)
	if err != nil {
		t.Fatal(err)
	}
	realDeep, err := filepath.EvalSymlinks(deepReal)
	if err != nil {
		t.Fatal(err)
	}
	gotApp := filepath.Clean(filepath.Join(realRender, appFlag))
	wantApp := filepath.Join(realDeep, "antigravity-cli")
	if gotApp != wantApp {
		t.Errorf("resolved app_data_dir = %q, want %q (rel=%q)", gotApp, wantApp, appFlag)
	}
}

func TestOmpSessionLaunch_NoConfigYmlIsolatesWhenClaudeDiffers(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	agentDir := filepath.Join(home, ".omp", "agent")
	if err := os.MkdirAll(agentDir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("HORDO_DIR", filepath.Join(home, ".hordo"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("OMP_PROFILE", "")
	t.Setenv("PI_PROFILE", "")
	t.Setenv("PI_CONFIG_FILES", "")

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{paths.ProfilesDir, paths.HubDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	mgr := NewManager(paths)
	p1, err := mgr.Create("p1", NewManifest("p1", ""))
	if err != nil {
		t.Fatal(err)
	}
	p2, err := mgr.Create("p2", NewManifest("p2", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p1.Path, paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p1.Path, "CLAUDE.md"), []byte("# P1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p2.Path, "CLAUDE.md"), []byte("# P2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := OmpSync(paths, p2); err != nil {
		t.Fatal(err)
	}

	// Without config.yml, omp loads native/claude discovery from ~/.claude (p1), so p2 must isolate.
	_, env, _, usedRender, err := OmpSessionLaunch(paths, p2, "", nil, nil)
	if err != nil {
		t.Fatalf("OmpSessionLaunch without config.yml: %v", err)
	}
	if usedRender == "" {
		t.Fatalf("expected isolated render when ~/.omp/agent/config.yml is absent and ~/.claude points to p1")
	}
	if piCfg := envValue(env, "PI_CONFIG_FILES"); !strings.Contains(piCfg, "overlay.yml") {
		t.Errorf("expected PI_CONFIG_FILES to include overlay.yml, got %q", piCfg)
	}

	// Explicitly disabling native discovery in config.yml allows the zero-render fast path.
	if err := os.WriteFile(filepath.Join(agentDir, "config.yml"), []byte("disabledProviders:\n  - native\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := OmpSync(paths, p2); err != nil {
		t.Fatal(err)
	}
	_, _, _, usedRender, err = OmpSessionLaunch(paths, p2, "", nil, nil)
	if err != nil {
		t.Fatalf("OmpSessionLaunch with disabled native: %v", err)
	}
	if usedRender != "" {
		t.Errorf("expected fast path when native provider is disabled, got render %q", usedRender)
	}
}

func TestHelpContract_AllowsOlderCLISubsetOfValueFlags(t *testing.T) {
	olderOmp := "USAGE\n  $ omp\n\nFLAGS\n      --model=<value>  Model\n"
	if err := VerifyOmpHelpContract(olderOmp); err != nil {
		t.Errorf("expected older omp help subset to pass, got %v", err)
	}
	if err := VerifyOmpHelpContract(olderOmp + "      --unknown-future-flag=<value>  New\n"); err == nil {
		t.Errorf("expected missing flag error for unknown-future-flag")
	}
	olderPi := "Commands:\n  pi list  List\nOptions:\n  --model <pattern>  Model\n"
	if err := VerifyPiHelpContract(olderPi); err != nil {
		t.Errorf("expected older pi help subset to pass, got %v", err)
	}
}

func TestVerifyAgyHelpContract(t *testing.T) {
	mainHelp := "Usage of agy:\n  --effort  Effort\n  --mode  Mode\n  --model  Model\n  --print  Print\n  --settings  Settings\n\nAvailable subcommands:\n  acp  ACP\n  plugin  Plugin\n  usage  Usage\n"
	acpHelp := "Usage: agy acp [flags]\n\nFlags:\n  --app_data_dir  Data\n  --gemini_dir  Gemini\n"
	if err := VerifyAgyHelpContract(mainHelp, acpHelp); err != nil {
		t.Errorf("valid agy help failed: %v", err)
	}
	if err := VerifyAgyHelpContract(strings.ReplaceAll(mainHelp, "--settings", "--other"), acpHelp); err == nil {
		t.Errorf("expected error when --settings missing")
	}
	if err := VerifyAgyHelpContract(mainHelp, strings.ReplaceAll(acpHelp, "--gemini_dir", "--other")); err == nil {
		t.Errorf("expected error when --gemini_dir missing")
	}
}

func TestVerifyCodexHelpContract(t *testing.T) {
	codexHelp := "Codex CLI\n\nCommands:\n  exec  Run\n  login  Login\n  mcp  MCP\n  doctor  Doctor\n  debug  Debug\n\nOptions:\n  -c, --config <k=v>  Cfg\n  -m, --model <M>  Model\n  -p, --profile <P>  Profile\n"
	if err := VerifyCodexHelpContract(codexHelp); err != nil {
		t.Errorf("valid codex help failed: %v", err)
	}
	if err := VerifyCodexHelpContract(strings.ReplaceAll(codexHelp, "--profile", "--other")); err == nil {
		t.Errorf("expected error when --profile missing")
	}
	if err := VerifyCodexHelpContract(strings.ReplaceAll(codexHelp, "  debug ", "  other ")); err == nil {
		t.Errorf("expected error when debug subcmd missing")
	}
}
