// Package botstage implements the on-demand control-plane relay between remote machine Daemons
// and authenticated Web workbench viewers for live browser/desktop previews and interactive
// human takeover with a strict single-controller mutex.
package botstage

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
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
	out := in
	if out.MaxFPS <= 0 {
		out.MaxFPS = DefaultMaxFPS
	}
	if out.MaxFPS < MinMaxFPS {
		out.MaxFPS = MinMaxFPS
	}
	if out.MaxFPS > MaxMaxFPS {
		out.MaxFPS = MaxMaxFPS
	}
	if out.MaxWidth <= 0 {
		out.MaxWidth = DefaultMaxWidth
	}
	if out.MaxWidth < MinMaxWidth {
		out.MaxWidth = MinMaxWidth
	}
	if out.MaxWidth > MaxMaxWidth {
		out.MaxWidth = MaxMaxWidth
	}
	if out.Quality <= 0 {
		out.Quality = DefaultQuality
	}
	if out.Quality < MinQuality {
		out.Quality = MinQuality
	}
	if out.Quality > MaxQuality {
		out.Quality = MaxQuality
	}
	return out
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

type viewer struct {
	id       string
	userID   string
	userName string
	cfg      StreamConfig
	stateCh  chan StateSnapshot
	frameCh  chan Frame
	done     chan struct{}
	closed   bool
}

func (v *viewer) sendState(snap StateSnapshot) {
	if v.closed {
		return
	}
	snap.YouAreController = snap.Controller != nil && snap.Controller.ViewerID == v.id
	// Drop stale state so a slow viewer never blocks broadcast.
	select {
	case v.stateCh <- snap:
	default:
		select {
		case <-v.stateCh:
		default:
		}
		select {
		case v.stateCh <- snap:
		default:
		}
	}
}

func (v *viewer) sendFrame(frame Frame) {
	if v.closed {
		return
	}
	// Latest-frame-wins single-slot buffer prevents unbounded memory growth.
	select {
	case v.frameCh <- frame:
	default:
		select {
		case <-v.frameCh:
		default:
		}
		select {
		case v.frameCh <- frame:
		default:
		}
	}
}

func (v *viewer) close() {
	if v.closed {
		return
	}
	v.closed = true
	close(v.done)
}

type controllerLease struct {
	userID      string
	userName    string
	viewerID    string
	takeoverID  string
	acquiredAt  time.Time
	lastInputAt time.Time
	inputCount  int64
}

func (c *controllerLease) info() *ControllerInfo {
	if c == nil {
		return nil
	}
	return &ControllerInfo{
		UserID:     c.userID,
		UserName:   c.userName,
		ViewerID:   c.viewerID,
		TakeoverID: c.takeoverID,
		AcquiredAt: c.acquiredAt,
	}
}

type sessionKey struct {
	workspaceID string
	agentID     string
	sessionName string
}

type stageSession struct {
	id             string
	key            sessionKey
	machineID      string
	machineName    string
	state          string // queued | active | closed
	streamState    string // waiting_daemon | waiting_session | live | stopped | error
	closeReason    string
	errorCode      string
	errorDetail    string
	screenshotOnly bool

	createdAt      time.Time
	claimedAt      time.Time
	daemonLastSeen time.Time
	closedAt       time.Time

	effCfg        StreamConfig
	configVersion int64
	screenshotSeq int64
	frameSeq      int64
	latestFrame   *Frame

	viewers           map[string]*viewer
	screenshotWaiters map[chan Frame]struct{}
	controller        *controllerLease

	nextInputSeq int64
	inputs       []InputCommand

	daemonSig chan struct{}
}

func newStageSession(id string, key sessionKey, machineID, machineName string, cfg StreamConfig, screenshotOnly bool, now time.Time) *stageSession {
	return &stageSession{
		id:                id,
		key:               key,
		machineID:         machineID,
		machineName:       machineName,
		state:             SessionQueued,
		streamState:       StreamWaitingDaemon,
		screenshotOnly:    screenshotOnly,
		createdAt:         now,
		effCfg:            cfg,
		configVersion:     1,
		viewers:           make(map[string]*viewer),
		screenshotWaiters: make(map[chan Frame]struct{}),
		daemonSig:         make(chan struct{}),
	}
}

func (ss *stageSession) wakeDaemon() {
	close(ss.daemonSig)
	ss.daemonSig = make(chan struct{})
}

func (ss *stageSession) recomputeConfig() bool {
	if len(ss.viewers) == 0 {
		return false
	}
	var maxFPS, maxWidth, quality int
	for _, v := range ss.viewers {
		if v.cfg.MaxFPS > maxFPS {
			maxFPS = v.cfg.MaxFPS
		}
		if v.cfg.MaxWidth > maxWidth {
			maxWidth = v.cfg.MaxWidth
		}
		if v.cfg.Quality > quality {
			quality = v.cfg.Quality
		}
	}
	next := NormalizeStreamConfig(StreamConfig{MaxFPS: maxFPS, MaxWidth: maxWidth, Quality: quality})
	if next != ss.effCfg {
		ss.effCfg = next
		ss.configVersion++
		return true
	}
	return false
}

