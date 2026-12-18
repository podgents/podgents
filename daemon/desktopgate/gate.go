// Package desktopgate intercepts foreground-requiring agent-desktop commands on the agent PATH
// and coordinates approval, window switching, and automatic focus restore through the desktop
// shell's loopback approval bridge.
package desktopgate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	EnvURL            = "PODGENTS_FOREGROUND_URL"
	EnvToken          = "PODGENTS_FOREGROUND_TOKEN"
	EnvOwner          = "PODGENTS_FOREGROUND_OWNER"
	EnvAgentID        = "PODGENTS_FOREGROUND_AGENT_ID"
	EnvAgentName      = "PODGENTS_FOREGROUND_AGENT"
	EnvTopicID        = "PODGENTS_FOREGROUND_TOPIC_ID"
	EnvTopicTitle     = "PODGENTS_FOREGROUND_TOPIC_TITLE"
	EnvLease          = "PODGENTS_FOREGROUND_LEASE"
	EnvRealBin        = "PODGENTS_REAL_AGENT_DESKTOP"
	EnvRealBrowserBin = "PODGENTS_REAL_AGENT_BROWSER"

	defaultAcquireTimeout = 120 * time.Second
	defaultLeaseTTL       = 90 * time.Second
	heartbeatInterval     = 20 * time.Second
	releaseTimeout        = 5 * time.Second
	maxResponseBytes      = 64 * 1024
	maxRefmapBytes        = 4 * 1024 * 1024
)

// CommandAnalysis describes whether an agent-desktop invocation needs foreground focus.
type CommandAnalysis struct {
	Command            string
	AppName            string
	WindowID           string
	WindowTitle        string
	SessionID          string
	Ref                string
	SnapshotID         string
	Reason             string
	Headed             bool
	RequiresForeground bool
}

// AcquireRequest asks the desktop shell to approve and focus a target native application.
type AcquireRequest struct {
	App         string `json:"app,omitempty"`
	WindowID    string `json:"window_id,omitempty"`
	WindowTitle string `json:"window_title,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Command     string `json:"command,omitempty"`
	OwnerID     string `json:"owner_id,omitempty"`
	AgentID     string `json:"agent_id,omitempty"`
	AgentName   string `json:"agent_name,omitempty"`
	TopicID     string `json:"topic_id,omitempty"`
	TopicTitle  string `json:"topic_title,omitempty"`
	TimeoutMs   int64  `json:"timeout_ms,omitempty"`
	TTLMs       int64  `json:"ttl_ms,omitempty"`
}

// CheckRequest verifies whether an existing foreground lease covers a target command/window.
type CheckRequest struct {
	LeaseID     string `json:"lease_id,omitempty"`
	OwnerID     string `json:"owner_id,omitempty"`
	App         string `json:"app,omitempty"`
	WindowID    string `json:"window_id,omitempty"`
	WindowTitle string `json:"window_title,omitempty"`
	Command     string `json:"command,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Heartbeat   bool   `json:"heartbeat"`
}

// AcquireResponse mirrors the loopback bridge's approval result.
type AcquireResponse struct {
	OK          bool   `json:"ok"`
	Status      string `json:"status"`
	LeaseID     string `json:"lease_id,omitempty"`
	Reused      bool   `json:"reused,omitempty"`
	TargetApp   string `json:"target_app,omitempty"`
	WindowID    string `json:"window_id,omitempty"`
	PreviousApp string `json:"previous_app,omitempty"`
	Focused     bool   `json:"focused,omitempty"`
	ExpiresAt   int64  `json:"expires_at,omitempty"`
	Code        string `json:"code,omitempty"`
	Message     string `json:"message,omitempty"`
}

