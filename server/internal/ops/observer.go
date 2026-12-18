package ops

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/sqlkit"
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
		v1.EventOperationDecided,
		v1.EventOperationExpired,
		v1.EventOperationVoided:
	default:
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()

	inc, ok := s.findIncidentForEvent(ctx, envelope)
	if !ok || !isActiveIncidentState(inc.State) {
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
			WHERE workspace_id = $1 AND id = $2
			  AND state IN `+activeIncidentStatesSQL,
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
			WHERE workspace_id = $1 AND id = $2
			  AND state IN `+activeIncidentStatesSQL,
			envelope.WorkspaceID, inc.ID, envelope.Subject.RunID, nextState, now)

	case v1.EventOperationRequested:
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET state = CASE WHEN state IN ('queued', 'investigating', 'acting') THEN 'awaiting_approval' ELSE state END,
			    updated_at = $3
			WHERE workspace_id = $1 AND id = $2
			  AND state IN `+activeIncidentStatesSQL,
			envelope.WorkspaceID, inc.ID, now)

	case v1.EventOperationDecided:
		var payload v1.OperationDecidedPayload
		_ = json.Unmarshal(envelope.Payload, &payload)
		if strings.EqualFold(strings.TrimSpace(payload.Decision), "approved") {
			_, _ = s.pool.Exec(ctx, `
				UPDATE agent_ops_incidents
				SET state = CASE WHEN state = 'awaiting_approval' THEN 'acting' ELSE state END,
				    updated_at = $3
				WHERE workspace_id = $1 AND id = $2
				  AND state IN `+activeIncidentStatesSQL,
				envelope.WorkspaceID, inc.ID, now)
			return
		}
		s.handleApprovalNotGranted(ctx, inc, envelope, IncidentCancelled, "Approval request rejected", now)

	case v1.EventOperationExpired:
		s.handleApprovalNotGranted(ctx, inc, envelope, IncidentFailed, "Approval request expired", now)

	case v1.EventOperationVoided:
		s.handleApprovalNotGranted(ctx, inc, envelope, IncidentCancelled, "Approval request voided", now)

	case v1.EventRunNoReply:
		runID := nonEmpty(envelope.Subject.RunID, inc.RunID)
		if s.hasPendingApproval(ctx, envelope.WorkspaceID, runID, inc.TopicID, inc.AgentID, inc.StartedAt, now) {
			_, _ = s.pool.Exec(ctx, `
				UPDATE agent_ops_incidents
				SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
				    state = 'awaiting_approval',
				    updated_at = $4
				WHERE workspace_id = $1 AND id = $2
				  AND state IN `+activeIncidentStatesSQL,
				envelope.WorkspaceID, inc.ID, envelope.Subject.RunID, now)
			return
		}
		s.finishIncident(ctx, inc, envelope, IncidentFailed, "Agent run finished without a reply", notification.TypeOpsIncidentFailed, "warning", now)

	case v1.EventRunSucceeded:
		runID := nonEmpty(envelope.Subject.RunID, inc.RunID)
		summary := s.extractRunReplySummary(ctx, envelope.WorkspaceID, inc.TopicID, envelope.Subject.RunID, envelope.Payload)
		if s.hasPendingApproval(ctx, envelope.WorkspaceID, runID, inc.TopicID, inc.AgentID, inc.StartedAt, now) {
			_, _ = s.pool.Exec(ctx, `
				UPDATE agent_ops_incidents
				SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
				    state = 'awaiting_approval',
				    diagnosis = CASE WHEN $4 <> '' THEN $4 ELSE diagnosis END,
				    updated_at = $5
				WHERE workspace_id = $1 AND id = $2
				  AND state IN `+activeIncidentStatesSQL,
				envelope.WorkspaceID, inc.ID, envelope.Subject.RunID, summary, now)
			return
		}
		if summary == "" && !s.hasSucceededOpsAction(ctx, envelope.WorkspaceID, inc.ID) {
			s.finishIncident(ctx, inc, envelope, IncidentFailed, "Agent run completed without a summary or completed action", notification.TypeOpsIncidentFailed, "warning", now)
			return
		}
		tag, err := s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
			    state = 'resolved',
			    resolution = CASE WHEN $4 <> '' THEN $4 ELSE resolution END,
			    finished_at = $5,
			    updated_at = $5
			WHERE workspace_id = $1 AND id = $2
			  AND state IN `+activeIncidentStatesSQL,
			envelope.WorkspaceID, inc.ID, envelope.Subject.RunID, summary, now)
		if err != nil || tag.RowsAffected() == 0 {
			return
		}
		if inc.AlertEventID != "" {
			metaJSON := sqlkit.MarshalJSONOr(map[string]any{
				"incident_id": inc.ID,
				"agent_id":    inc.AgentID,
				"agent_name":  inc.AgentName,
				"topic_id":    inc.TopicID,
				"run_id":      runID,
			}, []byte("{}"))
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
			if runState, err := sqlkit.QueryScalar[string](ctx, s.pool,
				`SELECT state FROM runs WHERE workspace_id = $1 AND id = $2`,
				envelope.WorkspaceID, envelope.Subject.RunID); err == nil && runState == "queued" {
				return
			}
		}
		s.finishIncident(ctx, inc, envelope, IncidentFailed, "", notification.TypeOpsIncidentFailed, "error", now)

	case v1.EventRunCancelled:
		tag, err := s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
			    state = 'cancelled',
			    finished_at = $4,
			    updated_at = $4
			WHERE workspace_id = $1 AND id = $2
			  AND state IN `+activeIncidentStatesSQL,
			envelope.WorkspaceID, inc.ID, envelope.Subject.RunID, now)
		if err == nil && tag.RowsAffected() > 0 && inc.ActionsCount > 0 {
			s.notifyIncidentOutcome(ctx, inc, notification.TypeOpsIncidentCompleted, "warning", "", IncidentCancelled, envelope.EventID)
		}
	}
}

func (s *Service) finishIncident(ctx context.Context, inc Incident, envelope v1.EventEnvelope, terminalState, resolution, notifType, severity string, now time.Time) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE agent_ops_incidents
		SET run_id = coalesce(NULLIF($3, '')::uuid, run_id),
		    state = $4,
		    resolution = CASE WHEN resolution = '' AND $5 <> '' THEN $5 ELSE resolution END,
		    finished_at = $6,
		    updated_at = $6
		WHERE workspace_id = $1 AND id = $2
		  AND state IN `+activeIncidentStatesSQL,
		envelope.WorkspaceID, inc.ID, envelope.Subject.RunID, terminalState, resolution, now)
	if err == nil && tag.RowsAffected() > 0 {
		s.notifyIncidentOutcome(ctx, inc, notifType, severity, resolution, terminalState, envelope.EventID)
	}
}

