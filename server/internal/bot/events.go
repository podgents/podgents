package bot

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func (a Actor) eventSource() v1.EventSource {
	switch a.Kind {
	case "agent":
		return v1.EventSource{Kind: v1.SourceKindAgent, ID: nonEmpty(a.ID, "agent")}
	case "system":
		return v1.EventSource{Kind: v1.SourceKindSystem, ID: nonEmpty(a.ID, "bot-scheduler")}
	default:
		return v1.EventSource{Kind: v1.SourceKindUser, ID: nonEmpty(a.ID, a.UserID, "user")}
	}
}

func (s *Service) emit(ctx context.Context, workspaceID string, eventType v1.EventType, source v1.EventSource, subject v1.Subject, payload any, meta RequestMeta) {
	if s.pub == nil || s.pub.Journal == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	traceID := nonEmpty(meta.TraceID, meta.RequestID, uuid.NewString())
	env := v1.EventEnvelope{
		EventID:       uuid.NewString(),
		Type:          eventType,
		SchemaVersion: v1.SchemaVersion,
		WorkspaceID:   workspaceID,
		OccurredAt:    s.now().UTC(),
		Source:        source,
		Subject:       subject,
		Causality:     v1.Causality{TraceID: traceID},
		Payload:       raw,
	}
	emitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if _, err := s.pub.Append(emitCtx, env); err != nil {
		s.logger.Warn("bot_event_emit_failed", "type", string(eventType), "workspace_id", workspaceID, "error", err)
	}
}

func (s *Service) emitBotUpdated(ctx context.Context, workspaceID string, actor Actor, view View, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotUpdated, actor.eventSource(),
		v1.Subject{AgentID: view.AgentID, TopicID: view.HomeTopicID},
		v1.BotUpdatedPayload{
			Enabled:        view.Enabled,
			AutonomyPaused: view.AutonomyPaused,
			State:          view.Status.State,
			HomeTopicID:    view.HomeTopicID,
			Version:        view.Version,
		}, meta)
}

func (s *Service) emitMemoryUpdated(ctx context.Context, workspaceID string, actor Actor, mem Memory, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotMemoryUpdated, actor.eventSource(),
		v1.Subject{AgentID: mem.AgentID},
		v1.BotMemoryUpdatedPayload{
			SizeBytes:     mem.SizeBytes,
			MaxBytes:      mem.MaxBytes,
			Version:       mem.Version,
			UpdatedByKind: mem.UpdatedByKind,
			UpdatedByID:   mem.UpdatedByID,
		}, meta)
}

func (s *Service) emitMemoryEntryUpdated(ctx context.Context, workspaceID string, actor Actor, agentID, entryID, action, kind, status string, version int, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotMemoryEntryUpdated, actor.eventSource(),
		v1.Subject{AgentID: agentID},
		v1.BotMemoryEntryUpdatedPayload{
			EntryID: entryID,
			Action:  action,
			Kind:    kind,
			Status:  status,
			Version: version,
		}, meta)
}

func (s *Service) emitTodoUpdated(ctx context.Context, workspaceID string, actor Actor, agentID, todoID, action, status string, version int, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotTodoUpdated, actor.eventSource(),
		v1.Subject{AgentID: agentID},
		v1.BotTodoUpdatedPayload{
			TodoID:  todoID,
			Action:  action,
			Status:  status,
			Version: version,
		}, meta)
}

func (s *Service) emitWakeupUpdated(ctx context.Context, workspaceID string, source v1.EventSource, w Wakeup, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotWakeupUpdated, source,
		v1.Subject{AgentID: w.AgentID, RunID: w.RunID},
		v1.BotWakeupUpdatedPayload{
			WakeupID: w.ID,
			Source:   w.Source,
			Status:   w.Status,
			RunID:    w.RunID,
			TodoID:   w.TodoID,
			Reason:   w.Reason,
		}, meta)
}

func (s *Service) emitWatcherUpdated(ctx context.Context, workspaceID string, source v1.EventSource, w Watcher, action string, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotWatcherUpdated, source,
		v1.Subject{AgentID: w.AgentID},
		v1.BotWatcherUpdatedPayload{
			WatcherID: w.ID,
			Action:    action,
			Kind:      w.Kind,
			Enabled:   w.Enabled,
			Version:   w.Version,
		}, meta)
}

func (s *Service) emitWebhookUpdated(ctx context.Context, workspaceID string, source v1.EventSource, wh Webhook, action string, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotWebhookUpdated, source,
		v1.Subject{AgentID: wh.AgentID},
		v1.BotWebhookUpdatedPayload{
			WebhookID: wh.ID,
			Action:    action,
			Enabled:   wh.Enabled,
			Version:   wh.Version,
		}, meta)
}

func (s *Service) emitTakeoverUpdated(ctx context.Context, workspaceID string, source v1.EventSource, tk Takeover, action string, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotTakeoverUpdated, source,
		v1.Subject{AgentID: tk.AgentID, TopicID: tk.TopicID},
		v1.BotTakeoverUpdatedPayload{
			TakeoverID:       tk.ID,
			Action:           action,
			Status:           tk.Status,
			ControllerUserID: tk.ControllerUserID,
			ResumeWakeupID:   tk.ResumeWakeupID,
			Version:          tk.Version,
		}, meta)
}

func nonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
