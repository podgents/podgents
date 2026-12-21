// Package botstage implements the on-demand control-plane relay between remote machine Daemons
// and authenticated Web workbench viewers for live browser/desktop previews and interactive
// human takeover with a strict single-controller mutex.
package botstage

import (
	"log/slog"
	"time"
)

const (
	// Stream lifecycle states reported to viewers.
	StreamWaitingDaemon  = "waiting_daemon"
	StreamWaitingSession = "waiting_session"
	StreamLive           = "live"
	StreamStopped        = "stopped"
	StreamError          = "error"

	// Relay session transport states reported to Daemons.
	SessionQueued = "queued"
	SessionActive = "active"
	SessionClosed = "closed"

	DefaultMaxFPS     = 4
	MinMaxFPS         = 1
	MaxMaxFPS         = 15
	DefaultMaxWidth   = 800
	MinMaxWidth       = 320
	MaxMaxWidth       = 1920
	DefaultQuality    = 72
	MinQuality        = 40
	MaxQuality        = 90
	MaxFrameBytes     = 1 << 20 // 1 MiB raw JPEG limit.
	maxInputQueue     = 128
	maxInputTextRunes = 256
	maxInputKeyLen    = 64
	maxURLBytes       = 2048
	maxTitleRunes     = 200
)

// Options tunes relay limits and disconnect/idle timeouts. Zero values use safe defaults.
type Options struct {
	Now                   func() time.Time
	Logger                *slog.Logger
	MaxSessionsPerMachine int
	MaxViewersPerSession  int
	DaemonSilence         time.Duration
	ClaimTimeout          time.Duration
	SessionTTL            time.Duration
	ControlIdleTimeout    time.Duration
	// OnControlReleased is invoked asynchronously whenever a controller lease ends via timeout,
	// daemon drop, or forced release.
	OnControlReleased func(info ControlReleaseInfo)
}

// StreamConfig expresses one viewer's desired frame rate and compression bounds.
type StreamConfig struct {
	MaxFPS   int `json:"max_fps,omitempty"`
	MaxWidth int `json:"max_width,omitempty"`
	Quality  int `json:"quality,omitempty"`
}

// NormalizeStreamConfig fills zero fields with defaults and clamps every field into safe bounds.
func NormalizeStreamConfig(in StreamConfig) StreamConfig {
	return StreamConfig{
		MaxFPS:   clampDefault(in.MaxFPS, DefaultMaxFPS, MinMaxFPS, MaxMaxFPS),
		MaxWidth: clampDefault(in.MaxWidth, DefaultMaxWidth, MinMaxWidth, MaxMaxWidth),
		Quality:  clampDefault(in.Quality, DefaultQuality, MinQuality, MaxQuality),
	}
}

func clampDefault(val, def, minVal, maxVal int) int {
	if val <= 0 {
		val = def
	}
	return min(max(val, minVal), maxVal)
}

// ViewerTarget binds a viewer attachment to an authorized workspace, Bot, machine, and browser session.
type ViewerTarget struct {
	WorkspaceID string
	AgentID     string
	MachineID   string
	MachineName string
	SessionName string
	UserID      string
	UserName    string
	Config      StreamConfig
}

// ControllerInfo describes the single active human controller of a Bot's remote stage.
type ControllerInfo struct {
	UserID     string    `json:"user_id"`
	UserName   string    `json:"user_name,omitempty"`
	ViewerID   string    `json:"viewer_id,omitempty"`
	TakeoverID string    `json:"takeover_id,omitempty"`
	AcquiredAt time.Time `json:"acquired_at"`
}

// ControlReleaseInfo summarizes a finished control lease for audit logging and takeover sync.
// Raw typed keyboard content is never recorded.
type ControlReleaseInfo struct {
	WorkspaceID string
	AgentID     string
	SessionID   string
	SessionName string
	TakeoverID  string
	UserID      string
	UserName    string
	ViewerID    string
	Reason      string
	InputCount  int64
	Duration    time.Duration
}

// Frame is one compressed JPEG frame delivered by a Daemon.
type Frame struct {
	Seq         int64     `json:"seq"`
	Data        []byte    `json:"-"`
	DataBase64  string    `json:"data,omitempty"`
	ContentType string    `json:"content_type"`
	Width       int       `json:"width"`
	Height      int       `json:"height"`
	URL         string    `json:"url,omitempty"`
	Title       string    `json:"title,omitempty"`
	Source      string    `json:"source,omitempty"` // "stream" | "screenshot"
	CapturedAt  time.Time `json:"captured_at"`
}

