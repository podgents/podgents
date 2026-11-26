//go:build !windows

package executor

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// Termination cadence: give the tool a grace window to wrap up (flush session, persist state, unsubscribe MCP), then force kill.
// A direct SIGKILL leaves the agent no time to write its session/output, so a rerun can only resume from an earlier state.
// The grace window is a variable, not a constant: tests shrink it to milliseconds, production keeps 3s.
var (
	processTermGrace = 3 * time.Second
	processTermPoll  = 50 * time.Millisecond
)

// processAlive reports whether the locally recorded PID is still a live process.
// Signal 0 only probes existence and does not change process state.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = process.Signal(syscall.Signal(0))
	if err == nil {
		return true
	}
	// EPERM means the process exists but belongs to another account (should not happen: this process started it).
	return errors.Is(err, syscall.EPERM)
}

// processGroupAlive reports whether the process group led by pid still has members.
// If the leader exits on SIGTERM while a child in the group (e.g. an MCP server ignoring SIGTERM) is still alive,
// checking only the leader would wrongly conclude it has finished. The group ID was pinned to the leader PID via setpgid at startup
// and is not reused after the leader exits, so probing -pid is safe.
func processGroupAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(-pid, syscall.Signal(0))
	if err == nil {
		return true
	}
	return errors.Is(err, syscall.EPERM)
}

type processInfo struct {
	pid   int
	ppid  int
	pgid  int
	token string
}

// terminateProcess makes a best effort to terminate orphaned tool processes started by this process; failures do not mask the reconciliation result.
//
// It snapshots the descendant tree before signaling so children that escape the process group
// (e.g. via setsid/setpgid) are tracked by start token even if their parent exits and they reparent to PID 1.
func terminateProcess(pid int) error {
	return terminateProcessWithToken(pid, "")
}

func terminateProcessWithToken(pid int, rootToken string) error {
	snapshot := snapshotProcessTree(pid, rootToken)
	return terminateCapturedProcessTree(pid, rootToken, snapshot)
}

func terminateCapturedProcessTree(pid int, rootToken string, initial []processInfo) error {
	if pid <= 0 {
		return nil
	}
	rootVerified := true
	if rootToken != "" {
		current, ok := processStartToken(pid)
		rootVerified = ok && current == rootToken
	}
	targets := make(map[int]processInfo, len(initial))
	for _, item := range initial {
		if item.pid > 1 && item.pid != os.Getpid() && (rootVerified || item.pid != pid) {
			targets[item.pid] = item
		}
	}
	if !rootVerified && len(targets) == 0 {
		return nil
	}
	mergeNewDescendants(targets)

	var termErr error
	if rootVerified {
		if err := signalProcessGroup(pid, syscall.SIGTERM); err != nil {
			return err
		}
	}
	for _, target := range targets {
		if rootVerified && (target.pid == pid || target.pgid == pid) {
			continue
		}
		signalVerifiedTarget(target, syscall.SIGTERM)
	}

	deadline := time.Now().Add(processTermGrace)
	for time.Now().Before(deadline) {
		mergeNewDescendants(targets)
		if (!rootVerified || !rootGroupAlive(pid, rootToken)) && !anyVerifiedTargetAlive(targets) {
			return nil
		}
		time.Sleep(processTermPoll)
	}

	mergeNewDescendants(targets)
	if rootVerified {
		termErr = signalProcessGroup(pid, syscall.SIGKILL)
	}
	for _, target := range targets {
		if rootVerified && (target.pid == pid || target.pgid == pid) {
			continue
		}
		signalVerifiedTarget(target, syscall.SIGKILL)
	}
	return termErr
}

// snapshotProcessTree captures the root process and all current descendants before termination begins.
func snapshotProcessTree(rootPID int, rootToken string) []processInfo {
	if rootPID <= 1 {
		return nil
	}
	currentRootToken, hasRootToken := processStartToken(rootPID)
	if rootToken != "" && (!hasRootToken || currentRootToken != rootToken) {
		return nil
	}
	snapshot, ok := platformProcessSnapshot()
	if !ok || len(snapshot) == 0 {
		if hasRootToken {
			return []processInfo{{pid: rootPID, pgid: rootPID, token: currentRootToken}}
		}
		return nil
	}
	return collectDescendants(snapshot, []int{rootPID}, rootPID)
}

