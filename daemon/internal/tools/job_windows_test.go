//go:build windows

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func assertProbeChildExited(t *testing.T, pid uint32) {
	t.Helper()
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return // Already exited and reaped.
	}
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	if event, err := windows.WaitForSingleObject(handle, 1000); err != nil || event != windows.WAIT_OBJECT_0 {
		t.Fatalf("probe left child %d running: event=%v, err=%v", pid, event, err)
	}
}

func TestOneShotProbeReleasesWindowsLauncherChild(t *testing.T) {
	for _, role := range []string{"exit", "hang"} {
		t.Run(role, func(t *testing.T) {
			assertProbeChildExited(t, uint32(runLauncherProbe(t, role)))
		})
	}
}

func TestRPCProbeReleasesWindowsLauncherChild(t *testing.T) {
	for _, id := range []string{"ready", "timeout"} {
		t.Run(id, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			out, err := runRPCProbe(ctx, os.Args[0], []string{probeTestArg},
				[]string{"start"}, []string{id}, []string{"PODGENTS_PROBE_TEST_ROLE=launcher"})
			var reply struct{ PID uint32 }
			if (err != nil) != (id == "timeout") || json.Unmarshal([]byte(out), &reply) != nil || reply.PID == 0 {
				t.Fatalf("probe output = %q, err = %v", out, err)
			}
			assertProbeChildExited(t, reply.PID)
		})
	}
}