// StateSnapshot is pushed to every connected viewer whenever session, viewer, or controller state changes.
type StateSnapshot struct {
	SessionID        string          `json:"session_id,omitempty"`
	StreamState      string          `json:"stream_state"`
	SessionName      string          `json:"session_name"`
	MachineID        string          `json:"machine_id,omitempty"`
	MachineName      string          `json:"machine_name,omitempty"`
	ViewerCount      int             `json:"viewer_count"`
	Controller       *ControllerInfo `json:"controller"`
	YouAreController bool            `json:"you_are_controller"`
	URL              string          `json:"url,omitempty"`
	Title            string          `json:"title,omitempty"`
	Width            int             `json:"width,omitempty"`
	Height           int             `json:"height,omitempty"`
	ErrorCode        string          `json:"error_code,omitempty"`
	ErrorDetail      string          `json:"error_detail,omitempty"`
}

// StatusSnapshot is the read-only stage summary returned by GET .../bot/stage.
type StatusSnapshot struct {
	SessionID   string          `json:"session_id,omitempty"`
	SessionName string          `json:"session_name"`
	StreamState string          `json:"stream_state"`
	Streaming   bool            `json:"streaming"`
	ViewerCount int             `json:"viewer_count"`
	HasFrame    bool            `json:"has_frame"`
	FrameURL    string          `json:"frame_url,omitempty"`
	FrameTitle  string          `json:"frame_title,omitempty"`
	FrameWidth  int             `json:"frame_width,omitempty"`
	FrameHeight int             `json:"frame_height,omitempty"`
	FrameAt     *time.Time      `json:"frame_at,omitempty"`
	Controller  *ControllerInfo `json:"controller"`
}

// InputCommand is one validated mouse or keyboard action queued for the Daemon.
type InputCommand struct {
	Seq        int64  `json:"seq"`
	Type       string `json:"type"`       // "input_mouse" | "input_keyboard"
	EventType  string `json:"event_type"` // mousePressed|mouseReleased|mouseMoved|mouseWheel|keyDown|keyUp|char
	X          int    `json:"x,omitempty"`
	Y          int    `json:"y,omitempty"`
	Button     string `json:"button,omitempty"` // left|middle|right
	ClickCount int    `json:"click_count,omitempty"`
	DeltaX     int    `json:"delta_x,omitempty"`
	DeltaY     int    `json:"delta_y,omitempty"`
	Modifiers  int    `json:"modifiers,omitempty"`
	Key        string `json:"key,omitempty"`
	Code       string `json:"code,omitempty"`
	Text       string `json:"text,omitempty"`
}

// DaemonClaim describes an active remote stage subscription handed to a machine Daemon.
type DaemonClaim struct {
	ID             string `json:"id"`
	AgentID        string `json:"agent_id"`
	SessionName    string `json:"session_name"`
	MaxFPS         int    `json:"max_fps"`
	MaxWidth       int    `json:"max_width"`
	Quality        int    `json:"quality"`
	ScreenshotOnly bool   `json:"screenshot_only,omitempty"`
	ScreenshotSeq  int64  `json:"screenshot_seq,omitempty"`
}

// DaemonCommands is returned by GET /api/v1/machines/bot-stage/{session_id}/commands.
type DaemonCommands struct {
	State         string         `json:"state"`
	CloseReason   string         `json:"close_reason,omitempty"`
	MaxFPS        int            `json:"max_fps"`
	MaxWidth      int            `json:"max_width"`
	Quality       int            `json:"quality"`
	ScreenshotSeq int64          `json:"screenshot_seq"`
	Inputs        []InputCommand `json:"inputs"`
}

// FrameUpload is sent by a Daemon to POST /api/v1/machines/bot-stage/{session_id}/frame.
type FrameUpload struct {
	Status      string `json:"status,omitempty"` // "live" | "waiting_session" | "error"
	ContentType string `json:"content_type,omitempty"`
	DataBase64  string `json:"data_base64,omitempty"`
	Data        []byte `json:"-"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	URL         string `json:"url,omitempty"`
	Title       string `json:"title,omitempty"`
	Source      string `json:"source,omitempty"` // "stream" | "screenshot"
	ErrorCode   string `json:"error_code,omitempty"`
	ErrorDetail string `json:"error_detail,omitempty"`
}

// FrameAck tells the Daemon whether viewers are still watching and returns the latest effective config.
type FrameAck struct {
	State         string `json:"state"`
	CloseReason   string `json:"close_reason,omitempty"`
	ViewerCount   int    `json:"viewer_count"`
	MaxFPS        int    `json:"max_fps"`
	MaxWidth      int    `json:"max_width"`
	Quality       int    `json:"quality"`
	ScreenshotSeq int64  `json:"screenshot_seq"`
}

// ViewerHandle exposes latest-frame and state channels for one connected browser WebSocket.
type ViewerHandle struct {
	SessionID   string
	ViewerID    string
	SessionName string
	StateCh     <-chan StateSnapshot
	FrameCh     <-chan Frame
	Done        <-chan struct{}
}
