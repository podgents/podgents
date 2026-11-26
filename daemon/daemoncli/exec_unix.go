//go:build !windows

package daemoncli

import "syscall"

// replaceProcess hands the current process over to the selected daemon binary, keeping the PID
// (and therefore the service manager's control channel) intact across an upgrade.
func replaceProcess(path string, args, env []string) error {
	return syscall.Exec(path, args, env)
}