func (ss *stageSession) snapshot() StateSnapshot {
	snap := StateSnapshot{
		SessionID:   ss.id,
		StreamState: ss.streamState,
		SessionName: ss.key.sessionName,
		MachineID:   ss.machineID,
		MachineName: ss.machineName,
		ViewerCount: len(ss.viewers),
		Controller:  ss.controller.info(),
		ErrorCode:   ss.errorCode,
		ErrorDetail: ss.errorDetail,
	}
	if ss.latestFrame != nil {
		snap.URL = ss.latestFrame.URL
		snap.Title = ss.latestFrame.Title
		snap.Width = ss.latestFrame.Width
		snap.Height = ss.latestFrame.Height
	}
	return snap
}

func (ss *stageSession) broadcastState() {
	snap := ss.snapshot()
	for _, v := range ss.viewers {
		v.sendState(snap)
	}
}

func (ss *stageSession) releaseController(reason string, now time.Time) *ControlReleaseInfo {
	if ss.controller == nil {
		return nil
	}
	c := ss.controller
	ss.controller = nil
	return &ControlReleaseInfo{
		WorkspaceID: ss.key.workspaceID,
		AgentID:     ss.key.agentID,
		SessionID:   ss.id,
		SessionName: ss.key.sessionName,
		TakeoverID:  c.takeoverID,
		UserID:      c.userID,
		UserName:    c.userName,
		ViewerID:    c.viewerID,
		Reason:      reason,
		InputCount:  c.inputCount,
		Duration:    max(0, now.Sub(c.acquiredAt)),
	}
}

// Service owns ephemeral in-memory stage relay sessions, viewer fan-out, and controller locks.
type Service struct {
	opts Options

	mu         sync.Mutex
	byID       map[string]*stageSession
	byKey      map[sessionKey]*stageSession
	machineSig map[string]chan struct{}
}

// New constructs a remote stage relay service.
func New(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.MaxSessionsPerMachine <= 0 {
		opts.MaxSessionsPerMachine = 16
	}
	if opts.MaxViewersPerSession <= 0 {
		opts.MaxViewersPerSession = 16
	}
	if opts.DaemonSilence <= 0 {
		opts.DaemonSilence = 30 * time.Second
	}
	if opts.ClaimTimeout <= 0 {
		opts.ClaimTimeout = 45 * time.Second
	}
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = 2 * time.Hour
	}
	if opts.ControlIdleTimeout <= 0 {
		opts.ControlIdleTimeout = 15 * time.Minute
	}
	return &Service{
		opts:       opts,
		byID:       make(map[string]*stageSession),
		byKey:      make(map[sessionKey]*stageSession),
		machineSig: make(map[string]chan struct{}),
	}
}

func (s *Service) notifyMachineLocked(machineID string) {
	if ch, ok := s.machineSig[machineID]; ok {
		close(ch)
		delete(s.machineSig, machineID)
	}
}

func (s *Service) machineSignalLocked(machineID string) <-chan struct{} {
	ch, ok := s.machineSig[machineID]
	if !ok {
		ch = make(chan struct{})
		s.machineSig[machineID] = ch
	}
	return ch
}

func (s *Service) openMachineSessionsLocked(machineID string) int {
	count := 0
	for _, ss := range s.byKey {
		if ss.machineID == machineID && ss.state != SessionClosed {
			count++
		}
	}
	return count
}

func (s *Service) emitReleased(info *ControlReleaseInfo) {
	if info == nil || s.opts.OnControlReleased == nil {
		return
	}
	s.opts.OnControlReleased(*info)
}

// Status returns the current relay snapshot for a Bot session without opening a stream.
func (s *Service) Status(workspaceID, agentID, sessionName string) StatusSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sessionKey{workspaceID: workspaceID, agentID: agentID, sessionName: sessionName}
	ss, ok := s.byKey[key]
	if !ok || ss.state == SessionClosed {
		return StatusSnapshot{
			SessionName: sessionName,
			StreamState: StreamStopped,
			Streaming:   false,
		}
	}
	out := StatusSnapshot{
		SessionID:   ss.id,
		SessionName: sessionName,
		StreamState: ss.streamState,
		Streaming:   len(ss.viewers) > 0 && ss.state != SessionClosed,
		ViewerCount: len(ss.viewers),
		Controller:  ss.controller.info(),
	}
	if ss.latestFrame != nil && len(ss.latestFrame.Data) > 0 {
		ts := ss.latestFrame.CapturedAt
		out.HasFrame = true
		out.FrameURL = ss.latestFrame.URL
		out.FrameTitle = ss.latestFrame.Title
		out.FrameWidth = ss.latestFrame.Width
		out.FrameHeight = ss.latestFrame.Height
		out.FrameAt = &ts
	}
	return out
}

