//go:build darwin

package executor

import (
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// platformStartToken reads the process start time (p_starttime from kern.proc.pid).
//
// macOS has no /proc, but p_starttime in kinfo_proc from sysctl combines with the PID as identity:
// when a PID is reused the start time always differs. Returns false when unavailable; callers treat that as unconfirmed identity.
func platformStartToken(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info == nil {
		return "", false
	}
	if int(info.Proc.P_pid) != pid {
		return "", false
	}
	start := info.Proc.P_starttime
	if start.Sec <= 0 {
		return "", false
	}
	return formatStartToken(pid, uint64(start.Sec), uint64(start.Usec)), true
}

// platformProcessSnapshot lists active processes with their parent, group, and start token.
func platformProcessSnapshot() ([]processInfo, bool) {
	list, err := unix.SysctlKinfoProcSlice("kern.proc.all", 0)
	if err != nil {
		return nil, false
	}
	out := make([]processInfo, 0, len(list))
	for _, item := range list {
		pid := int(item.Proc.P_pid)
		if pid <= 0 {
			continue
		}
		start := item.Proc.P_starttime
		var token string
		if start.Sec > 0 {
			token = formatStartToken(pid, uint64(start.Sec), uint64(start.Usec))
		}
		out = append(out, processInfo{
			pid:   pid,
			ppid:  int(item.Eproc.Ppid),
			pgid:  int(item.Eproc.Pgid),
			token: token,
		})
	}
	return out, true
}

// platformProcessCmdline returns the full command line for a running PID to verify ownership.
func platformProcessCmdline(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if err != nil {
		return "", false
	}
	cmd := strings.TrimSpace(string(out))
	if cmd == "" {
		return "", false
	}
	return cmd, true
}