// CheckResponse reports whether an existing foreground lease is still active or revoked.
type CheckResponse struct {
	OK        bool   `json:"ok"`
	Active    bool   `json:"active"`
	Revoked   bool   `json:"revoked"`
	LeaseID   string `json:"lease_id,omitempty"`
	TargetApp string `json:"target_app,omitempty"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
}

// ReleaseRequest ends a foreground lease (or all requests for an owner) and restores focus.
type ReleaseRequest struct {
	LeaseID string `json:"lease_id,omitempty"`
	OwnerID string `json:"owner_id,omitempty"`
	Restore *bool  `json:"restore,omitempty"`
}

// ReleaseResponse reports whether focus returned to the user's previous window.
type ReleaseResponse struct {
	OK          bool   `json:"ok"`
	Status      string `json:"status"`
	Restored    bool   `json:"restored"`
	PreviousApp string `json:"previous_app,omitempty"`
}

// StatusResponse exposes the current gate configuration and active/pending state.
type StatusResponse struct {
	OK              bool           `json:"ok"`
	RequireApproval bool           `json:"require_approval"`
	State           map[string]any `json:"state,omitempty"`
}

// Client talks to the desktop shell's loopback foreground approval bridge.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// IsShimInvocation reports whether argv0 addresses the agent-desktop shim.
func IsShimInvocation(argv0 string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(argv0)))
	return base == "agent-desktop" || base == "agent-desktop.exe"
}

// EnsureShim places an agent-desktop link in dir pointing at the current podgents executable.
// On Windows it falls back to a hard link or copy when unprivileged symlinks are unavailable.
func EnsureShim(dir, executable string) (string, error) {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(executable) == "" {
		return "", errors.New("shim directory and executable are required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := "agent-desktop"
	if runtime.GOOS == "windows" {
		name = "agent-desktop.exe"
	}
	target := filepath.Join(dir, name)
	if executableInfo, err := os.Stat(executable); err == nil {
		if targetInfo, targetErr := os.Stat(target); targetErr == nil && os.SameFile(executableInfo, targetInfo) {
			return dir, nil
		}
	}
	_ = os.Remove(target)
	if runtime.GOOS == "windows" {
		if err := os.Link(executable, target); err == nil {
			return dir, nil
		}
		return dir, copyExecutable(executable, target)
	}
	if err := os.Symlink(executable, target); err != nil {
		return "", err
	}
	return dir, nil
}

// ClientFromEnv constructs a loopback client from environment variables, or returns nil when unconfigured.
func ClientFromEnv(getenv func(string) string) (*Client, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	rawURL := strings.TrimRight(strings.TrimSpace(getenv(EnvURL)), "/")
	token := strings.TrimSpace(getenv(EnvToken))
	if rawURL == "" || token == "" {
		return nil, nil
	}
	if err := validateLoopbackURL(rawURL); err != nil {
		return nil, err
	}
	return &Client{
		baseURL: rawURL,
		token:   token,
		http:    &http.Client{},
	}, nil
}

// ReleaseOwnerFromEnv best-effort releases any foreground leases or pending requests held by ownerID.
func ReleaseOwnerFromEnv(ownerID string) {
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return
	}
	client, err := ClientFromEnv(os.Getenv)
	if err != nil || client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), releaseTimeout)
	defer cancel()
	restore := true
	_, _ = client.Release(ctx, ReleaseRequest{OwnerID: ownerID, Restore: &restore})
}

// Acquire requests approval from the desktop shell and waits until resolved or ctx cancels.
func (c *Client) Acquire(ctx context.Context, req AcquireRequest) (AcquireResponse, error) {
	var resp AcquireResponse
	status, err := c.doJSON(ctx, http.MethodPost, "/v1/foreground/acquire", req, &resp)
	if err != nil {
		return resp, err
	}
	if status == http.StatusUnauthorized {
		return resp, errors.New("foreground bridge rejected bearer token")
	}
	if resp.Status == "" && status >= 400 {
		return resp, fmt.Errorf("foreground bridge returned HTTP %d", status)
	}
	return resp, nil
}

// Check verifies whether a lease or owner still holds foreground access and optionally extends its TTL.
func (c *Client) Check(ctx context.Context, leaseID, ownerID, app string, heartbeat bool) (CheckResponse, error) {
	return c.CheckTarget(ctx, CheckRequest{
		LeaseID:   leaseID,
		OwnerID:   ownerID,
		App:       app,
		Heartbeat: heartbeat,
	})
}

// CheckTarget verifies whether an active foreground lease covers the specific target app/window
// and reports live command telemetry to the desktop shell.
func (c *Client) CheckTarget(ctx context.Context, req CheckRequest) (CheckResponse, error) {
	payload := CheckRequest{
		LeaseID:     strings.TrimSpace(req.LeaseID),
		OwnerID:     strings.TrimSpace(req.OwnerID),
		App:         strings.TrimSpace(req.App),
		WindowID:    strings.TrimSpace(req.WindowID),
		WindowTitle: strings.TrimSpace(req.WindowTitle),
		Command:     strings.TrimSpace(req.Command),
		Reason:      strings.TrimSpace(req.Reason),
		Heartbeat:   req.Heartbeat,
	}
	var resp CheckResponse
	status, err := c.doJSON(ctx, http.MethodPost, "/v1/foreground/check", payload, &resp)
	if err != nil {
		return resp, err
	}
	if status == http.StatusUnauthorized {
		return resp, errors.New("foreground bridge rejected bearer token")
	}
	return resp, nil
}

// Release releases a foreground lease and restores the user's previous window when requested.
func (c *Client) Release(ctx context.Context, req ReleaseRequest) (ReleaseResponse, error) {
	var resp ReleaseResponse
	status, err := c.doJSON(ctx, http.MethodPost, "/v1/foreground/release", req, &resp)
	if err != nil {
		return resp, err
	}
	if status == http.StatusUnauthorized {
		return resp, errors.New("foreground bridge rejected bearer token")
	}
	return resp, nil
}

// Status returns the current bridge configuration and active/pending state.
func (c *Client) Status(ctx context.Context) (StatusResponse, error) {
	var resp StatusResponse
	status, err := c.doJSON(ctx, http.MethodGet, "/v1/foreground/status", nil, &resp)
	if err != nil {
		return resp, err
	}
	if status >= 400 {
		return resp, fmt.Errorf("foreground bridge returned HTTP %d", status)
	}
	return resp, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return resp.StatusCode, err
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		_ = json.Unmarshal(raw, out)
	}
	return resp.StatusCode, nil
}

func validateLoopbackURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid foreground bridge URL: %w", err)
	}
	if parsed.Scheme != "http" {
		return errors.New("foreground bridge URL must use http")
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("foreground bridge URL must target loopback")
	}
	return nil
}

func copyExecutable(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(target)
		return err
	}
	return out.Close()
}
