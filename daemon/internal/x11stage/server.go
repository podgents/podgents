package x11stage

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/maphash"
	"image"
	"image/jpeg"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const (
	defaultFPS         = 4
	minFPS             = 1
	maxFPS             = 15
	defaultMaxWidth    = 1280
	minMaxWidth        = 320
	maxMaxWidth        = 1920
	defaultQuality     = 76
	minQuality         = 40
	maxQuality         = 92
	keepaliveInterval  = 10 * time.Second
	idleBackoffAfter   = 3
	idleMaxInterval    = 1 * time.Second
	maxInboundMsgBytes = 64 << 10
	wsWriteTimeout     = 5 * time.Second
)

// Server serves on-demand JPEG frames and forwards mouse/keyboard input for one Display.
type Server struct {
	display  Display
	token    string
	now      func() time.Time
	hashSeed maphash.Seed

	upgrader websocket.Upgrader

	captureMu      sync.Mutex
	mu             sync.Mutex
	clients        map[*viewerClient]struct{}
	loopCancel     context.CancelFunc
	loopDone       chan struct{}
	wakeCh         chan struct{}
	seq            atomic.Int64
	lastActivityAt atomic.Int64
}

type viewerClient struct {
	conn        *websocket.Conn
	writeMu     sync.Mutex
	mu          sync.Mutex
	maxFPS      int
	maxWidth    int
	quality     int
	pacingAck   bool
	inFlight    bool
	lastSentAt  time.Time
	lastRawHash uint64
	lastRawW    int
	lastRawH    int
	hasRawHash  bool
	forceNext   bool
	closed      bool
}

type encodeKey struct {
	width   int
	quality int
}

type frameEncoder struct {
	scaled *image.RGBA
	buf    bytes.Buffer
}

func (e *frameEncoder) encodeScaledJPEG(src *image.RGBA, maxWidth, quality int) ([]byte, error) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	var target image.Image = src
	if maxWidth > 0 && sw > maxWidth {
		dw := maxWidth
		dh := (sh * dw) / sw
		if dh < 1 {
			dh = 1
		}
		if e.scaled == nil || e.scaled.Bounds().Dx() != dw || e.scaled.Bounds().Dy() != dh {
			e.scaled = image.NewRGBA(image.Rect(0, 0, dw, dh))
		}
		dst := e.scaled
		// Fast nearest-neighbor scaling keeps CPU usage low in headless microVMs.
		for y := 0; y < dh; y++ {
			sy := (y * sh) / dh
			srcRow := sy * src.Stride
			dstRow := y * dst.Stride
			for x := 0; x < dw; x++ {
				sx := (x * sw) / dw
				si := srcRow + sx*4
				di := dstRow + x*4
				dst.Pix[di] = src.Pix[si]
				dst.Pix[di+1] = src.Pix[si+1]
				dst.Pix[di+2] = src.Pix[si+2]
				dst.Pix[di+3] = 0xff
			}
		}
		target = dst
	}
	e.buf.Reset()
	if err := jpeg.Encode(&e.buf, target, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return e.buf.Bytes(), nil
}

type frameMessage struct {
	Type     string        `json:"type"`
	Seq      int64         `json:"seq"`
	Data     string        `json:"data"`
	Metadata frameMetadata `json:"metadata"`
}

type frameMetadata struct {
	DeviceWidth  int `json:"deviceWidth"`
	DeviceHeight int `json:"deviceHeight"`
}

type inboundMessage struct {
	Type       string `json:"type"`
	Seq        int64  `json:"seq,omitempty"`
	MaxFPS     int    `json:"maxFps,omitempty"`
	MaxWidth   int    `json:"maxWidth,omitempty"`
	Quality    int    `json:"quality,omitempty"`
	EventType  string `json:"eventType,omitempty"`
	X          int    `json:"x,omitempty"`
	Y          int    `json:"y,omitempty"`
	Button     string `json:"button,omitempty"`
	ClickCount int    `json:"clickCount,omitempty"`
	DeltaX     int    `json:"deltaX,omitempty"`
	DeltaY     int    `json:"deltaY,omitempty"`
	Modifiers  int    `json:"modifiers,omitempty"`
	Key        string `json:"key,omitempty"`
	Code       string `json:"code,omitempty"`
	Text       string `json:"text,omitempty"`
}

