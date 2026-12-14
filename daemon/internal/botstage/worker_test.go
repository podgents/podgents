package botstage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

func makeTestImage(t *testing.T, w, h int, asPNG bool, fill color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((int(fill.R) + x) % 256),
				G: uint8((int(fill.G) + y) % 256),
				B: fill.B,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if asPNG {
		if err := png.Encode(&buf, img); err != nil {
			t.Fatalf("png encode: %v", err)
		}
	} else {
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
			t.Fatalf("jpeg encode: %v", err)
		}
	}
	return buf.Bytes()
}

func TestDiscoverSessionPrefersStreamAndGuardsPaths(t *testing.T) {
	if _, ok := DiscoverSession("../escape", []string{t.TempDir()}, nil); ok {
		t.Fatal("expected path traversal session name to be rejected")
	}

	root := t.TempDir()
	fallbackDir := filepath.Join(root, "plain")
	nsDir := filepath.Join(root, "namespaces", "podgents", "run")
	if err := os.MkdirAll(fallbackDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fallbackDir, "bot-123.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nsDir, "bot-123.pid"), []byte("4242"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nsDir, "bot-123.stream"), []byte("19234"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nsDir, "bot-123.target"), []byte(`{"url":"https://www.example.com/login"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Dead PID skips nsDir and falls back to socket-only entry.
	disc, ok := DiscoverSession("bot-123", []string{fallbackDir, nsDir}, func(int) bool { return false })
	if !ok || disc.StreamPort != 0 {
		t.Fatalf("dead PID should fall back to socket entry, got (%+v, %v)", disc, ok)
	}

	// Live PID prefers .stream entry even when listed second, and infers namespace.
	disc, ok = DiscoverSession("bot-123", []string{fallbackDir, nsDir}, func(pid int) bool { return pid == 4242 })
	if !ok || disc.StreamPort != 19234 || disc.Namespace != "podgents" || disc.Title != "example.com" {
		t.Fatalf("unexpected discovered session: (%+v, %v)", disc, ok)
	}
}

func TestCompressFrameDownscalesAndRespectsBudget(t *testing.T) {
	smallJPG := makeTestImage(t, 400, 225, false, color.RGBA{R: 20, G: 120, B: 90, A: 255})
	pass, err := CompressFrame(smallJPG, true, 800, 72, 256<<10)
	if err != nil {
		t.Fatalf("passthrough CompressFrame: %v", err)
	}
	if !bytes.Equal(pass.Data, smallJPG) || pass.Width != 400 || pass.Height != 225 {
		t.Fatalf("expected small JPEG passthrough, got %dx%d (%d vs %d bytes)", pass.Width, pass.Height, len(pass.Data), len(smallJPG))
	}

	largePNG := makeTestImage(t, 1600, 900, true, color.RGBA{R: 50, G: 80, B: 200, A: 255})
	encoded, err := CompressFrame(largePNG, false, 640, 72, 32<<10)
	if err != nil {
		t.Fatalf("downscale CompressFrame: %v", err)
	}
	if encoded.Width > 640 || len(encoded.Data) > 32<<10 {
		t.Fatalf("expected <=640w and <=32KiB, got %dx%d (%d bytes)", encoded.Width, encoded.Height, len(encoded.Data))
	}
}

type fakeStageClient struct {
	mu           sync.Mutex
	claim        *controlplane.BotStageSession
	claimServed  bool
	frames       []controlplane.BotStageFrameUpload
	pendingInput []controlplane.BotStageInput
	viewerCount  int
	closed       bool
	closeCalled  bool
	closeReason  string
	frameCh      chan controlplane.BotStageFrameUpload
	cmdWake      chan struct{}
}

func newFakeStageClient(claim *controlplane.BotStageSession) *fakeStageClient {
	return &fakeStageClient{
		claim:   claim,
		frameCh: make(chan controlplane.BotStageFrameUpload, 16),
		cmdWake: make(chan struct{}, 16),
	}
}

func (f *fakeStageClient) ClaimBotStage(ctx context.Context, _ time.Duration) (*controlplane.BotStageSession, error) {
	f.mu.Lock()
	if !f.claimServed && f.claim != nil {
		f.claimServed = true
		c := *f.claim
		f.mu.Unlock()
		return &c, nil
	}
	f.mu.Unlock()
	<-ctx.Done()
	return nil, ctx.Err()
}

func (f *fakeStageClient) BotStageCommands(ctx context.Context, _ string, after int64, fps, width, quality int, shotSeq int64, _ time.Duration) (controlplane.BotStageCommands, error) {
	for {
		f.mu.Lock()
		if f.closed {
			f.mu.Unlock()
			return controlplane.BotStageCommands{State: "closed", CloseReason: "no_viewers"}, nil
		}
		var out []controlplane.BotStageInput
		for _, inp := range f.pendingInput {
			if inp.Seq > after {
				out = append(out, inp)
			}
		}
		if len(out) > 0 {
			f.mu.Unlock()
			return controlplane.BotStageCommands{
				State: "active", MaxFPS: fps, MaxWidth: width, Quality: quality, ScreenshotSeq: shotSeq, Inputs: out,
			}, nil
		}
		f.mu.Unlock()
		select {
		case <-ctx.Done():
			return controlplane.BotStageCommands{}, ctx.Err()
		case <-f.cmdWake:
		}
	}
}

func (f *fakeStageClient) PostBotStageFrame(_ context.Context, _ string, upload controlplane.BotStageFrameUpload) (controlplane.BotStageFrameAck, error) {
	f.mu.Lock()
	f.frames = append(f.frames, upload)
	closed := f.closed
	viewers := f.viewerCount
	f.mu.Unlock()
	select {
	case f.frameCh <- upload:
	default:
	}
	state := "active"
	if closed {
		state = "closed"
	}
	return controlplane.BotStageFrameAck{State: state, ViewerCount: viewers, MaxFPS: 4, MaxWidth: 800, Quality: 72}, nil
}

func (f *fakeStageClient) PostBotStageClose(_ context.Context, _, reason, _, _ string) error {
	f.mu.Lock()
	f.closeCalled = true
	f.closeReason = reason
	f.mu.Unlock()
	return nil
}

func (f *fakeStageClient) queueInput(cmd controlplane.BotStageInput) {
	f.mu.Lock()
	f.pendingInput = append(f.pendingInput, cmd)
	f.mu.Unlock()
	select {
	case f.cmdWake <- struct{}{}:
	default:
	}
}

func (f *fakeStageClient) markClosed() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	select {
	case f.cmdWake <- struct{}{}:
	default:
	}
}

