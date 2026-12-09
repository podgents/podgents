package x11stage

import (
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jezek/xgb/xproto"
)

type fakeDisplay struct {
	mu       sync.Mutex
	fill     color.RGBA
	width    int
	height   int
	captures atomic.Int32
	mice     []InputMouse
	keys     []InputKeyboard
}

func newFakeDisplay(w, h int) *fakeDisplay {
	return &fakeDisplay{
		fill:   color.RGBA{R: 24, G: 140, B: 110, A: 255},
		width:  w,
		height: h,
	}
}

func (f *fakeDisplay) setColor(c color.RGBA) {
	f.mu.Lock()
	f.fill = c
	f.mu.Unlock()
}

func (f *fakeDisplay) Capture() (*image.RGBA, int, int, error) {
	f.captures.Add(1)
	f.mu.Lock()
	c := f.fill
	w, h := f.width, f.height
	f.mu.Unlock()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img, w, h, nil
}

func (f *fakeDisplay) MouseEvent(ev InputMouse) error {
	f.mu.Lock()
	f.mice = append(f.mice, ev)
	f.mu.Unlock()
	return nil
}

func (f *fakeDisplay) KeyboardEvent(ev InputKeyboard) error {
	f.mu.Lock()
	f.keys = append(f.keys, ev)
	f.mu.Unlock()
	return nil
}

func (f *fakeDisplay) Close() error { return nil }

func TestServerAuthAndOnDemandCapture(t *testing.T) {
	disp := newFakeDisplay(640, 400)
	srv := NewServer(disp, "secret-token")
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Zero captures while no viewers are connected.
	time.Sleep(120 * time.Millisecond)
	if got := disp.captures.Load(); got != 0 {
		t.Fatalf("expected 0 idle captures, got %d", got)
	}

	// Reject unauthenticated screenshot and WebSocket requests.
	resp, err := http.Get(ts.URL + "/screenshot")
	if err != nil {
		t.Fatalf("screenshot req: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth screenshot status = %d, want 401", resp.StatusCode)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/?pacing=ack&maxFps=10"
	if _, _, err := websocket.DefaultDialer.Dial(wsURL, nil); err == nil {
		t.Fatalf("expected unauthenticated WS dial to fail")
	}

	// Connect with Authorization bearer header.
	hdr := http.Header{"Authorization": []string{"Bearer secret-token"}}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		t.Fatalf("auth WS dial failed: %v", err)
	}
	defer conn.Close()

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read first frame: %v", err)
	}
	var msg frameMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("decode frame: %v", err)
	}
	if msg.Type != "frame" || msg.Metadata.DeviceWidth != 640 || msg.Metadata.DeviceHeight != 400 {
		t.Fatalf("unexpected frame envelope: %+v", msg.Metadata)
	}
	decoded, err := base64.StdEncoding.DecodeString(msg.Data)
	if err != nil || len(decoded) < 2 || decoded[0] != 0xff || decoded[1] != 0xd8 {
		t.Fatalf("frame payload is not valid JPEG")
	}

	// Forward mouse and keyboard inputs.
	if err := conn.WriteJSON(map[string]any{
		"type": "input_mouse", "eventType": "mousePressed", "x": 120, "y": 80, "button": "left",
	}); err != nil {
		t.Fatalf("send mouse: %v", err)
	}
	if err := conn.WriteJSON(map[string]any{
		"type": "input_keyboard", "eventType": "char", "text": "hi",
	}); err != nil {
		t.Fatalf("send keyboard: %v", err)
	}

	// Ack and mutate display color so a second frame arrives.
	disp.setColor(color.RGBA{R: 200, G: 60, B: 40, A: 255})
	if err := conn.WriteJSON(map[string]any{"type": "ack", "seq": msg.Seq}); err != nil {
		t.Fatalf("send ack: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, raw2, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read second frame: %v", err)
	}
	var msg2 frameMessage
	if err := json.Unmarshal(raw2, &msg2); err != nil || msg2.Seq <= msg.Seq {
		t.Fatalf("expected newer frame seq, got %d <= %d", msg2.Seq, msg.Seq)
	}

	disp.mu.Lock()
	miceCount, keyCount := len(disp.mice), len(disp.keys)
	disp.mu.Unlock()
	if miceCount != 1 || keyCount != 1 {
		t.Fatalf("expected 1 mouse and 1 key event, got %d / %d", miceCount, keyCount)
	}

	// Disconnect and verify capture stops.
	_ = conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for srv.ActiveViewers() > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if srv.ActiveViewers() != 0 {
		t.Fatalf("expected 0 active viewers after close")
	}
	countAfterClose := disp.captures.Load()
	time.Sleep(250 * time.Millisecond)
	if disp.captures.Load() > countAfterClose+1 {
		t.Fatalf("capture loop kept running after viewer closed: %d -> %d", countAfterClose, disp.captures.Load())
	}
}

