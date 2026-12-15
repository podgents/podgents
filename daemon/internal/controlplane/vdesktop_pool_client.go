package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// ClaimVDesktopCommand long-polls for a pending pooled virtual desktop command targeting this machine.
func (c *Client) ClaimVDesktopCommand(ctx context.Context, wait time.Duration) (*v1.VirtualDesktopCommand, error) {
	if wait <= 0 {
		wait = 25 * time.Second
	}
	payload, err := json.Marshal(map[string]int{"wait_seconds": int(wait / time.Second)})
	if err != nil {
		return nil, err
	}
	var response struct {
		Command *v1.VirtualDesktopCommand `json:"command"`
	}
	client := c.withTimeout(wait + 30*time.Second)
	if err := client.doJSON(ctx, http.MethodPost, "/api/v1/machines/vdesktop/commands/claim", bytes.NewReader(payload), &response); err != nil {
		return nil, err
	}
	return response.Command, nil
}

// DownloadVDesktopPayload streams the inbound file payload for a claimed copy_in command.
func (c *Client) DownloadVDesktopPayload(ctx context.Context, commandID string) (io.ReadCloser, error) {
	reqURL := c.BaseURL + "/api/v1/machines/vdesktop/commands/" + url.PathEscape(commandID) + "/payload"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	httpClient := c.withTimeout(2 * time.Minute).HTTP
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		return nil, decodeError(resp.StatusCode, raw)
	}
	return resp.Body, nil
}

// UploadVDesktopPayload uploads the extracted file bytes for a claimed copy_out command.
func (c *Client) UploadVDesktopPayload(ctx context.Context, commandID string, body io.Reader, size int64) error {
	reqURL := c.BaseURL + "/api/v1/machines/vdesktop/commands/" + url.PathEscape(commandID) + "/payload"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, body)
	if err != nil {
		return err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	httpClient := c.withTimeout(2 * time.Minute).HTTP
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return decodeError(resp.StatusCode, raw)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

// PostVDesktopResult reports the outcome of a claimed pooled virtual desktop command.
func (c *Client) PostVDesktopResult(ctx context.Context, commandID string, res v1.VirtualDesktopCommandResult) error {
	payload, err := json.Marshal(res)
	if err != nil {
		return fmt.Errorf("encode vdesktop result: %w", err)
	}
	client := c.withTimeout(30 * time.Second)
	return client.doJSON(ctx, http.MethodPost, "/api/v1/machines/vdesktop/commands/"+url.PathEscape(commandID)+"/result",
		bytes.NewReader(payload), nil)
}
