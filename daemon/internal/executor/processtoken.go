package executor

import "fmt"

// processStartToken returns a process start identifier, used to detect reuse of the same PID.
//
// Only child processes held directly by this process are safe (the kernel will not reuse their PID before Wait);
// after a restart, reconciliation sees historical PIDs, so the start token must be compared before acting,
// otherwise an unrelated process group that happens to reuse that PID could be killed.
func processStartToken(pid int) (string, bool) {
	return platformStartToken(pid)
}

// formatStartToken unifies the token shape on both ends; returns an empty string when unreadable.
func formatStartToken(pid int, seconds uint64, micros uint64) string {
	return fmt.Sprintf("%d:%d.%06d", pid, seconds, micros)
}