// mergeNewDescendants discovers any newly spawned children of already-tracked live targets.
func mergeNewDescendants(targets map[int]processInfo) {
	if len(targets) == 0 {
		return
	}
	snapshot, ok := platformProcessSnapshot()
	if !ok || len(snapshot) == 0 {
		return
	}
	seeds := make([]int, 0, len(targets))
	for pid, target := range targets {
		if verifiedTargetAlive(target) {
			seeds = append(seeds, pid)
		}
	}
	if len(seeds) == 0 {
		return
	}
	for _, item := range collectDescendants(snapshot, seeds, 0) {
		if _, exists := targets[item.pid]; !exists {
			targets[item.pid] = item
		}
	}
}

func collectDescendants(snapshot []processInfo, seeds []int, rootPGID int) []processInfo {
	selfPID := os.Getpid()
	byPID := make(map[int]processInfo, len(snapshot))
	children := make(map[int][]processInfo, len(snapshot))
	for _, item := range snapshot {
		if item.pid <= 1 || item.pid == selfPID {
			continue
		}
		byPID[item.pid] = item
		if item.ppid > 1 {
			children[item.ppid] = append(children[item.ppid], item)
		}
	}

	visited := make(map[int]bool, len(seeds)+8)
	queue := make([]int, 0, len(seeds)+8)
	out := make([]processInfo, 0, len(seeds)+8)
	enqueue := func(item processInfo) {
		if item.pid <= 1 || item.pid == selfPID || visited[item.pid] {
			return
		}
		if item.token == "" {
			if token, ok := processStartToken(item.pid); ok {
				item.token = token
			}
		}
		visited[item.pid] = true
		queue = append(queue, item.pid)
		out = append(out, item)
	}

	for _, seed := range seeds {
		if item, ok := byPID[seed]; ok {
			enqueue(item)
		} else if token, ok := processStartToken(seed); ok {
			enqueue(processInfo{pid: seed, pgid: seed, token: token})
		}
	}
	if rootPGID > 1 {
		for _, item := range snapshot {
			if item.pgid == rootPGID {
				enqueue(item)
			}
		}
	}

	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, child := range children[parent] {
			enqueue(child)
		}
	}
	return out
}

func rootGroupAlive(pid int, rootToken string) bool {
	if rootToken != "" {
		current, ok := processStartToken(pid)
		return (ok && current == rootToken && processAlive(pid)) || processGroupAlive(pid)
	}
	return processAlive(pid) || processGroupAlive(pid)
}

func verifiedTargetAlive(target processInfo) bool {
	if target.pid <= 1 || target.token == "" {
		return false
	}
	current, ok := processStartToken(target.pid)
	return ok && current == target.token && processAlive(target.pid)
}

func anyVerifiedTargetAlive(targets map[int]processInfo) bool {
	for _, target := range targets {
		if verifiedTargetAlive(target) {
			return true
		}
	}
	return false
}

func signalVerifiedTarget(target processInfo, signal syscall.Signal) {
	if target.pid <= 1 || target.token == "" {
		return
	}
	current, ok := processStartToken(target.pid)
	if !ok || current != target.token {
		return
	}
	// When an escaped child leads its own process group, signal that sub-group as well.
	if target.pgid == target.pid {
		if err := syscall.Kill(-target.pgid, signal); err == nil || errors.Is(err, syscall.ESRCH) {
			return
		}
	}
	if err := syscall.Kill(target.pid, signal); err != nil && !errors.Is(err, syscall.ESRCH) {
		if process, findErr := os.FindProcess(target.pid); findErr == nil {
			_ = process.Signal(signal)
		}
	}
}

// signalProcessGroup signals the whole process group; falls back to a single process when no group -pid exists.
func signalProcessGroup(pid int, signal syscall.Signal) error {
	if err := syscall.Kill(-pid, signal); err != nil {
		if errors.Is(err, syscall.ESRCH) && !processAlive(pid) {
			return nil
		}
		process, findErr := os.FindProcess(pid)
		if findErr != nil {
			return findErr
		}
		if killErr := process.Signal(signal); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
			return killErr
		}
	}
	return nil
}
