package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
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
	if s.Bots == nil || s.BotStage == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	agentID := pathParam(r, "agent_id")
	actor := s.botActor(r)
	if _, err := s.Bots.AuthorizeStageRead(r.Context(), workspaceID, agentID, actor); err != nil {
		s.failErr(w, r, err)
		return
	}
	requestedSession := strings.TrimSpace(r.URL.Query().Get("session_name"))
	takeoverID := strings.TrimSpace(r.URL.Query().Get("takeover_id"))
	target, authErr := s.Bots.AuthorizeStage(r.Context(), workspaceID, agentID, actor, requestedSession, takeoverID)
	if authErr != nil {
		var stageErr v1.APIError
		if errors.As(authErr, &stageErr) && (stageErr.Code == v1.ErrPrecondition || (stageErr.Code == v1.ErrConflict && stageErr.Details["reason"] == "bot_disabled")) {
			reason, _ := stageErr.Details["reason"].(string)
			machineID, _ := stageErr.Details["machine_id"].(string)
			sessionName := requestedSession
			if sessionName == "" {
				sessionName = bot.BrowserSessionName(agentID)
			}
			setCorrelationHeaders(w, r)
			writeJSON(w, http.StatusOK, map[string]any{
				"supported":    false,
				"reason":       reason,
				"machine_id":   machineID,
				"session_name": sessionName,
				"stream_state": botstage.StreamStopped,
				"streaming":    false,
				"viewer_count": 0,
				"has_frame":    false,
				"controller":   nil,
			})
			return
		}
		s.failErr(w, r, authErr)
		return
	}
	snap := s.BotStage.Status(workspaceID, agentID, target.SessionName)
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"supported":    true,
		"machine_id":   target.MachineID,
		"machine_name": target.MachineName,
		"session_id":   snap.SessionID,
		"session_name": snap.SessionName,
		"stream_state": snap.StreamState,
		"streaming":    snap.Streaming,
		"viewer_count": snap.ViewerCount,
		"has_frame":    snap.HasFrame,
		"frame_url":    snap.FrameURL,
		"frame_title":  snap.FrameTitle,
		"frame_width":  snap.FrameWidth,
		"frame_height": snap.FrameHeight,
		"frame_at":     snap.FrameAt,
		"controller":   snap.Controller,
	})
}

func (s *Server) handleCreateBotStageTicket(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil || s.BotStage == nil || s.stageWeb == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body createBotStageTicketRequest
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	agentID := pathParam(r, "agent_id")
	actor := s.botActor(r)
	target, err := s.Bots.AuthorizeStage(r.Context(), workspaceID, agentID, actor, body.SessionName, body.TakeoverID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	cfg := botstage.NormalizeStreamConfig(botstage.StreamConfig{
		MaxFPS:   body.MaxFPS,
		MaxWidth: body.MaxWidth,
		Quality:  body.Quality,
	})
	ticket, err := s.signBotStageTicket(botStageTicket{
		WorkspaceID: target.WorkspaceID,
		AgentID:     target.AgentID,
		UserID:      principal.UserID,
		ManagesAny:  actor.ManagesAny,
		SessionName: target.SessionName,
		TakeoverID:  target.TakeoverID,
		MaxFPS:      cfg.MaxFPS,
		MaxWidth:    cfg.MaxWidth,
		Quality:     cfg.Quality,
		ExpiresAt:   s.now().Add(botStageTicketTTL).Unix(),
	})
	if err != nil {
		s.fail(w, r, codeUnavailable, map[string]any{"reason": "stage_ticket_unavailable"})
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket":         ticket,
		"websocket_path": botStageWebPath,
		"session_name":   target.SessionName,
		"machine_id":     target.MachineID,
		"machine_name":   target.MachineName,
		"takeover_id":    target.TakeoverID,
	})
}

