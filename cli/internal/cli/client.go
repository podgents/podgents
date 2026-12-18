package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const maxPooledBufCap = 64 << 10

var sharedTransport = newSharedTransport()

func newSharedTransport() *http.Transport {
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		t := base.Clone()
		t.MaxIdleConns, t.MaxIdleConnsPerHost, t.IdleConnTimeout = 64, 16, 90*time.Second
		return t
	}
	return &http.Transport{MaxIdleConns: 64, MaxIdleConnsPerHost: 16, IdleConnTimeout: 90 * time.Second}
}

var bufPool = sync.Pool{New: func() any { return bytes.NewBuffer(make([]byte, 0, 2048)) }}

func acquireBuffer() *bytes.Buffer {
	buf := bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	return buf
}

func releaseBuffer(buf *bytes.Buffer) {
	if buf.Cap() <= maxPooledBufCap {
		buf.Reset()
		bufPool.Put(buf)
	}
}

// Client is the CLI's control-plane HTTP client.
type Client struct {
	BaseURL, Token, OperationID string
	HTTP                        *http.Client
}

// NewClient constructs a client sharing the pooled keep-alive transport.
func NewClient(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 20 * time.Second, Transport: sharedTransport},
	}
}

// WithNoTimeout returns a copy without an overall timeout for streaming and large transfers.
func (c *Client) WithNoTimeout() *Client {
	clone := *c
	transport := http.RoundTripper(sharedTransport)
	if c.HTTP != nil && c.HTTP.Transport != nil {
		transport = c.HTTP.Transport
	}
	clone.HTTP = &http.Client{Transport: transport}
	return &clone
}

func (c *Client) httpClientFor(ctx context.Context) *http.Client {
	if c.HTTP == nil {
		return &http.Client{Timeout: 20 * time.Second, Transport: sharedTransport}
	}
	if _, ok := ctx.Deadline(); ok && c.HTTP.Timeout > 0 {
		clone := *c.HTTP
		clone.Timeout = 0
		return &clone
	}
	return c.HTTP
}

func (c *Client) applyHeaders(req *http.Request, accept, contentType, idempotencyKey string, ifMatch int) {
	if accept == "" {
		accept = "application/json"
	}
	req.Header.Set("Accept", accept)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	if ifMatch > 0 {
		req.Header.Set("If-Match", strconv.Itoa(ifMatch))
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if id := strings.TrimSpace(c.OperationID); id != "" {
		req.Header.Set("X-PodGents-Operation-Id", id)
	}
}

// ServerError is a contract error returned by the control plane.
type ServerError struct {
	Status                        int
	Code                          v1.ErrorCode
	MessageKey, RequestID, TraceID string
	Retryable                     bool
	Details                       map[string]any
}

func (e *ServerError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("server error (http %d)", e.Status)
	}
	if reason := e.Reason(); reason != "" {
		return fmt.Sprintf("server error %s (http %d): %s", e.Code, e.Status, reason)
	}
	return fmt.Sprintf("server error %s (http %d)", e.Code, e.Status)
}

func (e *ServerError) APIError() v1.APIError {
	code := e.Code
	if code == "" {
		code = v1.ErrUnavailable
	}
	apiErr := v1.NewAPIError(code, e.Details)
	apiErr.MessageKey, apiErr.Retryable, apiErr.RequestID, apiErr.TraceID = e.MessageKey, e.Retryable, e.RequestID, e.TraceID
	return apiErr
}

func (e *ServerError) Reason() string { reason, _ := e.Details["reason"].(string); return reason }

// NewIdempotencyKey generates a unique idempotency key for write requests.
func NewIdempotencyKey() string { return newIdempotencyKey() }

func newIdempotencyKey() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("cli-%d", time.Now().UnixNano())
	}
	var out [36]byte
	copy(out[:4], "cli-")
	hex.Encode(out[4:], buf[:])
	return string(out[:])
}

