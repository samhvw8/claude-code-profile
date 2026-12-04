package profile

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

// pi (the pi coding agent) natively loads AGENTS.md, skills/, prompts/, and
// APPEND_SYSTEM.md from <agent-dir> (PI_CODING_AGENT_DIR or ~/.pi/agent).
// Agents and rules are excluded because pi does not load them from <agent-dir>.

func piHarnessManifest(dir string) *HarnessManifest {
	return &HarnessManifest{
		Root:        dir,
		Context:     &HarnessContextSpec{Link: "AGENTS.md"},
		Skills:      &HarnessItemSpec{Mode: "link", Dir: "skills"},
		Commands:    &HarnessItemSpec{Mode: "link", Dir: "prompts"},
		OutputStyle: &HarnessStyleSpec{File: "APPEND_SYSTEM.md"},
	}
}

// PiAgentDir returns pi's user-level agent directory: PI_CODING_AGENT_DIR when
// set, else ~/.pi/agent — the same rule pi uses.
func PiAgentDir() string {
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".pi", "agent")
}

// PiOptedIn reports whether ccp has synced to pi before: either through the
// harness state file or a legacy style-carrier ledger entry.
func PiOptedIn(paths *config.Paths) bool {
	if HarnessOptedIn(paths, "pi") {
		return true
	}
	ledger, err := loadCarrierLedger(paths)
	return err == nil && ledger.follows(carrierGroupPi)
}

// PiSync mirrors the profile's AGENTS.md, skills, prompts, and output style
// into pi's agent directory via HarnessPlan, and records opt-in for following.
func PiSync(paths *config.Paths, p *Profile) (HarnessResult, error) {
	dir := PiAgentDir()
	if dir == "" {
		return HarnessResult{}, fmt.Errorf("cannot locate pi's agent directory")
	}
	plan, err := buildManifestHarnessPlan(paths, "pi", piHarnessManifest(dir), p)
	if err != nil {
		return HarnessResult{}, err
	}
	if err := validateHarnessPlan(paths, &plan, false); err != nil {
		return HarnessResult{}, err
	}
	return applyHarnessPlan(paths, "pi", p, plan)
}

// PiFollowProfile re-syncs after the active profile changed, once the user has
// opted in by running 'ccp pi sync'.
func PiFollowProfile(paths *config.Paths, p *Profile) (HarnessResult, error) {
	if !PiOptedIn(paths) {
		return HarnessResult{}, nil
	}
	return PiSync(paths, p)
}
