package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/quick"

	"github.com/samhvw8/harness-ordo/internal/profile"
)

func clearUseFlagsNow() {
	useShowFlag = false
	useGlobalFlag = false
	useAccountsFlag = false
	useAccountsPool = ""
	useHarnessFlag = ""
	useClearFlag = false
}

func runUseArgs(t *testing.T, args ...string) error {
	t.Helper()
	clearUseFlagsNow()
	t.Cleanup(clearUseFlagsNow)
	rootCmd.SetArgs(append([]string{"use"}, args...))
	return rootCmd.Execute()
}

func TestUseHarness_MiseAndCoexistence(t *testing.T) {
	paths := accountCmdEnv(t, "p1", "p2")
	proj := t.TempDir()
	t.Chdir(proj)

	// Fake mise binary on PATH so mise auto-detection triggers without user's host mise.
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "mise"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	if err := runUseArgs(t, "p1", "--harness", "agy"); err != nil {
		t.Fatalf("use p1 --harness agy: %v", err)
	}
	if err := runUseArgs(t, "p2", "--harness", "omp"); err != nil {
		t.Fatalf("use p2 --harness omp: %v", err)
	}
	if err := runUseArgs(t, "p1"); err != nil {
		t.Fatalf("use p1: %v", err)
	}

	// Ensure {{config_root}}/.hordo/bin coexists cleanly with globalBinDir(paths).
	if err := ensureMisePath("mise.toml"); err != nil {
		t.Fatalf("ensureMisePath: %v", err)
	}
	if err := runUseArgs(t, "p1", "--harness", "agy"); err != nil {
		t.Fatalf("idempotent use p1 --harness agy: %v", err)
	}

	got := readFile(t, "mise.toml")
	binDirGlobal := globalBinDir(paths)
	for _, want := range []string{
		`HORDO_AGY_PROFILE = "p1"`,
		`HORDO_OMP_PROFILE = "p2"`,
		fmt.Sprintf(`CLAUDE_CONFIG_DIR = %q`, paths.ProfileDir("p1")),
		`{{config_root}}/.hordo/bin`,
		binDirGlobal,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("mise.toml missing %q:\n%s", want, got)
		}
	}
	if count := strings.Count(got, binDirGlobal); count != 1 {
		t.Errorf("globalBinDir appeared %d times in mise.toml:\n%s", count, got)
	}

	for _, h := range globalShimmedHarnesses {
		shim := filepath.Join(binDirGlobal, h)
		info, err := os.Stat(shim)
		if err != nil || info.Mode().Perm()&0o111 == 0 {
			t.Errorf("shim %s missing or not executable: %v", shim, err)
		}
	}
}

