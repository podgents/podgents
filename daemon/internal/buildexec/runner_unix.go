//go:build !windows

package buildexec

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configureCommand isolates the build command in its own process group so context
// cancellation terminates grandchildren that inherited stdout/stderr pipes.
func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}

func trackStartedCommand(_ *exec.Cmd) func() {
	return func() {}
}
