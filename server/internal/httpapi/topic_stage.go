package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/botstage"
)

func (s *Server) handleGetTopicStage(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil || s.BotStage == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	topicID := pathParam(r, "topic_id")
	agentID := strings.TrimSpace(r.URL.Query().Get("agent_id"))
	if agentID == "" {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "agent_id", "reason": "required"})
		return
	}
	requestedSession := strings.TrimSpace(r.URL.Query().Get("session_name"))
	takeoverID := strings.TrimSpace(r.URL.Query().Get("takeover_id"))
	actor := s.botActor(r)
	target, authErr := s.Bots.AuthorizeTopicStage(r.Context(), workspaceID, topicID, agentID, actor, requestedSession, takeoverID)
	if authErr != nil {
		var stageErr v1.APIError
		if errors.As(authErr, &stageErr) && stageErr.Code == v1.ErrPrecondition {
			reason, _ := stageErr.Details["reason"].(string)
			machineID, _ := stageErr.Details["machine_id"].(string)
			sessionName, _ := stageErr.Details["session_name"].(string)
			if sessionName == "" {
				sessionName = requestedSession
			}
			if sessionName == "" {
				sessionName = v1.TopicBrowserSessionName(topicID, agentID)
			}
			setCorrelationHeaders(w, r)
			writeJSON(w, http.StatusOK, map[string]any{
				"supported":    false,
				"reason":       reason,
				"machine_id":   machineID,
				"topic_id":     topicID,
				"agent_id":     agentID,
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
		"topic_id":     target.TopicID,
		"topic_title":  target.TopicTitle,
		"agent_id":     target.AgentID,
		"agent_name":   target.AgentName,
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

func (s *Server) handleCreateTopicStageTicket(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil || s.BotStage == nil || s.stageWeb == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body createTopicStageTicketRequest
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	agentID := strings.TrimSpace(body.AgentID)
	if agentID == "" {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "agent_id", "reason": "required"})
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	topicID := pathParam(r, "topic_id")
	actor := s.botActor(r)
	target, err := s.Bots.AuthorizeTopicStage(r.Context(), workspaceID, topicID, agentID, actor, body.SessionName, body.TakeoverID)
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
		TopicID:     target.TopicID,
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
		"topic_id":       target.TopicID,
		"topic_title":    target.TopicTitle,
		"agent_id":       target.AgentID,
		"agent_name":     target.AgentName,
		"session_name":   target.SessionName,
		"machine_id":     target.MachineID,
		"machine_name":   target.MachineName,
		"takeover_id":    target.TakeoverID,
	})
}

func (s *Server) handleTopicStageScreenshot(w http.ResponseWriter, r *http.Request) {
	if s.Bots == nil || s.BotStage == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body topicStageScreenshotRequest
	if err := decodeOptionalBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	agentID := strings.TrimSpace(body.AgentID)
	if agentID == "" {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "agent_id", "reason": "required"})
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	topicID := pathParam(r, "topic_id")
	actor := s.botActor(r)
	target, err := s.Bots.AuthorizeTopicStage(r.Context(), workspaceID, topicID, agentID, actor, body.SessionName, body.TakeoverID)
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
		"topic.stage.screenshot_saved", map[string]any{
			"topic_id":     target.TopicID,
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
	filename := fmt.Sprintf("topic-stage-%s-%s.%s", target.SessionName, frame.CapturedAt.Format("20060102-150405"), ext)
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