func (s *Server) handleBotStageScreenshot(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil || s.BotStage == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body botStageScreenshotRequest
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	agentID := pathParam(r, "agent_id")
	actor := s.botActor(r)
	target, err := s.Bots.AuthorizeStage(r.Context(), workspaceID, agentID, actor, body.SessionName, body.TakeoverID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	wait := 8 * time.Second
	if body.WaitSeconds > 0 {
		if body.WaitSeconds > 20 {
			body.WaitSeconds = 20
		}
		wait = time.Duration(body.WaitSeconds) * time.Second
	}
	frame, err := s.BotStage.CaptureScreenshot(r.Context(), botstage.ViewerTarget{
		WorkspaceID: target.WorkspaceID,
		AgentID:     target.AgentID,
		MachineID:   target.MachineID,
		MachineName: target.MachineName,
		SessionName: target.SessionName,
		UserID:      target.UserID,
		UserName:    target.UserName,
	}, body.Fresh, wait)
	if err != nil {
		s.failErr(w, r, err)
		return
	}

	s.Bots.WriteStageAudit(r.Context(), workspaceID, "user", target.UserID, agentID,
		"bot.stage.screenshot_saved", map[string]any{
			"session_name": target.SessionName,
			"width":        frame.Width,
			"height":       frame.Height,
			"size_bytes":   len(frame.Data),
			"source":       frame.Source,
			"url":          frame.URL,
		}, requestMeta(r))

	ext := "jpg"
	switch frame.ContentType {
	case "image/png":
		ext = "png"
	case "image/webp":
		ext = "webp"
	}
	filename := fmt.Sprintf("bot-stage-%s-%s.%s", target.SessionName, frame.CapturedAt.Format("20060102-150405"), ext)
	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", frame.ContentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(frame.Data)))
	w.Header().Set("Content-Disposition", contentDisposition(filename))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Stage-Session", target.SessionName)
	w.Header().Set("X-Stage-Width", strconv.Itoa(frame.Width))
	w.Header().Set("X-Stage-Height", strconv.Itoa(frame.Height))
	w.Header().Set("X-Stage-Captured-At", frame.CapturedAt.Format(time.RFC3339))
	if frame.URL != "" {
		w.Header().Set("X-Stage-URL", strings.NewReplacer("\r", "", "\n", "").Replace(frame.URL))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(frame.Data)
}

func (s *Server) handleBotStageWeb(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil || s.BotStage == nil || s.stageWeb == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ticket, err := s.verifyBotStageTicket(strings.TrimSpace(r.URL.Query().Get("ticket")))
	if err != nil {
		s.fail(w, r, codeUnauthorized, map[string]any{"reason": "stage_ticket_invalid"})
		return
	}
	// Re-verify live workspace membership, Bot/topic visibility, CanUse, and machine readiness before upgrade.
	actor := bot.UserActor(ticket.UserID, ticket.ManagesAny)
	var target bot.StageTarget
	if ticket.TopicID != "" {
		target, err = s.Bots.AuthorizeTopicStage(r.Context(), ticket.WorkspaceID, ticket.TopicID, ticket.AgentID, actor, ticket.SessionName, ticket.TakeoverID)
	} else {
		target, err = s.Bots.AuthorizeStage(r.Context(), ticket.WorkspaceID, ticket.AgentID, actor, ticket.SessionName, ticket.TakeoverID)
	}
	if err != nil {
		s.failErr(w, r, err)
		return
	}

	upgrader := s.botStageUpgrader()
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("bot_stage_ws_upgrade_failed",
				"agent_id", target.AgentID,
				"machine_id", target.MachineID,
				"session_name", target.SessionName,
				"host", r.Host,
				"origin", r.Header.Get("Origin"),
				"error", err.Error(),
			)
		}
		return
	}
	conn.SetReadLimit(botStageMaxWSRead)
	s.stageWeb.add(conn)
	defer s.stageWeb.remove(conn)

	handle, err := s.BotStage.AttachViewer(botstage.ViewerTarget{
		WorkspaceID: target.WorkspaceID,
		AgentID:     target.AgentID,
		MachineID:   target.MachineID,
		MachineName: target.MachineName,
		SessionName: target.SessionName,
		UserID:      target.UserID,
		UserName:    target.UserName,
		Config: botstage.StreamConfig{
			MaxFPS:   ticket.MaxFPS,
			MaxWidth: ticket.MaxWidth,
			Quality:  ticket.Quality,
		},
	})
	if err != nil {
		_ = writeStageWSJSON(conn, &sync.Mutex{}, map[string]any{
			"type":   "error",
			"code":   "stage_attach_failed",
			"detail": describeShellWebError(err),
		})
		_ = conn.Close()
		return
	}
	s.bridgeBotStageWeb(r.Context(), conn, actor, target, handle, requestMeta(r))
}

