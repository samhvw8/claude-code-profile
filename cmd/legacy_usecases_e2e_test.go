package cmd

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samhvw8/harness-ordo/internal/config"
	"github.com/samhvw8/harness-ordo/internal/source"
)

// TestLegacyUseCases_RealBinaryE2E builds the real ccp binary and runs every
// kept legacy user journey inside an isolated HOME / XDG / CCP_DIR sandbox.
func TestLegacyUseCases_RealBinaryE2E(t *testing.T) {
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(binDir, "hordo")
	buildCmd := exec.Command("go", "build", "-o", binPath, "../cmd/hordo")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build hordo failed: %v\n%s", err, out)
	}

	home := filepath.Join(tmp, "home")
	hordoDir := filepath.Join(tmp, "hordo")
	xdgCfg := filepath.Join(home, ".config")
	xdgData := filepath.Join(home, ".local", "share")
	fakeBin := filepath.Join(tmp, "fakebin")
	callLog := filepath.Join(tmp, "harness-calls.log")
	for _, d := range []string{home, xdgCfg, xdgData, fakeBin, filepath.Join(home, ".claude", "skills", "seed-skill")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"theme":"dark"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "CLAUDE.md"), []byte("# Base Instructions\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "skills", "seed-skill", "SKILL.md"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create lightweight fake harness executables capturing invocation & key env vars.
	for _, tool := range []string{"claude", "agy", "codex", "opencode", "omp", "pi"} {
		script := "#!/bin/sh\n" +
			"printf '%s|%s|%s|%s|%s|%s\\n' " +
			"'" + tool + "' \"$CLAUDE_CONFIG_DIR\" \"$CODEX_HOME\" \"$OPENCODE_CONFIG_DIR\" \"$HORDO_PI_AGENT_DIR\" \"$*\" >> " + callLog + "\n"
		p := filepath.Join(fakeBin, tool)
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	baseEnv := []string{
		"PATH=" + fakeBin + ":" + os.Getenv("PATH"),
		"HOME=" + home,
		"HORDO_DIR=" + hordoDir,
		"XDG_CONFIG_HOME=" + xdgCfg,
		"XDG_DATA_HOME=" + xdgData,
		"TERM=dumb",
	}

	runCLI := func(cwd string, args ...string) (string, error) {
		c := exec.Command(binPath, args...)
		if cwd != "" {
			c.Dir = cwd
		}
		c.Env = baseEnv
		out, err := c.CombinedOutput()
		return string(out), err
	}
	mustCLI := func(tb *testing.T, cwd string, args ...string) string {
		tb.Helper()
		out, err := runCLI(cwd, args...)
		if err != nil {
			tb.Fatalf("hordo %v failed: %v\n%s", args, err, out)
		}
		return out
	}

	// 1. Init, templates, base settings extraction, capture, check, fix, style, sync.
	t.Run("InitTemplatesProfileLifecycle", func(t *testing.T) {
		mustCLI(t, "", "init")

		tmplList := mustCLI(t, "", "template", "list", "--json")
		if !json.Valid([]byte(tmplList)) {
			t.Fatalf("template list --json returned invalid JSON: %s", tmplList)
		}

		customTmpl := filepath.Join(tmp, "custom-tmpl.json")
		if err := os.WriteFile(customTmpl, []byte(`{"model":"sonnet","permissions":{"allow":["Read"]}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		mustCLI(t, "", "template", "create", "custom-base", "--from-file", customTmpl)
		shown := mustCLI(t, "", "template", "show", "custom-base")
		if !strings.Contains(shown, `"sonnet"`) {
			t.Fatalf("template show custom-base missing model: %s", shown)
		}

		mustCLI(t, "", "profile", "create", "work", "--template", "custom-base", "-d", "Work profile")
		// Seed a live edit into work/settings.json, capture to fragment, extract template.
		workSettings := filepath.Join(hordoDir, "profiles", "work", "settings.json")
		if err := os.WriteFile(workSettings, []byte(`{"model":"sonnet","env":{"FOO":"bar"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		mustCLI(t, "", "profile", "capture", "work")
		mustCLI(t, "", "template", "extract", "extracted-work", "--from", "work")
		if out := mustCLI(t, "", "template", "show", "extracted-work"); !strings.Contains(out, `"FOO"`) {
			t.Fatalf("extracted template missing captured env: %s", out)
		}

		// Add output-style to hub, link it to work, and toggle it on work.
		stylesDir := filepath.Join(hordoDir, "hub", "output-styles")
		if err := os.MkdirAll(stylesDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stylesDir, "concise.md"), []byte("# Concise\nBe brief.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustCLI(t, "", "link", "work", "output-styles/concise.md")
		mustCLI(t, "", "profile", "style", "concise", "--profile", "work")
		mustCLI(t, "", "profile", "style", "none", "--profile", "work")

		// Introduce broken hub item in work/profile.toml -> check catches it -> fix --force heals it.
		manifestPath := filepath.Join(hordoDir, "profiles", "work", "profile.toml")
		rawM, err := os.ReadFile(manifestPath)
		if err != nil {
			t.Fatal(err)
		}
		var updatedM string
		if strings.Contains(string(rawM), "[hub]") {
			updatedM = strings.Replace(string(rawM), "[hub]", "[hub]\nskills = [\"nonexistent-skill\"]", 1)
		} else {
			updatedM = string(rawM) + "\n[hub]\nskills = [\"nonexistent-skill\"]\n"
		}
		if err := os.WriteFile(manifestPath, []byte(updatedM), 0o644); err != nil {
			t.Fatal(err)
		}
		checkOut, checkErr := runCLI("", "profile", "check", "work")
		if checkErr == nil && !strings.Contains(checkOut, "nonexistent-skill") {
			t.Fatalf("expected profile check to report nonexistent-skill, got err=%v out=%s", checkErr, checkOut)
		}
		mustCLI(t, "", "profile", "fix", "work", "--force")
		mustCLI(t, "", "profile", "check", "work")
		mustCLI(t, "", "profile", "sync", "work")
	})

	// 2. Hub add/list, link/unlink, local git source add/install/update, bootstrap.
	t.Run("HubLinkAndLocalGitSource", func(t *testing.T) {
		skillSrc := filepath.Join(tmp, "local-skill")
		if err := os.MkdirAll(skillSrc, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(skillSrc, "SKILL.md"), []byte("---\nname: local-skill\n---\nhello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustCLI(t, "", "hub", "add", "skills", skillSrc)
		if out := mustCLI(t, "", "hub", "list", "--json"); !strings.Contains(out, "local-skill") {
			t.Fatalf("hub list missing local-skill: %s", out)
		}
		mustCLI(t, "", "link", "work", "skills/local-skill")
		if _, err := os.Lstat(filepath.Join(hordoDir, "profiles", "work", "skills", "local-skill")); err != nil {
			t.Fatalf("linked skill missing from profile: %v", err)
		}
		mustCLI(t, "", "unlink", "work", "skills/local-skill")
		if _, err := os.Lstat(filepath.Join(hordoDir, "profiles", "work", "skills", "local-skill")); !os.IsNotExist(err) {
			t.Fatalf("skill still present after unlink: err=%v", err)
		}

		// Local bare git repo source + install + upstream commit + source update.
		if _, err := exec.LookPath("git"); err == nil {
			bareRepo := filepath.Join(tmp, "skills-upstream.git")
			workRepo := filepath.Join(tmp, "skills-upstream-work")
			gitMust := func(dir string, args ...string) {
				t.Helper()
				c := exec.Command("git", args...)
				if dir != "" {
					c.Dir = dir
				}
				c.Env = append(baseEnv, "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com")
				if out, err := c.CombinedOutput(); err != nil {
					t.Fatalf("git %v failed: %v\n%s", args, err, out)
				}
			}
			gitMust("", "init", "--bare", bareRepo)
			gitMust("", "clone", bareRepo, workRepo)
			gitSkillDir := filepath.Join(workRepo, "skills", "remote-skill")
			if err := os.MkdirAll(gitSkillDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(gitSkillDir, "SKILL.md"), []byte("v1"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitMust(workRepo, "add", ".")
			gitMust(workRepo, "commit", "-m", "v1")
			gitMust(workRepo, "push", "origin", "HEAD")

			// Register cloned bare-repo source in registry (matching cmd/shadow_test.go),
			// then drive real CLI install/list/update against it.
			paths := &config.Paths{HordoDir: hordoDir}
			srcID := "owner/skills-upstream"
			srcClone := paths.SourceDir(srcID)
			if err := os.MkdirAll(filepath.Dir(srcClone), 0o755); err != nil {
				t.Fatal(err)
			}
			gitMust("", "clone", "-q", bareRepo, srcClone)
			reg, err := source.LoadRegistry(paths.RegistryPath())
			if err != nil {
				t.Fatal(err)
			}
			reg.AddSource(srcID, source.Source{Provider: "git", URL: bareRepo, Path: srcClone})
			if err := reg.Save(); err != nil {
				t.Fatal(err)
			}

			srcList := mustCLI(t, "", "source", "list", "--json")
			if !strings.Contains(srcList, srcID) {
				t.Fatalf("source list missing %s: %s", srcID, srcList)
			}
			mustCLI(t, "", "install", srcID, "skills/remote-skill", "--link", "work")

			// Push v2 upstream and update via CLI.
			if err := os.WriteFile(filepath.Join(gitSkillDir, "SKILL.md"), []byte("v2"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitMust(workRepo, "add", ".")
			gitMust(workRepo, "commit", "-m", "v2")
			gitMust(workRepo, "push", "origin", "HEAD")
			mustCLI(t, "", "source", "update")
			gotSkill, err := os.ReadFile(filepath.Join(hordoDir, "profiles", "work", "skills", "remote-skill", "SKILL.md"))
			if err != nil || string(gotSkill) != "v2" {
				t.Fatalf("remote-skill did not update to v2: %q err=%v", gotSkill, err)
			}
		}
		mustCLI(t, "", "bootstrap")
	})

	// 3. Workspace use, global shim, which, migrate, and running all 6 harnesses.
	t.Run("WorkspaceUseWhichMigrateAndSixHarnesses", func(t *testing.T) {
		ws := filepath.Join(tmp, "project-ws")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		mustCLI(t, "", "use", "work", "--global")
		mustCLI(t, ws, "use", "work")
		mustCLI(t, ws, "use", "work", "--harness", "codex")
		whichOut := mustCLI(t, ws, "which", "--all", "--json")
		if !json.Valid([]byte(whichOut)) || !strings.Contains(whichOut, "work") {
			t.Fatalf("which --all --json invalid or missing work: %s", whichOut)
		}
		mustCLI(t, ws, "use", "--clear", "--harness", "codex")

		mustCLI(t, "", "profile", "sync", "work", "--harness", "agy", "--harness", "opencode", "--harness", "omp", "--harness", "pi")
		for _, h := range []string{"claude", "agy", "codex", "opencode", "omp", "pi"} {
			mustCLI(t, "", "run", "work", "--", h, "smoke")
		}
		logBytes, err := os.ReadFile(callLog)
		if err != nil {
			t.Fatal(err)
		}
		logText := string(logBytes)
		for _, h := range []string{"claude|", "agy|", "codex|", "opencode|", "omp|", "pi|"} {
			if !strings.Contains(logText, h) {
				t.Fatalf("harness %s was not invoked; callLog:\n%s", h, logText)
			}
		}
		mustCLI(t, "", "migrate", "--dry-run")
		mustCLI(t, "", "migrate")
	})

	// 4. Accounts + pools + doctor --probe + status + safe reset.
	t.Run("AccountsPoolsDoctorAndSafeReset", func(t *testing.T) {
		mustCLI(t, "", "account", "add", "c1", "work", "--pool", "team")
		mustCLI(t, "", "account", "add", "c2", "work", "--pool", "team")
		mustCLI(t, "", "account", "add", "agy1", "--harness", "agy")
		mustCLI(t, "", "account", "add", "cdx1", "--harness", "codex")

		acctJSON := mustCLI(t, "", "account", "list", "--json")
		for _, name := range []string{"c1", "c2", "agy1", "cdx1"} {
			if !strings.Contains(acctJSON, name) {
				t.Fatalf("account list --json missing %s: %s", name, acctJSON)
			}
		}

		mustCLI(t, "", "account", "use", "auto:team", "--profile", "work")
		mustCLI(t, "", "account", "use", "--clear", "--profile", "work")
		mustCLI(t, "", "account", "remove", "c2", "--force", "--all")

		probeOut := mustCLI(t, "", "doctor", "--probe", "all")
		if !strings.Contains(strings.ToLower(probeOut), "ok") && !strings.Contains(strings.ToLower(probeOut), "pass") {
			t.Fatalf("unexpected doctor --probe all output: %s", probeOut)
		}
		mustCLI(t, "", "status")
		mustCLI(t, "", "reset", "--force")
	})
}
