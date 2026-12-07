//go:build !windows

package botwatcher

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestProbeFileRejectsFIFOWithoutBlocking(t *testing.T) {
	fifoPath := filepath.Join(t.TempDir(), "stream.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}

	done := make(chan Result, 1)
	go func() {
		done <- Run(context.Background(), Task{
			Kind:   "file",
			Target: fifoPath,
		})
	}()

	select {
	case res := <-done:
		if res.Error != "path_not_regular_file" {
			t.Fatalf("expected path_not_regular_file, got %+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("probeFile blocked on FIFO")
	}
}
