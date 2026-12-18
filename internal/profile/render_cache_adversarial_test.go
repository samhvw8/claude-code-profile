package profile

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func setupRenderCacheEnv(t *testing.T) (*config.Paths, *Manager, *Profile) {
	t.Helper()
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	for _, d := range []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".codex"),
		filepath.Join(home, ".gemini", "config"),
		filepath.Join(home, ".config", "opencode"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("CCP_DIR", filepath.Join(home, ".ccp"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{
		paths.ProfilesDir,
		paths.HubItemDir(config.HubHooks),
		paths.HubItemDir(config.HubSkills),
		paths.HubItemDir(config.HubRules),
		paths.HubItemDir(config.HubOutputStyles),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mgr := NewManager(paths)
	p, err := mgr.Create("p", NewManifest("p", "cache test"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubHooks, "guard"), "hooks.json"), `{"hooks":{"PreToolUse":[{"matcher":"Edit","hooks":[{"type":"command","command":"echo HOOK_V1"}]}]}}`)
	if err := mgr.LinkHubItem("p", config.HubHooks, "guard"); err != nil {
		t.Fatal(err)
	}
	p, _ = mgr.Get("p")
	return paths, mgr, p
}

func TestAdversarial_CodexRenderCacheInvalidatesOnAdapterBinaryAndHookEdit(t *testing.T) {
	paths, mgr, p := setupRenderCacheEnv(t)

	origBin := agyAdapterBinary
	t.Cleanup(func() { agyAdapterBinary = origBin })

	agyAdapterBinary = func() string { return "/opt/ccp-v1/ccp" }
	dir1, err := RenderCodexSession(paths, p, "")
	if err != nil {
		t.Fatal(err)
	}
	hooks1, err := os.ReadFile(filepath.Join(dir1, "hooks.json"))
	if err != nil || !strings.Contains(string(hooks1), "/opt/ccp-v1/ccp") {
		t.Fatalf("expected v1 binary in codex hooks.json, got %q (err=%v)", hooks1, err)
	}

	// Changing adapter binary path must invalidate codex render cache immediately.
	agyAdapterBinary = func() string { return "/opt/ccp-v2/ccp" }
	dir2, err := RenderCodexSession(paths, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if dir2 == dir1 {
		t.Fatalf("Codex render cache served stale snapshot after adapter binary changed: %s", dir2)
	}
	hooks2, err := os.ReadFile(filepath.Join(dir2, "hooks.json"))
	if err != nil || !strings.Contains(string(hooks2), "/opt/ccp-v2/ccp") {
		t.Fatalf("expected v2 binary in new snapshot hooks.json, got %q (err=%v)", hooks2, err)
	}

	// Editing hub hook must invalidate both Codex and Agy caches.
	agyDir1, err := RenderAgySession(paths, p, "")
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(paths.HubItemPath(config.HubHooks, "guard"), "hooks.json"), `{"hooks":{"PreToolUse":[{"matcher":"Write","hooks":[{"type":"command","command":"echo HOOK_V2"}]}]}}`)
	dir3, err := RenderCodexSession(paths, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if dir3 == dir2 {
		t.Fatalf("Codex render cache missed hub hook edit: %s", dir3)
	}
	raw3, err := os.ReadFile(filepath.Join(dir3, "claude-hooks.json"))
	if err != nil || !strings.Contains(string(raw3), "HOOK_V2") {
		t.Fatalf("Codex render claude-hooks.json missing HOOK_V2: %q (%v)", raw3, err)
	}
	agyDir2, err := RenderAgySession(paths, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if agyDir2 == agyDir1 {
		t.Fatalf("Agy render cache missed hub hook edit: %s", agyDir2)
	}

	// Unlinking hooks must produce a clean render without stale hooks.json / claude-hooks.json.
	if err := mgr.UnlinkHubItem("p", config.HubHooks, "guard"); err != nil {
		t.Fatal(err)
	}
	p, _ = mgr.Get("p")
	dirClean, err := RenderCodexSession(paths, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dirClean, "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("hooks.json should not exist after unlinking all hooks (err=%v)", err)
	}
}

func TestAdversarial_ConcurrentRenderCacheStress(t *testing.T) {
	paths, _, p := setupRenderCacheEnv(t)

	const workers = 16
	var wg sync.WaitGroup
	codexDirs := make([]string, workers)
	agyDirs := make([]string, workers)
	errs := make(chan error, workers*2)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cdir, err := RenderCodexSession(paths, p, "")
			if err != nil {
				errs <- err
				return
			}
			codexDirs[idx] = cdir
			if b, rerr := os.ReadFile(filepath.Join(cdir, "hooks.json")); rerr != nil || strings.Contains(string(b), ".tmp") || !strings.Contains(string(b), filepath.Join(cdir, "claude-hooks.json")) {
				errs <- os.ErrInvalid
				return
			}

			adir, err := RenderAgySession(paths, p, "")
			if err != nil {
				errs <- err
				return
			}
			agyDirs[idx] = adir
			if b, rerr := os.ReadFile(filepath.Join(adir, "config", "plugins", "ccp", "hooks.json")); rerr != nil || strings.Contains(string(b), ".tmp") {
				errs <- os.ErrInvalid
				return
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent render failed: %v", err)
	}
	for i := 1; i < workers; i++ {
		if codexDirs[i] != codexDirs[0] {
			t.Fatalf("concurrent Codex render diverged: %s vs %s", codexDirs[i], codexDirs[0])
		}
		if agyDirs[i] != agyDirs[0] {
			t.Fatalf("concurrent Agy render diverged: %s vs %s", agyDirs[i], agyDirs[0])
		}
	}
}
