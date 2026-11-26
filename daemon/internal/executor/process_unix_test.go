//go:build !windows

package executor

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestTerminateProcessPrefersGracefulStop covers graceful-first behavior: when SIGTERM
// makes the process exit, it should not wait out the grace window or escalate to SIGKILL.
func TestTerminateProcessPrefersGracefulStop(t *testing.T) {
	restoreProcessTiming(t, 2*time.Second, 10*time.Millisecond)

	command := exec.Command("sleep", "30")
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	pid := command.Process.Pid
	waited := make(chan error, 1)
	go func() { waited <- command.Wait() }()

	start := time.Now()
	if err := terminateProcess(pid); err != nil {
		t.Fatalf("terminate: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("graceful stop took %s, want well under the grace window", elapsed)
	}
	select {
	case <-waited:
	case <-time.After(3 * time.Second):
		t.Fatal("process did not exit after terminate")
	}
	if processAlive(pid) {
		t.Fatalf("pid %d still alive", pid)
	}
}

// TestTerminateProcessEscalatesWhenSignalIgnored covers the forced-kill path after the grace period.
func TestTerminateProcessEscalatesWhenSignalIgnored(t *testing.T) {
	restoreProcessTiming(t, 120*time.Millisecond, 10*time.Millisecond)

	// Shell that ignores SIGTERM: only SIGKILL can make it exit.
	command := exec.Command("sh", "-c", `trap "" TERM; while :; do sleep 1; done`)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	pid := command.Process.Pid
	waited := make(chan error, 1)
	go func() { waited <- command.Wait() }()
	// Wait until the script ignores SIGTERM; otherwise this tests the default action, not escalation.
	time.Sleep(300 * time.Millisecond)

	start := time.Now()
	if err := terminateProcess(pid); err != nil {
		t.Fatalf("terminate: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 120*time.Millisecond {
		t.Fatalf("terminate returned in %s, want it to wait out the grace window", elapsed)
	}
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("process survived SIGKILL escalation")
	}
}

// TestProcessStartTokenDistinguishesProcesses covers identity: the same process yields a stable value,
// different processes yield different values; this is the sole criterion for whether a historical PID was reused.
func TestProcessStartTokenDistinguishesProcesses(t *testing.T) {
	first := exec.Command("sleep", "30")
	if err := first.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = first.Process.Kill(); _ = first.Wait() }()
	second := exec.Command("sleep", "30")
	if err := second.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = second.Process.Kill(); _ = second.Wait() }()

	token, ok := processStartToken(first.Process.Pid)
	if !ok || token == "" {
		t.Skip("platform does not expose a process start token")
	}
	again, ok := processStartToken(first.Process.Pid)
	if !ok || again != token {
		t.Fatalf("token not stable: %q then %q", token, again)
	}
	other, ok := processStartToken(second.Process.Pid)
	if !ok {
		t.Fatalf("second token unavailable")
	}
	if other == token {
		t.Fatalf("two live processes share token %q", token)
	}
	record := AttemptRecord{PID: first.Process.Pid, PIDToken: token}
	if !canTerminateRecordedAttempt(record) {
		t.Fatal("matching token must allow termination")
	}
	record.PIDToken = other
	if canTerminateRecordedAttempt(record) {
		t.Fatal("mismatched token must refuse termination")
	}
	record.PIDToken = ""
	if canTerminateRecordedAttempt(record) {
		t.Fatal("missing token (legacy ledger) must refuse termination")
	}
}

func restoreProcessTiming(t *testing.T, grace, poll time.Duration) {
	t.Helper()
	previousGrace, previousPoll := processTermGrace, processTermPoll
	processTermGrace, processTermPoll = grace, poll
	t.Cleanup(func() { processTermGrace, processTermPoll = previousGrace, previousPoll })
}