// AttachViewer attaches an authenticated browser viewer, starting an on-demand Daemon claim
// when this is the first viewer for the Bot's session.
func (s *Service) AttachViewer(target ViewerTarget) (*ViewerHandle, error) {
	now := s.opts.Now().UTC()
	cfg := NormalizeStreamConfig(target.Config)
	key := sessionKey{
		workspaceID: target.WorkspaceID,
		agentID:     target.AgentID,
		sessionName: target.SessionName,
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byKey[key]
	if ok && ss.state != SessionClosed && ss.machineID != target.MachineID {
		// Machine routing changed (e.g. active run failed over to another slot); rotate cleanly.
		released := s.closeSessionLocked(ss, "machine_changed", "", "", now)
		if released != nil {
			go s.emitReleased(released)
		}
		ok = false
	}
	created := false
	if !ok || ss.state == SessionClosed {
		if s.openMachineSessionsLocked(target.MachineID) >= s.opts.MaxSessionsPerMachine {
			return nil, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason":     "machine_stage_limit",
				"limit":      s.opts.MaxSessionsPerMachine,
				"machine_id": target.MachineID,
			})
		}
		ss = newStageSession(uuid.NewString(), key, target.MachineID, target.MachineName, cfg, false, now)
		s.byID[ss.id] = ss
		s.byKey[key] = ss
		created = true
	} else {
		// Upgrade an ephemeral screenshot-only session into a live viewer stream.
		ss.screenshotOnly = false
	}

	if len(ss.viewers) >= s.opts.MaxViewersPerSession {
		return nil, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "stage_viewer_limit",
			"limit":  s.opts.MaxViewersPerSession,
		})
	}

	v := &viewer{
		id:       uuid.NewString(),
		userID:   target.UserID,
		userName: target.UserName,
		cfg:      cfg,
		stateCh:  make(chan StateSnapshot, 4),
		frameCh:  make(chan Frame, 1),
		done:     make(chan struct{}),
	}
	ss.viewers[v.id] = v
	cfgChanged := ss.recomputeConfig()
	if created {
		s.notifyMachineLocked(target.MachineID)
	} else if cfgChanged {
		ss.wakeDaemon()
	}

	ss.broadcastState()
	if ss.latestFrame != nil && len(ss.latestFrame.Data) > 0 {
		v.sendFrame(*ss.latestFrame)
	}

	return &ViewerHandle{
		SessionID:   ss.id,
		ViewerID:    v.id,
		SessionName: target.SessionName,
		StateCh:     v.stateCh,
		FrameCh:     v.frameCh,
		Done:        v.done,
	}, nil
}

// DetachViewer removes a viewer, releases its controller lock if held, and immediately stops
// streaming when no viewers or screenshot waiters remain.
func (s *Service) DetachViewer(sessionID, viewerID string) *ControlReleaseInfo {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byID[sessionID]
	if !ok {
		return nil
	}
	v, exists := ss.viewers[viewerID]
	if exists {
		delete(ss.viewers, viewerID)
		v.close()
	}
	var released *ControlReleaseInfo
	if ss.controller != nil && ss.controller.viewerID == viewerID {
		released = ss.releaseController("client_disconnected", now)
	}
	if ss.state == SessionClosed {
		return released
	}
	if len(ss.viewers) == 0 && len(ss.screenshotWaiters) == 0 {
		if r := s.closeSessionLocked(ss, "no_viewers", "", "", now); r != nil && released == nil {
			released = r
		}
		return released
	}
	if ss.recomputeConfig() {
		ss.wakeDaemon()
	}
	ss.broadcastState()
	return released
}

// UpdateViewerConfig updates one viewer's desired fps/width/quality and wakes the Daemon if effective settings changed.
func (s *Service) UpdateViewerConfig(sessionID, viewerID string, cfg StreamConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.byID[sessionID]
	if !ok || ss.state == SessionClosed {
		return
	}
	v, ok := ss.viewers[viewerID]
	if !ok {
		return
	}
	v.cfg = NormalizeStreamConfig(cfg)
	if ss.recomputeConfig() {
		ss.wakeDaemon()
	}
}

// TriggerScreenshot signals the Daemon on an active session to push an immediate fresh frame.
func (s *Service) TriggerScreenshot(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.byID[sessionID]
	if !ok || ss.state == SessionClosed {
		return
	}
	ss.screenshotSeq++
	ss.wakeDaemon()
}

