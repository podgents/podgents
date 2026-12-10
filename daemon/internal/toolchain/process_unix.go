//go:build !windows

package toolchain

import (
	"os/exec"
	"syscall"
)

// processGroupAttr runs the tool in its own process group so aborting kills the
// whole group and child processes it spawned (e.g. commands run from bash) are not
// left as orphans that keep writing files.
func processGroupAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

// trackProcessTree is a no-op outside Windows: the tool already runs in its own process group,
// which termination signals as a whole, so there is no extra container to close.
func trackProcessTree(*exec.Cmd) (func(), error) { return nil, nil }

// terminateProcessGroup kills the tool's entire process group so spawned children do not survive as orphans.
func terminateProcessGroup(command *exec.Cmd) error {
	if command == nil || command.Process == nil {
		return nil
	}
	pid := command.Process.Pid
	if pid > 0 {
		if err := syscall.Kill(-pid, syscall.SIGKILL); err == nil || err == syscall.ESRCH {
			return nil
		}
	}
	return command.Process.Kill()
}