// NewServer constructs an authenticated X11 stage HTTP/WebSocket handler.
// Every frame stream, screenshot, and input call requires token when non-empty.
func NewServer(display Display, token string) *Server {
	s := &Server{
		display:  display,
		token:    strings.TrimSpace(token),
		now:      time.Now,
		hashSeed: maphash.MakeSeed(),
		clients:  make(map[*viewerClient]struct{}),
		wakeCh:   make(chan struct{}, 1),
	}
	s.upgrader = websocket.Upgrader{
		ReadBufferSize:  16 << 10,
		WriteBufferSize: 128 << 10,
		// Authentication is enforced via constant-time bearer token before upgrading.
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	return s
}

// Handler returns the HTTP mux exposing /health, /screenshot, and the WebSocket endpoint on /.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/screenshot", s.handleScreenshot)
	mux.HandleFunc("/", s.handleWS)
	return mux
}

// ActiveViewers returns the number of currently attached WebSocket viewers.
func (s *Server) ActiveViewers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.clients)
}

// LastActivityAt reports the timestamp of the last viewer connection or input event.
func (s *Server) LastActivityAt() time.Time {
	ns := s.lastActivityAt.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

// Close disconnects all viewers and stops the capture loop.
func (s *Server) Close() {
	s.mu.Lock()
	clients := make([]*viewerClient, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	cancel := s.loopCancel
	done := s.loopDone
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, c := range clients {
		_ = c.conn.Close()
	}
	if done != nil {
		<-done
	}
}

func (s *Server) touch() {
	s.lastActivityAt.Store(s.now().UnixNano())
}

func (s *Server) wakeCapture() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func (s *Server) authorized(r *http.Request) bool {
	if s.token == "" {
		return true
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		cand := strings.TrimSpace(auth[7:])
		if subtle.ConstantTimeCompare([]byte(cand), []byte(s.token)) == 1 {
			return true
		}
	}
	if q := strings.TrimSpace(r.URL.Query().Get("token")); q != "" {
		if subtle.ConstantTimeCompare([]byte(q), []byte(s.token)) == 1 {
			return true
		}
	}
	return false
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"ok":true,"viewers":%d}`, s.ActiveViewers())
}

func (s *Server) handleScreenshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.touch()
	maxWidth := clampRange(parseQueryInt(r, "maxWidth", defaultMaxWidth), minMaxWidth, maxMaxWidth)
	quality := clampRange(parseQueryInt(r, "quality", defaultQuality), minQuality, maxQuality)
	s.captureMu.Lock()
	img, devW, devH, err := s.display.Capture()
	if err != nil {
		s.captureMu.Unlock()
		http.Error(w, "capture failed", http.StatusServiceUnavailable)
		return
	}
	data, err := encodeScaledJPEG(img, maxWidth, quality)
	s.captureMu.Unlock()
	if err != nil {
		http.Error(w, "encode failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Device-Width", strconv.Itoa(devW))
	w.Header().Set("X-Device-Height", strconv.Itoa(devH))
	_, _ = w.Write(data)
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if !s.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(maxInboundMsgBytes)

	client := &viewerClient{
		conn:      conn,
		maxFPS:    clampRange(parseQueryInt(r, "maxFps", defaultFPS), minFPS, maxFPS),
		maxWidth:  clampRange(parseQueryInt(r, "maxWidth", defaultMaxWidth), minMaxWidth, maxMaxWidth),
		quality:   clampRange(parseQueryInt(r, "quality", defaultQuality), minQuality, maxQuality),
		pacingAck: strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("pacing")), "ack"),
		forceNext: true,
	}
	s.addClient(client)
	defer s.removeClient(client)

	for {
		msgType, payload, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if msgType != websocket.TextMessage {
			continue
		}
		var msg inboundMessage
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "ack":
			client.mu.Lock()
			client.inFlight = false
			client.mu.Unlock()
			s.wakeCapture()
		case "config":
			client.mu.Lock()
			if msg.MaxFPS > 0 {
				client.maxFPS = clampRange(msg.MaxFPS, minFPS, maxFPS)
			}
			if msg.MaxWidth > 0 {
				client.maxWidth = clampRange(msg.MaxWidth, minMaxWidth, maxMaxWidth)
				client.forceNext = true
			}
			if msg.Quality > 0 {
				client.quality = clampRange(msg.Quality, minQuality, maxQuality)
				client.forceNext = true
			}
			client.mu.Unlock()
			s.wakeCapture()
		case "input_mouse":
			s.touch()
			_ = s.display.MouseEvent(InputMouse{
				EventType:  msg.EventType,
				X:          msg.X,
				Y:          msg.Y,
				Button:     msg.Button,
				ClickCount: msg.ClickCount,
				DeltaX:     msg.DeltaX,
				DeltaY:     msg.DeltaY,
				Modifiers:  msg.Modifiers,
			})
			s.wakeCapture()
		case "input_keyboard":
			s.touch()
			_ = s.display.KeyboardEvent(InputKeyboard{
				EventType: msg.EventType,
				Key:       msg.Key,
				Code:      msg.Code,
				Text:      msg.Text,
				Modifiers: msg.Modifiers,
			})
			s.wakeCapture()
		}
	}
}

func (s *Server) addClient(c *viewerClient) {
	s.touch()
	s.mu.Lock()
	s.clients[c] = struct{}{}
	if s.loopCancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		s.loopCancel = cancel
		s.loopDone = done
		go s.captureLoop(ctx, done)
	}
	s.mu.Unlock()
	s.wakeCapture()
}

func (s *Server) removeClient(c *viewerClient) {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	_ = c.conn.Close()

	s.mu.Lock()
	delete(s.clients, c)
	var cancel context.CancelFunc
	if len(s.clients) == 0 && s.loopCancel != nil {
		cancel = s.loopCancel
		s.loopCancel = nil
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.touch()
}

type captureState struct {
	encoder       frameEncoder
	hasRawHash    bool
	lastRawHash   uint64
	lastRawW      int
	lastRawH      int
	encodedCache  map[encodeKey]string
	staticStreak  int
}

func (s *Server) captureLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	state := &captureState{
		encodedCache: make(map[encodeKey]string, 2),
	}
	for ctx.Err() == nil {
		now := s.now()
		due, maxClientFPS := s.dueClients(now)
		changedOrSent := false
		if len(due) > 0 {
			changedOrSent = s.captureAndBroadcast(state, due, now)
		}
		if changedOrSent {
			state.staticStreak = 0
		} else if len(due) > 0 {
			state.staticStreak++
		}
		baseInterval := time.Second / time.Duration(clampRange(maxClientFPS, minFPS, maxFPS))
		if baseInterval < 50*time.Millisecond {
			baseInterval = 50 * time.Millisecond
		}
		interval := baseInterval
		// Back off capture polling on static screens to save X11/Xvfb and encoder CPU; input wakes immediately.
		if state.staticStreak >= idleBackoffAfter {
			shift := min(state.staticStreak-idleBackoffAfter+1, 4)
			interval = min(baseInterval<<shift, idleMaxInterval)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.wakeCh:
			timer.Stop()
			state.staticStreak = 0
		case <-timer.C:
		}
	}
}

func (s *Server) captureAndBroadcast(state *captureState, clients []*viewerClient, now time.Time) bool {
	s.captureMu.Lock()
	img, devW, devH, err := s.display.Capture()
	if err != nil || img == nil {
		s.captureMu.Unlock()
		return false
	}
	rawHash := maphash.Bytes(s.hashSeed, img.Pix)
	b := img.Bounds()
	imgW, imgH := b.Dx(), b.Dy()
	rawChanged := !state.hasRawHash || state.lastRawHash != rawHash || state.lastRawW != imgW || state.lastRawH != imgH
	if rawChanged {
		state.hasRawHash = true
		state.lastRawHash = rawHash
		state.lastRawW = imgW
		state.lastRawH = imgH
		clear(state.encodedCache)
	}

	type pendingSend struct {
		client  *viewerClient
		payload []byte
		pacing  bool
	}
	var sends []pendingSend

	for _, c := range clients {
		c.mu.Lock()
		key := encodeKey{width: c.maxWidth, quality: c.quality}
		force := c.forceNext
		sameAsClient := c.hasRawHash && c.lastRawHash == rawHash && c.lastRawW == imgW && c.lastRawH == imgH
		lastSent := c.lastSentAt
		pacing := c.pacingAck
		c.mu.Unlock()

		// Skip JPEG encoding and base64 completely when pixels have not changed since this client's last frame.
		if !force && sameAsClient && now.Sub(lastSent) < keepaliveInterval {
			continue
		}

		b64, ok := state.encodedCache[key]
		if !ok {
			raw, encErr := state.encoder.encodeScaledJPEG(img, key.width, key.quality)
			if encErr != nil {
				continue
			}
			b64 = base64.StdEncoding.EncodeToString(raw)
			state.encodedCache[key] = b64
		}

		seq := s.seq.Add(1)
		payload, marshalErr := json.Marshal(frameMessage{
			Type: "frame",
			Seq:  seq,
			Data: b64,
			Metadata: frameMetadata{
				DeviceWidth:  devW,
				DeviceHeight: devH,
			},
		})
		if marshalErr != nil {
			continue
		}
		sends = append(sends, pendingSend{client: c, payload: payload, pacing: pacing})
	}
	s.captureMu.Unlock()

	sentAny := false
	for _, item := range sends {
		c := item.client
		c.writeMu.Lock()
		_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
		writeErr := c.conn.WriteMessage(websocket.TextMessage, item.payload)
		c.writeMu.Unlock()
		if writeErr != nil {
			_ = c.conn.Close()
			continue
		}
		sentAny = true
		c.mu.Lock()
		c.lastSentAt = now
		c.lastRawHash = rawHash
		c.lastRawW = imgW
		c.lastRawH = imgH
		c.hasRawHash = true
		c.forceNext = false
		if item.pacing {
			c.inFlight = true
		}
		c.mu.Unlock()
	}
	return rawChanged || sentAny
}

func (s *Server) dueClients(now time.Time) ([]*viewerClient, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	due := make([]*viewerClient, 0, len(s.clients))
	highestFPS := defaultFPS
	for c := range s.clients {
		c.mu.Lock()
		if c.maxFPS > highestFPS {
			highestFPS = c.maxFPS
		}
		minGap := time.Second / time.Duration(clampRange(c.maxFPS, minFPS, maxFPS))
		ready := !c.closed && (!c.pacingAck || !c.inFlight) && (c.forceNext || c.lastSentAt.IsZero() || now.Sub(c.lastSentAt) >= minGap)
		c.mu.Unlock()
		if ready {
			due = append(due, c)
		}
	}
	return due, highestFPS
}

func encodeScaledJPEG(src *image.RGBA, maxWidth, quality int) ([]byte, error) {
	var enc frameEncoder
	raw, err := enc.encodeScaledJPEG(src, maxWidth, quality)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(raw))
	copy(out, raw)
	return out, nil
}

func parseQueryInt(r *http.Request, name string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return parsed
}

func clampRange(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
