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

// BotStageSession describes one on-demand remote browser/desktop relay session claimed by a Daemon.
type BotStageSession struct {
	ID             string `json:"id"`
	AgentID        string `json:"agent_id"`
	SessionName    string `json:"session_name"`
	MaxFPS         int    `json:"max_fps"`
	MaxWidth       int    `json:"max_width"`
	Quality        int    `json:"quality"`
	ScreenshotOnly bool   `json:"screenshot_only,omitempty"`
	ScreenshotSeq  int64  `json:"screenshot_seq,omitempty"`
}

// BotStageInput is one mouse or keyboard command authorized by the control plane.
type BotStageInput struct {
	Seq        int64  `json:"seq"`
	Type       string `json:"type"`
	EventType  string `json:"event_type"`
	X          int    `json:"x,omitempty"`
	Y          int    `json:"y,omitempty"`
	Button     string `json:"button,omitempty"`
	ClickCount int    `json:"click_count,omitempty"`
	DeltaX     int    `json:"delta_x,omitempty"`
	DeltaY     int    `json:"delta_y,omitempty"`
	Modifiers  int    `json:"modifiers,omitempty"`
	Key        string `json:"key,omitempty"`
	Code       string `json:"code,omitempty"`
	Text       string `json:"text,omitempty"`
}

// BotStageCommands is one long-poll response carrying pending inputs, stream settings, and lifecycle state.
type BotStageCommands struct {
	State         string          `json:"state"`
	CloseReason   string          `json:"close_reason,omitempty"`
	MaxFPS        int             `json:"max_fps"`
	MaxWidth      int             `json:"max_width"`
	Quality       int             `json:"quality"`
	ScreenshotSeq int64           `json:"screenshot_seq"`
	Inputs        []BotStageInput `json:"inputs"`
}

// BotStageFrameUpload carries one compressed frame or waiting/error status heartbeat to the server.
type BotStageFrameUpload struct {
	Status      string `json:"status,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	DataBase64  string `json:"data_base64,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	URL         string `json:"url,omitempty"`
	Title       string `json:"title,omitempty"`
	Source      string `json:"source,omitempty"`
	ErrorCode   string `json:"error_code,omitempty"`
	ErrorDetail string `json:"error_detail,omitempty"`
}

// BotStageFrameAck returns the current viewer state and effective stream parameters after a frame upload.
type BotStageFrameAck struct {
	State         string `json:"state"`
	CloseReason   string `json:"close_reason,omitempty"`
	ViewerCount   int    `json:"viewer_count"`
	MaxFPS        int    `json:"max_fps"`
	MaxWidth      int    `json:"max_width"`
	Quality       int    `json:"quality"`
	ScreenshotSeq int64  `json:"screenshot_seq"`
}

// ClaimBotStage long-polls for an active viewer subscription on this machine.
func (c *Client) ClaimBotStage(ctx context.Context, wait time.Duration) (*BotStageSession, error) {
	if wait <= 0 {
		wait = 20 * time.Second
	}
	payload, err := json.Marshal(map[string]int{"wait_seconds": int(wait / time.Second)})
	if err != nil {
		return nil, err
	}
	var response struct {
		Session *BotStageSession `json:"session"`
	}
	client := c.withTimeout(wait + 30*time.Second)
	if err := client.doJSON(ctx, http.MethodPost, "/api/v1/machines/bot-stage/claim", bytes.NewReader(payload), &response); err != nil {
		return nil, err
	}
	return response.Session, nil
}

// BotStageCommands long-polls for pending controller inputs, config updates, screenshot requests, or closure.
func (c *Client) BotStageCommands(ctx context.Context, sessionID string, after int64, fps, width, quality int, screenshotSeq int64, wait time.Duration) (BotStageCommands, error) {
	if wait <= 0 {
		wait = 20 * time.Second
	}
	query := url.Values{}
	if after > 0 {
		query.Set("after", strconv.FormatInt(after, 10))
	}
	if fps > 0 {
		query.Set("fps", strconv.Itoa(fps))
	}
	if width > 0 {
		query.Set("width", strconv.Itoa(width))
	}
	if quality > 0 {
		query.Set("quality", strconv.Itoa(quality))
	}
	if screenshotSeq > 0 {
		query.Set("screenshot_seq", strconv.FormatInt(screenshotSeq, 10))
	}
	query.Set("wait", strconv.Itoa(int(wait/time.Second)))
	path := "/api/v1/machines/bot-stage/" + url.PathEscape(sessionID) + "/commands?" + query.Encode()
	var response BotStageCommands
	client := c.withTimeout(wait + 30*time.Second)
	if err := client.doJSON(ctx, http.MethodGet, path, nil, &response); err != nil {
		return BotStageCommands{}, err
	}
	return response, nil
}

// PostBotStageFrame uploads one compressed frame or status heartbeat for a claimed stage session.
func (c *Client) PostBotStageFrame(ctx context.Context, sessionID string, upload BotStageFrameUpload) (BotStageFrameAck, error) {
	payload, err := json.Marshal(upload)
	if err != nil {
		return BotStageFrameAck{}, err
	}
	var response BotStageFrameAck
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/machines/bot-stage/"+url.PathEscape(sessionID)+"/frame",
		bytes.NewReader(payload), &response)
	return response, err
}

// PostBotStageClose informs the control plane that the Daemon ended a claimed stage session.
func (c *Client) PostBotStageClose(ctx context.Context, sessionID, reason, errorCode, detail string) error {
	payload, err := json.Marshal(map[string]any{
		"reason":       reason,
		"error_code":   errorCode,
		"error_detail": detail,
	})
	if err != nil {
		return err
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/machines/bot-stage/"+url.PathEscape(sessionID)+"/close",
		bytes.NewReader(payload), nil)
}
