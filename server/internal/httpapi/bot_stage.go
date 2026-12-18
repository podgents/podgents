package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/botstage"
)

const (
	botStageWebPath      = "/api/v1/bot/stage/web"
	botStageTicketTTL    = 60 * time.Second
	botStageMaxFrameBody = 2 << 20 // 2 MiB JSON body ceiling for a 1 MiB base64 JPEG frame.
	botStageMaxWSRead    = 64 << 10
)

func (s *Server) botStageUpgrader() websocket.Upgrader {
	return websocket.Upgrader{
		ReadBufferSize:  32 << 10,
		WriteBufferSize: 128 << 10,
		CheckOrigin:     s.checkWebSocketOrigin,
	}
}

// checkWebSocketOrigin enforces same-origin protection for browser WebSockets while
// remaining compatible with reverse proxies that rewrite the upstream Host header.
func (s *Server) checkWebSocketOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return false
	}
	originHost := normalizeOriginHost(parsed.Scheme, parsed.Host)
	if originHost == "" {
		return false
	}
	if strings.EqualFold(originHost, normalizeOriginHost(parsed.Scheme, r.Host)) {
		return true
	}
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwd != "" {
		first, _, _ := strings.Cut(fwd, ",")
		if strings.EqualFold(originHost, normalizeOriginHost(parsed.Scheme, first)) {
			return true
		}
	}
	if pub := strings.TrimSpace(s.Config.HTTP.PublicURL); pub != "" {
		if pubURL, err := url.Parse(pub); err == nil && pubURL.Host != "" {
			if strings.EqualFold(originHost, normalizeOriginHost(pubURL.Scheme, pubURL.Host)) {
				return true
			}
		}
	}
	return false
}

func normalizeOriginHost(scheme, host string) string {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return ""
	}
	lowerScheme := strings.ToLower(strings.TrimSpace(scheme))
	if lowerScheme == "https" && strings.HasSuffix(trimmed, ":443") {
		return strings.TrimSuffix(trimmed, ":443")
	}
	if lowerScheme == "http" && strings.HasSuffix(trimmed, ":80") {
		return strings.TrimSuffix(trimmed, ":80")
	}
	return trimmed
}

type botStageTicket struct {
	WorkspaceID string `json:"workspace_id"`
	TopicID     string `json:"topic_id,omitempty"`
	AgentID     string `json:"agent_id"`
	UserID      string `json:"user_id"`
	ManagesAny  bool   `json:"manages_any,omitempty"`
	SessionName string `json:"session_name"`
	TakeoverID  string `json:"takeover_id,omitempty"`
	MaxFPS      int    `json:"max_fps,omitempty"`
	MaxWidth    int    `json:"max_width,omitempty"`
	Quality     int    `json:"quality,omitempty"`
	ExpiresAt   int64  `json:"exp"`
}

type createTopicStageTicketRequest struct {
	AgentID     string `json:"agent_id"`
	SessionName string `json:"session_name,omitempty"`
	TakeoverID  string `json:"takeover_id,omitempty"`
	MaxFPS      int    `json:"max_fps,omitempty"`
	MaxWidth    int    `json:"max_width,omitempty"`
	Quality     int    `json:"quality,omitempty"`
}

type topicStageScreenshotRequest struct {
	AgentID     string `json:"agent_id"`
	SessionName string `json:"session_name,omitempty"`
	TakeoverID  string `json:"takeover_id,omitempty"`
	Fresh       bool   `json:"fresh,omitempty"`
	WaitSeconds int    `json:"wait_seconds,omitempty"`
}

type createBotStageTicketRequest struct {
	SessionName string `json:"session_name,omitempty"`
	TakeoverID  string `json:"takeover_id,omitempty"`
	MaxFPS      int    `json:"max_fps,omitempty"`
	MaxWidth    int    `json:"max_width,omitempty"`
	Quality     int    `json:"quality,omitempty"`
}

type botStageScreenshotRequest struct {
	SessionName string `json:"session_name,omitempty"`
	TakeoverID  string `json:"takeover_id,omitempty"`
	Fresh       bool   `json:"fresh,omitempty"`
	WaitSeconds int    `json:"wait_seconds,omitempty"`
}

type botStageClaimRequest struct {
	WaitSeconds *int `json:"wait_seconds,omitempty"`
}

