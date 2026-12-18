package feishu

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	defaultPingInterval      = 120 * time.Second
	defaultReconnectInterval = 5 * time.Second
	maxReconnectInterval     = 60 * time.Second
	chunkRetention           = 30 * time.Second
)

// WSClientConfig holds timing parameters negotiated with Feishu's WS endpoint.
type WSClientConfig struct {
	ReconnectCount    int `json:"ReconnectCount"`
	ReconnectInterval int `json:"ReconnectInterval"`
	ReconnectNonce    int `json:"ReconnectNonce"`
	PingInterval      int `json:"PingInterval"`
}

// WSEventHandler handles one reassembled WebSocket data payload ("event" or "card").
// It returns an optional response body (used for card action responses) and HTTP-like status code.
type WSEventHandler func(ctx context.Context, msgType string, payload []byte) ([]byte, int)

// WSClient maintains a Feishu/Lark WebSocket long connection with heartbeat, chunk reassembly,
// immediate ACK, and exponential backoff reconnects.
type WSClient struct {
	appID     string
	appSecret string
	baseURL   string
	http      *http.Client
	dialer    *websocket.Dialer
	handler   WSEventHandler
	onStatus  func(status, message string)
	logger    *slog.Logger

	mu           sync.Mutex
	pingInterval time.Duration
	chunks       map[string]*chunkBuffer
}

type chunkBuffer struct {
	parts     [][]byte
	received  int
	createdAt time.Time
}

// WSClientOptions configures a Feishu long-connection client.
type WSClientOptions struct {
	Region     string
	BaseURL    string
	HTTPClient *http.Client
	Dialer     *websocket.Dialer
	OnStatus   func(status, message string)
	Logger     *slog.Logger
}

// NewWSClient constructs a WebSocket long-connection client for a Feishu/Lark app.
func NewWSClient(appID, appSecret string, handler WSEventHandler, opts WSClientOptions) *WSClient {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = OpenAPIBaseURL(opts.Region)
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: defaultHTTPTimeout}
	}
	dialer := opts.Dialer
	if dialer == nil {
		dialer = websocket.DefaultDialer
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &WSClient{
		appID:        strings.TrimSpace(appID),
		appSecret:    strings.TrimSpace(appSecret),
		baseURL:      base,
		http:         hc,
		dialer:       dialer,
		handler:      handler,
		onStatus:     opts.OnStatus,
		logger:       logger,
		pingInterval: defaultPingInterval,
		chunks:       map[string]*chunkBuffer{},
	}
}

// Run connects and stays connected until ctx is cancelled, automatically reconnecting on drops.
func (c *WSClient) Run(ctx context.Context) {
	backoff := defaultReconnectInterval
	for {
		if ctx.Err() != nil {
			c.notifyStatus("disconnected", "")
			return
		}
		c.notifyStatus("connecting", "")
		connected, err := c.connectAndServe(ctx)
		if ctx.Err() != nil {
			c.notifyStatus("disconnected", "")
			return
		}
		if connected {
			backoff = defaultReconnectInterval
		}
		errMsg := ""
		if err != nil {
			errMsg = err.Error()
			c.logger.Warn("feishu_ws_disconnected", "app_id", c.appID, "error", errMsg)
		}
		c.notifyStatus("error", errMsg)

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			c.notifyStatus("disconnected", "")
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxReconnectInterval {
			backoff = maxReconnectInterval
		}
	}
}

func (c *WSClient) notifyStatus(status, message string) {
	if c.onStatus != nil {
		c.onStatus(status, message)
	}
}

