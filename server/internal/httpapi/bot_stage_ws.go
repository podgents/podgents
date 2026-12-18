package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/botstage"
)

func (s *Server) handleBotStageWeb(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Bots != nil && s.BotStage != nil && s.stageWeb != nil) {
		return
	}
	ticket, err := s.verifyBotStageTicket(strings.TrimSpace(r.URL.Query().Get("ticket")))
	if err != nil {
		s.fail(w, r, codeUnauthorized, map[string]any{"reason": "stage_ticket_invalid"})
		return
	}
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
				"agent_id", target.AgentID, "machine_id", target.MachineID,
				"session_name", target.SessionName, "host", r.Host,
				"origin", r.Header.Get("Origin"), "error", err.Error(),
			)
		}
		return
	}
	conn.SetReadLimit(botStageMaxWSRead)
	s.stageWeb.add(conn)
	defer s.stageWeb.remove(conn)

	handle, err := s.BotStage.AttachViewer(botstage.ViewerTarget{
		WorkspaceID: target.WorkspaceID, AgentID: target.AgentID, MachineID: target.MachineID,
		MachineName: target.MachineName, SessionName: target.SessionName, UserID: target.UserID, UserName: target.UserName,
		Config: botstage.StreamConfig{MaxFPS: ticket.MaxFPS, MaxWidth: ticket.MaxWidth, Quality: ticket.Quality},
	})
	if err != nil {
		_ = writeStageWSJSON(conn, &sync.Mutex{}, map[string]any{
			"type": "error", "code": "stage_attach_failed", "detail": describeShellWebError(err),
		})
		_ = conn.Close()
		return
	}
	s.bridgeBotStageWeb(r.Context(), conn, actor, target, handle, requestMeta(r))
}

func (s *Server) bridgeBotStageWeb(
	ctx context.Context, conn *websocket.Conn, actor bot.Actor,
	target bot.StageTarget, handle *botstage.ViewerHandle, meta bot.RequestMeta,
) {
	var writeMu sync.Mutex
	defer func() {
		if released := s.BotStage.DetachViewer(handle.SessionID, handle.ViewerID); released != nil {
			s.Bots.WriteStageAudit(context.Background(), released.WorkspaceID, "user", released.UserID, released.AgentID,
				"bot.stage.control_released", map[string]any{
					"session_id": released.SessionID, "session_name": released.SessionName,
					"takeover_id": released.TakeoverID, "reason": released.Reason,
					"input_count": released.InputCount, "duration_ms": released.Duration.Milliseconds(),
				}, meta)
			if released.TakeoverID != "" {
				s.Bots.ReleaseTakeoverOnDisconnect(context.Background(), released.WorkspaceID, released.AgentID,
					released.TakeoverID, released.UserID, released.Reason)
			}
		}
		_ = conn.Close()
	}()

	readDone := make(chan struct{})
	go s.readBotStageWSLoop(ctx, conn, &writeMu, actor, target, handle, meta, readDone)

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
				"type": "state", "session_id": snap.SessionID, "stream_state": snap.StreamState,
				"session_name": snap.SessionName, "machine_id": snap.MachineID, "machine_name": snap.MachineName,
				"viewer_count": snap.ViewerCount, "controller": snap.Controller, "you_are_controller": snap.YouAreController,
				"url": snap.URL, "title": snap.Title, "width": snap.Width, "height": snap.Height,
				"error_code": snap.ErrorCode, "error_detail": snap.ErrorDetail,
			}); err != nil {
				return
			}
		case frame := <-handle.FrameCh:
			if err := writeStageWSJSON(conn, &writeMu, map[string]any{
				"type": "frame", "seq": frame.Seq, "data": frame.DataBase64, "content_type": frame.ContentType,
				"width": frame.Width, "height": frame.Height, "url": frame.URL, "title": frame.Title,
				"source": frame.Source, "captured_at": frame.CapturedAt.Format(time.RFC3339Nano),
			}); err != nil {
				return
			}
		case <-handle.Done:
			select {
			case snap := <-handle.StateCh:
				_ = writeStageWSJSON(conn, &writeMu, map[string]any{
					"type": "state", "session_id": snap.SessionID, "stream_state": snap.StreamState,
					"session_name": snap.SessionName, "viewer_count": snap.ViewerCount, "controller": snap.Controller,
					"you_are_controller": false, "error_code": snap.ErrorCode, "error_detail": snap.ErrorDetail,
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

func (s *Server) readBotStageWSLoop(
	ctx context.Context, conn *websocket.Conn, writeMu *sync.Mutex,
	actor bot.Actor, target bot.StageTarget, handle *botstage.ViewerHandle, meta bot.RequestMeta, done chan struct{},
) {
	defer close(done)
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
				MaxFPS: msg.MaxFPS, MaxWidth: msg.MaxWidth, Quality: msg.Quality,
			})
		case "screenshot_request":
			s.BotStage.TriggerScreenshot(handle.SessionID)
		case "control_acquire":
			s.handleStageWSControlAcquire(ctx, conn, writeMu, actor, target, handle, meta, strings.TrimSpace(msg.TakeoverID))
		case "control_release":
			s.handleStageWSControlRelease(ctx, conn, writeMu, actor, target, handle, meta)
		case "input_mouse", "input_keyboard":
			if err := s.BotStage.EnqueueInput(handle.SessionID, handle.ViewerID, target.UserID, botstage.InputCommand{
				Type: msg.Type, EventType: msg.EventType, X: msg.X, Y: msg.Y, Button: msg.Button,
				ClickCount: msg.ClickCount, DeltaX: msg.DeltaX, DeltaY: msg.DeltaY,
				Modifiers: msg.Modifiers, Key: msg.Key, Code: msg.Code, Text: msg.Text,
			}); err != nil {
				_ = writeStageWSJSON(conn, writeMu, map[string]any{
					"type": "error", "code": apiErrorReason(err, "stage_input_rejected"), "detail": describeShellWebError(err),
				})
			}
		}
	}
}