// TestTerminateProcessKillsGroupMembersLeftByLeader covers when the leader exits first and same-group
// children ignore SIGTERM: tracking only the leader returns early when it exits, leaving children that
// ignore SIGTERM (such as MCP servers) as orphans; the group must be cleaned unconditionally after the grace period.
func TestTerminateProcessKillsGroupMembersLeftByLeader(t *testing.T) {
	restoreProcessTiming(t, 150*time.Millisecond, 10*time.Millisecond)

	// Leader exits on SIGTERM; the child it spawns ignores SIGTERM and only SIGKILL can remove it.
	command := exec.Command("sh", "-c", `trap 'exit 0' TERM; ( trap '' TERM; exec sleep 30 ) & echo $!; wait`)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := command.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	pid := command.Process.Pid
	waited := make(chan error, 1)
	go func() { waited <- command.Wait() }()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read child pid: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("parse child pid %q: %v", line, err)
	}
	// Wait until the child truly ignores SIGTERM; otherwise this tests the default action, not the leftover path.
	time.Sleep(300 * time.Millisecond)

	if err := terminateProcess(pid); err != nil {
		t.Fatalf("terminate: %v", err)
	}
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("leader survived terminate")
	}
	// After SIGKILL, group children may briefly appear as zombies (reaped by init); allow time for them to disappear.
	deadline := time.Now().Add(3 * time.Second)
	for processAlive(childPID) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if processAlive(childPID) {
		_ = syscall.Kill(childPID, syscall.SIGKILL)
		t.Fatalf("child pid %d in group survived terminate", childPID)
	}
}

// TestProcessTreeHelper acts as a spawned parent or session-escaped child process for tree cleanup tests.
func TestProcessTreeHelper(t *testing.T) {
	role := os.Getenv("PODGENTS_PROCESS_HELPER_ROLE")
	if role == "" {
		return
	}
	switch role {
	case "escaped-child":
		if os.Getenv("PODGENTS_HELPER_IGNORE_TERM") == "1" {
			signal.Ignore(syscall.SIGTERM)
		}
		for {
			time.Sleep(time.Second)
		}
	case "parent":
		if os.Getenv("PODGENTS_HELPER_PARENT_EXIT_ON_TERM") == "1" {
			ch := make(chan os.Signal, 1)
			signal.Notify(ch, syscall.SIGTERM)
			go func() {
				<-ch
				os.Exit(0)
			}()
		} else if os.Getenv("PODGENTS_HELPER_PARENT_IGNORE_TERM") == "1" {
			signal.Ignore(syscall.SIGTERM)
		}
		child := exec.Command(os.Args[0], "-test.run=^TestProcessTreeHelper$")
		child.Env = append(os.Environ(), "PODGENTS_PROCESS_HELPER_ROLE=escaped-child")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		fmt.Println(child.Process.Pid)
		for {
			time.Sleep(time.Second)
		}
	}
}

