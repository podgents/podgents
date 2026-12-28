//go:build linux

package terminal

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// waitExitBeforeReap blocks until pid terminates without reaping it, keeping pid/pgid
// reserved in the kernel while we kill any remaining descendants in its process group.
func waitExitBeforeReap(pid int) bool {
	if pid <= 0 {
		return false
	}
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if err == nil {
			return true
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return false
	}
}