func (s *Server) bridgeBotStageWeb(
	ctx context.Context,
	conn *websocket.Conn,
	actor bot.Actor,
	target bot.StageTarget,
	handle *botstage.ViewerHandle,
	meta bot.RequestMeta,
) {
	var writeMu sync.Mutex
	defer func() {
		if released := s.BotStage.DetachViewer(handle.SessionID, handle.ViewerID); released != nil {
			s.Bots.WriteStageAudit(context.Background(), released.WorkspaceID, "user", released.UserID, released.AgentID,
				"bot.stage.control_released", map[string]any{
					"session_id":   released.SessionID,
					"session_name": released.SessionName,
					"takeover_id":  released.TakeoverID,
					"reason":       released.Reason,
					"input_count":  released.InputCount,
					"duration_ms":  released.Duration.Milliseconds(),
				}, meta)
			if released.TakeoverID != "" {
				s.Bots.ReleaseTakeoverOnDisconnect(context.Background(), released.WorkspaceID, released.AgentID,
					released.TakeoverID, released.UserID, released.Reason)
			}
		}
		_ = conn.Close()
	}()

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			msgType, payload, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if msgType != websocket.TextMessage {
				continue
			}
			var msg struct {
				Type       string `json:"type"`
				MaxFPS     int    `json:"max_fps,omitempty"`
				MaxWidth   int    `json:"max_width,omitempty"`
				Quality    int    `json:"quality,omitempty"`
				TakeoverID string `json:"takeover_id,omitempty"`
				EventType  string `json:"event_type,omitempty"`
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
			if json.Unmarshal(payload, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "config":
				s.BotStage.UpdateViewerConfig(handle.SessionID, handle.ViewerID, botstage.StreamConfig{
					MaxFPS:   msg.MaxFPS,
					MaxWidth: msg.MaxWidth,
					Quality:  msg.Quality,
				})
			case "screenshot_request":
				s.BotStage.TriggerScreenshot(handle.SessionID)
			case "control_acquire":
				takeoverID := strings.TrimSpace(msg.TakeoverID)
				if takeoverID == "" {
					takeoverID = target.TakeoverID
				}
				// Re-verify live authorization before granting interactive control.
				var authErr error
				if target.TopicID != "" {
					_, authErr = s.Bots.AuthorizeTopicStage(ctx, target.WorkspaceID, target.TopicID, target.AgentID, actor, target.SessionName, takeoverID)
				} else {
					_, authErr = s.Bots.AuthorizeStage(ctx, target.WorkspaceID, target.AgentID, actor, target.SessionName, takeoverID)
				}
				if authErr != nil {
					_ = writeStageWSJSON(conn, &writeMu, map[string]any{
						"type":   "control_result",
						"action": "acquire",
						"ok":     false,
						"reason": apiErrorReason(authErr, "forbidden"),
					})
					continue
				}
				// Acquire the in-memory viewer lease before touching DB takeover state so a competing
				// tab by the same user cannot reset an already-active takeover lock.
				info, newlyAcquired, acqErr := s.BotStage.AcquireControl(handle.SessionID, handle.ViewerID, target.UserID, target.UserName, takeoverID)
				if acqErr != nil {
					resp := map[string]any{
						"type":   "control_result",
						"action": "acquire",
						"ok":     false,
						"reason": apiErrorReason(acqErr, "stage_control_occupied"),
					}
					var apiErr v1.APIError
					if errors.As(acqErr, &apiErr) {
						if uid, ok := apiErr.Details["controller_user_id"].(string); ok && uid != "" {
							resp["controller"] = map[string]any{
								"user_id":   uid,
								"user_name": apiErr.Details["controller_name"],
							}
						}
					}
					_ = writeStageWSJSON(conn, &writeMu, resp)
					continue
				}
				boundTakeover := false
				if takeoverID != "" {
					if _, startErr := s.Bots.StartTakeover(ctx, target.WorkspaceID, target.AgentID, takeoverID, actor, meta); startErr != nil {
						if newlyAcquired {
							_, _ = s.BotStage.ReleaseControl(handle.SessionID, handle.ViewerID, target.UserID, false, "takeover_start_failed")
						}
						resp := map[string]any{
							"type":   "control_result",
							"action": "acquire",
							"ok":     false,
							"reason": apiErrorReason(startErr, "takeover_already_controlled"),
						}
						var apiErr v1.APIError
						if errors.As(startErr, &apiErr) {
							if uid, ok := apiErr.Details["controller_user_id"].(string); ok && uid != "" {
								resp["controller"] = map[string]any{
									"user_id":   uid,
									"user_name": apiErr.Details["controller_name"],
								}
							}
						}
						_ = writeStageWSJSON(conn, &writeMu, resp)
						continue
					}
					if !newlyAcquired && info.TakeoverID == "" {
						if updated, changed := s.BotStage.BindControlTakeover(handle.SessionID, handle.ViewerID, takeoverID); changed {
							info = updated
							boundTakeover = true
						}
					}
				}
				if newlyAcquired || boundTakeover {
					s.Bots.WriteStageAudit(ctx, target.WorkspaceID, "user", target.UserID, target.AgentID,
						"bot.stage.control_acquired", map[string]any{
							"session_id":   handle.SessionID,
							"session_name": target.SessionName,
							"takeover_id":  takeoverID,
							"machine_id":   target.MachineID,
						}, meta)
				}
				_ = writeStageWSJSON(conn, &writeMu, map[string]any{
					"type":       "control_result",
					"action":     "acquire",
					"ok":         true,
					"controller": info,
				})
			case "control_release":
				released, relErr := s.BotStage.ReleaseControl(handle.SessionID, handle.ViewerID, target.UserID, false, "user_released")
				if relErr != nil {
					_ = writeStageWSJSON(conn, &writeMu, map[string]any{
						"type":   "control_result",
						"action": "release",
						"ok":     false,
						"reason": apiErrorReason(relErr, "stage_control_occupied"),
					})
					continue
				}
				if released != nil {
					s.Bots.WriteStageAudit(ctx, target.WorkspaceID, "user", target.UserID, target.AgentID,
						"bot.stage.control_released", map[string]any{
							"session_id":   released.SessionID,
							"session_name": released.SessionName,
							"takeover_id":  released.TakeoverID,
							"reason":       released.Reason,
							"input_count":  released.InputCount,
							"duration_ms":  released.Duration.Milliseconds(),
						}, meta)
					if released.TakeoverID != "" {
						_, _ = s.Bots.ReleaseTakeover(ctx, target.WorkspaceID, target.AgentID, released.TakeoverID, actor, meta)
					}
				}
				_ = writeStageWSJSON(conn, &writeMu, map[string]any{
					"type":   "control_result",
					"action": "release",
					"ok":     true,
				})
			case "input_mouse", "input_keyboard":
				if err := s.BotStage.EnqueueInput(handle.SessionID, handle.ViewerID, target.UserID, botstage.InputCommand{
					Type:       msg.Type,
					EventType:  msg.EventType,
					X:          msg.X,
					Y:          msg.Y,
					Button:     msg.Button,
					ClickCount: msg.ClickCount,
					DeltaX:     msg.DeltaX,
					DeltaY:     msg.DeltaY,
					Modifiers:  msg.Modifiers,
					Key:        msg.Key,
					Code:       msg.Code,
					Text:       msg.Text,
				}); err != nil {
					_ = writeStageWSJSON(conn, &writeMu, map[string]any{
						"type":   "error",
						"code":   apiErrorReason(err, "stage_input_rejected"),
						"detail": describeShellWebError(err),
					})
				}
			}
		}
	}()

	pingTicker := time.NewTicker(25 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-readDone:
			return
		case snap := <-handle.StateCh:
			if err := writeStageWSJSON(conn, &writeMu, map[string]any{
				"type":               "state",
				"session_id":         snap.SessionID,
				"stream_state":       snap.StreamState,
				"session_name":       snap.SessionName,
				"machine_id":         snap.MachineID,
				"machine_name":       snap.MachineName,
				"viewer_count":       snap.ViewerCount,
				"controller":         snap.Controller,
				"you_are_controller": snap.YouAreController,
				"url":                snap.URL,
				"title":              snap.Title,
				"width":              snap.Width,
				"height":             snap.Height,
				"error_code":         snap.ErrorCode,
				"error_detail":       snap.ErrorDetail,
			}); err != nil {
				return
			}
		case frame := <-handle.FrameCh:
			if err := writeStageWSJSON(conn, &writeMu, map[string]any{
				"type":         "frame",
				"seq":          frame.Seq,
				"data":         frame.DataBase64,
				"content_type": frame.ContentType,
				"width":        frame.Width,
				"height":       frame.Height,
				"url":          frame.URL,
				"title":        frame.Title,
				"source":       frame.Source,
				"captured_at":  frame.CapturedAt.Format(time.RFC3339Nano),
			}); err != nil {
				return
			}
		case <-handle.Done:
			// Drain one final state snapshot if buffered before closing socket.
			select {
			case snap := <-handle.StateCh:
				_ = writeStageWSJSON(conn, &writeMu, map[string]any{
					"type":               "state",
					"session_id":         snap.SessionID,
					"stream_state":       snap.StreamState,
					"session_name":       snap.SessionName,
					"viewer_count":       snap.ViewerCount,
					"controller":         snap.Controller,
					"you_are_controller": false,
					"error_code":         snap.ErrorCode,
					"error_detail":       snap.ErrorDetail,
				})
			default:
			}
			return
		case <-pingTicker.C:
			writeMu.Lock()
			err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second))
			writeMu.Unlock()
			if err != nil {
				return
			}
		}
	}
}

