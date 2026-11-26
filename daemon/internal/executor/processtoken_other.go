//go:build !windows && !linux && !darwin

package executor

// platformStartToken reports unavailable on platforms that expose no process
// start time, so callers refuse to kill by historical PID: an orphan process
// is preferred over killing an unrelated process group.
func platformStartToken(pid int) (string, bool) {
	return "", false
}

func platformProcessSnapshot() ([]processInfo, bool) {
	return nil, false
}

func platformProcessCmdline(pid int) (string, bool) {
	return "", false
}