// AcquireControl grants exclusive input control to one viewer, enforcing a single controller
// per Bot across all active sessions in the workspace. The boolean return reports whether a
// new lease was created (false on idempotent re-acquire by the same viewer).
func (s *Service) AcquireControl(sessionID, viewerID, userID, userName, takeoverID string) (ControllerInfo, bool, error) {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byID[sessionID]
	if !ok || ss.state == SessionClosed {
		return ControllerInfo{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "stage_session_closed"})
	}
	if _, ok := ss.viewers[viewerID]; !ok {
		return ControllerInfo{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "stage_viewer_missing"})
	}

	// Enforce single active controller per (workspace, agent) across all open sessions.
	for _, other := range s.byKey {
		if other.state == SessionClosed {
			continue
		}
		if other.key.workspaceID != ss.key.workspaceID || other.key.agentID != ss.key.agentID {
			continue
		}
		if other.controller == nil {
			continue
		}
		if now.Sub(other.controller.lastInputAt) >= s.opts.ControlIdleTimeout {
			released := other.releaseController("idle_timeout", now)
			other.broadcastState()
			if released != nil {
				go s.emitReleased(released)
			}
			continue
		}
		if other.id == ss.id && other.controller.viewerID == viewerID && other.controller.userID == userID {
			other.controller.lastInputAt = now
			return *other.controller.info(), false, nil
		}
		return ControllerInfo{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason":             "stage_control_occupied",
			"controller_user_id": other.controller.userID,
			"controller_name":    other.controller.userName,
			"takeover_id":        other.controller.takeoverID,
		})
	}

	ss.controller = &controllerLease{
		userID:      userID,
		userName:    userName,
		viewerID:    viewerID,
		takeoverID:  takeoverID,
		acquiredAt:  now,
		lastInputAt: now,
	}
	ss.broadcastState()
	return *ss.controller.info(), true, nil
}

// BindControlTakeover attaches a takeover ID to an existing free controller lease held by viewerID.
func (s *Service) BindControlTakeover(sessionID, viewerID, takeoverID string) (ControllerInfo, bool) {
	if takeoverID == "" {
		return ControllerInfo{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.byID[sessionID]
	if !ok || ss.state == SessionClosed || ss.controller == nil || ss.controller.viewerID != viewerID {
		return ControllerInfo{}, false
	}
	if ss.controller.takeoverID == "" {
		ss.controller.takeoverID = takeoverID
		ss.broadcastState()
		return *ss.controller.info(), true
	}
	return *ss.controller.info(), false
}

// ReleaseControl drops the controller lock held by viewerID (or overridden by a manager).
func (s *Service) ReleaseControl(sessionID, viewerID, userID string, allowManagerOverride bool, reason string) (*ControlReleaseInfo, error) {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byID[sessionID]
	if !ok {
		return nil, nil
	}
	if ss.controller == nil {
		return nil, nil
	}
	if ss.controller.viewerID != viewerID && ss.controller.userID != userID && !allowManagerOverride {
		return nil, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason":             "stage_control_occupied",
			"controller_user_id": ss.controller.userID,
			"controller_name":    ss.controller.userName,
		})
	}
	released := ss.releaseController(reason, now)
	ss.broadcastState()
	return released, nil
}

// ReleaseControlForTakeover clears any active stage controller lease bound to takeoverID
// (or any active controller for that Bot when takeoverID is empty).
func (s *Service) ReleaseControlForTakeover(workspaceID, agentID, takeoverID, reason string) *ControlReleaseInfo {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, ss := range s.byKey {
		if ss.state == SessionClosed || ss.key.workspaceID != workspaceID || ss.key.agentID != agentID {
			continue
		}
		if ss.controller == nil {
			continue
		}
		if takeoverID != "" && ss.controller.takeoverID != "" && ss.controller.takeoverID != takeoverID {
			continue
		}
		released := ss.releaseController(reason, now)
		ss.broadcastState()
		return released
	}
	return nil
}