func writeStageWSJSON(conn *websocket.Conn, mu *sync.Mutex, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return conn.WriteMessage(websocket.TextMessage, data)
}

func apiErrorReason(err error, fallback string) string {
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		if reason, ok := apiErr.Details["reason"].(string); ok && reason != "" {
			return reason
		}
		if apiErr.Code != "" {
			return string(apiErr.Code)
		}
	}
	return fallback
}

func (s *Server) authenticateBotStageMachine(w http.ResponseWriter, r *http.Request, requireIdem bool) (string, string, bool) {
	if s.Machines == nil || s.BotStage == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return "", "", false
	}
	if requireIdem {
		if _, ok := s.idempotencyKey(r); !ok {
			s.fail(w, r, codeInvalidArgument, map[string]any{
				"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
			})
			return "", "", false
		}
	}
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.fail(w, r, codeUnauthorized, map[string]any{"reason": "machine_token_missing"})
		return "", "", false
	}
	cred, err := s.Machines.Authenticate(r.Context(), token)
	if err != nil {
		s.failErr(w, r, err)
		return "", "", false
	}
	return cred.WorkspaceID, cred.MachineID, true
}

func (s *Server) handleClaimBotStage(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateBotStageMachine(w, r, true)
	if !ok {
		return
	}
	var body botStageClaimRequest
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	wait := 20 * time.Second
	if body.WaitSeconds != nil {
		wait = time.Duration(*body.WaitSeconds) * time.Second
		if wait < 0 {
			wait = 0
		}
	}
	claim, err := s.BotStage.Claim(r.Context(), wsID, machineID, wait)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"session": claim})
}

