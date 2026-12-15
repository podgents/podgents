//go:build windows

package toolchain

import (
	"os/exec"
	"syscall"
)

// processGroupAttr sets no process group on Windows; the caller kills the process by PID.
func processGroupAttr() *syscall.SysProcAttr { return nil }

// terminateProcessGroup kills the tool process on Windows; the job object handles descendants on close.
func terminateProcessGroup(command *exec.Cmd) error {
	if command == nil || command.Process == nil {
		return nil
	}
	return command.Process.Kill()
}
