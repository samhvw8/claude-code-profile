package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/profile"
)

func setupStyleAndHarnessEnv(t *testing.T) (*config.Paths, *profile.Manager, string) {
	t.Helper()
	paths := accountCmdEnv(t, "work", "other")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(filepath.Dir(paths.GlobalClaudeDir), ".config"))
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("PI_CONFIG_DIR", "")
	t.Setenv("PI_CONFIG_FILES", "")
	t.Setenv("HORDO_RENDER", "")
	t.Setenv("CCP_RENDER", "")
	os.Unsetenv("OMP_PROFILE")
	os.Unsetenv("PI_PROFILE")

	for _, dir := range []string{
		paths.HubItemDir(config.HubOutputStyles),
		paths.HubItemDir(config.HubRules),
		paths.HubItemDir(config.HubSkills),
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(paths.HubItemDir(config.HubOutputStyles), "ste-lite.md"),
		[]byte("---\nname: STE Lite\n---\n\nShort sentences.\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.HubItemDir(config.HubOutputStyles), "concise.md"),
		[]byte("---\nname: Concise\n---\n\nBe concise.\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.HubItemDir(config.HubRules), "go-rule.md"),
		[]byte("---\ndescription: Go rule\n---\nUse gofmt.\n"), 0644); err != nil {
		t.Fatal(err)
	}

	mgr := profile.NewManager(paths)
	for _, pName := range []string{"work", "other"} {
		if err := os.WriteFile(filepath.Join(paths.ProfileDir(pName), "CLAUDE.md"),
			[]byte("# Context "+pName+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := mgr.LinkHubItem(pName, config.HubOutputStyles, "ste-lite.md"); err != nil {
			t.Fatal(err)
		}
		if err := mgr.LinkHubItem(pName, config.HubOutputStyles, "concise.md"); err != nil {
			t.Fatal(err)
		}
		if err := mgr.LinkHubItem(pName, config.HubRules, "go-rule.md"); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(paths.ProfileDir("work"), "settings.json"),
		[]byte(`{"outputStyle":"STE Lite"}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.ProfileDir("other"), "settings.json"),
		[]byte(`{"outputStyle":"Concise"}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(paths.ProfileDir("work"), paths.GlobalClaudeDir); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
	return paths, mgr, binDir
}

func TestProfileStyleCmd(t *testing.T) {
	paths, mgr, _ := setupStyleAndHarnessEnv(t)
	t.Cleanup(func() { styleProfile = "" })

	work, err := mgr.Get("work")
	if err != nil {
		t.Fatal(err)
	}
	// Opt in agy, opencode, omp, pi so followHarnesses updates all carriers.
	if _, err := profile.AgySync(paths, work); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.OpencodeSync(paths, work); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.OmpSync(paths, work); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.PiSync(paths, work); err != nil {
		t.Fatal(err)
	}

	out, err := captureStdout(t, func() error {
		return runCcp(t, "profile", "style")
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "* STE Lite") || !strings.Contains(out, "Concise") {
		t.Errorf("list output = %q", out)
	}

	out, err = captureStdout(t, func() error {
		return runCcp(t, "profile", "style", "concise")
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Switched profile 'work' output style to 'Concise'") {
		t.Errorf("switch output = %q", out)
	}
	for _, carrier := range []string{
		filepath.Join(profile.AgyConfigDir(), "GEMINI.md"),
		filepath.Join(profile.OpencodeConfigDir(), "output-style.md"),
		filepath.Join(profile.OmpAgentDir(), "APPEND_SYSTEM.md"),
		filepath.Join(profile.PiAgentDir(), "APPEND_SYSTEM.md"),
	} {
		data, err := os.ReadFile(carrier)
		if err != nil || !strings.Contains(string(data), "Be concise.") {
			t.Errorf("carrier %s = %q, %v", carrier, data, err)
		}
	}

	if _, err := captureStdout(t, func() error {
		return runCcp(t, "profile", "style", "none")
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(profile.AgyConfigDir(), "GEMINI.md")); !os.IsNotExist(err) {
		t.Errorf("expected GEMINI.md removed after style none")
	}
}

func TestRunStyleAndMultiHarnessIsolation(t *testing.T) {
	paths, mgr, binDir := setupStyleAndHarnessEnv(t)
	for _, h := range []string{"agy", "opencode", "omp", "pi", "claude"} {
		script := "#!/bin/sh\nexit 0\n"
		if err := os.WriteFile(filepath.Join(binDir, h), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}

	work, _ := mgr.Get("work")
	if _, err := profile.AgySync(paths, work); err != nil {
		t.Fatal(err)
	}

	// Plain fast path for agy when global agy matches "work" and no --style.
	ra, err := parseRunArgs([]string{"work", "--", "agy", "-p", "hi"})
	if err != nil {
		t.Fatal(err)
	}
	c, rel, err := prepareRunCmd(paths, ra)
	if rel != nil {
		rel()
	}
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(c.Args, " "), "--gemini_dir") {
		t.Errorf("expected plain fast path without --gemini_dir, got %v", c.Args)
	}

	// Isolated agy with --style concise on "work".
	ra, err = parseRunArgs([]string{"work", "--style", "concise", "--", "agy", "-p", "hi"})
	if err != nil {
		t.Fatal(err)
	}
	c, rel, err = prepareRunCmd(paths, ra)
	if rel != nil {
		rel()
	}
	if err != nil {
		t.Fatal(err)
	}
	wantAgyPrefix := paths.RenderDir(profile.HarnessAgy, "work--style-concise") + "--"
	gotAgyRender := ""
	for _, a := range c.Args {
		if strings.HasPrefix(a, "--gemini_dir="+wantAgyPrefix) {
			gotAgyRender = strings.TrimPrefix(a, "--gemini_dir=")
			break
		}
	}
	if gotAgyRender == "" {
		t.Errorf("expected --gemini_dir=%s..., got %v", wantAgyPrefix, c.Args)
	}
	if data, err := os.ReadFile(filepath.Join(gotAgyRender, "config", "GEMINI.md")); err != nil || !strings.Contains(string(data), "Be concise.") {
		t.Errorf("rendered GEMINI.md = %q, %v", data, err)
	}

	// Isolated opencode on "other".
	ra, err = parseRunArgs([]string{"other", "--style", "ste-lite", "--", "opencode"})
	if err != nil {
		t.Fatal(err)
	}
	c, rel, err = prepareRunCmd(paths, ra)
	if rel != nil {
		rel()
	}
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(c.Args, "--standalone") || !slices.Contains(c.Env, "OPENCODE_DISABLE_CLAUDE_CODE=1") {
		t.Errorf("opencode args/env = %v / %v", c.Args, c.Env)
	}

	// Isolated omp unsets CLAUDE_CONFIG_DIR, sets PI_CONFIG_FILES, and passes --append-system-prompt.
	t.Setenv("CLAUDE_CONFIG_DIR", paths.ProfileDir("work"))
	ra, err = parseRunArgs([]string{"other", "--style", "ste-lite", "--", "omp"})
	if err != nil {
		t.Fatal(err)
	}
	c, rel, err = prepareRunCmd(paths, ra)
	if rel != nil {
		rel()
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range c.Env {
		if strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") {
			t.Errorf("expected CLAUDE_CONFIG_DIR unset for isolated omp, got %q", kv)
		}
	}
	ompPrefix := paths.RenderDir("omp", "other--style-ste-lite") + "--"
	ompRender := ""
	for _, kv := range c.Env {
		if strings.HasPrefix(kv, "PI_CONFIG_FILES="+ompPrefix) && strings.HasSuffix(kv, string(filepath.Separator)+"overlay.yml") {
			ompRender = filepath.Dir(strings.TrimPrefix(kv, "PI_CONFIG_FILES="))
			break
		}
	}
	if ompRender == "" {
		t.Errorf("omp env missing PI_CONFIG_FILES (%s*): %v", ompPrefix, c.Env)
	}
	if !slices.Contains(c.Args, "--append-system-prompt="+filepath.Join(ompRender, "APPEND_SYSTEM.md")) {
		t.Errorf("omp args missing --append-system-prompt: %v", c.Args)
	}

	// Isolated pi passes space-separated --agent-dir and --session-dir.
	ra, err = parseRunArgs([]string{"other", "--style", "none", "--", "pi"})
	if err != nil {
		t.Fatal(err)
	}
	c, rel, err = prepareRunCmd(paths, ra)
	if rel != nil {
		rel()
	}
	if err != nil {
		t.Fatal(err)
	}
	piPrefix := paths.RenderDir("pi", "other--style-none") + "--"
	if len(c.Args) != 5 || c.Args[0] != "pi" || c.Args[1] != "--agent-dir" ||
		!strings.HasPrefix(c.Args[2], piPrefix) || c.Args[3] != "--session-dir" ||
		c.Args[4] != filepath.Join(profile.PiAgentDir(), "sessions") {
		t.Errorf("pi args = %v, want pi --agent-dir %s... --session-dir %s", c.Args, piPrefix, filepath.Join(profile.PiAgentDir(), "sessions"))
	}

	// Claude --style inserts --settings before user args / "--" and preserves built-in Explanatory.
	ra, err = parseRunArgs([]string{"work", "--style", "concise", "--", "claude", "-p", "--", "hello"})
	if err != nil {
		t.Fatal(err)
	}
	c, rel, err = prepareRunCmd(paths, ra)
	if rel != nil {
		rel()
	}
	if err != nil {
		t.Fatal(err)
	}
	wantClaudeArgs := []string{"claude", `--settings={"outputStyle":"Concise"}`, "-p", "--", "hello"}
	if !slices.Equal(c.Args, wantClaudeArgs) {
		t.Errorf("claude args = %v, want %v", c.Args, wantClaudeArgs)
	}
	ra, _ = parseRunArgs([]string{"work", "--style", "explanatory", "--", "claude", "-p", "hi"})
	c, rel, err = prepareRunCmd(paths, ra)
	if rel != nil {
		rel()
	}
	if err != nil || !slices.Contains(c.Args, `--settings={"outputStyle":"Explanatory"}`) {
		t.Errorf("claude explanatory args = %v, err=%v", c.Args, err)
	}

	// --or-profile fallback still isolates non-Claude harnesses and never leaks --settings.
	for _, h := range []string{"agy", "opencode", "omp", "pi"} {
		ra, err = parseRunArgs([]string{"other", "--account", "auto", "--or-profile", "--style", "concise", "--", h})
		if err != nil {
			t.Fatal(err)
		}
		_, c, rel, err := func() (string, *exec.Cmd, func(), error) {
			var cmdOut *exec.Cmd
			var relOut func()
			var prepErr error
			se, _ := stderrOf(t, func() error {
				cmdOut, relOut, prepErr = prepareRunCmd(paths, ra)
				return nil
			})
			return se, cmdOut, relOut, prepErr
		}()
		if rel != nil {
			rel()
		}
		if err != nil {
			t.Fatalf("%s --or-profile failed: %v", h, err)
		}
		for _, a := range c.Args {
			if strings.Contains(a, "outputStyle") {
				t.Errorf("%s leaked Claude --settings: %v", h, c.Args)
			}
		}
		renderPrefix := "HORDO_RENDER=" + paths.RenderDir(h, "other--style-concise") + "--"
		hasRender := false
		for _, kv := range c.Env {
			if strings.HasPrefix(kv, renderPrefix) {
				hasRender = true
				break
			}
		}
		if !hasRender {
			t.Errorf("%s missing %s... in --or-profile: %v", h, renderPrefix, c.Env)
		}
	}
	ra, _ = parseRunArgs([]string{"other", "--account", "auto", "--or-profile", "--style", "concise", "--", "npm", "test"})
	if _, _, err := prepareRunCmd(paths, ra); err == nil {
		t.Errorf("expected error for --or-profile --style with npm")
	}

	// Error on --style with non-harness command or unknown style.
	ra, _ = parseRunArgs([]string{"work", "--style", "concise", "--", "npm", "test"})
	if _, _, err := prepareRunCmd(paths, ra); err == nil {
		t.Errorf("expected error for --style with npm")
	}
	ra, _ = parseRunArgs([]string{"work", "--style", "nope", "--", "claude"})
	if _, _, err := prepareRunCmd(paths, ra); err == nil {
		t.Errorf("expected error for unknown style")
	}
}

func TestDoctorProbe(t *testing.T) {
	_, _, binDir := setupStyleAndHarnessEnv(t)
	t.Cleanup(func() { doctorProbe = "" })

	installStub := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	installStub("agy", `echo "--gemini_dir --app_data_dir --settings"`)
	installStub("codex", `echo "--config --profile"`)
	installStub("opencode", `echo "--standalone"`)
	installStub("omp", `echo "--config"`)
	installStub("pi", `echo "--agent-dir --session-dir"`)

	out, err := captureStdout(t, func() error {
		return runCcp(t, "doctor", "--probe")
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Probing agy... OK",
		"Probing codex... OK",
		"Probing opencode... OK",
		"Probing omp... OK",
		"Probing pi... OK",
		"All checks passed!",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor --probe output missing %q:\n%s", want, out)
		}
	}

	if err := runCcp(t, "doctor", "--probe=pi", "extra"); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Errorf("expected extra arg error, got %v", err)
	}
	if err := runCcp(t, "doctor", "--probe", "a", "b"); err == nil || !strings.Contains(err.Error(), "a b") {
		t.Errorf("expected 'a b' arg error, got %v", err)
	}
}