func decodeServerError(status int, body []byte) error {
	var env struct {
		Error struct {
			Code       v1.ErrorCode   `json:"code"`
			MessageKey string         `json:"message_key"`
			Retryable  bool           `json:"retryable"`
			RequestID  string         `json:"request_id"`
			TraceID    string         `json:"trace_id"`
			Details    map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil || env.Error.Code == "" {
		return &ServerError{Status: status, Code: v1.ErrUnavailable}
	}
	return &ServerError{
		Status: status, Code: env.Error.Code, MessageKey: env.Error.MessageKey,
		Retryable: env.Error.Retryable, RequestID: env.Error.RequestID, TraceID: env.Error.TraceID, Details: env.Error.Details,
	}
}

// Request describes one control-plane API call.
type Request struct {
	Method, Path, IdempotencyKey, Accept string
	Query                                url.Values
	Body                                 any
	IfMatch                              int
}

// Response preserves status code, response headers, and raw payload bytes.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

func (r Request) URL() string {
	if len(r.Query) == 0 {
		return r.Path
	}
	return r.Path + "?" + r.Query.Encode()
}

func (c *Client) readResponse(response *http.Response, limit int64, target any) (Response, error) {
	defer func() { _ = response.Body.Close() }()
	respBuf := acquireBuffer()
	defer releaseBuffer(respBuf)
	if _, err := respBuf.ReadFrom(io.LimitReader(response.Body, limit)); err != nil {
		return Response{}, err
	}
	payload := append([]byte(nil), respBuf.Bytes()...)
	result := Response{Status: response.StatusCode, Header: response.Header, Body: payload}
	if response.StatusCode >= 400 {
		return result, decodeServerError(response.StatusCode, payload)
	}
	if target != nil && len(payload) > 0 {
		if err := json.Unmarshal(payload, target); err != nil {
			return result, fmt.Errorf("decode response: %w", err)
		}
	}
	return result, nil
}

// Do executes a control-plane request and decodes the JSON response into target.
func (c *Client) Do(ctx context.Context, req Request, target any) (Response, error) {
	var bodyReader io.Reader
	contentType := ""
	if req.Body != nil {
		reqBuf := acquireBuffer()
		defer releaseBuffer(reqBuf)
		if err := json.NewEncoder(reqBuf).Encode(req.Body); err != nil {
			return Response{}, err
		}
		data := reqBuf.Bytes()
		if len(data) > 0 && data[len(data)-1] == '\n' {
			data = data[:len(data)-1]
		}
		bodyReader, contentType = bytes.NewReader(data), "application/json"
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, c.BaseURL+req.URL(), bodyReader)
	if err != nil {
		return Response{}, err
	}
	c.applyHeaders(httpReq, req.Accept, contentType, req.IdempotencyKey, req.IfMatch)
	response, err := c.httpClientFor(ctx).Do(httpReq)
	if err != nil {
		return Response{}, err
	}
	return c.readResponse(response, 32<<20, target)
}

// DoStream executes a request and returns the open response stream.
func (c *Client) DoStream(ctx context.Context, req Request) (*http.Response, error) {
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, c.BaseURL+req.URL(), nil)
	if err != nil {
		return nil, err
	}
	c.applyHeaders(httpReq, req.Accept, "", "", 0)
	response, err := c.httpClientFor(ctx).Do(httpReq)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 400 {
		defer func() { _ = response.Body.Close() }()
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		return response, decodeServerError(response.StatusCode, payload)
	}
	return response, nil
}

// UploadFile uploads a local file via multipart form data and returns server metadata.
func (c *Client) UploadFile(ctx context.Context, workspaceID, filePath, name, contentType string) (map[string]any, error) {
	handle, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = handle.Close() }()
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	if strings.TrimSpace(name) == "" {
		name = filepath.Base(filePath)
	}
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(part, handle); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/v1/workspaces/"+workspaceID+"/files", &buffer)
	if err != nil {
		return nil, err
	}
	c.applyHeaders(httpReq, "application/json", writer.FormDataContentType(), newIdempotencyKey(), 0)
	if contentType != "" {
		httpReq.Header.Set("X-PodGents-File-Content-Type", contentType)
	}
	response, err := c.httpClientFor(ctx).Do(httpReq)
	if err != nil {
		return nil, err
	}
	var meta map[string]any
	_, err = c.readResponse(response, 8<<20, &meta)
	return meta, err
}

// OpenFile opens the binary content stream for a workspace file.
func (c *Client) OpenFile(ctx context.Context, workspaceID, fileID string) (*http.Response, error) {
	return c.DoStream(ctx, Request{
		Method: http.MethodGet,
		Path:   "/api/v1/workspaces/" + workspaceID + "/files/" + url.PathEscape(fileID) + "/content",
		Accept: "application/octet-stream",
	})
}