// ValidateAndNormalizeInput verifies input_mouse / input_keyboard payloads before queuing them.
func ValidateAndNormalizeInput(cmd InputCommand) (InputCommand, error) {
	switch cmd.Type {
	case "input_mouse":
		switch cmd.EventType {
		case "mousePressed", "mouseReleased", "mouseMoved", "mouseWheel":
		default:
			return InputCommand{}, errors.New("invalid mouse event_type")
		}
		if cmd.X < -10000 || cmd.X > 20000 || cmd.Y < -10000 || cmd.Y > 20000 {
			return InputCommand{}, errors.New("mouse coordinates out of range")
		}
		if cmd.EventType == "mousePressed" || cmd.EventType == "mouseReleased" {
			switch cmd.Button {
			case "", "left":
				cmd.Button = "left"
			case "middle", "right":
			default:
				return InputCommand{}, errors.New("invalid mouse button")
			}
			if cmd.ClickCount <= 0 {
				cmd.ClickCount = 1
			}
			if cmd.ClickCount > 4 {
				cmd.ClickCount = 4
			}
		} else {
			cmd.Button = ""
			cmd.ClickCount = 0
		}
		if cmd.EventType == "mouseWheel" {
			if math.Abs(float64(cmd.DeltaX)) > 20000 || math.Abs(float64(cmd.DeltaY)) > 20000 {
				return InputCommand{}, errors.New("wheel delta out of range")
			}
		} else {
			cmd.DeltaX = 0
			cmd.DeltaY = 0
		}
		cmd.Modifiers &= 0x0f
		cmd.Key = ""
		cmd.Code = ""
		cmd.Text = ""
		return cmd, nil

	case "input_keyboard":
		switch cmd.EventType {
		case "keyDown", "keyUp", "char":
		default:
			return InputCommand{}, errors.New("invalid keyboard event_type")
		}
		if len(cmd.Key) > maxInputKeyLen || len(cmd.Code) > maxInputKeyLen {
			return InputCommand{}, errors.New("key identifier too long")
		}
		if len([]rune(cmd.Text)) > maxInputTextRunes {
			return InputCommand{}, errors.New("text payload too long")
		}
		if cmd.EventType == "char" && cmd.Text == "" {
			return InputCommand{}, errors.New("char text required")
		}
		if (cmd.EventType == "keyDown" || cmd.EventType == "keyUp") && cmd.Key == "" && cmd.Code == "" && cmd.Text == "" {
			return InputCommand{}, errors.New("key required")
		}
		cmd.Modifiers &= 0x0f
		cmd.X, cmd.Y, cmd.ClickCount, cmd.DeltaX, cmd.DeltaY = 0, 0, 0, 0, 0
		cmd.Button = ""
		return cmd, nil

	default:
		return InputCommand{}, fmt.Errorf("unsupported input type %q", cmd.Type)
	}
}

// EnqueueInput buffers one mouse or keyboard command for the Daemon if and only if viewerID holds control.
func (s *Service) EnqueueInput(sessionID, viewerID, userID string, raw InputCommand) error {
	cmd, err := ValidateAndNormalizeInput(raw)
	if err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "stage_input_invalid", "detail": err.Error()})
	}
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byID[sessionID]
	if !ok || ss.state == SessionClosed {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "stage_session_closed"})
	}
	if ss.controller == nil || ss.controller.viewerID != viewerID || ss.controller.userID != userID {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "stage_control_required"})
	}
	if len(ss.inputs) >= maxInputQueue {
		if cmd.EventType == "mouseMoved" {
			return nil
		}
		// Evict the oldest mouseMoved event to make room for discrete clicks or keys.
		evicted := false
		for i, existing := range ss.inputs {
			if existing.EventType == "mouseMoved" {
				ss.inputs = append(ss.inputs[:i], ss.inputs[i+1:]...)
				evicted = true
				break
			}
		}
		if !evicted {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "stage_input_backpressure"})
		}
	}
	ss.nextInputSeq++
	cmd.Seq = ss.nextInputSeq
	ss.inputs = append(ss.inputs, cmd)
	ss.controller.lastInputAt = now
	ss.controller.inputCount++
	ss.wakeDaemon()
	return nil
}

// CaptureScreenshot returns the latest cached frame when available (and !fresh), or requests
// an on-demand screenshot from the Daemon, waiting up to wait before cleaning up ephemeral state.
func (s *Service) CaptureScreenshot(ctx context.Context, target ViewerTarget, fresh bool, wait time.Duration) (Frame, error) {
	if wait <= 0 {
		wait = 8 * time.Second
	}
	now := s.opts.Now().UTC()
	key := sessionKey{
		workspaceID: target.WorkspaceID,
		agentID:     target.AgentID,
		sessionName: target.SessionName,
	}

	s.mu.Lock()
	ss, ok := s.byKey[key]
	if ok && ss.state != SessionClosed && !fresh && ss.latestFrame != nil && len(ss.latestFrame.Data) > 0 {
		frame := *ss.latestFrame
		s.mu.Unlock()
		return frame, nil
	}

	created := false
	if !ok || ss.state == SessionClosed {
		if s.openMachineSessionsLocked(target.MachineID) >= s.opts.MaxSessionsPerMachine {
			s.mu.Unlock()
			return Frame{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason":     "machine_stage_limit",
				"limit":      s.opts.MaxSessionsPerMachine,
				"machine_id": target.MachineID,
			})
		}
		cfg := NormalizeStreamConfig(StreamConfig{MaxFPS: 1, MaxWidth: 1280, Quality: 82})
		ss = newStageSession(uuid.NewString(), key, target.MachineID, target.MachineName, cfg, true, now)
		s.byID[ss.id] = ss
		s.byKey[key] = ss
		created = true
	}
	waiter := make(chan Frame, 1)
	ss.screenshotWaiters[waiter] = struct{}{}
	ss.screenshotSeq++
	if created {
		s.notifyMachineLocked(target.MachineID)
	} else {
		ss.wakeDaemon()
	}
	sessionID := ss.id
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		cur, exists := s.byID[sessionID]
		if !exists {
			return
		}
		delete(cur.screenshotWaiters, waiter)
		if cur.state != SessionClosed && len(cur.viewers) == 0 && len(cur.screenshotWaiters) == 0 {
			released := s.closeSessionLocked(cur, "screenshot_done", "", "", s.opts.Now().UTC())
			if released != nil {
				go s.emitReleased(released)
			}
		}
	}()

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case frame, ok := <-waiter:
		if !ok || len(frame.Data) == 0 {
			return Frame{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "stage_frame_unavailable"})
		}
		return frame, nil
	case <-timer.C:
		return Frame{}, v1.NewAPIError(v1.ErrTimeout, map[string]any{"reason": "stage_screenshot_timeout"})
	case <-ctx.Done():
		return Frame{}, v1.NewAPIError(v1.ErrTimeout, map[string]any{"reason": "stage_screenshot_cancelled"})
	}
}

