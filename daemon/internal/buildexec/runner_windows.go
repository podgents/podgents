//go:build windows

package buildexec

import (
	"os/exec"

	"github.com/podgents/podgents/daemon/internal/tools"
)

func configureCommand(_ *exec.Cmd) {}

// trackStartedCommand assigns the started process to a Windows Job Object so closing
// the handle terminates the entire process tree and releases inherited pipes.
func trackStartedCommand(cmd *exec.Cmd) func() {
	release, err := tools.TrackProcessTree(cmd)
	if err != nil || release == nil {
		return func() {}
	}
	return release
}