func (s *Service) handleApprovalNotGranted(ctx context.Context, inc Incident, envelope v1.EventEnvelope, terminalState, reason string, now time.Time) {
	runID := nonEmpty(envelope.Subject.RunID, inc.RunID)
	if s.hasPendingApproval(ctx, envelope.WorkspaceID, runID, inc.TopicID, inc.AgentID, inc.StartedAt, now) {
		return
	}
	if s.isRunActive(ctx, envelope.WorkspaceID, runID) {
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET state = CASE WHEN state = 'awaiting_approval' THEN 'investigating' ELSE state END,
			    updated_at = $3
			WHERE workspace_id = $1 AND id = $2
			  AND state IN `+activeIncidentStatesSQL,
			envelope.WorkspaceID, inc.ID, now)
		return
	}
	sev := "warning"
	if terminalState == IncidentFailed {
		sev = "error"
	}
	s.finishIncident(ctx, inc, envelope, terminalState, reason, notification.TypeOpsIncidentFailed, sev, now)
}

func (s *Service) hasPendingApproval(ctx context.Context, workspaceID, runID, topicID, agentID string, startedAt, now time.Time) bool {
	runUUID := nullableUUID(runID)
	topicUUID := nullableUUID(topicID)
	agentUUID := nullableUUID(agentID)
	if runUUID == nil && (topicUUID == nil || agentUUID == nil) {
		return false
	}
	exists, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
		SELECT EXISTS (
			SELECT 1 FROM operation_journal
			WHERE workspace_id = $1 AND state = 'requested'
			  AND (expires_at IS NULL OR expires_at > $2)
			  AND (($3::uuid IS NOT NULL AND run_id = $3::uuid)
			    OR ($4::uuid IS NOT NULL AND $5::uuid IS NOT NULL AND topic_id = $4::uuid AND agent_id = $5::uuid AND requested_at >= $6))
		)`, workspaceID, now, runUUID, topicUUID, agentUUID, startedAt)
	return err == nil && exists
}