// Claim long-polls for one queued stage session assigned to machineID. Returns nil when wait expires.
func (s *Service) Claim(ctx context.Context, workspaceID, machineID string, wait time.Duration) (*DaemonClaim, error) {
	if wait < 0 {
		wait = 0
	}
	if wait > 25*time.Second {
		wait = 25 * time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		now := s.opts.Now().UTC()
		s.mu.Lock()
		var candidate *stageSession
		for _, ss := range s.byKey {
			if ss.state != SessionQueued || ss.machineID != machineID || ss.key.workspaceID != workspaceID {
				continue
			}
			if len(ss.viewers) == 0 && len(ss.screenshotWaiters) == 0 {
				s.closeSessionLocked(ss, "no_viewers", "", "", now)
				continue
			}
			if candidate == nil || ss.createdAt.Before(candidate.createdAt) {
				candidate = ss
			}
		}
		if candidate != nil {
			candidate.state = SessionActive
			candidate.streamState = StreamWaitingSession
			candidate.claimedAt = now
			candidate.daemonLastSeen = now
			claim := &DaemonClaim{
				ID:             candidate.id,
				AgentID:        candidate.key.agentID,
				SessionName:    candidate.key.sessionName,
				MaxFPS:         candidate.effCfg.MaxFPS,
				MaxWidth:       candidate.effCfg.MaxWidth,
				Quality:        candidate.effCfg.Quality,
				ScreenshotOnly: candidate.screenshotOnly,
				ScreenshotSeq:  candidate.screenshotSeq,
			}
			candidate.broadcastState()
			s.mu.Unlock()
			return claim, nil
		}
		sig := s.machineSignalLocked(machineID)
		s.mu.Unlock()

		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, nil
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, nil
		case <-sig:
			timer.Stop()
		case <-timer.C:
			return nil, nil
		}
	}
}