type botStageCloseRequest struct {
	Reason      string `json:"reason,omitempty"`
	ErrorCode   string `json:"error_code,omitempty"`
	ErrorDetail string `json:"error_detail,omitempty"`
}

// botStageWebHub tracks active browser stage sockets so server shutdown closes them promptly.
type botStageWebHub struct {
	mu    sync.Mutex
	conns map[*websocket.Conn]struct{}
}

func newBotStageWebHub() *botStageWebHub {
	return &botStageWebHub{conns: map[*websocket.Conn]struct{}{}}
}

func (h *botStageWebHub) add(conn *websocket.Conn) {
	h.mu.Lock()
	h.conns[conn] = struct{}{}
	h.mu.Unlock()
}

func (h *botStageWebHub) remove(conn *websocket.Conn) {
	h.mu.Lock()
	delete(h.conns, conn)
	h.mu.Unlock()
}

func (h *botStageWebHub) closeAll() {
	h.mu.Lock()
	conns := make([]*websocket.Conn, 0, len(h.conns))
	for conn := range h.conns {
		conns = append(conns, conn)
	}
	h.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

// CloseBotStageStreams terminates all active remote stage WebSockets and relay sessions on shutdown.
func (s *Server) CloseBotStageStreams() {
	if s == nil {
		return
	}
	if s.BotStage != nil {
		s.BotStage.CloseAll()
	}
	if s.stageWeb != nil {
		s.stageWeb.closeAll()
	}
}

func (s *Server) onStageControlReleased(info botstage.ControlReleaseInfo) {
	if s == nil || s.Bots == nil {
		return
	}
	ctx := context.Background()
	s.Bots.WriteStageAudit(ctx, info.WorkspaceID, "system", "bot-stage", info.AgentID,
		"bot.stage.control_released", map[string]any{
			"session_id":         info.SessionID,
			"session_name":       info.SessionName,
			"takeover_id":        info.TakeoverID,
			"controller_user_id": info.UserID,
			"reason":             info.Reason,
			"input_count":        info.InputCount,
			"duration_ms":        info.Duration.Milliseconds(),
		}, bot.RequestMeta{})
	if info.TakeoverID != "" {
		s.Bots.ReleaseTakeoverOnDisconnect(ctx, info.WorkspaceID, info.AgentID, info.TakeoverID, info.UserID, info.Reason)
	}
}

func (s *Server) handleGetBotStage(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil && s.BotStage != nil) {
		return
	}
	wsID, agentID, actor := pathParam(r, "workspace_id"), pathParam(r, "agent_id"), s.botActor(r)
	if _, err := s.Bots.AuthorizeStageRead(r.Context(), wsID, agentID, actor); err != nil {
		s.failErr(w, r, err)
		return
	}
	requestedSession := strings.TrimSpace(r.URL.Query().Get("session_name"))
	takeoverID := strings.TrimSpace(r.URL.Query().Get("takeover_id"))
	target, authErr := s.Bots.AuthorizeStage(r.Context(), wsID, agentID, actor, requestedSession, takeoverID)
	if authErr != nil {
		var stageErr v1.APIError
		if errors.As(authErr, &stageErr) && (stageErr.Code == v1.ErrPrecondition || (stageErr.Code == v1.ErrConflict && stageErr.Details["reason"] == "bot_disabled")) {
			reason, _ := stageErr.Details["reason"].(string)
			machineID, _ := stageErr.Details["machine_id"].(string)
			sessionName := firstNonEmpty(requestedSession, bot.BrowserSessionName(agentID))
			s.respondJSON(w, r, http.StatusOK, map[string]any{
				"supported": false, "reason": reason, "machine_id": machineID,
				"session_name": sessionName, "stream_state": botstage.StreamStopped,
				"streaming": false, "viewer_count": 0, "has_frame": false, "controller": nil,
			})
			return
		}
		s.failErr(w, r, authErr)
		return
	}
	snap := s.BotStage.Status(wsID, agentID, target.SessionName)
	s.respondJSON(w, r, http.StatusOK, map[string]any{
		"supported": true, "machine_id": target.MachineID, "machine_name": target.MachineName,
		"session_id": snap.SessionID, "session_name": snap.SessionName, "stream_state": snap.StreamState,
		"streaming": snap.Streaming, "viewer_count": snap.ViewerCount, "has_frame": snap.HasFrame,
		"frame_url": snap.FrameURL, "frame_title": snap.FrameTitle, "frame_width": snap.FrameWidth,
		"frame_height": snap.FrameHeight, "frame_at": snap.FrameAt, "controller": snap.Controller,
	})
}

