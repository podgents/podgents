//go:build darwin

package terminal

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// waitExitBeforeReap watches pid for exit via kqueue EVFILT_PROC without reaping it,
// keeping pid/pgid reserved in the kernel while we kill any remaining descendants in its process group.
func waitExitBeforeReap(pid int) bool {
	if pid <= 0 {
		return false
	}
	kq, err := unix.Kqueue()
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(kq) }()

	change := []unix.Kevent_t{{
		Ident:  uint64(pid),
		Filter: unix.EVFILT_PROC,
		Flags:  unix.EV_ADD | unix.EV_ONESHOT,
		Fflags: unix.NOTE_EXIT,
	}}
	events := make([]unix.Kevent_t, 1)
	for {
		n, keErr := unix.Kevent(kq, change, events, nil)
		if keErr != nil {
			if errors.Is(keErr, syscall.EINTR) {
				change = nil
				continue
			}
			return false
		}
		if n > 0 {
			if events[0].Flags&unix.EV_ERROR != 0 {
				return false
			}
			return true
		}
		change = nil
	}
}