func (s *Service) isRunActive(ctx context.Context, workspaceID, runID string) bool {
	if runID == "" {
		return false
	}
	state, err := sqlkit.QueryScalar[string](ctx, s.pool,
		`SELECT state FROM runs WHERE workspace_id = $1 AND id = $2`, workspaceID, runID)
	if err != nil {
		return false
	}
	switch state {
	case "queued", "leased", "running", "waiting":
		return true
	default:
		return false
	}
}

func (s *Service) hasSucceededOpsAction(ctx context.Context, workspaceID, incidentID string) bool {
	exists, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
		SELECT EXISTS (
			SELECT 1 FROM agent_action_records
			WHERE workspace_id = $1 AND incident_id = $2 AND outcome = 'succeeded'
			  AND `+opsPointSQL("agent_action_records")+`
		)`, workspaceID, incidentID)
	return err == nil && exists
}

func (s *Service) findIncidentForEvent(ctx context.Context, envelope v1.EventEnvelope) (Incident, bool) {
	runUUID := nullableUUID(envelope.Subject.RunID)
	topicUUID := nullableUUID(envelope.Subject.TopicID)
	if runUUID == nil && topicUUID == nil {
		return Incident{}, false
	}
	inc, err := sqlkit.QueryOne(ctx, s.pool, incidentSelectBaseSQL+`
		WHERE i.workspace_id = $1
		  AND (($2::uuid IS NOT NULL AND i.run_id = $2::uuid)
		    OR ($3::uuid IS NOT NULL AND i.topic_id = $3::uuid))
		ORDER BY CASE WHEN $2::uuid IS NOT NULL AND i.run_id = $2::uuid THEN 0 ELSE 1 END, i.created_at DESC
		LIMIT 1`, scanIncident, envelope.WorkspaceID, runUUID, topicUUID)
	if err != nil {
		return Incident{}, false
	}
	return inc, true
}

func (s *Service) extractRunReplySummary(ctx context.Context, workspaceID, topicID, runID string, rawPayload []byte) string {
	var payload v1.RunSucceededPayload
	_ = json.Unmarshal(rawPayload, &payload)
	var body string
	if payload.ResultMessageID != "" {
		body, _ = sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT body FROM topic_messages WHERE workspace_id = $1 AND id = $2`,
			workspaceID, payload.ResultMessageID)
	}
	if body == "" && runID != "" {
		body, _ = sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT body FROM topic_messages
			WHERE workspace_id = $1 AND agent_run_id = $2 AND author_kind = 'agent'
			ORDER BY sequence DESC LIMIT 1`, workspaceID, runID)
	}
	if body == "" && topicID != "" {
		body, _ = sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT body FROM topic_messages
			WHERE workspace_id = $1 AND topic_id = $2 AND author_kind = 'agent'
			ORDER BY sequence DESC LIMIT 1`, workspaceID, topicID)
	}
	return truncateSummary(body, 1200)
}
