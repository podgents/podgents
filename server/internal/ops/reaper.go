package ops

import (
	"context"
	"time"

	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	queuedIncidentTimeout           = 30 * time.Minute
	activeIncidentStaleTimeout      = 1 * time.Hour
	activeIncidentHardTimeout       = 2 * time.Hour
	awaitingApprovalIncidentTimeout = 2 * time.Hour
)

// StartReaper periodically closes timed-out active incidents until ctx is canceled.
func (s *Service) StartReaper(ctx context.Context, interval time.Duration) {
	if s == nil || s.pool == nil {
		return
	}
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ReapTimedOutIncidents(ctx)
		}
	}
}

// ReapTimedOutIncidents marks abandoned or timed-out active incidents as failed in a single batch update.
func (s *Service) ReapTimedOutIncidents(ctx context.Context) int {
	if s == nil || s.pool == nil {
		return 0
	}
	now := s.now()
	queuedCutoff := now.Add(-queuedIncidentTimeout)
	staleCutoff := now.Add(-activeIncidentStaleTimeout)
	hardCutoff := now.Add(-activeIncidentHardTimeout)
	approvalCutoff := now.Add(-awaitingApprovalIncidentTimeout)

	stale, err := sqlkit.QueryAll(ctx, s.pool, incidentSelectBaseSQL+`
		LEFT JOIN runs r ON r.id = i.run_id AND r.workspace_id = i.workspace_id
		WHERE i.state IN `+activeIncidentStatesSQL+`
		  AND (
		      (i.state = 'queued' AND i.updated_at < $1)
		      OR (i.state IN ('investigating', 'acting') AND (
		          i.updated_at < $3
		          OR (i.updated_at < $2 AND (r.id IS NULL OR r.state NOT IN ('queued', 'leased', 'running', 'waiting')))
		      ))
		      OR (i.state = 'awaiting_approval' AND (
		          i.updated_at < $4
		          OR (
		              i.updated_at < $2
		              AND (r.id IS NULL OR r.state NOT IN ('queued', 'leased', 'running', 'waiting'))
		              AND NOT EXISTS (
		                  SELECT 1 FROM operation_journal oj
		                  WHERE oj.workspace_id = i.workspace_id
		                    AND oj.state = 'requested'
		                    AND (oj.expires_at IS NULL OR oj.expires_at > $5)
		                    AND ((i.run_id IS NOT NULL AND oj.run_id = i.run_id)
		                         OR (i.topic_id IS NOT NULL AND oj.topic_id = i.topic_id AND oj.agent_id = i.agent_id AND oj.requested_at >= i.started_at))
		              )
		          )
		      ))
		  )
		LIMIT 100`, scanIncident, queuedCutoff, staleCutoff, hardCutoff, approvalCutoff, now)
	if err != nil {
		s.logger.Warn("ops_reap_incidents_query_failed", "error", err)
		return 0
	}
	if len(stale) == 0 {
		return 0
	}

	wsIDs := make([]string, len(stale))
	incIDs := make([]string, len(stale))
	for i, inc := range stale {
		wsIDs[i] = inc.WorkspaceID
		incIDs[i] = inc.ID
	}

	reason := "Incident timed out before completion"
	reapedIDs, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		UPDATE agent_ops_incidents i
		SET state = 'failed',
		    resolution = CASE WHEN i.resolution = '' THEN $3 ELSE i.resolution END,
		    finished_at = $4,
		    updated_at = $4
		FROM unnest($1::uuid[], $2::uuid[]) AS target(workspace_id, id)
		WHERE i.workspace_id = target.workspace_id
		  AND i.id = target.id
		  AND i.state IN `+activeIncidentStatesSQL+`
		RETURNING i.id::text`, wsIDs, incIDs, reason, now)
	if err != nil {
		s.logger.Warn("ops_reap_incidents_update_failed", "error", err)
		return 0
	}
	reapedSet := make(map[string]struct{}, len(reapedIDs))
	for _, id := range reapedIDs {
		reapedSet[id] = struct{}{}
	}
	for _, inc := range stale {
		if _, ok := reapedSet[inc.ID]; ok {
			s.notifyIncidentOutcome(ctx, inc, notification.TypeOpsIncidentFailed, "error", reason, IncidentFailed, "")
		}
	}
	return len(reapedIDs)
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
