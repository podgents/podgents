package agent

import (
	"context"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// PendingOperation enriches an open elevation request with display metadata for triage views.
type PendingOperation struct {
	Operation
	AgentName       string `json:"agent_name,omitempty"`
	AgentAvatar     string `json:"agent_avatar,omitempty"`
	TopicTitle      string `json:"topic_title,omitempty"`
	RequestedByName string `json:"requested_by_name,omitempty"`
}

const maxTriageOperationsLimit = 1000

// ListPendingOperations returns unexpired pending elevation requests visible to the caller,
// ordered by earliest expiration first, along with the total visible count before applying limit.
// Passing limit <= 0 computes only the exact post-visibility count without materializing items.
func (s *Service) ListPendingOperations(
	ctx context.Context,
	workspaceID, viewerID string,
	viewerRole v1.UserRole,
	viewerPermissions []v1.PermissionPoint,
	viewerAppIDs []string,
	limit int,
) ([]PendingOperation, int, error) {
	if limit > maxTriageOperationsLimit {
		limit = maxTriageOperationsLimit
	}
	now := s.now().UTC()

	rows, err := s.pool.Query(ctx, `
		SELECT
			o.id, coalesce(o.run_id::text, ''), coalesce(o.topic_id::text, ''), coalesce(o.agent_id::text, ''),
			coalesce(o.attempt_id::text, ''), o.permission_point, o.app_id, o.target_resource, o.params_digest,
			o.summary_key, o.state, coalesce(o.requested_by::text, ''), coalesce(o.decided_by::text, ''),
			coalesce(o.decided_by_role, ''), o.decided_at, o.requested_at, o.expires_at, o.result,
			coalesce(o.external_evidence, ''), o.note,
			coalesce(a.name, ''), coalesce(a.avatar, ''),
			coalesce(t.title, ''),
			coalesce(nullif(u.display_name, ''), u.email, '')
		FROM operation_journal o
		LEFT JOIN agents a ON a.workspace_id = o.workspace_id AND a.id = o.agent_id
		LEFT JOIN topics t ON t.workspace_id = o.workspace_id AND t.id = o.topic_id
		LEFT JOIN users u ON u.id = o.requested_by
		WHERE o.workspace_id = $1
		  AND o.state = 'requested'
		  AND o.expires_at > $2
		  AND (t.id IS NULL OR t.deleted_at IS NULL)
		ORDER BY o.expires_at ASC, o.id::text ASC`, workspaceID, now)
	if err != nil {
		return nil, 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	candidates := make([]PendingOperation, 0)
	for rows.Next() {
		var item PendingOperation
		var result []byte
		if err := rows.Scan(
			&item.ID, &item.RunID, &item.TopicID, &item.AgentID, &item.AttemptID, &item.PermissionPoint,
			&item.AppID, &item.TargetResource, &item.ParamsDigest, &item.SummaryKey, &item.State, &item.RequestedBy,
			&item.DecidedBy, &item.DecidedByRole, &item.DecidedAt, &item.RequestedAt, &item.ExpiresAt,
			&result, &item.ExternalEvidence, &item.Note,
			&item.AgentName, &item.AgentAvatar, &item.TopicTitle, &item.RequestedByName,
		); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.RequestedAt = item.RequestedAt.UTC()
		item.ExpiresAt = item.ExpiresAt.UTC()
		if item.DecidedAt != nil {
			utc := item.DecidedAt.UTC()
			item.DecidedAt = &utc
		}
		if len(result) > 0 {
			item.Result = result
		}
		candidates = append(candidates, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, v1.NewAPIError(v1.ErrInternal, nil)
	}

	actor := operationActor{
		WorkspaceID: workspaceID,
		ActorID:     viewerID,
		Role:        viewerRole,
		Permissions: viewerPermissions,
		AppIDs:      viewerAppIDs,
	}
	visibleCache := make(map[string]bool, len(candidates))
	var actionable, blocked []PendingOperation
	if limit > 0 {
		actionable = make([]PendingOperation, 0, min(len(candidates), limit))
	}
	total := 0
	for _, item := range candidates {
		visible, cached := visibleCache[item.RunID]
		if !cached {
			var visErr error
			visible, visErr = s.canViewRun(ctx, workspaceID, item.RunID, viewerID, item.RequestedBy)
			if visErr != nil {
				return nil, 0, visErr
			}
			visibleCache[item.RunID] = visible
		}
		if !visible {
			continue
		}
		total++
		if limit <= 0 {
			continue
		}
		allowed, reason := operationEligibility(item.Operation, actor, now)
		canDecide := allowed
		item.CanDecide = &canDecide
		item.DecisionBlockedReason = reason
		// Partition actionable (tier 1) before non-actionable (tier 4) so the top-K slice
		// matches the aggregator's exact global ordering before offset truncation.
		if allowed {
			if len(actionable) < limit {
				actionable = append(actionable, item)
			}
		} else if len(actionable)+len(blocked) < limit {
			blocked = append(blocked, item)
		}
	}
	if limit <= 0 {
		return nil, total, nil
	}
	out := make([]PendingOperation, 0, min(len(actionable)+len(blocked), limit))
	out = append(out, actionable...)
	if remaining := limit - len(out); remaining > 0 && len(blocked) > 0 {
		out = append(out, blocked[:min(len(blocked), remaining)]...)
	}
	return out, total, nil
}