func (s *Server) handleBotStageCommands(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateBotStageMachine(w, r, false)
	if !ok {
		return
	}
	q := r.URL.Query()
	after, _ := strconv.ParseInt(strings.TrimSpace(q.Get("after")), 10, 64)
	lastFPS, _ := strconv.Atoi(strings.TrimSpace(q.Get("fps")))
	lastWidth, _ := strconv.Atoi(strings.TrimSpace(q.Get("width")))
	lastQuality, _ := strconv.Atoi(strings.TrimSpace(q.Get("quality")))
	lastShot, _ := strconv.ParseInt(strings.TrimSpace(q.Get("screenshot_seq")), 10, 64)
	waitSecs, _ := strconv.Atoi(strings.TrimSpace(q.Get("wait")))
	wait := time.Duration(waitSecs) * time.Second
	if q.Get("wait") == "" {
		wait = 20 * time.Second
	}
	cmds, err := s.BotStage.PollCommands(r.Context(), wsID, machineID, pathParam(r, "session_id"),
		after, lastFPS, lastWidth, lastQuality, lastShot, wait)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, cmds)
}

func (s *Server) handleBotStageFrame(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateBotStageMachine(w, r, true)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, botStageMaxFrameBody)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "stage_frame_body_invalid"})
		return
	}
	var upload botstage.FrameUpload
	if err := json.Unmarshal(rawBody, &upload); err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "stage_frame_body_invalid"})
		return
	}
	ack, err := s.BotStage.PushFrame(wsID, machineID, pathParam(r, "session_id"), upload)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, ack)
}

