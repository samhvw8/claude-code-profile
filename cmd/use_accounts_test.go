package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samhvw8/harness-ordo/internal/profile"
)

func useAccounts(t *testing.T, args ...string) error {
	t.Helper()
	t.Cleanup(func() {
		useAccountsFlag, useGlobalFlag = false, false
		useCmd.Flags().Lookup("accounts").Changed = false
		useCmd.Flags().Lookup("global").Changed = false
	})
	_, err := captureStdout(t, func() error { return runCcp(t, args...) })
	return err
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestUseAccounts_Mise(t *testing.T) {
	paths := accountCmdEnv(t, "work")
	t.Chdir(t.TempDir())
	os.WriteFile("mise.toml", []byte("[env]\n# gh wrapper\n_.path = [\"{{config_root}}/bin\"]\n\n[tools]\ngo = \"1\"\n"), 0o644)
	for range 2 { // the second run must change nothing
		if err := useAccounts(t, "use", "work", "--accounts"); err != nil {
			t.Fatal(err)
		}
	}
	got := readFile(t, "mise.toml")
	for _, want := range []string{
		"CLAUDE_CONFIG_DIR = \"" + paths.ProfileDir("work") + "\"",
		"_.path = [\"{{config_root}}/.hordo/bin\", \"{{config_root}}/bin\"]",
		"# gh wrapper", "[tools]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("mise.toml lacks %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, ".hordo/bin"); n != 1 {
		t.Errorf(".hordo/bin appears %d times:\n%s", n, got)
	}
	info, err := os.Stat(".hordo/bin/claude")
	if err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("shim missing or not executable: %v", err)
	}
	if shim := readFile(t, ".hordo/bin/claude"); !strings.Contains(shim, "hordo run --account auto --or-profile") || strings.Contains(shim, "work") {
		t.Errorf("shim must call run --or-profile and name no profile:\n%s", shim)
	}
}

func TestUseAccounts_Refusals(t *testing.T) {
	accountCmdEnv(t, "work")
	t.Chdir(t.TempDir())
	if err := useAccounts(t, "use", "work", "--accounts", "-g"); err == nil || !strings.Contains(err.Error(), "cannot be used with -g") {
		t.Errorf("-g: err %v", err)
	}
}

func TestEnsureMisePath(t *testing.T) {
	cases := []struct{ in, want string }{
		{"[env]\nA = \"1\"\n", "[env]\n_.path = [\"{{config_root}}/.hordo/bin\"]\nA = \"1\"\n"},
		{"[tools]\ngo = \"1\"\n", "[tools]\ngo = \"1\"\n\n[env]\n_.path = [\"{{config_root}}/.hordo/bin\"]\n"},
		{"[env]\n_.path = \"./bin\"\n", "[env]\n_.path = [\"{{config_root}}/.hordo/bin\", \"./bin\"]\n"},
		{"[env]\n_.path = []\n", "[env]\n_.path = [\"{{config_root}}/.hordo/bin\"]\n"},
		// _.path of another table is not the env PATH.
		{"[tasks.x.env]\n_.path = \"y\"\n[env]\n", "[tasks.x.env]\n_.path = \"y\"\n[env]\n_.path = [\"{{config_root}}/.hordo/bin\"]\n"},
	}
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "mise.toml")
		os.WriteFile(path, []byte(c.in), 0o644)
		if err := ensureMisePath(path); err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		if got := readFile(t, path); got != c.want {
			t.Errorf("in %q\ngot  %q\nwant %q", c.in, got, c.want)
		}
	}
	path := filepath.Join(t.TempDir(), "mise.toml")
	os.WriteFile(path, []byte("[env]\n_.path = [\n  \"a\",\n]\n"), 0o644)
	if err := ensureMisePath(path); err == nil || !strings.Contains(err.Error(), "by hand") {
		t.Errorf("multi-line array: err %v", err)
	}
}

