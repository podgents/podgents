package botstage

import (
	"context"
	"image"
	"image/color"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/vdesktop"
	"github.com/podgents/podgents/daemon/internal/x11stage"
)

func TestDiscoverVirtualDesktopAndScreenshotAuth(t *testing.T) {
	dataDir := t.TempDir()
	if _, ok := DiscoverVirtualDesktop(dataDir); ok {
		t.Fatalf("expected no virtual desktop when state.json is absent")
	}

	// Sleeping state must not advertise an active stream.
	if err := vdesktop.WriteState(dataDir, vdesktop.State{
		Enabled: true,
		State:   v1.VirtualDesktopStateSleeping,
	}); err != nil {
		t.Fatalf("write sleeping state: %v", err)
	}
	if _, ok := DiscoverVirtualDesktop(dataDir); ok {
		t.Fatalf("expected sleeping virtual desktop not to discover as live")
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/screenshot" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 0xd9})
	}))
	defer ts.Close()

	_, portStr, _ := net.SplitHostPort(ts.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)

	if err := vdesktop.WriteState(dataDir, vdesktop.State{
		Enabled:     true,
		State:       v1.VirtualDesktopStateRunning,
		StreamPort:  port,
		StreamToken: "tok-123",
	}); err != nil {
		t.Fatalf("write running state: %v", err)
	}
	disc, ok := DiscoverVirtualDesktop(dataDir)
	if !ok || disc.StreamPort != port || disc.StreamToken != "tok-123" || disc.Title != "Linux" {
		t.Fatalf("unexpected discovered virtual desktop: ok=%v disc=%+v", ok, disc)
	}

	raw, isJPEG, err := fetchVirtualDesktopScreenshot(context.Background(), disc)
	if err != nil || !isJPEG || len(raw) != 4 {
		t.Fatalf("fetchVirtualDesktopScreenshot failed: len=%d isJPEG=%v err=%v", len(raw), isJPEG, err)
	}
}

type fakeX11Display struct {
	mu     sync.Mutex
	mouse  []x11stage.InputMouse
	key    []x11stage.InputKeyboard
	width  int
	height int
}

func (f *fakeX11Display) Capture() (*image.RGBA, int, int, error) {
	img := image.NewRGBA(image.Rect(0, 0, f.width, f.height))
	for y := 0; y < f.height; y++ {
		for x := 0; x < f.width; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 20, G: 40, B: 60, A: 255})
		}
	}
	return img, f.width, f.height, nil
}

func (f *fakeX11Display) MouseEvent(ev x11stage.InputMouse) error {
	f.mu.Lock()
	f.mouse = append(f.mouse, ev)
	f.mu.Unlock()
	return nil
}

func (f *fakeX11Display) KeyboardEvent(ev x11stage.InputKeyboard) error {
	f.mu.Lock()
	f.key = append(f.key, ev)
	f.mu.Unlock()
	return nil
}

func (f *fakeX11Display) Close() error { return nil }

type fakePoolStageControlPlane struct {
	mu        sync.Mutex
	claim     *controlplane.BotStageSession
	claimed   bool
	frames    []controlplane.BotStageFrameUpload
	frameCh   chan controlplane.BotStageFrameUpload
	pendingIn []controlplane.BotStageInput
	inputSig  chan struct{}
	closedCh  chan struct{}
	closeOnce sync.Once
}

func (f *fakePoolStageControlPlane) enqueueInput(in controlplane.BotStageInput) {
	f.mu.Lock()
	f.pendingIn = append(f.pendingIn, in)
	sig := f.inputSig
	f.inputSig = make(chan struct{})
	f.mu.Unlock()
	close(sig)
}

func (f *fakePoolStageControlPlane) ClaimBotStage(ctx context.Context, _ time.Duration) (*controlplane.BotStageSession, error) {
	f.mu.Lock()
	if !f.claimed && f.claim != nil {
		f.claimed = true
		c := *f.claim
		f.mu.Unlock()
		return &c, nil
	}
	f.mu.Unlock()
	<-ctx.Done()
	return nil, ctx.Err()
}