func (s *Server) handleCreateBotStageTicket(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Bots != nil && s.BotStage != nil && s.stageWeb != nil)
	if !ok {
		return
	}
	body, ok := decodeOptionalJSON[createBotStageTicketRequest](s, w, r)
	if !ok {
		return
	}
	wsID, agentID, actor := pathParam(r, "workspace_id"), pathParam(r, "agent_id"), s.botActor(r)
	target, err := s.Bots.AuthorizeStage(r.Context(), wsID, agentID, actor, body.SessionName, body.TakeoverID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	cfg := botstage.NormalizeStreamConfig(botstage.StreamConfig{
		MaxFPS: body.MaxFPS, MaxWidth: body.MaxWidth, Quality: body.Quality,
	})
	ticket, err := s.signBotStageTicket(botStageTicket{
		WorkspaceID: target.WorkspaceID, AgentID: target.AgentID, UserID: principal.UserID,
		ManagesAny: actor.ManagesAny, SessionName: target.SessionName, TakeoverID: target.TakeoverID,
		MaxFPS: cfg.MaxFPS, MaxWidth: cfg.MaxWidth, Quality: cfg.Quality,
		ExpiresAt: s.now().Add(botStageTicketTTL).Unix(),
	})
	if err != nil {
		s.fail(w, r, codeUnavailable, map[string]any{"reason": "stage_ticket_unavailable"})
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{
		"ticket": ticket, "websocket_path": botStageWebPath, "session_name": target.SessionName,
		"machine_id": target.MachineID, "machine_name": target.MachineName, "takeover_id": target.TakeoverID,
	})
}

func (s *Server) handleBotStageScreenshot(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil && s.BotStage != nil) {
		return
	}
	body, ok := decodeOptionalJSON[botStageScreenshotRequest](s, w, r)
	if !ok {
		return
	}
	wsID, agentID := pathParam(r, "workspace_id"), pathParam(r, "agent_id")
	target, err := s.Bots.AuthorizeStage(r.Context(), wsID, agentID, s.botActor(r), body.SessionName, body.TakeoverID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	wait := 8 * time.Second
	if body.WaitSeconds > 0 {
		wait = time.Duration(min(body.WaitSeconds, 20)) * time.Second
	}
	frame, err := s.BotStage.CaptureScreenshot(r.Context(), botstage.ViewerTarget{
		WorkspaceID: target.WorkspaceID, AgentID: target.AgentID, MachineID: target.MachineID,
		MachineName: target.MachineName, SessionName: target.SessionName, UserID: target.UserID, UserName: target.UserName,
	}, body.Fresh, wait)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.Bots.WriteStageAudit(r.Context(), wsID, "user", target.UserID, agentID, "bot.stage.screenshot_saved", map[string]any{
		"session_name": target.SessionName, "width": frame.Width, "height": frame.Height,
		"size_bytes": len(frame.Data), "source": frame.Source, "url": frame.URL,
	}, requestMeta(r))

	ext := "jpg"
	if frame.ContentType == "image/png" {
		ext = "png"
	} else if frame.ContentType == "image/webp" {
		ext = "webp"
	}
	filename := fmt.Sprintf("bot-stage-%s-%s.%s", target.SessionName, frame.CapturedAt.Format("20060102-150405"), ext)
	setCorrelationHeaders(w, r)
	h := w.Header()
	h.Set("Content-Type", frame.ContentType)
	h.Set("Content-Length", strconv.Itoa(len(frame.Data)))
	h.Set("Content-Disposition", contentDisposition(filename))
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Stage-Session", target.SessionName)
	h.Set("X-Stage-Width", strconv.Itoa(frame.Width))
	h.Set("X-Stage-Height", strconv.Itoa(frame.Height))
	h.Set("X-Stage-Captured-At", frame.CapturedAt.Format(time.RFC3339))
	if frame.URL != "" {
		h.Set("X-Stage-URL", strings.NewReplacer("\r", "", "\n", "").Replace(frame.URL))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(frame.Data)
}
