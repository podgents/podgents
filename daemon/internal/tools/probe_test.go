package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestRPCProbeHelper emulates a launcher, a long-lived RPC child, and a noisy CLI.
func TestRPCProbeHelper(t *testing.T) {
	switch os.Getenv("PODGENTS_PROBE_TEST_ROLE") {
	case "launcher":
		// Wait for the probe to be attached to its job before starting the child.
		var request string
		if _, err := fmt.Scanln(&request); err != nil {
			t.Fatal(err)
		}
		child := exec.Command(os.Args[0], "-test.run=^TestRPCProbeHelper$")
		child.Env = append(os.Environ(), "PODGENTS_PROBE_TEST_ROLE=child")
		child.Stdout = os.Stdout
		if err := child.Run(); err != nil {
			t.Fatal(err)
		}
	case "child":
		fmt.Printf(`{"id":"ready","pid":%d}`+"\n", os.Getpid())
		time.Sleep(10 * time.Second)
	case "noise":
		line := strings.Repeat("x", 64<<10)
		for range 130 {
			fmt.Println(line)
		}
		fmt.Println(`{"id":"ready"}`)
	}
}

func TestRPCProbeBoundsTotalOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	out, err := runRPCProbe(ctx, os.Args[0], []string{"-test.run=^TestRPCProbeHelper$"}, nil,
		[]string{"ready"}, []string{"PODGENTS_PROBE_TEST_ROLE=noise"})
	if err == nil || !strings.Contains(err.Error(), "exceeded") || out != "" {
		t.Fatalf("unexpected probe result: %d bytes, err=%v", len(out), err)
	}
}