// TestTerminateProcessKillsEscapedSessionChildren verifies descendants that call setsid()
// are tracked before termination and cleaned up even if the parent exits immediately or ignores SIGTERM.
func TestTerminateProcessKillsEscapedSessionChildren(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
	}{
		{
			name: "parent_exits_on_sigterm_child_ignores_sigterm",
			env: []string{
				"PODGENTS_PROCESS_HELPER_ROLE=parent",
				"PODGENTS_HELPER_PARENT_EXIT_ON_TERM=1",
				"PODGENTS_HELPER_IGNORE_TERM=1",
			},
		},
		{
			name: "both_ignore_sigterm_require_sigkill",
			env: []string{
				"PODGENTS_PROCESS_HELPER_ROLE=parent",
				"PODGENTS_HELPER_PARENT_IGNORE_TERM=1",
				"PODGENTS_HELPER_IGNORE_TERM=1",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			restoreProcessTiming(t, 150*time.Millisecond, 10*time.Millisecond)
			command := exec.Command(os.Args[0], "-test.run=^TestProcessTreeHelper$")
			command.Env = append(os.Environ(), tc.env...)
			command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			stdout, err := command.StdoutPipe()
			if err != nil {
				t.Fatalf("stdout pipe: %v", err)
			}
			if err := command.Start(); err != nil {
				t.Fatalf("start: %v", err)
			}
			pid := command.Process.Pid
			waited := make(chan error, 1)
			go func() { waited <- command.Wait() }()

			line, err := bufio.NewReader(stdout).ReadString('\n')
			if err != nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
				t.Fatalf("read child pid: %v", err)
			}
			childPID, err := strconv.Atoi(strings.TrimSpace(line))
			if err != nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
				t.Fatalf("parse child pid %q: %v", line, err)
			}
			t.Cleanup(func() {
				_ = syscall.Kill(childPID, syscall.SIGKILL)
				_ = syscall.Kill(pid, syscall.SIGKILL)
			})
			// Let the child install its SIGTERM ignore handler before signaling.
			time.Sleep(150 * time.Millisecond)

			if err := terminateProcess(pid); err != nil {
				t.Fatalf("terminate: %v", err)
			}
			select {
			case <-waited:
			case <-time.After(5 * time.Second):
				t.Fatal("parent survived terminate")
			}
			deadline := time.Now().Add(3 * time.Second)
			for processAlive(childPID) && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if processAlive(childPID) {
				t.Fatalf("escaped session child pid %d survived terminate", childPID)
			}
		})
	}
}

// TestTerminateCapturedProcessTreeSkipsReusedPIDToken verifies mismatched start tokens are never signaled.
func TestTerminateCapturedProcessTreeSkipsReusedPIDToken(t *testing.T) {
	restoreProcessTiming(t, 50*time.Millisecond, 10*time.Millisecond)
	victim := exec.Command("sleep", "30")
	if err := victim.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = victim.Process.Kill(); _ = victim.Wait() }()

	fakeTarget := processInfo{
		pid:   victim.Process.Pid,
		pgid:  victim.Process.Pid,
		token: fmt.Sprintf("%d:9999999999.000000", victim.Process.Pid),
	}
	signalVerifiedTarget(fakeTarget, syscall.SIGKILL)
	time.Sleep(50 * time.Millisecond)
	if !processAlive(victim.Process.Pid) {
		t.Fatal("process with mismatched pid_token must not be killed")
	}
}

// TestTerminateCapturedProcessTreeCleansChildrenWhenRootAlreadyExited verifies captured children
// are still terminated even when the root PID exited before termination and fails root token check.
func TestTerminateCapturedProcessTreeCleansChildrenWhenRootAlreadyExited(t *testing.T) {
	restoreProcessTiming(t, 120*time.Millisecond, 10*time.Millisecond)
	escaped := exec.Command("sh", "-c", `trap "" TERM; while :; do sleep 1; done`)
	escaped.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := escaped.Start(); err != nil {
		t.Fatalf("start escaped: %v", err)
	}
	escapedPID := escaped.Process.Pid
	escapedDone := make(chan error, 1)
	go func() { escapedDone <- escaped.Wait() }()
	t.Cleanup(func() {
		if escaped.Process != nil {
			_ = escaped.Process.Kill()
		}
	})
	token, ok := processStartToken(escapedPID)
	if !ok {
		t.Skip("platform does not expose a process start token")
	}
	// Let the child install its SIGTERM ignore handler.
	time.Sleep(150 * time.Millisecond)

	// Root PID 999999 does not exist (simulating a root that exited after CloseInput),
	// yet the already-captured child with a valid token must still be killed.
	if err := terminateCapturedProcessTree(999999, "999999:1.000000", []processInfo{
		{pid: escapedPID, pgid: escapedPID, token: token},
	}); err != nil {
		t.Fatalf("terminateCapturedProcessTree: %v", err)
	}
	select {
	case <-escapedDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("captured child pid %d survived after root exited", escapedPID)
	}
}

