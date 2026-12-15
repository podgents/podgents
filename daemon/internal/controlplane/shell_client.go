package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// This file implements the interactive terminal protocol. Responses may carry cluster
// credentials for a pod terminal; they are used once to build a temporary kubeconfig and are
// never logged, forwarded or written to the Daemon ledger.

// ShellSession is one claimed terminal.
type ShellSession struct {
	ID      string     `json:"id"`
	Command string     `json:"command,omitempty"`
	Term    string     `json:"term,omitempty"`
	TTY     bool       `json:"tty"`
	Cols    int        `json:"cols,omitempty"`
	Rows    int        `json:"rows,omitempty"`
	Target  string     `json:"target"`
	Kube    *ShellKube `json:"kube,omitempty"`
}

// ShellKube is the cluster endpoint and exec credential for a pod terminal.
type ShellKube struct {
	APIServer string `json:"api_server"`
	CAPEM     string `json:"ca_pem"`
	Token     string `json:"token"`
	Namespace string `json:"namespace"`
	Pod       string `json:"pod"`
	Container string `json:"container,omitempty"`
}

// ShellFrame is a terminal frame; payload is base64 in JSON.
type ShellFrame struct {
	Seq     int64  `json:"seq,omitempty"`
	Stream  string `json:"stream"`
	Payload []byte `json:"payload"`
}

// ShellInput is one input poll result.
type ShellInput struct {
	Frames      []ShellFrame `json:"frames"`
	State       string       `json:"state"`
	CloseReason string       `json:"close_reason,omitempty"`
}

// ShellOutputAck reports whether an output batch was stored.
type ShellOutputAck struct {
	Accepted     bool   `json:"accepted"`
	PendingBytes int    `json:"pending_bytes,omitempty"`
	RetryAfterMS int    `json:"retry_after_ms,omitempty"`
	State        string `json:"state"`
}

func (c *Client) withTimeout(timeout time.Duration) *Client {
	clone := *c
	var transport http.RoundTripper = sharedControlPlaneTransport
	if c.HTTP != nil && c.HTTP.Transport != nil {
		transport = c.HTTP.Transport
	}
	clone.HTTP = &http.Client{
		Timeout:   timeout,
		Transport: transport,
	}
	return &clone
}

// ClaimShell claims a queued terminal for this machine. wait keeps the request open so a new
// terminal starts without a polling delay.
func (c *Client) ClaimShell(ctx context.Context, wait time.Duration) (*ShellSession, error) {
	if wait <= 0 {
		wait = 20 * time.Second
	}
	payload, err := json.Marshal(map[string]int{"wait_seconds": int(wait / time.Second)})
	if err != nil {
		return nil, err
	}
	var response struct {
		Session *ShellSession `json:"session"`
	}
	client := c.withTimeout(wait + 30*time.Second)
	if err := client.doJSON(ctx, http.MethodPost, "/api/v1/machines/shells/claim", bytes.NewReader(payload), &response); err != nil {
		return nil, err
	}
	return response.Session, nil
}

// ShellInput returns gateway input after the given sequence, waiting up to wait for new keys.
func (c *Client) ShellInput(ctx context.Context, sessionID string, after int64, wait time.Duration) (ShellInput, error) {
	if wait <= 0 {
		wait = 20 * time.Second
	}
	query := url.Values{}
	if after > 0 {
		query.Set("after", strconv.FormatInt(after, 10))
	}
	query.Set("wait", strconv.Itoa(int(wait/time.Second)))
	path := "/api/v1/machines/shells/" + url.PathEscape(sessionID) + "/input?" + query.Encode()
	var response ShellInput
	client := c.withTimeout(wait + 30*time.Second)
	if err := client.doJSON(ctx, http.MethodGet, path, nil, &response); err != nil {
		return ShellInput{}, err
	}
	return response, nil
}

// PostShellOutput uploads one output batch. The caller retries the same batch when the server
// reports backpressure until it is accepted.
func (c *Client) PostShellOutput(ctx context.Context, sessionID string, frames []ShellFrame) (ShellOutputAck, error) {
	payload, err := json.Marshal(map[string]any{"frames": frames})
	if err != nil {
		return ShellOutputAck{}, err
	}
	var response ShellOutputAck
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/machines/shells/"+url.PathEscape(sessionID)+"/output",
		bytes.NewReader(payload), &response)
	return response, err
}

// PostShellExit reports the shell process result.
func (c *Client) PostShellExit(ctx context.Context, sessionID string, exitCode int, errorCode, detail string) error {
	payload, err := json.Marshal(map[string]any{
		"exit_code": exitCode, "error_code": errorCode, "error_detail": detail,
	})
	if err != nil {
		return err
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/machines/shells/"+url.PathEscape(sessionID)+"/exit",
		bytes.NewReader(payload), nil)
}
