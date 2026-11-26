//go:build !windows

package terminal

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

// TestRunSessionStreamsOutputAndExitCode runs a real shell and verifies that output reaches the
// control plane and the exit status is reported (not invented).
func TestRunSessionStreamsOutputAndExitCode(t *testing.T) {
	fake := newFakeClient(controlplane.ShellSession{
		ID: "s-1", Target: "machine", Command: "printf hello",
	})
	worker := New(fake, Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	worker.runSession(context.Background(), fake.session)
	if code := fake.exitStatus(); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if output := fake.output(); output != "hello" {
		t.Fatalf("output = %q", output)
	}
}

func TestRunSessionReportsNonZeroExit(t *testing.T) {
	fake := newFakeClient(controlplane.ShellSession{ID: "s-2", Target: "machine", Command: "exit 3"})
	worker := New(fake, Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	worker.runSession(context.Background(), fake.session)
	if code := fake.exitStatus(); code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}
}

func TestRunSessionAppliesInputAndEOF(t *testing.T) {
	fake := newFakeClient(controlplane.ShellSession{ID: "s-3", Target: "machine", Command: "read line; printf '%s' \"$line\""})
	fake.inputs = [][]controlplane.ShellFrame{
		{{Stream: "stdin", Payload: []byte("hi\n")}},
		{{Stream: "eof"}},
	}
	worker := New(fake, Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	worker.runSession(context.Background(), fake.session)
	if output := fake.output(); output != "hi" {
		t.Fatalf("output = %q", output)
	}
}

func TestRunSessionUsesPTY(t *testing.T) {
	fake := newFakeClient(controlplane.ShellSession{ID: "s-4", Target: "machine", Command: "printf pty", TTY: true, Cols: 100, Rows: 30})
	worker := New(fake, Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	worker.runSession(context.Background(), fake.session)
	if output := fake.output(); output != "pty" {
		t.Fatalf("output = %q", output)
	}
}

func TestPodLaunchUsesKubectlAndRemovesKubeconfig(t *testing.T) {
	dataDir := t.TempDir()
	binDir := t.TempDir()
	kubectl := filepath.Join(binDir, "kubectl")
	script := "#!/bin/sh\necho \"args:$@\"\necho \"kubeconfig:$KUBECONFIG\"\necho \"token:$(grep -c exec-token \"$KUBECONFIG\")\"\n"
	if err := os.WriteFile(kubectl, []byte(script), 0o700); err != nil {
		t.Fatalf("write kubectl: %v", err)
	}
	fake := newFakeClient(controlplane.ShellSession{
		ID: "s-5", Target: "pod",
		Kube: &controlplane.ShellKube{
			APIServer: "https://kube.example.test:6443", CAPEM: "ca-pem", Token: "exec-token",
			Namespace: "apps", Pod: "api", Container: "web",
		},
	})
	worker := New(fake, Options{
		DataDir: dataDir, KubectlPath: kubectl,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	worker.runSession(context.Background(), fake.session)
	output := fake.output()
	for _, expected := range []string{"exec -n apps api -c web", "-- sh -lc", "kubeconfig:", "token:1"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("output %q does not contain %q", output, expected)
		}
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatalf("read data dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("temporary kubeconfig directory was not removed: %v", entries)
	}
}

type fakeClient struct {
	mu       sync.Mutex
	session  controlplane.ShellSession
	frames   []controlplane.ShellFrame
	inputs   [][]controlplane.ShellFrame
	exitCode int
	exited   bool
}

func newFakeClient(session controlplane.ShellSession) *fakeClient {
	return &fakeClient{session: session}
}

func (f *fakeClient) ClaimShell(context.Context, time.Duration) (*controlplane.ShellSession, error) {
	return nil, nil
}

func (f *fakeClient) ShellInput(ctx context.Context, _ string, _ int64, _ time.Duration) (controlplane.ShellInput, error) {
	f.mu.Lock()
	if len(f.inputs) > 0 {
		frames := f.inputs[0]
		f.inputs = f.inputs[1:]
		f.mu.Unlock()
		return controlplane.ShellInput{Frames: frames, State: "claimed"}, nil
	}
	f.mu.Unlock()
	select {
	case <-ctx.Done():
		return controlplane.ShellInput{State: "closed"}, nil
	case <-time.After(30 * time.Millisecond):
		return controlplane.ShellInput{State: "claimed"}, nil
	}
}

func (f *fakeClient) PostShellOutput(_ context.Context, _ string, frames []controlplane.ShellFrame) (controlplane.ShellOutputAck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.frames = append(f.frames, frames...)
	return controlplane.ShellOutputAck{Accepted: true, State: "claimed"}, nil
}

func (f *fakeClient) PostShellExit(_ context.Context, _ string, exitCode int, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.exitCode = exitCode
	f.exited = true
	return nil
}

func (f *fakeClient) output() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var builder strings.Builder
	for _, frame := range f.frames {
		builder.Write(frame.Payload)
	}
	return builder.String()
}

func (f *fakeClient) exitStatus() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.exitCode
}