// The shim runs the next real claude on PATH (never itself or a mise shim)
// through hordo run --account auto --or-profile, passing its arguments on.
func TestAccountShim_Exec(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "proj", ".hordo", "bin")
	fakeBin := filepath.Join(dir, "fake")
	miseShims := filepath.Join(dir, "mise", "shims")
	for _, d := range []string{bin, fakeBin, miseShims} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(bin, "claude"), []byte(accountShimScript("")), 0o755)
	os.WriteFile(filepath.Join(miseShims, "claude"), []byte("#!/bin/sh\necho WRONG mise shim\n"), 0o755)
	os.WriteFile(filepath.Join(fakeBin, "claude"), []byte("#!/bin/sh\necho real\n"), 0o755)
	// A fake hordo that prints what it was asked to run.
	os.WriteFile(filepath.Join(fakeBin, "hordo"), []byte("#!/bin/sh\necho \"hordo $*\"\n"), 0o755)
	cmd := exec.Command(filepath.Join(bin, "claude"), "-c", "hi there")
	cmd.Env = []string{"PATH=" + strings.Join([]string{bin, miseShims, fakeBin, "/usr/bin", "/bin"}, ":")}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("shim: %v\n%s", err, out)
	}
	want := "hordo run --account auto --or-profile -- " + filepath.Join(fakeBin, "claude") + " -c hi there\n"
	if string(out) != want {
		t.Errorf("shim ran\n%q\nwant\n%q", out, want)
	}
}

func TestRunOrProfile(t *testing.T) {
	paths := accountCmdEnv(t, "dev")
	out := filepath.Join(t.TempDir(), "dir")
	run := func() string {
		t.Helper()
		os.Remove(out)
		if err := runCcp(t, "run", "dev", "--account", "auto", "--or-profile", "--", "sh", "-c", "printf %s \"$CLAUDE_CONFIG_DIR\" > "+out); err != nil {
			t.Fatal(err)
		}
		return readFile(t, out)
	}
	if got := run(); got != paths.ProfileDir("dev") {
		t.Errorf("empty pool: ran in %q, want the profile", got)
	}
	acct, _, err := profile.LinkAccount(paths, "w1", "dev")
	if err != nil {
		t.Fatal(err)
	}
	if got := run(); got != paths.ProfileDir("dev") {
		t.Errorf("no account logged in: ran in %q, want the profile", got)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", acct)
	if got := run(); got != acct {
		t.Errorf("already on an account: ran in %q, want %q", got, acct)
	}
	if _, err := parseRunArgs([]string{"dev", "--account", "w1", "--or-profile"}); err == nil {
		t.Error("--or-profile with a named account was accepted")
	}
}

func TestUseAccounts_Pool(t *testing.T) {
	accountCmdEnv(t, "dev")
	proj := t.TempDir()
	t.Chdir(proj)
	os.WriteFile("mise.toml", []byte("[tools]\n"), 0o644)
	t.Cleanup(func() {
		useAccountsPool = ""
		useCmd.Flags().Lookup("pool").Changed = false
	})
	if err := useAccounts(t, "use", "dev", "--pool", "company"); err == nil || !strings.Contains(err.Error(), "--pool needs --accounts") {
		t.Errorf("--pool without --accounts: %v", err)
	}
	useAccountsPool = ""
	if err := useAccounts(t, "use", "dev", "--accounts", "--pool", "a:b"); err == nil {
		t.Error("invalid pool accepted")
	}
	useAccountsPool = ""
	if err := useAccounts(t, "use", "dev", "--accounts", "--pool", "company"); err != nil {
		t.Fatal(err)
	}
	shim := readFile(t, filepath.Join(proj, ".hordo", "bin", "claude"))
	if !strings.Contains(shim, `exec hordo run --account auto:company --or-profile -- "$real" "$@"`) || strings.Contains(shim, accountShimPlaceholder) {
		t.Errorf("shim:\n%s", shim)
	}
	if plain := accountShimScript(""); !strings.Contains(plain, `exec hordo run --account auto --or-profile -- "$real" "$@"`) || strings.Contains(plain, "auto:") {
		t.Errorf("no pool:\n%s", plain)
	}
}