func TestWebKeyToKeysym(t *testing.T) {
	if got := webKeyToKeysym("Enter", "Enter", ""); got != ksReturn {
		t.Fatalf("Enter keysym = %#x, want %#x", got, ksReturn)
	}
	if got := webKeyToKeysym("a", "KeyA", "a"); got != 'a' {
		t.Fatalf("'a' keysym = %#x, want 'a'", got)
	}
	if got := webKeyToKeysym("Shift", "ShiftRight", ""); got != ksShiftR {
		t.Fatalf("ShiftRight keysym = %#x, want %#x", got, ksShiftR)
	}
	if got := webKeyToKeysym("中", "", "中"); got != xproto.Keysym(0x01000000|'中') {
		t.Fatalf("Unicode CJK keysym = %#x", got)
	}
}

func TestStaticScreenSkipsDuplicateEncodesAndBacksOff(t *testing.T) {
	disp := newFakeDisplay(640, 400)
	srv := NewServer(disp, "tok")
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/?pacing=ack&maxFps=15"
	hdr := http.Header{"Authorization": []string{"Bearer tok"}}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read initial frame: %v", err)
	}
	var msg frameMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if err := conn.WriteJSON(map[string]any{"type": "ack", "seq": msg.Seq}); err != nil {
		t.Fatalf("ack: %v", err)
	}

	// Let static backoff settle; at 15 FPS without backoff this window would trigger ~15 captures.
	time.Sleep(850 * time.Millisecond)
	staticCaptures := disp.captures.Load()
	if staticCaptures > 8 {
		t.Fatalf("expected static-screen capture backoff <= 8 captures in 850ms, got %d", staticCaptures)
	}

	// Input wakes the capture loop immediately so screen updates arrive promptly.
	disp.setColor(color.RGBA{R: 12, G: 90, B: 220, A: 255})
	start := time.Now()
	if err := conn.WriteJSON(map[string]any{
		"type": "input_mouse", "eventType": "mouseMoved", "x": 40, "y": 40,
	}); err != nil {
		t.Fatalf("input: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatalf("expected immediate wake after input, got err: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Fatalf("input wake took %v, expected < 400ms", elapsed)
	}
}

func BenchmarkStaticFrameBroadcast(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = 32
		img.Pix[i+1] = 64
		img.Pix[i+2] = 96
		img.Pix[i+3] = 255
	}
	disp := &staticBenchDisplay{img: img}
	srv := NewServer(disp, "")
	client := &viewerClient{
		maxFPS:   4,
		maxWidth: 800,
		quality:  72,
	}
	state := &captureState{encodedCache: make(map[encodeKey]string, 2)}
	now := time.Now()
	// Prime initial raw hash on client as if initial frame was already sent.
	rawHash := srv.captureAndPrimeForBench(state, client, img, now)
	_ = rawHash

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		srv.captureAndBroadcast(state, []*viewerClient{client}, now.Add(time.Second))
	}
}

type staticBenchDisplay struct {
	img *image.RGBA
}

func (d *staticBenchDisplay) Capture() (*image.RGBA, int, int, error) {
	return d.img, d.img.Bounds().Dx(), d.img.Bounds().Dy(), nil
}
func (d *staticBenchDisplay) MouseEvent(InputMouse) error       { return nil }
func (d *staticBenchDisplay) KeyboardEvent(InputKeyboard) error { return nil }
func (d *staticBenchDisplay) Close() error                      { return nil }

func (s *Server) captureAndPrimeForBench(state *captureState, c *viewerClient, img *image.RGBA, now time.Time) uint64 {
	b := img.Bounds()
	state.hasRawHash = true
	state.lastRawW = b.Dx()
	state.lastRawH = b.Dy()
	// Run once with forceNext=false after seeding hash via captureAndBroadcast with no conn.
	c.lastSentAt = now
	c.hasRawHash = true
	c.lastRawW = b.Dx()
	c.lastRawH = b.Dy()
	// Compute matching hash by hashing img.Pix directly through Server's seed.
	var h uint64
	s.captureAndBroadcast(state, nil, now)
	h = state.lastRawHash
	c.lastRawHash = h
	return h
}
