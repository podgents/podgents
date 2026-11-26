package ops

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/notification"
)

// HandleEvent implements events.Observer and keeps autonomous ops incidents
// synchronized with run and elevation lifecycle events.
func (s *Service) HandleEvent(ctx context.Context, envelope v1.EventEnvelope) {
	if s == nil || s.pool == nil {
		return
	}
	switch envelope.Type {
	case v1.EventRunLeased,
		v1.EventRunStarted,
		v1.EventRunProgress,
		v1.EventRunSucceeded,
		v1.EventRunFailed,
		v1.EventRunCancelled,
		v1.EventRunNoReply,
		v1.EventRunResultUnknown,
		v1.EventOperationRequested,
		v1.EventOperationDecided:
	default:
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()

	inc, ok := s.findIncidentForEvent(ctx, envelope)
	if !ok {
		return
	}

	now := s.now()
	switch envelope.Type {
	case v1.EventRunLeased, v1.EventRunStarted:
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
			    state = CASE WHEN state = 'queued' THEN 'investigating' ELSE state END,
			    updated_at = $4
			WHERE workspace_id = $1 AND id = $2`,
			envelope.WorkspaceID, inc.ID, envelope.Subject.RunID, now)

	case v1.EventRunProgress:
		var payload v1.RunProgressPayload
		_ = json.Unmarshal(envelope.Payload, &payload)
		nextState := IncidentInvestigating
		if payload.Phase == "tool_call" {
			nextState = IncidentActing
		}
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
			    state = CASE WHEN state IN ('queued', 'investigating', 'acting') THEN $4 ELSE state END,
			    updated_at = $5
			WHERE workspace_id = $1 AND id = $2`,
			envelope.WorkspaceID, inc.ID, envelope.Subject.RunID, nextState, now)

	case v1.EventOperationRequested:
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET state = CASE WHEN state IN ('queued', 'investigating', 'acting') THEN 'awaiting_approval' ELSE state END,
			    updated_at = $3
			WHERE workspace_id = $1 AND id = $2`,
			envelope.WorkspaceID, inc.ID, now)

	case v1.EventOperationDecided:
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET state = CASE WHEN state = 'awaiting_approval' THEN 'acting' ELSE state END,
			    updated_at = $3
			WHERE workspace_id = $1 AND id = $2`,
			envelope.WorkspaceID, inc.ID, now)

	case v1.EventRunSucceeded, v1.EventRunNoReply:
		summary := s.extractRunReplySummary(ctx, envelope.WorkspaceID, inc.TopicID, envelope.Subject.RunID, envelope.Payload)
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
			    state = 'resolved',
			    resolution = CASE WHEN $4 <> '' THEN $4 ELSE resolution END,
			    finished_at = $5,
			    updated_at = $5
			WHERE workspace_id = $1 AND id = $2`,
			envelope.WorkspaceID, inc.ID, envelope.Subject.RunID, summary, now)
		if inc.AlertEventID != "" {
			metaJSON, _ := json.Marshal(map[string]any{
				"incident_id": inc.ID,
				"agent_id":    inc.AgentID,
				"agent_name":  inc.AgentName,
				"topic_id":    inc.TopicID,
				"run_id":      nonEmpty(envelope.Subject.RunID, inc.RunID),
			})
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO alert_event_activities (
					workspace_id, event_id, action, actor_kind, actor_id, actor_name, message, metadata, created_at
				) VALUES ($1, $2, 'agent_resolved', 'agent', $3, $4, $5, $6, $7)`,
				envelope.WorkspaceID, inc.AlertEventID, inc.AgentID, inc.AgentName,
				truncateSummary(summary, 320), metaJSON, now)
		}
		s.notifyIncidentOutcome(ctx, inc, notification.TypeOpsIncidentCompleted, "success", summary, IncidentResolved, envelope.EventID)

	case v1.EventRunFailed, v1.EventRunResultUnknown:
		// Ignore intermediate retryable attempts when the run has returned to queued.
		if envelope.Subject.RunID != "" {
			var runState string
			if err := s.pool.QueryRow(ctx, `SELECT state FROM runs WHERE workspace_id = $1 AND id = $2`,
				envelope.WorkspaceID, envelope.Subject.RunID).Scan(&runState); err == nil && runState == "queued" {
				return
			}
		}
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
			    state = 'failed',
			    finished_at = $4,
			    updated_at = $4
			WHERE workspace_id = $1 AND id = $2`,
			envelope.WorkspaceID, inc.ID, envelope.Subject.RunID, now)
		s.notifyIncidentOutcome(ctx, inc, notification.TypeOpsIncidentFailed, "error", "", IncidentFailed, envelope.EventID)

	case v1.EventRunCancelled:
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
			    state = 'cancelled',
			    finished_at = $4,
			    updated_at = $4
			WHERE workspace_id = $1 AND id = $2`,
			envelope.WorkspaceID, inc.ID, envelope.Subject.RunID, now)
		// Actions already executed before the cancel have no other receipt; report them once.
		if inc.ActionsCount > 0 {
			s.notifyIncidentOutcome(ctx, inc, notification.TypeOpsIncidentCompleted, "warning", "", IncidentCancelled, envelope.EventID)
		}
	}
}