// PollCommands acknowledges input commands <= after and long-polls for new inputs, config changes,
// screenshot requests, or session closure.
func (s *Service) PollCommands(ctx context.Context, workspaceID, machineID, sessionID string, after int64, lastConfigFPS, lastConfigWidth, lastConfigQuality int, lastScreenshotSeq int64, wait time.Duration) (DaemonCommands, error) {
	if wait < 0 {
		wait = 0
	}
	if wait > 25*time.Second {
		wait = 25 * time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		now := s.opts.Now().UTC()
		s.mu.Lock()
		ss, ok := s.byID[sessionID]
		if !ok || ss.key.workspaceID != workspaceID || ss.machineID != machineID {
			s.mu.Unlock()
			return DaemonCommands{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "stage_session"})
		}
		if ss.state == SessionActive {
			ss.daemonLastSeen = now
		}
		if after > 0 && len(ss.inputs) > 0 {
			kept := ss.inputs[:0]
			for _, cmd := range ss.inputs {
				if cmd.Seq > after {
					kept = append(kept, cmd)
				}
			}
			ss.inputs = kept
		}
		pending := make([]InputCommand, 0, len(ss.inputs))
		for _, cmd := range ss.inputs {
			if cmd.Seq > after {
				pending = append(pending, cmd)
			}
		}
		cfgChanged := (lastConfigFPS > 0 && ss.effCfg.MaxFPS != lastConfigFPS) ||
			(lastConfigWidth > 0 && ss.effCfg.MaxWidth != lastConfigWidth) ||
			(lastConfigQuality > 0 && ss.effCfg.Quality != lastConfigQuality)
		shotRequested := ss.screenshotSeq > lastScreenshotSeq

		if ss.state == SessionClosed || len(pending) > 0 || cfgChanged || shotRequested {
			res := DaemonCommands{
				State:         ss.state,
				CloseReason:   ss.closeReason,
				MaxFPS:        ss.effCfg.MaxFPS,
				MaxWidth:      ss.effCfg.MaxWidth,
				Quality:       ss.effCfg.Quality,
				ScreenshotSeq: ss.screenshotSeq,
				Inputs:        pending,
			}
			s.mu.Unlock()
			return res, nil
		}
		sig := ss.daemonSig
		s.mu.Unlock()

		remaining := time.Until(deadline)
		if remaining <= 0 {
			s.mu.Lock()
			res := DaemonCommands{
				State:         ss.state,
				CloseReason:   ss.closeReason,
				MaxFPS:        ss.effCfg.MaxFPS,
				MaxWidth:      ss.effCfg.MaxWidth,
				Quality:       ss.effCfg.Quality,
				ScreenshotSeq: ss.screenshotSeq,
				Inputs:        []InputCommand{},
			}
			s.mu.Unlock()
			return res, nil
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			return DaemonCommands{State: SessionActive, Inputs: []InputCommand{}}, nil
		case <-sig:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// PushFrame accepts one compressed JPEG frame (or status heartbeat) from the owning machine Daemon
// and broadcasts it to all active viewers without blocking on slow receivers.
func (s *Service) PushFrame(workspaceID, machineID, sessionID string, in FrameUpload) (FrameAck, error) {
	raw := in.Data
	b64 := strings.TrimSpace(in.DataBase64)
	if len(raw) == 0 && b64 != "" {
		if base64.StdEncoding.DecodedLen(len(b64)) > MaxFrameBytes+64 {
			return FrameAck{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "stage_frame_too_large"})
		}
		decoded, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return FrameAck{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "stage_frame_invalid_base64"})
		}
		raw = decoded
	} else if len(raw) > 0 && b64 == "" {
		b64 = base64.StdEncoding.EncodeToString(raw)
	}
	if len(raw) > MaxFrameBytes {
		return FrameAck{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "stage_frame_too_large"})
	}
	contentType := strings.TrimSpace(in.ContentType)
	if contentType == "" {
		contentType = "image/jpeg"
	}
	if contentType != "image/jpeg" && contentType != "image/png" && contentType != "image/webp" {
		return FrameAck{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "stage_frame_invalid_content_type"})
	}
	frameURL := strings.TrimSpace(in.URL)
	if len(frameURL) > maxURLBytes {
		frameURL = frameURL[:maxURLBytes]
	}
	frameTitle := truncateRunes(strings.TrimSpace(in.Title), maxTitleRunes)
	source := strings.TrimSpace(in.Source)
	if source != "stream" && source != "screenshot" {
		source = "stream"
	}

	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byID[sessionID]
	if !ok || ss.key.workspaceID != workspaceID || ss.machineID != machineID {
		return FrameAck{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "stage_session"})
	}
	if ss.state == SessionClosed {
		return FrameAck{
			State:       SessionClosed,
			CloseReason: ss.closeReason,
		}, nil
	}
	ss.daemonLastSeen = now

	prevState := ss.streamState
	prevURL := ""
	prevTitle := ""
	if ss.latestFrame != nil {
		prevURL = ss.latestFrame.URL
		prevTitle = ss.latestFrame.Title
	}

	if len(raw) > 0 {
		ss.frameSeq++
		w, h := in.Width, in.Height
		if w < 0 {
			w = 0
		}
		if h < 0 {
			h = 0
		}
		frame := Frame{
			Seq:         ss.frameSeq,
			Data:        raw,
			DataBase64:  b64,
			ContentType: contentType,
			Width:       w,
			Height:      h,
			URL:         frameURL,
			Title:       frameTitle,
			Source:      source,
			CapturedAt:  now,
		}
		ss.latestFrame = &frame
		ss.streamState = StreamLive
		ss.errorCode = ""
		ss.errorDetail = ""
		for _, v := range ss.viewers {
			v.sendFrame(frame)
		}
		for ch := range ss.screenshotWaiters {
			select {
			case ch <- frame:
			default:
			}
			delete(ss.screenshotWaiters, ch)
		}
	} else {
		switch strings.TrimSpace(in.Status) {
		case StreamWaitingSession:
			ss.streamState = StreamWaitingSession
			ss.errorCode = ""
			ss.errorDetail = ""
		case StreamError:
			ss.streamState = StreamError
			ss.errorCode = truncateRunes(strings.TrimSpace(in.ErrorCode), 64)
			ss.errorDetail = truncateRunes(strings.TrimSpace(in.ErrorDetail), 300)
		case StreamLive:
			ss.streamState = StreamLive
		}
	}

	if ss.streamState != prevState || (ss.latestFrame != nil && (ss.latestFrame.URL != prevURL || ss.latestFrame.Title != prevTitle)) {
		ss.broadcastState()
	}

	if len(ss.viewers) == 0 && len(ss.screenshotWaiters) == 0 {
		released := s.closeSessionLocked(ss, "no_viewers", "", "", now)
		if released != nil {
			go s.emitReleased(released)
		}
	}

	return FrameAck{
		State:         ss.state,
		CloseReason:   ss.closeReason,
		ViewerCount:   len(ss.viewers),
		MaxFPS:        ss.effCfg.MaxFPS,
		MaxWidth:      ss.effCfg.MaxWidth,
		Quality:       ss.effCfg.Quality,
		ScreenshotSeq: ss.screenshotSeq,
	}, nil
}

