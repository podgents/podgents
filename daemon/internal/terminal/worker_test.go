//go:build !windows

package terminal

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/draingate"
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

func TestRunSessionCancelDoesNotDeadlockOnFullOutputBuffer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Produce >2 MiB so the 64-slot output channel fills while PostShellOutput blocks on ctx.
	fake := newFakeClient(controlplane.ShellSession{
		ID:      "s-flood",
		Target:  "machine",
		Command: "yes 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef | head -c 2500000",
	})
	firstPost := make(chan struct{})
	var firstOnce sync.Once
	fake.postOutputHook = func(postCtx context.Context, _ []controlplane.ShellFrame) (controlplane.ShellOutputAck, error) {
		firstOnce.Do(func() { close(firstPost) })
		<-postCtx.Done()
		return controlplane.ShellOutputAck{}, postCtx.Err()
	}

	worker := New(fake, Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.runSession(ctx, fake.session)
	}()

	select {
	case <-firstPost:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first output batch")
	}
	// Give pumpOutput time to fill the 64-frame channel before canceling ctx.
	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("runSession deadlocked after ctx cancel with full output buffer")
	}
}

func TestRunSessionProtectsActiveTerminalWithDrainGate(t *testing.T) {
	gate := draingate.New()
	started := make(chan struct{})
	var startOnce sync.Once

	fake := newFakeClient(controlplane.ShellSession{
		ID:      "s-gate",
		Target:  "machine",
		Command: "printf ready; read line",
	})
	fake.postOutputHook = func(_ context.Context, frames []controlplane.ShellFrame) (controlplane.ShellOutputAck, error) {
		for _, f := range frames {
			if strings.Contains(string(f.Payload), "ready") {
				startOnce.Do(func() { close(started) })
			}
		}
		return controlplane.ShellOutputAck{Accepted: true, State: "claimed"}, nil
	}

	worker := New(fake, Options{
		DataDir: t.TempDir(),
		Gate:    gate,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.runSession(context.Background(), fake.session)
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for terminal session to start")
	}

	// Pausing the drain gate must not mark the daemon idle while a terminal is active.
	gate.Pause()
	if gate.Active() != 1 || gate.Idle() {
		t.Fatalf("gate active=%d idle=%v, want active=1 idle=false", gate.Active(), gate.Idle())
	}

	// Reject new sessions while draining without starting a shell.
	rejected := newFakeClient(controlplane.ShellSession{ID: "s-reject", Target: "machine", Command: "printf nope"})
	workerRejected := New(rejected, Options{
		DataDir: t.TempDir(),
		Gate:    gate,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	workerRejected.runSession(context.Background(), rejected.session)
	if rejected.errorCode != "daemon_draining" {
		t.Fatalf("draining session errorCode = %q, want daemon_draining", rejected.errorCode)
	}

	// Let the running terminal exit and verify the gate becomes idle.
	fake.mu.Lock()
	fake.inputs = append(fake.inputs, []controlplane.ShellFrame{{Stream: "stdin", Payload: []byte("bye\n")}})
	fake.mu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("active terminal did not finish")
	}
	if !gate.Idle() || gate.Active() != 0 {
		t.Fatalf("gate active=%d idle=%v after exit, want active=0 idle=true", gate.Active(), gate.Idle())
	}
}

func TestTerminateSkipsSignalingAfterMarkExited(t *testing.T) {
	fake := newFakeClient(controlplane.ShellSession{ID: "s-reaped", Target: "machine", Command: "true"})
	worker := New(fake, Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	launch, err := worker.buildLaunch(fake.session)
	if err != nil {
		t.Fatalf("buildLaunch: %v", err)
	}
	defer launch.cleanup()
	proc, err := startProcess(launch.command, false, 80, 24, launch.env)
	if err != nil {
		t.Fatalf("startProcess: %v", err)
	}
	defer proc.close()
	if err := proc.command.Wait(); err != nil {
		t.Fatalf("wait: %v", err)
	}
	proc.markExited()
	// Calling terminate after reaping must be a safe no-op.
	proc.terminate()
	proc.terminate()
}

func TestRunSessionReapsDescendantHoldingPipeAndPTYAfterParentExits(t *testing.T) {
	cases := []struct {
		name    string
		tty     bool
		command string
		wantOut string
	}{
		{
			name:    "pipe-descendant",
			tty:     false,
			command: "printf pipe-done; sleep 30 & exit 0",
			wantOut: "pipe-done",
		},
		{
			name:    "pty-descendant-ignores-term-hup",
			tty:     true,
			command: `printf pty-done; (trap "" TERM HUP; sleep 30) & exit 0`,
			wantOut: "pty-done",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gate := draingate.New()
			fake := newFakeClient(controlplane.ShellSession{
				ID:      "s-" + tc.name,
				Target:  "machine",
				Command: tc.command,
				TTY:     tc.tty,
				Cols:    80,
				Rows:    24,
			})
			worker := New(fake, Options{
				DataDir: t.TempDir(),
				Gate:    gate,
				Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			})

			start := time.Now()
			done := make(chan struct{})
			go func() {
				defer close(done)
				worker.runSession(context.Background(), fake.session)
			}()

			select {
			case <-done:
			case <-time.After(4 * time.Second):
				t.Fatalf("%s: runSession hung waiting on descendant holding output fd", tc.name)
			}
			if elapsed := time.Since(start); elapsed > 3*time.Second {
				t.Fatalf("%s: took too long (%s)", tc.name, elapsed)
			}
			if !strings.Contains(fake.output(), tc.wantOut) {
				t.Fatalf("%s: output = %q, want %q", tc.name, fake.output(), tc.wantOut)
			}
			if code := fake.exitStatus(); code != 0 {
				t.Fatalf("%s: exit code = %d, want 0", tc.name, code)
			}
			if gate.Active() != 0 {
				t.Fatalf("%s: gate active = %d, want 0", tc.name, gate.Active())
			}
		})
	}
}

func TestRunSessionDeliversTailFramesAfterSlowUploadRetriesRecover(t *testing.T) {
	// Produce >1.5 MiB with a distinct tail marker so the 64-slot outputs channel fills while
	// PostShellOutput experiences transient failures lasting longer than the read stall timeout.
	fake := newFakeClient(controlplane.ShellSession{
		ID:      "s-slow-retry",
		Target:  "machine",
		Command: "yes 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef | head -c 1500000; printf TAIL_MARKER_OK",
	})
	var attempts int
	var mu sync.Mutex
	fake.postOutputHook = func(_ context.Context, frames []controlplane.ShellFrame) (controlplane.ShellOutputAck, error) {
		mu.Lock()
		attempts++
		call := attempts
		mu.Unlock()
		if call <= 3 {
			// 3 retries * 500ms sleep = ~1.5s (> outputReadStallLimit + outputDrainHardLimit).
			return controlplane.ShellOutputAck{}, io.ErrUnexpectedEOF
		}
		fake.mu.Lock()
		fake.frames = append(fake.frames, frames...)
		fake.mu.Unlock()
		return controlplane.ShellOutputAck{Accepted: true, State: "claimed"}, nil
	}
	fake.skipDefaultFrameRecord = true

	worker := New(fake, Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	worker.runSession(context.Background(), fake.session)

	if code := fake.exitStatus(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.HasSuffix(fake.output(), "TAIL_MARKER_OK") {
		out := fake.output()
		tail := out
		if len(tail) > 64 {
			tail = tail[len(tail)-64:]
		}
		t.Fatalf("tail frame lost during slow upload recovery: len=%d tail=%q", len(out), tail)
	}
}

// TestHelperChattySetsidChild is a test-only helper process that detaches into a new session
// (escaping the shell's process group) and writes to inherited stdout every 100ms.
func TestHelperChattySetsidChild(t *testing.T) {
	if os.Getenv("PODGENTS_TEST_CHATTY_SETSID_MODE") == "" {
		return
	}
	pidFile := os.Getenv("PODGENTS_TEST_CHATTY_PID_FILE")
	if os.Getenv("PODGENTS_TEST_CHATTY_SETSID_MODE") == "spawn" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperChattySetsidChild$")
		cmd.Env = append(os.Environ(), "PODGENTS_TEST_CHATTY_SETSID_MODE=child")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			os.Exit(2)
		}
		_ = os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
		_, _ = os.Stdout.WriteString("parent-ready\n")
		os.Exit(0)
	}
	for {
		if _, err := os.Stdout.WriteString("tick\n"); err != nil {
			os.Exit(0)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestRunSessionReleasesGateWhenEscapedDescendantWritesContinuously(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "chatty.pid")
	t.Cleanup(func() {
		if raw, err := os.ReadFile(pidFile); err == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw))); convErr == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})

	gate := draingate.New()
	cmd := "PODGENTS_TEST_CHATTY_SETSID_MODE=spawn PODGENTS_TEST_CHATTY_PID_FILE=" + pidFile +
		` "` + os.Args[0] + `" -test.run='^TestHelperChattySetsidChild$'`
	fake := newFakeClient(controlplane.ShellSession{
		ID:      "s-chatty-setsid",
		Target:  "machine",
		Command: cmd,
	})
	worker := New(fake, Options{
		DataDir: t.TempDir(),
		Gate:    gate,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	start := time.Now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.runSession(context.Background(), fake.session)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("runSession hung on continuously writing escaped-PGID descendant")
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("runSession took too long to stop post-exit reading: %s", elapsed)
	}
	if !strings.Contains(fake.output(), "parent-ready") {
		t.Fatalf("output missing parent output before read cap: %q", fake.output())
	}
	if gate.Active() != 0 {
		t.Fatalf("gate active = %d, want 0", gate.Active())
	}
}

type fakeClient struct {
	mu                     sync.Mutex
	session                controlplane.ShellSession
	frames                 []controlplane.ShellFrame
	inputs                 [][]controlplane.ShellFrame
	exitCode               int
	errorCode              string
	exited                 bool
	skipDefaultFrameRecord bool
	postOutputHook         func(ctx context.Context, frames []controlplane.ShellFrame) (controlplane.ShellOutputAck, error)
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

func (f *fakeClient) PostShellOutput(ctx context.Context, _ string, frames []controlplane.ShellFrame) (controlplane.ShellOutputAck, error) {
	f.mu.Lock()
	hook := f.postOutputHook
	if !f.skipDefaultFrameRecord {
		f.frames = append(f.frames, frames...)
	}
	f.mu.Unlock()
	if hook != nil {
		return hook(ctx, frames)
	}
	return controlplane.ShellOutputAck{Accepted: true, State: "claimed"}, nil
}

func (f *fakeClient) PostShellExit(_ context.Context, _ string, exitCode int, errorCode, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.exitCode = exitCode
	f.errorCode = errorCode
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