func (s *Server) handleBotStageClose(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateBotStageMachine(w, r, true)
	if !ok {
		return
	}
	var body botStageCloseRequest
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.BotStage.CloseByDaemon(wsID, machineID, pathParam(r, "session_id"),
		body.Reason, body.ErrorCode, body.ErrorDetail); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"closed": true})
}

func (s *Server) signBotStageTicket(ticket botStageTicket) (string, error) {
	key := s.botStageTicketKey()
	if key == nil {
		return "", errors.New("stage ticket key is not configured")
	}
	payload, err := json.Marshal(ticket)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("podgents/bot-stage-ticket/v1:"))
	mac.Write([]byte(body))
	return body + "." + hex.EncodeToString(mac.Sum(nil)), nil
}

func (s *Server) verifyBotStageTicket(token string) (botStageTicket, error) {
	body, signature, ok := strings.Cut(token, ".")
	if !ok || body == "" || signature == "" {
		return botStageTicket{}, errors.New("invalid ticket")
	}
	key := s.botStageTicketKey()
	if key == nil {
		return botStageTicket{}, errors.New("ticket key is not configured")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("podgents/bot-stage-ticket/v1:"))
	mac.Write([]byte(body))
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(signature)) {
		return botStageTicket{}, errors.New("invalid ticket signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return botStageTicket{}, errors.New("invalid ticket payload")
	}
	var ticket botStageTicket
	if err := json.Unmarshal(payload, &ticket); err != nil {
		return botStageTicket{}, errors.New("invalid ticket payload")
	}
	if ticket.UserID == "" || ticket.WorkspaceID == "" || ticket.AgentID == "" || !bot.ValidateBrowserSessionName(ticket.SessionName) {
		return botStageTicket{}, errors.New("invalid ticket claims")
	}
	if ticket.ExpiresAt <= s.now().Unix() {
		return botStageTicket{}, errors.New("ticket expired")
	}
	return ticket, nil
}

func (s *Server) botStageTicketKey() []byte {
	secret := s.runTokenSecret()
	if len(secret) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("podgents/bot-stage-ticket/key/v1"))
	return mac.Sum(nil)
}