// CloseByDaemon closes a session initiated by the owning machine Daemon.
func (s *Service) CloseByDaemon(workspaceID, machineID, sessionID, reason, errCode, errDetail string) error {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	ss, ok := s.byID[sessionID]
	if !ok || ss.key.workspaceID != workspaceID || ss.machineID != machineID {
		s.mu.Unlock()
		return v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "stage_session"})
	}
	if reason == "" {
		reason = "daemon_closed"
	}
	released := s.closeSessionLocked(ss, reason, errCode, errDetail, now)
	s.mu.Unlock()
	s.emitReleased(released)
	return nil
}

func (s *Service) closeSessionLocked(ss *stageSession, reason, errCode, errDetail string, now time.Time) *ControlReleaseInfo {
	if ss.state == SessionClosed {
		return nil
	}
	ss.state = SessionClosed
	ss.closeReason = truncateRunes(strings.TrimSpace(reason), 64)
	ss.errorCode = truncateRunes(strings.TrimSpace(errCode), 64)
	ss.errorDetail = truncateRunes(strings.TrimSpace(errDetail), 300)
	if ss.errorCode != "" {
		ss.streamState = StreamError
	} else {
		ss.streamState = StreamStopped
	}
	ss.closedAt = now
	released := ss.releaseController(ss.closeReason, now)
	ss.broadcastState()
	for _, v := range ss.viewers {
		v.close()
	}
	for ch := range ss.screenshotWaiters {
		close(ch)
		delete(ss.screenshotWaiters, ch)
	}
	ss.inputs = nil
	ss.latestFrame = nil
	clear(ss.viewers)
	if cur, ok := s.byKey[ss.key]; ok && cur.id == ss.id {
		delete(s.byKey, ss.key)
	}
	ss.wakeDaemon()
	return released
}

// StartReaper periodically closes stale/expired sessions, drops idle controller locks,
// and prunes old closed session records from memory.
func (s *Service) StartReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ReapOnce()
		}
	}
}

// ReapOnce performs one synchronous reaper pass (also called directly in tests).
func (s *Service) ReapOnce() {
	now := s.opts.Now().UTC()
	var releases []ControlReleaseInfo

	s.mu.Lock()
	for id, ss := range s.byID {
		if ss.state == SessionClosed {
			if now.Sub(ss.closedAt) > 2*time.Minute {
				delete(s.byID, id)
			}
			continue
		}
		if len(ss.viewers) == 0 && len(ss.screenshotWaiters) == 0 {
			if r := s.closeSessionLocked(ss, "no_viewers", "", "", now); r != nil {
				releases = append(releases, *r)
			}
			continue
		}
		if ss.controller != nil && now.Sub(ss.controller.lastInputAt) >= s.opts.ControlIdleTimeout {
			if r := ss.releaseController("idle_timeout", now); r != nil {
				releases = append(releases, *r)
			}
			ss.broadcastState()
		}
		if now.Sub(ss.createdAt) >= s.opts.SessionTTL {
			if r := s.closeSessionLocked(ss, "session_expired", "session_expired", "stage session exceeded maximum lifetime", now); r != nil {
				releases = append(releases, *r)
			}
			continue
		}
		if ss.state == SessionQueued && now.Sub(ss.createdAt) >= s.opts.ClaimTimeout {
			if r := s.closeSessionLocked(ss, "daemon_unresponsive", "daemon_unresponsive", "machine daemon did not accept the stage stream in time", now); r != nil {
				releases = append(releases, *r)
			}
			continue
		}
		if ss.state == SessionActive && now.Sub(ss.daemonLastSeen) >= s.opts.DaemonSilence {
			if r := s.closeSessionLocked(ss, "daemon_lost", "daemon_lost", "machine daemon stopped sending heartbeats", now); r != nil {
				releases = append(releases, *r)
			}
			continue
		}
	}
	s.mu.Unlock()

	for i := range releases {
		s.emitReleased(&releases[i])
	}
}

// CloseAll closes every active stage session during server shutdown.
func (s *Service) CloseAll() {
	now := s.opts.Now().UTC()
	var releases []ControlReleaseInfo
	s.mu.Lock()
	for _, ss := range s.byID {
		if ss.state != SessionClosed {
			if r := s.closeSessionLocked(ss, "server_shutdown", "", "", now); r != nil {
				releases = append(releases, *r)
			}
		}
	}
	s.mu.Unlock()
	for i := range releases {
		s.emitReleased(&releases[i])
	}
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}
