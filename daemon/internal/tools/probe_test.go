package tools

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const probeTestArg = "-test.run=^TestProbeHelper$"

// TestProbeHelper emulates a launcher, a long-lived child, and a noisy CLI.
func TestProbeHelper(t *testing.T) {
	switch os.Getenv("PODGENTS_PROBE_TEST_ROLE") {
	case "launcher":
		// Wait for the probe to be attached to its job before starting the child.
		var request string
		if _, err := fmt.Scanln(&request); err != nil {
			t.Fatal(err)
		}
		child := exec.Command(os.Args[0], probeTestArg)
		child.Env = append(os.Environ(), "PODGENTS_PROBE_TEST_ROLE=child")
		child.Stdout = os.Stdout
		if err := child.Run(); err != nil {
			t.Fatal(err)
		}
	case "child":
		fmt.Printf(`{"id":"ready","pid":%d}`+"\n", os.Getpid())
		time.Sleep(10 * time.Second)
	case "exit", "hang":
		child := exec.Command(os.Args[0], probeTestArg)
		child.Env = append(os.Environ(), "PODGENTS_PROBE_TEST_ROLE=hold-pipe")
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(os.Stderr, "child=%d\n", child.Process.Pid)
		if os.Getenv("PODGENTS_PROBE_TEST_ROLE") == "hang" {
			_ = child.Wait()
		}
	case "hold-pipe":
		// On platforms without jobs the test removes this directory to release the pipe.
		for range 200 {
			if _, err := os.Stat(os.Getenv("PODGENTS_PROBE_TEST_DIR")); err != nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	case "noise":
		line := strings.Repeat("x", 64<<10)
		for range 130 {
			fmt.Println(line)
		}
		fmt.Println(`{"id":"ready"}`)
	case "sequential-acp":
		// Emulates an ACP server (like coder/acp-go-sdk) that dispatches incoming requests
		// concurrently and rejects session/new if it arrives before initialize completes.
		var inited atomic.Bool
		scanner := bufio.NewScanner(os.Stdin)
		done := make(chan struct{})
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.Contains(line, `"method":"initialize"`):
				go func() {
					time.Sleep(120 * time.Millisecond)
					inited.Store(true)
					fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`)
				}()
			case strings.Contains(line, `"method":"session/new"`):
				if !inited.Load() {
					fmt.Println(`{"jsonrpc":"2.0","id":2,"error":{"code":-32002,"message":"not initialized"}}`)
				} else {
					fmt.Println(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s1"}}`)
				}
				close(done)
			}
		}
		<-done
	}
}

func TestOneShotProbeBoundsTotalOutput(t *testing.T) {
	d := New(nil, nil, 10*time.Second)
	d.Env = []string{"PODGENTS_PROBE_TEST_ROLE=noise"}
	out, err := d.runWithTimeout(t.Context(), os.Args[0], probeTestArg)
	if err == nil || !strings.Contains(err.Error(), "exceeded") || out != "" {
		t.Fatalf("unexpected probe result: %d bytes, err=%v", len(out), err)
	}
}

func runLauncherProbe(t *testing.T, role string) int {
	t.Helper()
	d := New(nil, nil, 3*time.Second)
	d.Env = []string{"PODGENTS_PROBE_TEST_ROLE=" + role, "PODGENTS_PROBE_TEST_DIR=" + t.TempDir()}
	start := time.Now()
	out, err := d.runWithTimeout(t.Context(), os.Args[0], probeTestArg)
	if err == nil || (role == "exit" && !errors.Is(err, exec.ErrWaitDelay)) || time.Since(start) > 6*time.Second {
		t.Fatalf("launcher %q: waited %v, err=%v, output=%q", role, time.Since(start), err, out)
	}
	line, _, _ := strings.Cut(out, "\n")
	pid, err := strconv.Atoi(strings.TrimPrefix(line, "child="))
	if err != nil || pid <= 0 {
		t.Fatalf("missing child PID on stderr: %q", out)
	}
	return pid
}

func TestOneShotProbeBoundsInheritedPipeWait(t *testing.T) {
	runLauncherProbe(t, "exit")
}

func TestRPCProbeBoundsTotalOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	out, err := runRPCProbe(ctx, os.Args[0], []string{probeTestArg}, nil,
		[]string{"ready"}, []string{"PODGENTS_PROBE_TEST_ROLE=noise"})
	if err == nil || !strings.Contains(err.Error(), "exceeded") || out != "" {
		t.Fatalf("unexpected probe result: %d bytes, err=%v", len(out), err)
	}
}

func TestRPCProbeWaitsForInitBeforeSessionNew(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	reqs := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}`,
		`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/tmp","mcpServers":[]}}`,
	}
	out, err := runRPCProbe(ctx, os.Args[0], []string{probeTestArg}, reqs,
		[]string{"1", "2"}, []string{"PODGENTS_PROBE_TEST_ROLE=sequential-acp"})
	if err != nil {
		t.Fatalf("runRPCProbe() error = %v, output = %q", err, out)
	}
	if !strings.Contains(out, `"sessionId":"s1"`) {
		t.Fatalf("expected session/new to succeed after delayed initialize, got %q", out)
	}
}
