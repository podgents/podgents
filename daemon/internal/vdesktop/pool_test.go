package vdesktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

type fakePoolBackend struct {
	mu             sync.Mutex
	key            string
	running        bool
	startCount     int
	prepCount      int
	stopCount      int
	resetCount     int
	lastPrepSpec   Spec
	lastStartSpec  Spec
	prepErr        error
	files          map[string][]byte
	execHandler    func(argv []string, opts ExecOptions) (ExecResult, error)
	copyOutHandler func(guestPath, hostPath string) error
}

func (f *fakePoolBackend) Name() string { return v1.VirtualDesktopBackendDocker }

func (f *fakePoolBackend) Probe(_ context.Context) ProbeResult {
	return ProbeResult{Backend: v1.VirtualDesktopBackendDocker, Supported: true, Available: true}
}

func (f *fakePoolBackend) EnsurePrepared(_ context.Context, spec Spec, _ func(Progress)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prepCount++
	f.lastPrepSpec = spec
	return f.prepErr
}

func (f *fakePoolBackend) Start(_ context.Context, spec Spec, _ string) (Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCount++
	f.running = true
	f.lastStartSpec = spec
	return Instance{
		Backend:     v1.VirtualDesktopBackendDocker,
		StreamPort:  28000 + f.startCount,
		StreamToken: "tok-" + f.key,
		Display:     DefaultGuestDisplay,
		InstanceID:  "cid-" + f.key,
		ImageDigest: "sha256:digest-" + spec.Image,
	}, nil
}

func (f *fakePoolBackend) Stop(_ context.Context, _ State) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCount++
	f.running = false
	return nil
}

func (f *fakePoolBackend) Reset(_ context.Context, _ State) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resetCount++
	f.running = false
	f.files = map[string][]byte{}
	return nil
}

func (f *fakePoolBackend) IsRunning(_ context.Context, _ State) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

func (f *fakePoolBackend) Exec(_ context.Context, _ State, argv []string, opts ExecOptions) (ExecResult, error) {
	if f.execHandler != nil {
		return f.execHandler(argv, opts)
	}
	_, _ = opts.Stdout.Write([]byte(strings.Join(argv, " ")))
	return ExecResult{ExitCode: 0}, nil
}

func (f *fakePoolBackend) CopyIn(_ context.Context, _ State, hostPath, guestPath string) error {
	raw, err := os.ReadFile(hostPath)
	if err != nil {
		return err
	}
	f.mu.Lock()
	if f.files == nil {
		f.files = map[string][]byte{}
	}
	f.files[guestPath] = raw
	f.mu.Unlock()
	return nil
}

func (f *fakePoolBackend) CopyOut(_ context.Context, _ State, guestPath, hostPath string) error {
	f.mu.Lock()
	hook := f.copyOutHandler
	raw, ok := f.files[guestPath]
	f.mu.Unlock()
	if hook != nil {
		return hook(guestPath, hostPath)
	}
	if !ok {
		return os.ErrNotExist
	}
	return os.WriteFile(hostPath, raw, 0o600)
}