func (c *WSClient) fetchEndpoint(ctx context.Context) (string, int32, WSClientConfig, error) {
	body, err := json.Marshal(map[string]string{
		"AppID":     c.appID,
		"AppSecret": c.appSecret,
	})
	if err != nil {
		return "", 0, WSClientConfig{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/callback/ws/endpoint", bytes.NewReader(body))
	if err != nil {
		return "", 0, WSClientConfig{}, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("locale", "zh")

	resp, err := c.http.Do(req)
	if err != nil {
		return "", 0, WSClientConfig{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, WSClientConfig{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, WSClientConfig{}, &APIError{HTTPStatus: resp.StatusCode, Msg: strings.TrimSpace(string(raw))}
	}
	var parsed struct {
		apiStatus
		Data struct {
			URL          string         `json:"URL"`
			ClientConfig WSClientConfig `json:"ClientConfig"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", 0, WSClientConfig{}, fmt.Errorf("decode ws endpoint: %w", err)
	}
	if parsed.Code != 0 {
		return "", 0, WSClientConfig{}, &APIError{Code: parsed.Code, Msg: parsed.Msg}
	}
	if strings.TrimSpace(parsed.Data.URL) == "" {
		return "", 0, WSClientConfig{}, errors.New("feishu returned empty ws endpoint url")
	}
	var serviceID int32
	if u, err := url.Parse(parsed.Data.URL); err == nil {
		if sid, err := strconv.ParseInt(u.Query().Get("service_id"), 10, 32); err == nil {
			serviceID = int32(sid)
		}
	}
	return parsed.Data.URL, serviceID, parsed.Data.ClientConfig, nil
}

func (c *WSClient) connectAndServe(ctx context.Context) (bool, error) {
	wsURL, serviceID, cfg, err := c.fetchEndpoint(ctx)
	if err != nil {
		return false, err
	}
	if cfg.PingInterval > 0 {
		c.setPingInterval(time.Duration(cfg.PingInterval) * time.Second)
	}

	conn, _, err := c.dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = conn.Close() }()
	c.notifyStatus("connected", "")

	connCtx, cancelConn := context.WithCancel(ctx)
	defer cancelConn()

	var writeMu sync.Mutex
	writeFrame := func(frame Frame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteMessage(websocket.BinaryMessage, MarshalFrame(frame))
	}

	go func() {
		<-connCtx.Done()
		_ = conn.Close()
	}()

	// Periodic control ping loop.
	go func() {
		for {
			timer := time.NewTimer(c.getPingInterval())
			select {
			case <-connCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
				if err := writeFrame(Frame{
					Service: serviceID,
					Method:  frameMethodControl,
					Headers: []FrameHeader{{Key: headerType, Value: messageTypePing}},
				}); err != nil {
					cancelConn()
					return
				}
			}
		}
	}()

	readTimeout := func() time.Duration {
		timeout := c.getPingInterval()*2 + 30*time.Second
		if timeout < 60*time.Second {
			timeout = 60 * time.Second
		}
		return timeout
	}

	for {
		_ = conn.SetReadDeadline(time.Now().Add(readTimeout()))
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			return true, err
		}
		if msgType != websocket.BinaryMessage {
			continue
		}
		frame, err := UnmarshalFrame(data)
		if err != nil {
			c.logger.Debug("feishu_ws_frame_decode_failed", "error", err)
			continue
		}
		switch frame.Method {
		case frameMethodControl:
			if frame.Header(headerType) == messageTypePong && len(frame.Payload) > 0 {
				var nextCfg WSClientConfig
				if json.Unmarshal(frame.Payload, &nextCfg) == nil && nextCfg.PingInterval > 0 {
					c.setPingInterval(time.Duration(nextCfg.PingInterval) * time.Second)
				}
			}
		case frameMethodData:
			c.handleDataFrame(connCtx, frame, writeFrame)
		}
	}
}

func (c *WSClient) handleDataFrame(ctx context.Context, frame Frame, writeFrame func(Frame) error) {
	payload, complete := c.reassemble(frame)
	if !complete {
		return
	}
	evType := frame.Header(headerType)
	go func() {
		start := time.Now()
		var respData []byte
		statusCode := http.StatusOK
		if c.handler != nil {
			respData, statusCode = c.handler(ctx, evType, payload)
			if statusCode == 0 {
				statusCode = http.StatusOK
			}
		}
		ackBody := map[string]any{"code": statusCode}
		if len(respData) > 0 {
			ackBody["data"] = base64.StdEncoding.EncodeToString(respData)
		}
		encodedAck, _ := json.Marshal(ackBody)
		headers := make([]FrameHeader, len(frame.Headers)+1)
		copy(headers, frame.Headers)
		headers[len(frame.Headers)] = FrameHeader{
			Key:   headerBizRT,
			Value: strconv.FormatInt(time.Since(start).Milliseconds(), 10),
		}
		_ = writeFrame(Frame{
			SeqID:           frame.SeqID,
			LogID:           frame.LogID,
			Service:         frame.Service,
			Method:          frame.Method,
			Headers:         headers,
			PayloadEncoding: frame.PayloadEncoding,
			PayloadType:     frame.PayloadType,
			Payload:         encodedAck,
			LogIDNew:        frame.LogIDNew,
		})
	}()
}

func (c *WSClient) reassemble(frame Frame) ([]byte, bool) {
	sum, _ := strconv.Atoi(frame.Header(headerSum))
	seq, _ := strconv.Atoi(frame.Header(headerSeq))
	msgID := frame.Header(headerMessageID)
	if sum <= 1 || msgID == "" || seq < 0 || seq >= sum {
		return frame.Payload, true
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, buf := range c.chunks {
		if now.Sub(buf.createdAt) > chunkRetention {
			delete(c.chunks, k)
		}
	}
	buf, exists := c.chunks[msgID]
	if !exists || len(buf.parts) != sum {
		buf = &chunkBuffer{parts: make([][]byte, sum), createdAt: now}
		c.chunks[msgID] = buf
	}
	if buf.parts[seq] == nil {
		buf.received++
	}
	buf.parts[seq] = frame.Payload
	if buf.received < sum {
		return nil, false
	}
	delete(c.chunks, msgID)

	total := 0
	for _, p := range buf.parts {
		total += len(p)
	}
	combined := make([]byte, 0, total)
	for _, p := range buf.parts {
		combined = append(combined, p...)
	}
	return combined, true
}

func (c *WSClient) setPingInterval(d time.Duration) {
	if d < 10*time.Second {
		d = 10 * time.Second
	}
	c.mu.Lock()
	c.pingInterval = d
	c.mu.Unlock()
}

func (c *WSClient) getPingInterval() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pingInterval <= 0 {
		return defaultPingInterval
	}
	return c.pingInterval
}