func TestUseHarness_ShimsExecAndAntiRecursion(t *testing.T) {
	paths, _, _ := setupStyleAndHarnessEnv(t)
	if _, err := ensureAllGlobalShims(paths); err != nil {
		t.Fatal(err)
	}

	realBin := t.TempDir()
	for _, bin := range append([]string{"hordo"}, globalShimmedHarnesses...) {
		script := fmt.Sprintf("#!/bin/sh\necho \"REAL:%s ARGS:$*\"\n", bin)
		if err := os.WriteFile(filepath.Join(realBin, bin), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Stub hordo captures "hordo run <profile> -- <real> <args...>" invocations.
	hordoStub := "#!/bin/sh\necho \"STUB_HORDO ARGS:$*\"\n"
	if err := os.WriteFile(filepath.Join(realBin, "hordo"), []byte(hordoStub), 0o755); err != nil {
		t.Fatal(err)
	}

	shimDir := globalBinDir(paths)
	shimFirstPath := shimDir + ":" + realBin + ":" + os.Getenv("PATH")
	t.Setenv("PATH", shimFirstPath)
	t.Setenv("HORDO_BYPASS", "")
	t.Setenv("CCP_BYPASS", "")
	for _, h := range profile.ShimmedHarnesses {
		t.Setenv(harnessProfileEnvVar(h), "")
		t.Setenv(legacyHarnessProfileEnvVar(h), "")
	}

	// 1. Unset HORDO_OMP_PROFILE & CLAUDE_CONFIG_DIR -> pass-through directly to real omp.
	out, err := exec.Command(filepath.Join(shimDir, "omp"), "chat", "--fast").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "REAL:omp ARGS:chat --fast" {
		t.Fatalf("pass-through output = %q, err = %v", string(out), err)
	}

	// 2. Set HORDO_AGY_PROFILE -> routes agy through hordo run --profile-rule so account rules apply uniformly.
	cmdRun := exec.Command(filepath.Join(shimDir, "agy"), "chat", "--fast")
	cmdRun.Env = profile.WithEnv(os.Environ(), "HORDO_AGY_PROFILE=work")
	out, err = cmdRun.CombinedOutput()
	want := fmt.Sprintf("STUB_HORDO ARGS:run --profile-rule -- %s chat --fast", filepath.Join(realBin, "agy"))
	if err != nil || strings.TrimSpace(string(out)) != want {
		t.Fatalf("routed output = %q, want %q, err = %v", string(out), want, err)
	}

	// 3. Set HORDO_BYPASS=1 -> skips hordo even when HORDO_AGY_PROFILE is set.
	cmdBypass := exec.Command(filepath.Join(shimDir, "agy"), "chat")
	cmdBypass.Env = profile.WithEnv(os.Environ(), "HORDO_AGY_PROFILE=work", "HORDO_BYPASS=1")
	out, err = cmdBypass.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "REAL:agy ARGS:chat" {
		t.Fatalf("bypass output = %q, err = %v", string(out), err)
	}

	// 4. Explicit 'hordo run other -- omp' while globalBinDir is first on PATH and
	// HORDO_OMP_PROFILE=work resolves past the shim directly to realBin/omp.
	t.Setenv("HORDO_OMP_PROFILE", "work")
	ra, err := parseRunArgs([]string{"other", "--", "omp", "-p", "hi"})
	if err != nil {
		t.Fatal(err)
	}
	execCmd, release, err := prepareRunCmd(paths, ra)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if execCmd.Path != filepath.Join(realBin, "omp") {
		t.Errorf("prepareRunCmd path = %q, want real %q", execCmd.Path, filepath.Join(realBin, "omp"))
	}

	// 5. 'hordo run -- agy' (no profile argument) resolves profile from HORDO_AGY_PROFILE.
	t.Setenv("HORDO_AGY_PROFILE", "other")
	raEnv, err := parseRunArgs([]string{"--", "agy", "chat"})
	if err != nil {
		t.Fatalf("parseRunArgs with HORDO_AGY_PROFILE: %v", err)
	}
	execEnvCmd, relEnv, err := prepareRunCmd(paths, raEnv)
	if err != nil {
		t.Fatalf("prepareRunCmd with HORDO_AGY_PROFILE: %v", err)
	}
	defer relEnv()
	if execEnvCmd.Path != filepath.Join(realBin, "agy") {
		t.Errorf("env-resolved agy path = %q, want %q", execEnvCmd.Path, filepath.Join(realBin, "agy"))
	}
}

func TestUseHarness_ClearMiseShowAndErrors(t *testing.T) {
	paths := accountCmdEnv(t, "p1", "p2")
	t.Chdir(t.TempDir())
	binDirGlobal := globalBinDir(paths)

	if err := os.WriteFile("mise.toml", []byte("[tools]\ngo = \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Partial clear in mise.toml keeps _.path until last CCP_*_PROFILE is removed.
	if err := runUseArgs(t, "p1", "--harness", "agy"); err != nil {
		t.Fatal(err)
	}
	if err := runUseArgs(t, "p2", "--harness", "pi"); err != nil {
		t.Fatal(err)
	}
	if err := runUseArgs(t, "--harness", "agy", "--clear"); err != nil {
		t.Fatal(err)
	}
	ml := readFile(t, "mise.toml")
	if strings.Contains(ml, "HORDO_AGY_PROFILE") || !strings.Contains(ml, "HORDO_PI_PROFILE") || !strings.Contains(ml, binDirGlobal) {
		t.Errorf("partial clear mise.toml = %q", ml)
	}
	if err := runUseArgs(t, "--harness", "pi", "--clear"); err != nil {
		t.Fatal(err)
	}
	mlAfter := readFile(t, "mise.toml")
	if strings.Contains(mlAfter, "HORDO_PI_PROFILE") || strings.Contains(mlAfter, binDirGlobal) {
		t.Errorf("full clear mise.toml = %q", mlAfter)
	}

	// hordo use --show reports active profile and active harness overrides.
	if err := runUseArgs(t, "p1", "-g"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HORDO_AGY_PROFILE", "p1")
	t.Setenv("HORDO_OMP_PROFILE", "p2")
	showOut, err := captureStdout(t, func() error {
		return runUseArgs(t, "--show")
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(showOut, "Harness overrides:") || !strings.Contains(showOut, "agy: p1 (HORDO_AGY_PROFILE)") || !strings.Contains(showOut, "omp: p2 (HORDO_OMP_PROFILE)") {
		t.Errorf("use --show output = %q", showOut)
	}

	// Error cases.
	for _, args := range [][]string{
		{"p1", "-g", "--harness", "agy"},
		{"-g", "--harness", "agy", "--clear"},
		{"--clear"},
		{"p1", "--harness", "agy", "--clear"},
		{"p1", "--harness", "unknown-cli"},
		{"--show", "--harness", "agy"},
	} {
		if err := runUseArgs(t, args...); err == nil {
			t.Errorf("expected error for ccp use %v", args)
		}
	}
}

func TestMisePathEntry_Property(t *testing.T) {
	cfg := &quick.Config{MaxCount: 100}
	if err := quick.Check(func(rawVal string, hasExisting bool) bool {
		// Safe printable single-segment path token without quotes/newlines.
		clean := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				return r
			}
			return -1
		}, rawVal)
		if clean == "" {
			clean = "harnesses"
		}
		entry := `"/tmp/` + clean + `"`
		path := filepath.Join(t.TempDir(), "mise.local.toml")
		doc := "[tools]\ngo = \"1\"\n\n[env]\nKEEP = \"yes\"\n"
		if hasExisting {
			doc += "_.path = [\"/existing/bin\"]\n"
		}
		if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
			return false
		}
		if err := ensureMisePathEntry(path, entry); err != nil {
			return false
		}
		once, _ := os.ReadFile(path)
		if err := ensureMisePathEntry(path, entry); err != nil {
			return false
		}
		twice, _ := os.ReadFile(path)
		if string(once) != string(twice) {
			return false
		}
		if !strings.Contains(string(once), entry) || !strings.Contains(string(once), `KEEP = "yes"`) {
			return false
		}
		if err := removeMisePathEntry(path, entry); err != nil {
			return false
		}
		removed, _ := os.ReadFile(path)
		if strings.Contains(string(removed), entry) || !strings.Contains(string(removed), `KEEP = "yes"`) {
			return false
		}
		if hasExisting && !strings.Contains(string(removed), `"/existing/bin"`) {
			return false
		}
		return true
	}, cfg); err != nil {
		t.Fatalf("TestMisePathEntry_Property failed: %v", err)
	}
}