func (s *Service) findIncidentForEvent(ctx context.Context, envelope v1.EventEnvelope) (Incident, bool) {
	var row Incident
	var err error
	if envelope.Subject.RunID != "" {
		err = s.pool.QueryRow(ctx, `
			SELECT i.id::text, i.workspace_id::text, coalesce(i.assignment_id::text, ''),
			       i.object_kind, i.object_id::text, i.object_name,
			       i.agent_id::text, coalesce(a.name, ''), coalesce(a.avatar, ''),
			       i.delegated_by::text, coalesce(nullif(u.display_name, ''), u.email, ''),
			       i.trigger_kind, coalesce(i.alert_event_id::text, ''),
			       '', '', '',
			       coalesce(i.topic_id::text, ''), coalesce(i.run_id::text, ''),
			       i.state, i.title, i.diagnosis, i.resolution, i.actions_count,
			       i.started_at, i.finished_at, i.created_at, i.updated_at
			FROM agent_ops_incidents i
			LEFT JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
			LEFT JOIN users u ON u.id = i.delegated_by
			WHERE i.workspace_id = $1 AND i.run_id = $2
			ORDER BY i.created_at DESC LIMIT 1`,
			envelope.WorkspaceID, envelope.Subject.RunID).Scan(
			&row.ID, &row.WorkspaceID, &row.AssignmentID,
			&row.ObjectKind, &row.ObjectID, &row.ObjectName,
			&row.AgentID, &row.AgentName, &row.AgentAvatar,
			&row.DelegatedBy, &row.DelegatedByName,
			&row.TriggerKind, &row.AlertEventID,
			&row.AlertRuleName, &row.AlertSeverity, &row.AlertState,
			&row.TopicID, &row.RunID,
			&row.State, &row.Title, &row.Diagnosis, &row.Resolution, &row.ActionsCount,
			&row.StartedAt, &row.FinishedAt, &row.CreatedAt, &row.UpdatedAt,
		)
		if err == nil {
			return row, true
		}
	}
	if envelope.Subject.TopicID != "" {
		err = s.pool.QueryRow(ctx, `
			SELECT i.id::text, i.workspace_id::text, coalesce(i.assignment_id::text, ''),
			       i.object_kind, i.object_id::text, i.object_name,
			       i.agent_id::text, coalesce(a.name, ''), coalesce(a.avatar, ''),
			       i.delegated_by::text, coalesce(nullif(u.display_name, ''), u.email, ''),
			       i.trigger_kind, coalesce(i.alert_event_id::text, ''),
			       '', '', '',
			       coalesce(i.topic_id::text, ''), coalesce(i.run_id::text, ''),
			       i.state, i.title, i.diagnosis, i.resolution, i.actions_count,
			       i.started_at, i.finished_at, i.created_at, i.updated_at
			FROM agent_ops_incidents i
			LEFT JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
			LEFT JOIN users u ON u.id = i.delegated_by
			WHERE i.workspace_id = $1 AND i.topic_id = $2
			ORDER BY i.created_at DESC LIMIT 1`,
			envelope.WorkspaceID, envelope.Subject.TopicID).Scan(
			&row.ID, &row.WorkspaceID, &row.AssignmentID,
			&row.ObjectKind, &row.ObjectID, &row.ObjectName,
			&row.AgentID, &row.AgentName, &row.AgentAvatar,
			&row.DelegatedBy, &row.DelegatedByName,
			&row.TriggerKind, &row.AlertEventID,
			&row.AlertRuleName, &row.AlertSeverity, &row.AlertState,
			&row.TopicID, &row.RunID,
			&row.State, &row.Title, &row.Diagnosis, &row.Resolution, &row.ActionsCount,
			&row.StartedAt, &row.FinishedAt, &row.CreatedAt, &row.UpdatedAt,
		)
		if err == nil {
			return row, true
		}
	}
	return Incident{}, false
}

func (s *Service) extractRunReplySummary(ctx context.Context, workspaceID, topicID, runID string, rawPayload []byte) string {
	var payload v1.RunSucceededPayload
	_ = json.Unmarshal(rawPayload, &payload)
	var body string
	if payload.ResultMessageID != "" {
		_ = s.pool.QueryRow(ctx, `
			SELECT body FROM topic_messages
			WHERE workspace_id = $1 AND id = $2`, workspaceID, payload.ResultMessageID).Scan(&body)
	}
	if body == "" && runID != "" {
		_ = s.pool.QueryRow(ctx, `
			SELECT body FROM topic_messages
			WHERE workspace_id = $1 AND agent_run_id = $2 AND author_kind = 'agent'
			ORDER BY sequence DESC LIMIT 1`, workspaceID, runID).Scan(&body)
	}
	if body == "" && topicID != "" {
		_ = s.pool.QueryRow(ctx, `
			SELECT body FROM topic_messages
			WHERE workspace_id = $1 AND topic_id = $2 AND author_kind = 'agent'
			ORDER BY sequence DESC LIMIT 1`, workspaceID, topicID).Scan(&body)
	}
	return truncateSummary(body, 1200)
}

func (s *Service) notifyIncidentOutcome(ctx context.Context, inc Incident, notifType, severity, summary, state, eventID string) {
	if s.notifier == nil || inc.DelegatedBy == "" {
		return
	}
	_ = s.notifier.Publish(ctx, notification.Input{
		WorkspaceID: inc.WorkspaceID,
		Category:    "ops",
		Type:        notifType,
		Severity:    severity,
		Link:        "monitoring/ops?incident=" + inc.ID,
		Recipients:  []string{inc.DelegatedBy},
		EventID:     eventID,
		Metadata: map[string]any{
			"incident_id":    inc.ID,
			"incident_title": inc.Title,
			"agent_id":       inc.AgentID,
			"agent_name":     inc.AgentName,
			"object_kind":    inc.ObjectKind,
			"object_id":      inc.ObjectID,
			"object_name":    inc.ObjectName,
			"state":          state,
			"actions_count":  inc.ActionsCount,
			"summary":        truncateSummary(firstLine(summary), 180),
		},
	})
}

func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(strings.TrimLeft(line, "#*- "))
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func truncateSummary(text string, maxRunes int) string {
	trimmed := strings.TrimSpace(text)
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}