func TestPoolManagerMultiInstanceLifecycleAndReconcile(t *testing.T) {
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	backends := map[string]*fakePoolBackend{}
	getBackend := func(key string) *fakePoolBackend {
		mu.Lock()
		defer mu.Unlock()
		if b, ok := backends[key]; ok {
			return b
		}
		b := &fakePoolBackend{key: key}
		backends[key] = b
		return b
	}

	mgr := NewPoolManager(PoolManagerOptions{
		DataDir: dataDir,
		Now:     func() time.Time { return now },
		ProbeDocker: func(_ context.Context) ProbeResult {
			return ProbeResult{Backend: v1.VirtualDesktopBackendDocker, Supported: true, Available: true}
		},
		ProbeHealth: func(_ context.Context, _ int) (StreamHealth, bool) {
			return StreamHealth{OK: true, Viewers: 1}, true
		},
		BackendFactory: func(_, _, instanceKey, _ string, _ map[string]string) Backend {
			return getBackend(instanceKey)
		},
	})

	spec := v1.VirtualDesktopCommandSpec{
		CPUs:       2,
		MemoryMiB:  2048,
		ShmSizeMiB: 512,
		PidsLimit:  512,
		Resolution: "1280x800",
		Image:      v1.DefaultVirtualDesktopImage,
	}
	ws := "ws-1"
	idA := "11111111-1111-1111-1111-111111111111"
	idB := "22222222-2222-2222-2222-222222222222"

	stA, err := mgr.EnsureStarted(context.Background(), ws, idA, spec)
	if err != nil || stA.State != v1.VirtualDesktopStateRunning {
		t.Fatalf("start A failed: st=%+v err=%v", stA, err)
	}
	stB, err := mgr.EnsureStarted(context.Background(), ws, idB, spec)
	if err != nil || stB.State != v1.VirtualDesktopStateRunning {
		t.Fatalf("start B failed: st=%+v err=%v", stB, err)
	}
	if stA.StreamToken == stB.StreamToken || stA.InstanceID == stB.InstanceID {
		t.Fatalf("expected isolated instances, got A=%+v B=%+v", stA, stB)
	}

	// Re-invoking EnsureStarted with identical spec reuses running container.
	if _, err := mgr.EnsureStarted(context.Background(), ws, idA, spec); err != nil {
		t.Fatalf("reuse A failed: %v", err)
	}
	bA := getBackend(PoolInstanceKey(dataDir, ws, idA))
	if bA.startCount != 1 {
		t.Fatalf("expected startCount=1 on reuse, got %d", bA.startCount)
	}

	// Compact ID lookup supports botstage session discovery.
	compactA := strings.ReplaceAll(idA, "-", "")
	foundID, foundState, ok := FindPoolInstanceByCompactID(dataDir, ws, compactA)
	if !ok || foundID != idA || foundState.StreamToken == "" {
		t.Fatalf("FindPoolInstanceByCompactID failed: ok=%v id=%s", ok, foundID)
	}

	// CopyIn / CopyOut enforce size limits and preserve file bytes.
	if _, err := mgr.CopyIn(context.Background(), ws, idA, &spec, "note.txt", strings.NewReader("hello pool"), 1024); err != nil {
		t.Fatalf("CopyIn failed: %v", err)
	}
	var out bytes.Buffer
	if _, err := mgr.CopyOut(context.Background(), ws, idA, &spec, "/home/podgents/note.txt", &out, 1024); err != nil {
		t.Fatalf("CopyOut failed: %v", err)
	}
	if out.String() != "hello pool" {
		t.Fatalf("CopyOut mismatch: got %q", out.String())
	}
	if _, err := mgr.CopyIn(context.Background(), ws, idA, &spec, "big.bin", strings.NewReader("1234567890"), 4); err == nil {
		t.Fatal("expected CopyIn size cap rejection")
	}

	// CopyOut rejects symlinks and directories so container symlinks cannot read host files.
	hostSecret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(hostSecret, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	bA.mu.Lock()
	bA.copyOutHandler = func(_, hostPath string) error {
		return os.Symlink(hostSecret, hostPath)
	}
	bA.mu.Unlock()
	var symBuf bytes.Buffer
	if n, err := mgr.CopyOut(context.Background(), ws, idA, &spec, "/home/podgents/leak", &symBuf, 1024); err == nil || n != 0 || symBuf.Len() != 0 {
		t.Fatalf("expected symlink CopyOut rejection, got n=%d bytes=%q err=%v", n, symBuf.String(), err)
	}
	bA.mu.Lock()
	bA.copyOutHandler = func(_, hostPath string) error {
		return os.Mkdir(hostPath, 0o700)
	}
	bA.mu.Unlock()
	var dirBuf bytes.Buffer
	if _, err := mgr.CopyOut(context.Background(), ws, idA, &spec, "/home/podgents/dir", &dirBuf, 1024); err == nil {
		t.Fatal("expected directory CopyOut rejection")
	}
	bA.mu.Lock()
	bA.copyOutHandler = nil
	bA.mu.Unlock()

	// Exec truncates oversized stdout cleanly.
	bA.execHandler = func(_ []string, opts ExecOptions) (ExecResult, error) {
		_, _ = opts.Stdout.Write([]byte("abcdefghij"))
		return ExecResult{ExitCode: 0}, nil
	}
	execOut, err := mgr.Exec(context.Background(), ws, idA, &spec, []string{"echo"}, "", nil, nil, 4, 4)
	if err != nil || !execOut.Truncated || string(execOut.Stdout) != "abcd" {
		t.Fatalf("unexpected truncated exec output: %+v err=%v", execOut, err)
	}

	// Report reflects both live instances and viewer count without leaking tokens.
	rep := mgr.Report(context.Background(), ws)
	if !rep.DockerAvailable || rep.RunningCount != 2 || len(rep.Instances) != 2 {
		t.Fatalf("unexpected report: %+v", rep)
	}

	// Reconcile respects fresh grace period, then removes orphaned instance B once aged.
	mgr.mu.Lock()
	mgr.configs[ws] = v1.VirtualDesktopPoolConfig{
		VirtualDesktopPoolSettings: v1.DefaultVirtualDesktopPoolSettings(),
		Revision:                   2,
		ActiveInstanceIDs:          []string{idA},
	}
	mgr.mu.Unlock()
	mgr.ReconcileWorkspace(context.Background(), ws)
	dirB, _ := PoolInstanceDir(dataDir, ws, idB)
	if _, err := os.Stat(dirB); err != nil {
		t.Fatalf("expected fresh instance B kept during grace period, stat err=%v", err)
	}
	now = now.Add(2 * time.Minute)
	mgr.ReconcileWorkspace(context.Background(), ws)
	if _, err := os.Stat(dirB); !os.IsNotExist(err) {
		t.Fatalf("expected orphaned instance B removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "vdesktop", "pool", ws, idA, "state.json")); err != nil {
		t.Fatalf("expected active instance A preserved, err=%v", err)
	}
}

type fakePoolCP struct {
	cmds      chan *v1.VirtualDesktopCommand
	downloads map[string][]byte
	uploads   map[string][]byte
	results   chan v1.VirtualDesktopCommandResult
	calls     atomic.Int32
}

func (f *fakePoolCP) ClaimVDesktopCommand(ctx context.Context, _ time.Duration) (*v1.VirtualDesktopCommand, error) {
	f.calls.Add(1)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case cmd := <-f.cmds:
		return cmd, nil
	}
}

func (f *fakePoolCP) DownloadVDesktopPayload(_ context.Context, id string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(f.downloads[id])), nil
}

