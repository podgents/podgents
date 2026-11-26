//go:build windows

package executor

import (
	"time"

	"golang.org/x/sys/windows"
)

// platformStartToken reads the process creation time through the process handle.
// Windows never reuses a PID with the same creation time, so the pair identifies
// one process instance even after the PID is recycled.
func platformStartToken(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(handle)
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return "", false
	}
	nanos := creation.Nanoseconds()
	if nanos <= 0 {
		return "", false
	}
	seconds := uint64(nanos / int64(time.Second))
	micros := uint64((nanos % int64(time.Second)) / int64(time.Microsecond))
	return formatStartToken(pid, seconds, micros), true
}