func (f *fakePoolStageControlPlane) BotStageCommands(ctx context.Context, _ string, after int64, fps, width, quality int, shotSeq int64, _ time.Duration) (controlplane.BotStageCommands, error) {
	for {
		f.mu.Lock()
		var due []controlplane.BotStageInput
		for _, in := range f.pendingIn {
			if in.Seq > after {
				due = append(due, in)
			}
		}
		sig := f.inputSig
		f.mu.Unlock()
		if len(due) > 0 {
			return controlplane.BotStageCommands{
				State: "active", MaxFPS: fps, MaxWidth: width, Quality: quality, ScreenshotSeq: shotSeq, Inputs: due,
			}, nil
		}
		select {
		case <-sig:
		case <-f.closedCh:
			return controlplane.BotStageCommands{State: "closed", CloseReason: "no_viewers"}, nil
		case <-ctx.Done():
			return controlplane.BotStageCommands{}, ctx.Err()
		}
	}
}

func (f *fakePoolStageControlPlane) PostBotStageFrame(_ context.Context, _ string, upload controlplane.BotStageFrameUpload) (controlplane.BotStageFrameAck, error) {
	f.mu.Lock()
	f.frames = append(f.frames, upload)
	f.mu.Unlock()
	select {
	case f.frameCh <- upload:
	default:
	}
	return controlplane.BotStageFrameAck{State: "active", ViewerCount: 1, MaxFPS: 4, MaxWidth: 800, Quality: 72}, nil
}

func (f *fakePoolStageControlPlane) PostBotStageClose(_ context.Context, _, _, _, _ string) error {
	return nil
}

func TestWorkerRelaysPooledVirtualDesktopFramesAndInput(t *testing.T) {
	dataDir := t.TempDir()
	wsID := "11111111-1111-1111-1111-111111111111"
	desktopID := "22222222-2222-2222-2222-222222222222"
	sessionName := v1.VirtualDesktopInstanceStageSession(desktopID)

	disp := &fakeX11Display{width: 1280, height: 800}
	stageSrv := x11stage.NewServer(disp, "pool-stream-secret")
	defer stageSrv.Close()
	ts := httptest.NewServer(stageSrv.Handler())
	defer ts.Close()

	_, portStr, _ := net.SplitHostPort(ts.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)

	statePath, err := vdesktop.PoolStatePath(dataDir, wsID, desktopID)
	if err != nil {
		t.Fatalf("PoolStatePath: %v", err)
	}
	if err := vdesktop.WriteStateFile(statePath, vdesktop.State{
		Enabled:     true,
		State:       v1.VirtualDesktopStateRunning,
		Backend:     v1.VirtualDesktopBackendDocker,
		StreamPort:  port,
		StreamToken: "pool-stream-secret",
	}); err != nil {
		t.Fatalf("WriteStateFile: %v", err)
	}

	disc, ok := DiscoverVirtualDesktopSession(dataDir, wsID, sessionName)
	if !ok || disc.StreamPort != port || disc.StreamToken != "pool-stream-secret" {
		t.Fatalf("expected pooled virtual desktop discovery, got ok=%v disc=%+v", ok, disc)
	}

	cp := &fakePoolStageControlPlane{
		claim: &controlplane.BotStageSession{
			ID:          "stage-sess-1",
			AgentID:     "agent-1",
			SessionName: sessionName,
			MaxFPS:      4,
			MaxWidth:    800,
			Quality:     72,
		},
		frameCh:  make(chan controlplane.BotStageFrameUpload, 4),
		inputSig: make(chan struct{}),
		closedCh: make(chan struct{}),
	}

	w := New(cp, Options{
		DataDir:           dataDir,
		WorkspaceID:       wsID,
		MaxSessions:       1,
		DiscoveryInterval: 20 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = w.Run(ctx)
	}()

	select {
	case frame := <-cp.frameCh:
		if frame.Status != "live" || frame.DataBase64 == "" || frame.Width != 1280 || frame.Height != 800 {
			t.Fatalf("unexpected relayed pooled frame: status=%q dims=%dx%d b64=%d", frame.Status, frame.Width, frame.Height, len(frame.DataBase64))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pooled virtual desktop frame")
	}

	cp.enqueueInput(controlplane.BotStageInput{
		Seq: 1, Type: "input_mouse", EventType: "mousePressed", X: 320, Y: 240, Button: "left", ClickCount: 1,
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		disp.mu.Lock()
		gotMouse := len(disp.mouse)
		disp.mu.Unlock()
		if gotMouse > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	disp.mu.Lock()
	if len(disp.mouse) == 0 || disp.mouse[0].X != 320 || disp.mouse[0].Y != 240 {
		disp.mu.Unlock()
		t.Fatalf("expected forwarded mouse input on pooled x11stage display, got %+v", disp.mouse)
	}
	disp.mu.Unlock()

	cp.closeOnce.Do(func() { close(cp.closedCh) })
	cancel()
	<-done
}