func (f *fakePoolCP) UploadVDesktopPayload(_ context.Context, id string, body io.Reader, _ int64) error {
	raw, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	f.uploads[id] = raw
	return nil
}

func (f *fakePoolCP) PostVDesktopResult(_ context.Context, _ string, res v1.VirtualDesktopCommandResult) error {
	f.results <- res
	return nil
}

func TestPoolWorkerExecutesClaimedCommand(t *testing.T) {
	dataDir := t.TempDir()
	b := &fakePoolBackend{key: "worker-1"}
	mgr := NewPoolManager(PoolManagerOptions{
		DataDir: dataDir,
		ProbeDocker: func(_ context.Context) ProbeResult {
			return ProbeResult{Backend: v1.VirtualDesktopBackendDocker, Supported: true, Available: true}
		},
		BackendFactory: func(_, _, _, _ string, _ map[string]string) Backend { return b },
	})
	cp := &fakePoolCP{
		cmds:      make(chan *v1.VirtualDesktopCommand, 2),
		downloads: map[string][]byte{},
		uploads:   map[string][]byte{},
		results:   make(chan v1.VirtualDesktopCommandResult, 2),
	}
	worker := NewPoolWorker(cp, PoolWorkerOptions{
		WorkspaceID:    "ws-1",
		Manager:        mgr,
		MaxConcurrency: 1,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = worker.Run(ctx) }()

	spec := &v1.VirtualDesktopCommandSpec{
		CPUs: 2, MemoryMiB: 2048, ShmSizeMiB: 512, PidsLimit: 512,
		Resolution: "1280x800", Image: v1.DefaultVirtualDesktopImage,
	}
	cp.cmds <- &v1.VirtualDesktopCommand{
		ID:        "cmd-1",
		DesktopID: "11111111-1111-1111-1111-111111111111",
		Action:    v1.VirtualDesktopCmdExec,
		Spec:      spec,
		Argv:      []string{"agent-desktop", "status"},
	}

	select {
	case res := <-cp.results:
		if !res.OK || res.ExitCode != 0 {
			t.Fatalf("unexpected worker result: %+v", res)
		}
		decoded, _ := base64.StdEncoding.DecodeString(res.StdoutBase64)
		if string(decoded) != "agent-desktop status" {
			t.Fatalf("unexpected stdout: %q", string(decoded))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for worker result")
	}
}

func TestPoolManagerForcePullAndSafeFailure(t *testing.T) {
	dataDir := t.TempDir()
	b := &fakePoolBackend{key: "upgrade-1"}
	mgr := NewPoolManager(PoolManagerOptions{
		DataDir: dataDir,
		ProbeDocker: func(_ context.Context) ProbeResult {
			return ProbeResult{Backend: v1.VirtualDesktopBackendDocker, Supported: true, Available: true}
		},
		BackendFactory: func(_, _, _, _ string, _ map[string]string) Backend { return b },
	})

	ws := "ws-1"
	id := "33333333-3333-3333-3333-333333333333"
	spec := v1.VirtualDesktopCommandSpec{
		CPUs: 2, MemoryMiB: 2048, ShmSizeMiB: 512, PidsLimit: 512,
		Resolution: "1280x800", Image: "ghcr.io/podgents/podgents-vdesktop:0.1.0",
	}

	st, err := mgr.EnsureStarted(context.Background(), ws, id, spec)
	if err != nil || st.RunningImage != spec.Image || b.startCount != 1 {
		t.Fatalf("initial start failed: st=%+v err=%v starts=%d", st, err, b.startCount)
	}

	// Same tag with ForcePull=true bypasses running-instance reuse and triggers a fresh pull + recreate.
	forceSpec := spec
	forceSpec.ForcePull = true
	st2, err := mgr.EnsureStarted(context.Background(), ws, id, forceSpec)
	if err != nil || !b.lastPrepSpec.ForcePull || b.startCount != 2 || b.resetCount != 0 {
		t.Fatalf("force pull failed: st=%+v err=%v starts=%d resets=%d forcePull=%v", st2, err, b.startCount, b.resetCount, b.lastPrepSpec.ForcePull)
	}

	// A failed pull while upgrading a running instance preserves the existing live container and state.
	b.mu.Lock()
	b.prepErr = os.ErrNotExist
	b.mu.Unlock()
	badSpec := spec
	badSpec.Image = "ghcr.io/podgents/podgents-vdesktop:9.9.9"
	badSpec.ForcePull = true
	stFail, err := mgr.EnsureStarted(context.Background(), ws, id, badSpec)
	if err == nil {
		t.Fatal("expected prepare error on bad image")
	}
	if stFail.State != v1.VirtualDesktopStateRunning || stFail.RunningImage != spec.Image || b.startCount != 2 {
		t.Fatalf("failed upgrade should preserve running container, got st=%+v starts=%d", stFail, b.startCount)
	}
}