func TestWorkerRelaysStreamFramesInputsAndStopsOnRemoteClose(t *testing.T) {
	upgrader := websocket.Upgrader{}
	wsClosed := make(chan struct{})
	inputCh := make(chan map[string]any, 4)
	ackCh := make(chan int64, 4)

	jpegBytes := makeTestImage(t, 640, 360, false, color.RGBA{R: 31, G: 160, B: 126, A: 255})
	b64 := base64.StdEncoding.EncodeToString(jpegBytes)

	mockStream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() {
			_ = conn.Close()
			close(wsClosed)
		}()
		_ = conn.WriteJSON(map[string]any{"type": "url", "url": "https://app.example.com/2fa"})
		_ = conn.WriteJSON(map[string]any{
			"type":     "frame",
			"seq":      7,
			"data":     b64,
			"metadata": map[string]any{"deviceWidth": 1280, "deviceHeight": 720},
		})
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var decoded map[string]any
			if json.Unmarshal(msg, &decoded) != nil {
				continue
			}
			switch decoded["type"] {
			case "ack":
				if seq, ok := decoded["seq"].(float64); ok {
					ackCh <- int64(seq)
				}
			case "input_mouse", "input_keyboard":
				inputCh <- decoded
			}
		}
	}))
	defer mockStream.Close()

	parsedURL, _ := url.Parse(mockStream.URL)
	runDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(runDir, "bot-live.stream"), []byte(parsedURL.Port()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "bot-live.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}

	client := newFakeStageClient(&controlplane.BotStageSession{
		ID: "sess-1", AgentID: "agent-1", SessionName: "bot-live", MaxFPS: 4, MaxWidth: 800, Quality: 72,
	})
	worker := New(client, Options{
		MaxSessions:       1,
		BrowserRunDirs:    []string{runDir},
		DiscoveryInterval: 50 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		_ = worker.Run(ctx)
		close(done)
	}()

	select {
	case uploaded := <-client.frameCh:
		if uploaded.Status != "live" || uploaded.Width != 1280 || uploaded.Height != 720 || uploaded.URL != "https://app.example.com/2fa" {
			t.Fatalf("unexpected uploaded frame: %+v", uploaded)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for relayed frame")
	}

	select {
	case seq := <-ackCh:
		if seq != 7 {
			t.Fatalf("ack seq = %d, want 7", seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for frame ack")
	}

	client.queueInput(controlplane.BotStageInput{
		Seq: 1, Type: "input_mouse", EventType: "mousePressed", X: 300, Y: 420, Button: "left", ClickCount: 1,
	})
	select {
	case got := <-inputCh:
		if got["eventType"] != "mousePressed" || got["x"].(float64) != 300 || got["y"].(float64) != 420 {
			t.Fatalf("unexpected forwarded input: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forwarded mouse input")
	}

	// Closing the session from control plane disconnects the local .stream WebSocket immediately.
	client.markClosed()
	select {
	case <-wsClosed:
	case <-time.After(2 * time.Second):
		t.Fatal("local .stream WebSocket did not close after remote stop")
	}
	cancel()
	<-done
}

func TestWorkerRelaysFloatMetadataAndTabsURL(t *testing.T) {
	upgrader := websocket.Upgrader{}
	ackCh := make(chan int64, 4)
	sendNextCh := make(chan struct{}, 1)

	jpegBytes := makeTestImage(t, 640, 360, false, color.RGBA{R: 25, G: 110, B: 190, A: 255})
	b64 := base64.StdEncoding.EncodeToString(jpegBytes)

	mockStream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		wsDone := make(chan struct{})
		defer func() {
			close(wsDone)
			_ = conn.Close()
		}()

		// Emit raw JSON matching agent-browser's serde_json format with float metadata and tabs payload.
		tabsPayload := `{"type":"tabs","tabs":[{"active":false,"url":"https://ignored.example.com"},{"active":true,"url":"https://mail.podgents.com/login"}]}`
		_ = conn.WriteMessage(websocket.TextMessage, []byte(tabsPayload))
		framePayload := `{"type":"frame","seq":5115,"data":"` + b64 + `","metadata":{"deviceWidth":1280.0,"deviceHeight":633.5,"offsetTop":0.0,"pageScaleFactor":1.0}}`
		_ = conn.WriteMessage(websocket.TextMessage, []byte(framePayload))

		go func() {
			select {
			case <-sendNextCh:
			case <-wsDone:
				return
			}
			// Switch active tab URL while sending an identical image frame within the dedup window.
			tabsPayload2 := `{"type":"tabs","tabs":[{"active":true,"url":"https://accounts.podgents.com/verify"}]}`
			_ = conn.WriteMessage(websocket.TextMessage, []byte(tabsPayload2))
			framePayload2 := `{"type":"frame","seq":5116,"data":"` + b64 + `","metadata":{"deviceWidth":1280.0,"deviceHeight":633.5}}`
			_ = conn.WriteMessage(websocket.TextMessage, []byte(framePayload2))
		}()

		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var decoded map[string]any
			if json.Unmarshal(msg, &decoded) != nil {
				continue
			}
			if decoded["type"] == "ack" {
				if seq, ok := decoded["seq"].(float64); ok {
					ackCh <- int64(seq)
				}
			}
		}
	}))
	defer mockStream.Close()

	parsedURL, _ := url.Parse(mockStream.URL)
	runDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(runDir, "bot-float.stream"), []byte(parsedURL.Port()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "bot-float.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}

	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	client := newFakeStageClient(&controlplane.BotStageSession{
		ID: "sess-float", AgentID: "agent-1", SessionName: "bot-float", MaxFPS: 4, MaxWidth: 800, Quality: 72,
	})
	worker := New(client, Options{
		MaxSessions:       1,
		BrowserRunDirs:    []string{runDir},
		DiscoveryInterval: 50 * time.Millisecond,
		Now: func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return curTime
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		_ = worker.Run(ctx)
		close(done)
	}()

	select {
	case uploaded := <-client.frameCh:
		if uploaded.Status != "live" || uploaded.Width != 1280 || uploaded.Height != 634 || uploaded.URL != "https://mail.podgents.com/login" || uploaded.Title != "mail.podgents.com" {
			t.Fatalf("unexpected uploaded frame: %+v", uploaded)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for relayed frame with float metadata")
	}

	select {
	case seq := <-ackCh:
		if seq != 5115 {
			t.Fatalf("ack seq = %d, want 5115", seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for frame ack")
	}

	// Advance clock past FPS pacing (250ms) but inside the 10s image dedup window.
	clockMu.Lock()
	curTime = curTime.Add(1 * time.Second)
	clockMu.Unlock()
	sendNextCh <- struct{}{}

	select {
	case uploaded := <-client.frameCh:
		if uploaded.URL != "https://accounts.podgents.com/verify" || uploaded.Title != "accounts.podgents.com" {
			t.Fatalf("expected updated URL/title on identical image frame, got %+v", uploaded)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for identical-image frame after URL change")
	}

	select {
	case seq := <-ackCh:
		if seq != 5116 {
			t.Fatalf("ack seq = %d, want 5116", seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second frame ack")
	}

	client.markClosed()
	cancel()
	<-done
}

func TestWorkerScreenshotFallbackSingleShot(t *testing.T) {
	runDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(runDir, "bot-snap.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pngBytes := makeTestImage(t, 1024, 576, true, color.RGBA{R: 12, G: 34, B: 56, A: 255})
	client := newFakeStageClient(&controlplane.BotStageSession{
		ID: "sess-shot", AgentID: "agent-1", SessionName: "bot-snap",
		MaxFPS: 1, MaxWidth: 640, Quality: 75, ScreenshotOnly: true, ScreenshotSeq: 1,
	})
	worker := New(client, Options{
		MaxSessions:        1,
		BrowserRunDirs:     []string{runDir},
		ScreenshotInterval: 50 * time.Millisecond,
		CaptureFallback: func(_ context.Context, _ DiscoveredSession) ([]byte, bool, error) {
			return pngBytes, false, nil
		},
	})

	worker.serveSession(context.Background(), *client.claim)

	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.frames) != 1 || client.frames[0].Source != "screenshot" || client.frames[0].Width != 640 {
		t.Fatalf("expected 1 downscaled fallback screenshot, got %+v", client.frames)
	}
	if !client.closeCalled {
		t.Fatal("expected PostBotStageClose after screenshot_only session completed")
	}
}

func TestWorkerUpgradedScreenshotOnlySessionStaysAliveForViewer(t *testing.T) {
	runDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(runDir, "bot-upgrade.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	frame1 := makeTestImage(t, 640, 360, true, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	frame2 := makeTestImage(t, 640, 360, true, color.RGBA{R: 40, G: 120, B: 80, A: 255})
	var calls int
	client := newFakeStageClient(&controlplane.BotStageSession{
		ID: "sess-upgrade", AgentID: "agent-1", SessionName: "bot-upgrade",
		MaxFPS: 1, MaxWidth: 640, Quality: 75, ScreenshotOnly: true, ScreenshotSeq: 1,
	})
	client.viewerCount = 1
	worker := New(client, Options{
		MaxSessions:        1,
		BrowserRunDirs:     []string{runDir},
		ScreenshotInterval: 25 * time.Millisecond,
		CaptureFallback: func(_ context.Context, _ DiscoveredSession) ([]byte, bool, error) {
			calls++
			if calls == 1 {
				return frame1, false, nil
			}
			return frame2, false, nil
		},
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.serveSession(context.Background(), *client.claim)
	}()

	for i := 0; i < 2; i++ {
		select {
		case <-client.frameCh:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for frame %d on upgraded screenshot_only session", i+1)
		}
	}
	client.markClosed()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop after upgraded session closed remotely")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.closeCalled {
		t.Fatalf("expected upgraded session stopped by remote close, not daemon PostBotStageClose (%s)", client.closeReason)
	}
}
