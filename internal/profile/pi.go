package profile

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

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

// PiSync mirrors the profile into pi's agent directory using the embedded
// harnesses/pi.toml manifest, and records opt-in for following.
func PiSync(paths *config.Paths, p *Profile) (HarnessResult, error) {
	if PiAgentDir() == "" {
		return HarnessResult{}, fmt.Errorf("cannot locate pi's agent directory")
	}
	return HarnessSyncBuiltin(paths, "pi", p)
}

// PiFollowProfile re-syncs after the active profile changed, once the user has
// opted in by running 'ccp pi sync'.
func PiFollowProfile(paths *config.Paths, p *Profile) (HarnessResult, error) {
	if !PiOptedIn(paths) {
		return HarnessResult{}, nil
	}
	return PiSync(paths, p)
}
