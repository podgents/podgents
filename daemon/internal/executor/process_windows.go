//go:build windows

package executor

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

// processTermWait bounds the wait for a terminated process to disappear; TerminateProcess is
// immediate, so this only covers the scheduler handing back the process object.
const processTermWait = 5 * time.Second

// processAlive reports whether the locally recorded PID is still a live process.
// The handle probe needs query access only; a recycled PID reports alive like any other process,
// which is why callers also compare the start token before acting on it.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// Access denied means the process exists but belongs to another account. This daemon only
		// tracks processes it started, so treat an unreadable process as not observable.
		return false
	}
	defer windows.CloseHandle(handle)
	// A zero-time wait reports "still running" without trusting the exit code, which can also be
	// 259 for a process that really exited.
	event, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		return false
	}
	return event == uint32(windows.WAIT_TIMEOUT)
}

// terminateProcess ends the tool process. Windows has no SIGTERM, so there is no graceful phase:
// the process is terminated and descendants are ended by the job object closed when the run ends.
// Failures for an already exited or inaccessible process are not errors, because reconciliation
// only needs the process gone.
func terminateProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return nil
		}
		return err
	}
	defer windows.CloseHandle(handle)
	if err := windows.TerminateProcess(handle, 1); err != nil && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	_, _ = windows.WaitForSingleObject(handle, uint32(processTermWait/time.Millisecond))
	return nil
}

type processInfo struct {
	pid   int
	ppid  int
	pgid  int
	token string
}

func snapshotProcessTree(rootPID int, rootToken string) []processInfo {
	return nil
}

func terminateCapturedProcessTree(pid int, rootToken string, _ []processInfo) error {
	return terminateProcessWithToken(pid, rootToken)
}

func terminateProcessWithToken(pid int, rootToken string) error {
	if pid <= 0 {
		return nil
	}
	if rootToken != "" {
		if current, ok := processStartToken(pid); !ok || current != rootToken {
			return nil
		}
	}
	return terminateProcess(pid)
}

func platformProcessCmdline(pid int) (string, bool) {
	return "", false
}
