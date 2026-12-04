package profile

import (
	"fmt"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

// PiAgentDir returns pi's user-level agent directory: PI_CODING_AGENT_DIR when
// set, else ~/.pi/agent — the same rule pi uses.
func PiAgentDir() string {
	dir, err := ExpandHarnessPath("${env:PI_CODING_AGENT_DIR:-~/.pi/agent}")
	if err != nil {
		return ""
	}
	return dir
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
	res, err := HarnessSyncBuiltin(paths, "pi", p)
	if err != nil {
		return res, err
	}
	if err := clearCarrierFollow(paths, carrierGroupPi); err != nil {
		return res, err
	}
	return res, nil
}

// PiRemove removes ccp-owned files, links, output-style carriers, state, and
// legacy follow opt-in for pi.
func PiRemove(paths *config.Paths) (HarnessResult, error) {
	res, err := harnessRemoveByID(paths, "pi")
	if err != nil {
		return res, err
	}
	if err := clearCarrierFollow(paths, carrierGroupPi); err != nil {
		return res, err
	}
	return res, nil
}

// PiFollowProfile re-syncs after the active profile changed, once the user has
// opted in by running 'ccp pi sync'.
func PiFollowProfile(paths *config.Paths, p *Profile) (HarnessResult, error) {
	if !PiOptedIn(paths) {
		return HarnessResult{}, nil
	}
	return PiSync(paths, p)
}
