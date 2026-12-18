//go:build !unix

package cmd

import (
	"os/exec"
	"time"
)

func configureHookProcessGroup(cmd *exec.Cmd) {
	cmd.WaitDelay = 200 * time.Millisecond
}
