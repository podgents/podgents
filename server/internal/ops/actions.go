package ops

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// IsObserveModeRun reports whether the given run or topic belongs to an autonomous ops
// incident operating in read-only observe mode.
func (s *Service) IsObserveModeRun(ctx context.Context, workspaceID, runID, topicID string) (bool, error) {
	if s == nil || s.pool == nil {
		return false, nil
	}
	if _, err := uuid.Parse(workspaceID); err != nil {
		return false, nil
	}
	runUUID := nullableUUID(runID)
	topicUUID := nullableUUID(topicID)
	if runUUID == nil && topicUUID == nil {
		return false, nil
	}
	var incMode, assignMode string
	err := s.pool.QueryRow(ctx, `
		SELECT i.autonomy_mode, coalesce(oa.autonomy_mode, '')
		FROM agent_ops_incidents i
		LEFT JOIN object_agent_assignments oa
		  ON oa.workspace_id = i.workspace_id AND oa.id = i.assignment_id
		WHERE i.workspace_id = $1
		  AND (($2::uuid IS NOT NULL AND i.run_id = $2::uuid)
		    OR ($3::uuid IS NOT NULL AND i.topic_id = $3::uuid))
		ORDER BY i.created_at DESC
		LIMIT 1`, workspaceID, runUUID, topicUUID).Scan(&incMode, &assignMode)
	if sqlkit.IsNotFound(err) {
		if topicUUID == nil {
			return false, nil
		}
		err = s.pool.QueryRow(ctx, `
			SELECT i.autonomy_mode, coalesce(oa.autonomy_mode, '')
			FROM topic_messages m
			JOIN agent_ops_incidents i
			  ON i.workspace_id = m.workspace_id
			 AND i.id::text = m.meta->>'ops_incident_id'
			LEFT JOIN object_agent_assignments oa
			  ON oa.workspace_id = i.workspace_id AND oa.id = i.assignment_id
			WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.sequence = 1
			  AND m.meta ? 'ops_incident_id'
			LIMIT 1`, workspaceID, topicUUID).Scan(&incMode, &assignMode)
		if sqlkit.IsNotFound(err) {
			return false, nil
		}
	}
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return incMode == AutonomyObserve || assignMode == AutonomyObserve, nil
}

// RecordAgentAction persists an agent's platform API execution for audit and replay,
// links it to any active ops incident, and sends a completion notification when
// an autonomous pre-granted action succeeds.
func (s *Service) RecordAgentAction(ctx context.Context, in RecordActionInput) {
	if s == nil || s.pool == nil || in.WorkspaceID == "" || in.AgentID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
	defer cancel()

	var incidentID, incidentState string
	if IsOpsPermissionPoint(in.PermissionPoint) {
		runUUID := nullableUUID(in.RunID)
		topicUUID := nullableUUID(in.TopicID)
		if runUUID != nil || topicUUID != nil {
			_ = s.pool.QueryRow(ctx, `
				SELECT id::text, state FROM agent_ops_incidents
				WHERE workspace_id = $1
				  AND state IN `+activeIncidentStatesSQL+`
				  AND (($2::uuid IS NOT NULL AND run_id = $2::uuid)
				    OR ($3::uuid IS NOT NULL AND topic_id = $3::uuid))
				ORDER BY CASE WHEN $2::uuid IS NOT NULL AND run_id = $2::uuid THEN 0 ELSE 1 END, created_at DESC
				LIMIT 1`, in.WorkspaceID, runUUID, topicUUID).Scan(&incidentID, &incidentState)
		}
	}

	objectName := s.lookupActionObjectName(ctx, in.WorkspaceID, in.ObjectKind, in.ObjectID)

	actionLabel := strings.TrimSpace(in.ActionLabel)
	if actionLabel == "" {
		actionLabel = HumanizeActionLabel(in.PermissionPoint, in.HTTPMethod, in.TargetPath)
	}
	authMode := in.AuthMode
	if authMode != AuthElevated {
		authMode = AuthPregranted
	}
	outcome := in.Outcome
	if outcome == "" {
		outcome = OutcomeSucceeded
	}

	reqJSON := sqlkit.MarshalJSONOr(nonNilMap(in.RequestSummary), []byte("{}"))
	respJSON := sqlkit.MarshalJSONOr(nonNilMap(in.ResponseSummary), []byte("{}"))

	shouldNotify := s.shouldNotifyAction(ctx, in, incidentState)
	now := s.now()
	recordID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		INSERT INTO agent_action_records (
			workspace_id, agent_id, run_id, topic_id, incident_id, delegated_by,
			permission_point, http_method, target_path, object_kind, object_id, object_name,
			action_label, auth_mode, operation_id, status_code, outcome,
			request_summary, response_summary, duration_ms, notified, created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12,
			$13, $14, $15, $16, $17,
			$18, $19, $20, $21, $22
		)
		RETURNING id::text`,
		in.WorkspaceID, in.AgentID, nullableUUID(in.RunID), nullableUUID(in.TopicID), nullableUUID(incidentID), nullableUUID(in.DelegatedBy),
		in.PermissionPoint, in.HTTPMethod, in.TargetPath, in.ObjectKind, nullableUUID(in.ObjectID), objectName,
		actionLabel, authMode, nullableUUID(in.OperationID), in.StatusCode, outcome,
		reqJSON, respJSON, in.DurationMS, shouldNotify, now)
	if err != nil {
		s.logger.Debug("ops_action_record_failed", "error", err, "workspace_id", in.WorkspaceID)
		return
	}

	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: in.WorkspaceID,
		ActorKind:   "agent",
		ActorID:     in.AgentID,
		Action:      "agent.ops." + in.PermissionPoint,
		TargetKind:  nonEmpty(in.ObjectKind, "platform"),
		TargetID:    nonEmpty(in.ObjectID, in.TargetPath),
		RequestID:   in.RequestID,
		TraceID:     in.TraceID,
		Details: map[string]any{
			"record_id":        recordID,
			"incident_id":      incidentID,
			"run_id":           in.RunID,
			"permission_point": in.PermissionPoint,
			"auth_mode":        authMode,
			"outcome":          outcome,
			"status_code":      in.StatusCode,
			"object_name":      objectName,
			"action_label":     actionLabel,
		},
	})

	if incidentID != "" {
		nextState := IncidentActing
		if outcome == OutcomeAwaitingApproval {
			nextState = IncidentAwaitingApproval
		}
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_ops_incidents
			SET actions_count = actions_count + 1,
			    state = $3,
			    updated_at = $4
			WHERE workspace_id = $1 AND id = $2
			  AND state IN `+activeIncidentStatesSQL,
			in.WorkspaceID, incidentID, nextState, now)
	}

	if shouldNotify && s.notifier != nil {
		agentName, _ := sqlkit.QueryScalar[string](ctx, s.pool,
			`SELECT coalesce(name, '') FROM agents WHERE workspace_id = $1 AND id = $2`,
			in.WorkspaceID, in.AgentID)
		recipients := s.resolveActionRecipients(ctx, in)
		if len(recipients) > 0 {
			link := objectNotificationLink(in.ObjectKind, in.ObjectID, incidentID)
			_ = s.notifier.Publish(ctx, notification.Input{
				WorkspaceID: in.WorkspaceID,
				Category:    "ops",
				Type:        notification.TypeOpsActionCompleted,
				Severity:    "info",
				Link:        link,
				Recipients:  recipients,
				Metadata: map[string]any{
					"record_id":        recordID,
					"incident_id":      incidentID,
					"agent_id":         in.AgentID,
					"agent_name":       agentName,
					"object_kind":      in.ObjectKind,
					"object_id":        in.ObjectID,
					"object_name":      objectName,
					"action_label":     actionLabel,
					"permission_point": in.PermissionPoint,
					"auth_mode":        authMode,
				},
			})
		}
	}
}

