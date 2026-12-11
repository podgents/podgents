package feishu

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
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
	frameMethodControl int32 = 0
	frameMethodData    int32 = 1

	headerType      = "type"
	headerMessageID = "message_id"
	headerSum       = "sum"
	headerSeq       = "seq"
	headerBizRT     = "biz_rt"

	messageTypeEvent = "event"
	messageTypeCard  = "card"
	messageTypePing  = "ping"
	messageTypePong  = "pong"

	defaultPingInterval      = 120 * time.Second
	defaultReconnectInterval = 5 * time.Second
	maxReconnectInterval     = 60 * time.Second
	chunkRetention           = 30 * time.Second
)

// FrameHeader is one key/value metadata entry inside a pbbp2 Frame.
type FrameHeader struct {
	Key   string
	Value string
}

// Frame models the Feishu pbbp2 binary WebSocket protobuf envelope.
type Frame struct {
	SeqID           uint64
	LogID           uint64
	Service         int32
	Method          int32
	Headers         []FrameHeader
	PayloadEncoding string
	PayloadType     string
	Payload         []byte
	LogIDNew        string
}

// Header returns the first header value matching key.
func (f Frame) Header(key string) string {
	for _, h := range f.Headers {
		if h.Key == key {
			return h.Value
		}
	}
	return ""
}

// MarshalFrame serializes a Frame into pbbp2 protobuf wire format.
func MarshalFrame(f Frame) []byte {
	var out []byte
	if f.SeqID != 0 {
		out = appendVarintField(out, 1, f.SeqID)
	}
	if f.LogID != 0 {
		out = appendVarintField(out, 2, f.LogID)
	}
	if f.Service != 0 {
		out = appendVarintField(out, 3, uint64(uint32(f.Service)))
	}
	if f.Method != 0 {
		out = appendVarintField(out, 4, uint64(uint32(f.Method)))
	}
	for _, h := range f.Headers {
		var hb []byte
		if h.Key != "" {
			hb = appendBytesField(hb, 1, []byte(h.Key))
		}
		if h.Value != "" {
			hb = appendBytesField(hb, 2, []byte(h.Value))
		}
		out = appendBytesField(out, 5, hb)
	}
	if f.PayloadEncoding != "" {
		out = appendBytesField(out, 6, []byte(f.PayloadEncoding))
	}
	if f.PayloadType != "" {
		out = appendBytesField(out, 7, []byte(f.PayloadType))
	}
	if len(f.Payload) > 0 {
		out = appendBytesField(out, 8, f.Payload)
	}
	if f.LogIDNew != "" {
		out = appendBytesField(out, 9, []byte(f.LogIDNew))
	}
	return out
}

// UnmarshalFrame decodes a pbbp2 protobuf binary frame.
func UnmarshalFrame(raw []byte) (Frame, error) {
	var f Frame
	i := 0
	for i < len(raw) {
		tag, n := binary.Uvarint(raw[i:])
		if n <= 0 {
			return Frame{}, errors.New("invalid protobuf field tag")
		}
		i += n
		fieldNum := tag >> 3
		wireType := tag & 0x7
		switch wireType {
		case 0:
			val, vn := binary.Uvarint(raw[i:])
			if vn <= 0 {
				return Frame{}, errors.New("invalid protobuf varint")
			}
			i += vn
			switch fieldNum {
			case 1:
				f.SeqID = val
			case 2:
				f.LogID = val
			case 3:
				f.Service = int32(val)
			case 4:
				f.Method = int32(val)
			}
		case 2:
			length, ln := binary.Uvarint(raw[i:])
			if ln <= 0 || int(length) < 0 || i+ln+int(length) > len(raw) {
				return Frame{}, errors.New("invalid protobuf length-delimited field")
			}
			i += ln
			slice := raw[i : i+int(length)]
			i += int(length)
			switch fieldNum {
			case 5:
				h, err := unmarshalFrameHeader(slice)
				if err != nil {
					return Frame{}, err
				}
				f.Headers = append(f.Headers, h)
			case 6:
				f.PayloadEncoding = string(slice)
			case 7:
				f.PayloadType = string(slice)
			case 8:
				cp := make([]byte, len(slice))
				copy(cp, slice)
				f.Payload = cp
			case 9:
				f.LogIDNew = string(slice)
			}
		case 1:
			if i+8 > len(raw) {
				return Frame{}, errors.New("truncated 64-bit field")
			}
			i += 8
		case 5:
			if i+4 > len(raw) {
				return Frame{}, errors.New("truncated 32-bit field")
			}
			i += 4
		default:
			return Frame{}, fmt.Errorf("unsupported protobuf wire type %d", wireType)
		}
	}
	return f, nil
}

func unmarshalFrameHeader(raw []byte) (FrameHeader, error) {
	var h FrameHeader
	i := 0
	for i < len(raw) {
		tag, n := binary.Uvarint(raw[i:])
		if n <= 0 {
			return FrameHeader{}, errors.New("invalid header tag")
		}
		i += n
		fieldNum := tag >> 3
		wireType := tag & 0x7
		switch wireType {
		case 2:
			length, ln := binary.Uvarint(raw[i:])
			if ln <= 0 || i+ln+int(length) > len(raw) {
				return FrameHeader{}, errors.New("invalid header string")
			}
			i += ln
			val := string(raw[i : i+int(length)])
			i += int(length)
			switch fieldNum {
			case 1:
				h.Key = val
			case 2:
				h.Value = val
			}
		case 0:
			_, vn := binary.Uvarint(raw[i:])
			if vn <= 0 {
				return FrameHeader{}, errors.New("invalid header varint")
			}
			i += vn
		default:
			return FrameHeader{}, fmt.Errorf("unsupported header wire type %d", wireType)
		}
	}
	return h, nil
}

func appendVarintField(dst []byte, fieldNum uint64, val uint64) []byte {
	dst = binary.AppendUvarint(dst, (fieldNum<<3)|0)
	return binary.AppendUvarint(dst, val)
}

func appendBytesField(dst []byte, fieldNum uint64, data []byte) []byte {
	dst = binary.AppendUvarint(dst, (fieldNum<<3)|2)
	dst = binary.AppendUvarint(dst, uint64(len(data)))
	return append(dst, data...)
}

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
		Code int    `json:"code"`
		Msg  string `json:"msg"`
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
			interval := c.getPingInterval()
			timer := time.NewTimer(interval)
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
		headers := append([]FrameHeader{}, frame.Headers...)
		headers = append(headers, FrameHeader{
			Key:   headerBizRT,
			Value: strconv.FormatInt(time.Since(start).Milliseconds(), 10),
		})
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
	var combined bytes.Buffer
	for _, p := range buf.parts {
		combined.Write(p)
	}
	return combined.Bytes(), true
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
