package profile

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

func TestPiSync_MirrorsNativeDirsOnlyAndPrunes(t *testing.T) {
	paths, p, home := setupHarnessTestEnv(t)
	piDir := filepath.Join(home, ".pi", "agent")
	t.Setenv("PI_CODING_AGENT_DIR", piDir)

	res, err := PiSync(paths, p)
	if err != nil {
		t.Fatalf("PiSync: %v", err)
	}
	for _, want := range []string{"AGENTS.md", "skills/alpha", "prompts/deploy.md"} {
		if !slices.Contains(res.Linked, want) {
			t.Errorf("expected %q in Linked, got %v", want, res.Linked)
		}
		info, err := os.Lstat(filepath.Join(piDir, filepath.FromSlash(want)))
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("expected symlink at %s, err=%v", want, err)
		}
	}
	for _, excluded := range []string{"agents", "rules"} {
		if _, err := os.Lstat(filepath.Join(piDir, excluded)); !os.IsNotExist(err) {
			t.Errorf("did not expect pi dir %q to be created/linked, err=%v", excluded, err)
		}
	}
	styleBytes, err := os.ReadFile(filepath.Join(piDir, "APPEND_SYSTEM.md"))
	if err != nil || !strings.Contains(string(styleBytes), "Keep replies short.") {
		t.Errorf("APPEND_SYSTEM.md = %q (%v)", styleBytes, err)
	}
	carriers, err := OwnedStyleCarriers(paths, carrierGroupPi)
	if err != nil || len(carriers) != 1 {
		t.Errorf("OwnedStyleCarriers(carrierGroupPi) = %+v (%v)", carriers, err)
	}

	// Unlinking a skill and command prunes stale symlinks on PiFollowProfile.
	mgr := NewManager(paths)
	if err := mgr.UnlinkHubItem("dev", config.HubSkills, "alpha"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.UnlinkHubItem("dev", config.HubCommands, "deploy.md"); err != nil {
		t.Fatal(err)
	}
	p2, err := mgr.Get("dev")
	if err != nil {
		t.Fatal(err)
	}
	followRes, err := PiFollowProfile(paths, p2)
	if err != nil {
		t.Fatalf("PiFollowProfile: %v", err)
	}
	for _, pruned := range []string{"skills/alpha", "prompts/deploy.md"} {
		if !slices.Contains(followRes.Removed, pruned) {
			t.Errorf("expected %q in Removed, got %v", pruned, followRes.Removed)
		}
		if _, err := os.Lstat(filepath.Join(piDir, filepath.FromSlash(pruned))); !os.IsNotExist(err) {
			t.Errorf("expected pruned symlink %s removed, err=%v", pruned, err)
		}
	}
}

func TestPiSync_PreservesOccupiedAndFollowsDotfilesSymlink(t *testing.T) {
	paths, p, home := setupHarnessTestEnv(t)
	piDir := filepath.Join(home, ".pi", "agent")
	t.Setenv("PI_CODING_AGENT_DIR", piDir)

	// Pre-existing non-ccp skill directory matching no profile item or colliding with alpha.
	occupiedDir := filepath.Join(piDir, "skills", "alpha")
	if err := os.MkdirAll(occupiedDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(occupiedDir, "SKILL.md"), []byte("user owned"), 0644); err != nil {
		t.Fatal(err)
	}

	// Dotfiles-managed CLAUDE.md symlink inside profile pointing outside ~/.ccp.
	dotfilesDir := filepath.Join(home, ".dotfiles")
	if err := os.MkdirAll(dotfilesDir, 0755); err != nil {
		t.Fatal(err)
	}
	dotfilesClaude := filepath.Join(dotfilesDir, "CLAUDE.md")
	if err := os.WriteFile(dotfilesClaude, []byte("# Dotfiles Context\n"), 0644); err != nil {
		t.Fatal(err)
	}
	profileClaude := filepath.Join(p.Path, "CLAUDE.md")
	if err := os.Remove(profileClaude); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dotfilesClaude, profileClaude); err != nil {
		t.Fatal(err)
	}

	res, err := PiSync(paths, p)
	if err != nil {
		t.Fatalf("PiSync with dotfiles CLAUDE.md: %v", err)
	}
	if !slices.Contains(res.Occupied, "skills/alpha") {
		t.Errorf("expected skills/alpha in Occupied, got %v", res.Occupied)
	}
	if got, _ := os.ReadFile(filepath.Join(occupiedDir, "SKILL.md")); string(got) != "user owned" {
		t.Errorf("occupied skills/alpha was modified: %q", got)
	}
	if data, err := os.ReadFile(filepath.Join(piDir, "AGENTS.md")); err != nil || !strings.Contains(string(data), "Dotfiles Context") {
		t.Errorf("AGENTS.md did not resolve dotfiles symlink: %q (%v)", data, err)
	}

	// Public ValidateHarnessPlan remains strict for arbitrary exec plugin escape links.
	outsideSecret := filepath.Join(home, "secret.txt")
	os.WriteFile(outsideSecret, []byte("secret"), 0600)
	escapeLink := filepath.Join(paths.HubDir, "escape-check")
	os.Symlink(outsideSecret, escapeLink)
	strictPlan := HarnessPlan{
		APIVersion: HarnessAPIVersion,
		Root:       filepath.Join(home, ".strict-check"),
		Links:      map[string]string{"leak": escapeLink},
	}
	if err := ValidateHarnessPlan(paths, &strictPlan); err == nil {
		t.Fatal("expected ValidateHarnessPlan to remain strict on symlink escaping ~/.ccp")
	}
}

func TestPiSync_ResetLinksNoDoubleFollowAndLegacyOptIn(t *testing.T) {
	paths, p, home := setupHarnessTestEnv(t)
	piDir := filepath.Join(home, ".pi", "agent")
	t.Setenv("PI_CODING_AGENT_DIR", piDir)

	// Simulate legacy opt-in: only carrierGroupPi in style-carriers.json, no harnesses/pi.json.
	if _, err := updateCarrierLedger(paths, func(l *carrierLedger) error {
		l.Follow = append(l.Follow, carrierGroupPi)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !PiOptedIn(paths) {
		t.Fatal("expected legacy carrierGroupPi ledger entry to count as PiOptedIn")
	}

	res, err := PiFollowProfile(paths, p)
	if err != nil {
		t.Fatalf("PiFollowProfile legacy upgrade: %v", err)
	}
	if !slices.Contains(res.Linked, "skills/alpha") {
		t.Errorf("expected skills/alpha linked on legacy upgrade, got %+v", res)
	}
	if !HarnessOptedIn(paths, "pi") {
		t.Error("expected state/harnesses/pi.json to exist after PiFollowProfile")
	}

	// HarnessFollowAll skips "pi" (followHarnesses calls PiFollowProfile once).
	if all := HarnessFollowAll(paths, p); len(all) != 0 {
		t.Errorf("expected HarnessFollowAll to skip built-in pi, got %+v", all)
	}

	// HarnessManagedLinks includes pi links so 'ccp reset' cleans them up.
	managed := HarnessManagedLinks(paths)
	piLinks := managed[piDir]
	if len(piLinks) < 3 {
		t.Errorf("expected pi managed links in HarnessManagedLinks, got %+v", managed)
	}
}
