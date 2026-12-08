package x11stage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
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
	maxInboundMsgBytes = 64 << 10
	wsWriteTimeout     = 5 * time.Second
)

// Server serves on-demand JPEG frames and forwards mouse/keyboard input for one Display.
type Server struct {
	display Display
	token   string
	now     func() time.Time

	upgrader websocket.Upgrader

	mu             sync.Mutex
	clients        map[*viewerClient]struct{}
	loopCancel     context.CancelFunc
	loopDone       chan struct{}
	seq            atomic.Int64
	lastActivityAt atomic.Int64
}

type viewerClient struct {
	conn       *websocket.Conn
	writeMu    sync.Mutex
	mu         sync.Mutex
	maxFPS     int
	maxWidth   int
	quality    int
	pacingAck  bool
	inFlight   bool
	lastSentAt time.Time
	lastDigest [32]byte
	hasDigest  bool
	forceNext  bool
	closed     bool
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
		display: display,
		token:   strings.TrimSpace(token),
		now:     time.Now,
		clients: make(map[*viewerClient]struct{}),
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
	img, devW, devH, err := s.display.Capture()
	if err != nil {
		http.Error(w, "capture failed", http.StatusServiceUnavailable)
		return
	}
	data, err := encodeScaledJPEG(img, maxWidth, quality)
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
		case "input_keyboard":
			s.touch()
			_ = s.display.KeyboardEvent(InputKeyboard{
				EventType: msg.EventType,
				Key:       msg.Key,
				Code:      msg.Code,
				Text:      msg.Text,
				Modifiers: msg.Modifiers,
			})
		}
	}
}

func (s *Server) addClient(c *viewerClient) {
	s.touch()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients[c] = struct{}{}
	if s.loopCancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		s.loopCancel = cancel
		s.loopDone = done
		go s.captureLoop(ctx, done)
	}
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

func (s *Server) captureLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	for ctx.Err() == nil {
		now := s.now()
		due, maxClientFPS := s.dueClients(now)
		if len(due) > 0 {
			img, devW, devH, err := s.display.Capture()
			if err == nil && img != nil {
				s.broadcastFrame(due, img, devW, devH, now)
			}
		}
		interval := time.Second / time.Duration(clampRange(maxClientFPS, minFPS, maxFPS))
		if interval < 50*time.Millisecond {
			interval = 50 * time.Millisecond
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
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

func (s *Server) broadcastFrame(clients []*viewerClient, img *image.RGBA, devW, devH int, now time.Time) {
	type encodeKey struct {
		width   int
		quality int
	}
	type encodedFrame struct {
		b64    string
		digest [32]byte
	}
	cache := make(map[encodeKey]encodedFrame, 2)

	for _, c := range clients {
		c.mu.Lock()
		key := encodeKey{width: c.maxWidth, quality: c.quality}
		force := c.forceNext
		prevDigest := c.lastDigest
		hasDigest := c.hasDigest
		lastSent := c.lastSentAt
		pacing := c.pacingAck
		c.mu.Unlock()

		enc, ok := cache[key]
		if !ok {
			raw, err := encodeScaledJPEG(img, key.width, key.quality)
			if err != nil {
				continue
			}
			enc = encodedFrame{
				b64:    base64.StdEncoding.EncodeToString(raw),
				digest: sha256.Sum256(raw),
			}
			cache[key] = enc
		}
		if !force && hasDigest && enc.digest == prevDigest && now.Sub(lastSent) < keepaliveInterval {
			continue
		}

		seq := s.seq.Add(1)
		payload, err := json.Marshal(frameMessage{
			Type: "frame",
			Seq:  seq,
			Data: enc.b64,
			Metadata: frameMetadata{
				DeviceWidth:  devW,
				DeviceHeight: devH,
			},
		})
		if err != nil {
			continue
		}

		c.writeMu.Lock()
		_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
		err = c.conn.WriteMessage(websocket.TextMessage, payload)
		c.writeMu.Unlock()
		if err != nil {
			_ = c.conn.Close()
			continue
		}

		c.mu.Lock()
		c.lastSentAt = now
		c.lastDigest = enc.digest
		c.hasDigest = true
		c.forceNext = false
		if pacing {
			c.inFlight = true
		}
		c.mu.Unlock()
	}
}

func encodeScaledJPEG(src *image.RGBA, maxWidth, quality int) ([]byte, error) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	var target image.Image = src
	if maxWidth > 0 && sw > maxWidth {
		dw := maxWidth
		dh := (sh * dw) / sw
		if dh < 1 {
			dh = 1
		}
		dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
		// Fast nearest-neighbor scaling keeps CPU usage low in headless microVMs.
		for y := 0; y < dh; y++ {
			sy := (y * sh) / dh
			srcRow := (sy) * src.Stride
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
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, target, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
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