func (s *Server) handleStageWSControlAcquire(
	ctx context.Context, conn *websocket.Conn, writeMu *sync.Mutex,
	actor bot.Actor, target bot.StageTarget, handle *botstage.ViewerHandle, meta bot.RequestMeta, takeoverID string,
) {
	if takeoverID == "" {
		takeoverID = target.TakeoverID
	}
	var authErr error
	if target.TopicID != "" {
		_, authErr = s.Bots.AuthorizeTopicStage(ctx, target.WorkspaceID, target.TopicID, target.AgentID, actor, target.SessionName, takeoverID)
	} else {
		_, authErr = s.Bots.AuthorizeStage(ctx, target.WorkspaceID, target.AgentID, actor, target.SessionName, takeoverID)
	}
	if authErr != nil {
		_ = writeStageWSJSON(conn, writeMu, map[string]any{
			"type": "control_result", "action": "acquire", "ok": false, "reason": apiErrorReason(authErr, "forbidden"),
		})
		return
	}
	info, newlyAcquired, acqErr := s.BotStage.AcquireControl(handle.SessionID, handle.ViewerID, target.UserID, target.UserName, takeoverID)
	if acqErr != nil {
		_ = writeStageWSJSON(conn, writeMu, controlAcquireErrorPayload(acqErr, "stage_control_occupied"))
		return
	}
	boundTakeover := false
	if takeoverID != "" {
		if _, startErr := s.Bots.StartTakeover(ctx, target.WorkspaceID, target.AgentID, takeoverID, actor, meta); startErr != nil {
			if newlyAcquired {
				_, _ = s.BotStage.ReleaseControl(handle.SessionID, handle.ViewerID, target.UserID, false, "takeover_start_failed")
			}
			_ = writeStageWSJSON(conn, writeMu, controlAcquireErrorPayload(startErr, "takeover_already_controlled"))
			return
		}
		if !newlyAcquired && info.TakeoverID == "" {
			if updated, changed := s.BotStage.BindControlTakeover(handle.SessionID, handle.ViewerID, takeoverID); changed {
				info = updated
				boundTakeover = true
			}
		}
	}
	if newlyAcquired || boundTakeover {
		s.Bots.WriteStageAudit(ctx, target.WorkspaceID, "user", target.UserID, target.AgentID, "bot.stage.control_acquired", map[string]any{
			"session_id": handle.SessionID, "session_name": target.SessionName,
			"takeover_id": takeoverID, "machine_id": target.MachineID,
		}, meta)
	}
	_ = writeStageWSJSON(conn, writeMu, map[string]any{
		"type": "control_result", "action": "acquire", "ok": true, "controller": info,
	})
}

func controlAcquireErrorPayload(err error, fallback string) map[string]any {
	resp := map[string]any{
		"type": "control_result", "action": "acquire", "ok": false, "reason": apiErrorReason(err, fallback),
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		if uid, ok := apiErr.Details["controller_user_id"].(string); ok && uid != "" {
			resp["controller"] = map[string]any{"user_id": uid, "user_name": apiErr.Details["controller_name"]}
		}
	}
	return resp
}

func (s *Server) handleStageWSControlRelease(
	ctx context.Context, conn *websocket.Conn, writeMu *sync.Mutex,
	actor bot.Actor, target bot.StageTarget, handle *botstage.ViewerHandle, meta bot.RequestMeta,
) {
	released, relErr := s.BotStage.ReleaseControl(handle.SessionID, handle.ViewerID, target.UserID, false, "user_released")
	if relErr != nil {
		_ = writeStageWSJSON(conn, writeMu, map[string]any{
			"type": "control_result", "action": "release", "ok": false, "reason": apiErrorReason(relErr, "stage_control_occupied"),
		})
		return
	}
	if released != nil {
		s.Bots.WriteStageAudit(ctx, target.WorkspaceID, "user", target.UserID, target.AgentID, "bot.stage.control_released", map[string]any{
			"session_id": released.SessionID, "session_name": released.SessionName,
			"takeover_id": released.TakeoverID, "reason": released.Reason,
			"input_count": released.InputCount, "duration_ms": released.Duration.Milliseconds(),
		}, meta)
		if released.TakeoverID != "" {
			_, _ = s.Bots.ReleaseTakeover(ctx, target.WorkspaceID, target.AgentID, released.TakeoverID, actor, meta)
		}
	}
	_ = writeStageWSJSON(conn, writeMu, map[string]any{"type": "control_result", "action": "release", "ok": true})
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
