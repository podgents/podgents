//go:build !windows

package tools

import (
	"os/exec"
	"syscall"
	"time"
)

// configureShellProbe starts the shell probe in its own session (no controlling terminal, new
// process group) so interactive rc files cannot block on SIGTTIN/SIGTTOU and a timeout cleanly
// terminates any hanging child processes.
func configureShellProbe(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 200 * time.Millisecond
}