func (s *Service) shouldNotifyAction(ctx context.Context, in RecordActionInput, incidentState string) bool {
	if isActiveIncidentState(incidentState) {
		return false
	}
	if in.Outcome != OutcomeSucceeded || in.AuthMode != AuthPregranted {
		return false
	}
	switch in.HTTPMethod {
	case "POST", "PUT", "PATCH", "DELETE", "SSH":
	default:
		return false
	}
	if !IsOpsPermissionPoint(in.PermissionPoint) {
		return false
	}
	if IsValidObjectKind(in.ObjectKind) && in.ObjectID != "" {
		notify, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
			SELECT notify_on_action FROM object_agent_assignments
			WHERE workspace_id = $1 AND object_kind = $2 AND object_id = $3`,
			in.WorkspaceID, in.ObjectKind, in.ObjectID)
		if err == nil && !notify {
			return false
		}
	}
	return true
}

func (s *Service) resolveActionRecipients(ctx context.Context, in RecordActionInput) []string {
	recipients := make([]string, 0, 2)
	if in.DelegatedBy != "" {
		recipients = append(recipients, in.DelegatedBy)
	}
	if IsValidObjectKind(in.ObjectKind) && in.ObjectID != "" {
		assignedBy, err := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT assigned_by::text FROM object_agent_assignments
			WHERE workspace_id = $1 AND object_kind = $2 AND object_id = $3 AND notify_on_action = true`,
			in.WorkspaceID, in.ObjectKind, in.ObjectID)
		if err == nil && assignedBy != "" && !slices.Contains(recipients, assignedBy) {
			recipients = append(recipients, assignedBy)
		}
	}
	return recipients
}

// HumanizeActionLabel produces a readable short label for an agent HTTP operation.
func HumanizeActionLabel(permissionPoint, method, path string) string {
	return notification.LocalizedPermissionLabel("en", permissionPoint, "Operation")
}

func objectNotificationLink(kind, objectID, incidentID string) string {
	if incidentID != "" {
		return "monitoring/ops?incident=" + incidentID
	}
	switch kind {
	case ObjectMachine:
		return "infra/machines/" + objectID
	case ObjectCluster:
		return "infra/clusters/" + objectID
	case ObjectEnvironment:
		return "infra/environments/" + objectID
	case ObjectApp:
		return "apps/" + objectID
	case ObjectProject:
		return "projects/" + objectID
	default:
		return "monitoring/ops"
	}
}

func (s *Service) lookupActionObjectName(ctx context.Context, workspaceID, kind, objectID string) string {
	if kind == "" || objectID == "" {
		return ""
	}
	if _, err := uuid.Parse(objectID); err != nil {
		return ""
	}
	if IsValidObjectKind(kind) {
		if name, err := s.verifyObjectExists(ctx, workspaceID, kind, objectID); err == nil {
			return name
		}
		return ""
	}
	switch kind {
	case ObjectIngress:
		name, _ := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT coalesce(host, '') || coalesce(path, '') FROM ingress_routes
			WHERE workspace_id = $1 AND id = $2`, workspaceID, objectID)
		return name
	case ObjectCertificate:
		name, _ := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT coalesce(name, '') FROM certificates
			WHERE workspace_id = $1 AND id = $2`, workspaceID, objectID)
		return name
	}
	return ""
}
