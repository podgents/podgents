package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/topic"
)

// HandleAlertFiring dispatches a newly firing alert to the target object's responsible agent
// when an enabled assignment matches the alert severity and is outside its cooldown window.
func (s *Service) HandleAlertFiring(ctx context.Context, snap AlertSnapshot) {
	if s == nil || s.pool == nil || s.topics == nil {
		return
	}
	if !IsValidObjectKind(snap.ScopeKind) || strings.TrimSpace(snap.ScopeID) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	resolved, err := s.ResolveResponsibleAgent(ctx, snap.WorkspaceID, snap.ScopeKind, snap.ScopeID)
	if err != nil || resolved.Assignment == nil {
		return
	}
	assign := resolved.Assignment
	if !assign.AgentEnabled {
		return
	}
	if !slices.Contains(assign.AlertSeverities, strings.ToLower(strings.TrimSpace(snap.Severity))) {
		return
	}

	// Avoid duplicate runs for the same alert event or within the assignment cooldown window.
	if snap.EventID != "" {
		var existing int
		if err := s.pool.QueryRow(ctx, `
			SELECT count(*) FROM agent_ops_incidents
			WHERE workspace_id = $1 AND alert_event_id = $2
			  AND state IN ('queued', 'investigating', 'acting', 'awaiting_approval')`,
			snap.WorkspaceID, snap.EventID).Scan(&existing); err == nil && existing > 0 {
			return
		}
	}
	if s.isAlertInCooldown(ctx, snap.WorkspaceID, snap.ScopeKind, snap.ScopeID, assign.CooldownSeconds, snap) {
		return
	}

	if _, err := s.dispatchIncident(ctx, dispatchParams{
		WorkspaceID: snap.WorkspaceID,
		Assignment:  *assign,
		ObjectKind:  snap.ScopeKind,
		ObjectID:    snap.ScopeID,
		ObjectName:  nonEmpty(snap.TargetName, assign.ObjectName),
		TriggerKind: TriggerAlert,
		Alert:       &snap,
		DelegatedBy: assign.AssignedBy,
	}); err != nil {
		s.logger.Warn("ops_alert_dispatch_failed",
			"workspace_id", snap.WorkspaceID,
			"event_id", snap.EventID,
			"agent_id", assign.AgentID,
			"error", err)
	}
}

// isAlertInCooldown checks whether a recent alert incident for the same rule with equal or
// higher severity already ran within the assignment cooldown window.
func (s *Service) isAlertInCooldown(ctx context.Context, workspaceID, objectKind, objectID string, cooldownSeconds int, snap AlertSnapshot) bool {
	if cooldownSeconds <= 0 {
		return false
	}
	cutoff := s.now().Add(-time.Duration(cooldownSeconds) * time.Second)
	incomingRank := alertSeverityRank(snap.Severity)
	var recent int
	var err error
	if _, parseErr := uuid.Parse(strings.TrimSpace(snap.RuleID)); parseErr == nil {
		err = s.pool.QueryRow(ctx, `
			SELECT count(*)
			FROM agent_ops_incidents i
			JOIN alert_events ae ON ae.id = i.alert_event_id AND ae.workspace_id = i.workspace_id
			WHERE i.workspace_id = $1 AND i.object_kind = $2 AND i.object_id = $3
			  AND i.trigger_kind = 'alert' AND i.created_at >= $4
			  AND ae.rule_id = $5
			  AND (CASE lower(ae.severity) WHEN 'critical' THEN 3 WHEN 'warning' THEN 2 WHEN 'info' THEN 1 ELSE 0 END) >= $6`,
			workspaceID, objectKind, objectID, cutoff, strings.TrimSpace(snap.RuleID), incomingRank).Scan(&recent)
	} else {
		err = s.pool.QueryRow(ctx, `
			SELECT count(*)
			FROM agent_ops_incidents i
			JOIN alert_events ae ON ae.id = i.alert_event_id AND ae.workspace_id = i.workspace_id
			WHERE i.workspace_id = $1 AND i.object_kind = $2 AND i.object_id = $3
			  AND i.trigger_kind = 'alert' AND i.created_at >= $4
			  AND ae.rule_name = $5
			  AND (CASE lower(ae.severity) WHEN 'critical' THEN 3 WHEN 'warning' THEN 2 WHEN 'info' THEN 1 ELSE 0 END) >= $6`,
			workspaceID, objectKind, objectID, cutoff, snap.RuleName, incomingRank).Scan(&recent)
	}
	return err == nil && recent > 0
}

// HandleAlertResolved records recovery on any open autonomous ops incident linked to the alert.
func (s *Service) HandleAlertResolved(ctx context.Context, snap AlertSnapshot) {
	if s == nil || s.pool == nil || snap.EventID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	var incID, topicID, delegatedBy string
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, coalesce(topic_id::text, ''), delegated_by::text
		FROM agent_ops_incidents
		WHERE workspace_id = $1 AND alert_event_id = $2
		ORDER BY created_at DESC LIMIT 1`,
		snap.WorkspaceID, snap.EventID).Scan(&incID, &topicID, &delegatedBy)
	if err != nil {
		return
	}
	if topicID != "" && s.topics != nil && delegatedBy != "" {
		// Record recovery as a non-triggering system notice so replay distinguishes platform events from user replies.
		body := fmt.Sprintf("告警已自动恢复：**%s** · `%s`", snap.RuleName, nonEmpty(snap.TargetName, snap.ScopeID))
		_ = s.topics.PostSystemNotice(ctx, snap.WorkspaceID, topicID, delegatedBy, body, map[string]any{
			"type":           "ops_alert_resolved",
			"alert_event_id": snap.EventID,
			"incident_id":    incID,
		})
	}
}

// TriggerAlertDispatch manually dispatches (or re-dispatches) an alert event to its responsible agent.
func (s *Service) TriggerAlertDispatch(ctx context.Context, workspaceID, actorID, alertEventID string, meta RequestMeta) (Incident, error) {
	if _, err := uuid.Parse(alertEventID); err != nil {
		return Incident{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var snap AlertSnapshot
	var labelsJSON, annsJSON []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, coalesce(rule_id::text, ''), rule_name, scope_kind, coalesce(scope_id::text, ''),
		       target_name, severity, metric_name, trigger_expr, trigger_value, threshold, operator, labels, annotations
		FROM alert_events
		WHERE workspace_id = $1 AND id = $2`, workspaceID, alertEventID).Scan(
		&snap.EventID, &snap.RuleID, &snap.RuleName, &snap.ScopeKind, &snap.ScopeID,
		&snap.TargetName, &snap.Severity, &snap.MetricName, &snap.TriggerExpr, &snap.TriggerValue,
		&snap.Threshold, &snap.Operator, &labelsJSON, &annsJSON,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Incident{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Incident{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	snap.WorkspaceID = workspaceID
	_ = json.Unmarshal(labelsJSON, &snap.Labels)
	var anns map[string]string
	_ = json.Unmarshal(annsJSON, &anns)
	snap.Summary = anns["summary"]

	resolved, err := s.ResolveResponsibleAgent(ctx, workspaceID, snap.ScopeKind, snap.ScopeID)
	if err != nil {
		return Incident{}, err
	}
	if resolved.Assignment == nil {
		return Incident{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "no_responsible_agent"})
	}
	if !resolved.Assignment.AgentEnabled {
		return Incident{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "agent_disabled"})
	}
	return s.dispatchIncident(ctx, dispatchParams{
		WorkspaceID: workspaceID,
		Assignment:  *resolved.Assignment,
		ObjectKind:  snap.ScopeKind,
		ObjectID:    snap.ScopeID,
		ObjectName:  nonEmpty(snap.TargetName, resolved.Assignment.ObjectName),
		TriggerKind: TriggerAlert,
		Alert:       &snap,
		DelegatedBy: actorID,
		Meta:        meta,
	})
}

// TriggerPatrol starts an on-demand health check by the object's responsible agent.
func (s *Service) TriggerPatrol(ctx context.Context, workspaceID, actorID, kind, objectID, note string, meta RequestMeta) (Incident, error) {
	if !IsValidObjectKind(kind) {
		return Incident{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_kind"})
	}
	if _, err := uuid.Parse(objectID); err != nil {
		return Incident{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "object_id"})
	}
	objectName, err := s.verifyObjectExists(ctx, workspaceID, kind, objectID)
	if err != nil {
		return Incident{}, err
	}
	resolved, err := s.ResolveResponsibleAgent(ctx, workspaceID, kind, objectID)
	if err != nil {
		return Incident{}, err
	}
	if resolved.Assignment == nil {
		return Incident{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "no_responsible_agent"})
	}
	if !resolved.Assignment.AgentEnabled {
		return Incident{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "agent_disabled"})
	}
	return s.dispatchIncident(ctx, dispatchParams{
		WorkspaceID: workspaceID,
		Assignment:  *resolved.Assignment,
		ObjectKind:  kind,
		ObjectID:    objectID,
		ObjectName:  nonEmpty(objectName, resolved.Assignment.ObjectName),
		TriggerKind: TriggerManualCheck,
		ManualNote:  strings.TrimSpace(note),
		DelegatedBy: actorID,
		Meta:        meta,
	})
}

type dispatchParams struct {
	WorkspaceID string
	Assignment  Assignment
	ObjectKind  string
	ObjectID    string
	ObjectName  string
	TriggerKind string
	Alert       *AlertSnapshot
	ManualNote  string
	DelegatedBy string
	Meta        RequestMeta
}

func (s *Service) dispatchIncident(ctx context.Context, p dispatchParams) (Incident, error) {
	if s.topics == nil {
		return Incident{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	delegatedBy := nonEmpty(p.DelegatedBy, p.Assignment.AssignedBy)
	granted := p.Assignment.GrantedPermissions
	if s.agents != nil {
		if grant, err := s.agents.PermissionGrant(ctx, p.WorkspaceID, p.Assignment.AgentID, delegatedBy, false); err == nil {
			granted = filterRelevantPermissions(RelevantPermissionsForKind(p.ObjectKind), grant.PermissionPoints)
		}
	}

	title := buildIncidentTitle(p)
	prompt := buildIncidentPrompt(p, granted)

	now := s.now()
	autonomyMode := strings.TrimSpace(p.Assignment.AutonomyMode)
	if autonomyMode != AutonomyObserve {
		autonomyMode = AutonomyAuto
	}
	var assignmentUUID, alertUUID any
	if _, err := uuid.Parse(p.Assignment.ID); err == nil {
		assignmentUUID = p.Assignment.ID
	}
	if p.Alert != nil && p.Alert.EventID != "" {
		if _, err := uuid.Parse(p.Alert.EventID); err == nil {
			alertUUID = p.Alert.EventID
		}
	}

	// Reserve the incident row before creating the hidden topic so concurrent alert
	// callbacks or double-clicked manual dispatches cannot spawn duplicate topics or runs.
	var incID string
	var err error
	if alertUUID != nil {
		err = s.pool.QueryRow(ctx, `
			INSERT INTO agent_ops_incidents (
				workspace_id, assignment_id, object_kind, object_id, object_name,
				agent_id, delegated_by, trigger_kind, alert_event_id, autonomy_mode,
				state, title, started_at, created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, $5,
				$6, $7, $8, $9, $10,
				'queued', $11, $12, $12, $12
			)
			ON CONFLICT (workspace_id, alert_event_id)
				WHERE alert_event_id IS NOT NULL
				  AND state IN ('queued', 'investigating', 'acting', 'awaiting_approval')
			DO NOTHING
			RETURNING id::text`,
			p.WorkspaceID, assignmentUUID, p.ObjectKind, p.ObjectID, p.ObjectName,
			p.Assignment.AgentID, delegatedBy, p.TriggerKind, alertUUID, autonomyMode,
			title, now).Scan(&incID)
		if errors.Is(err, pgx.ErrNoRows) {
			var existingID string
			if qerr := s.pool.QueryRow(ctx, `
				SELECT id::text FROM agent_ops_incidents
				WHERE workspace_id = $1 AND alert_event_id = $2
				  AND state IN ('queued', 'investigating', 'acting', 'awaiting_approval')
				ORDER BY created_at DESC LIMIT 1`,
				p.WorkspaceID, alertUUID).Scan(&existingID); qerr == nil && existingID != "" {
				return s.GetIncidentDetail(ctx, p.WorkspaceID, existingID)
			}
			return Incident{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "incident_already_active"})
		}
		if err != nil {
			return Incident{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	} else {
		err = s.pool.QueryRow(ctx, `
			INSERT INTO agent_ops_incidents (
				workspace_id, assignment_id, object_kind, object_id, object_name,
				agent_id, delegated_by, trigger_kind, alert_event_id, autonomy_mode,
				state, title, started_at, created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, $5,
				$6, $7, $8, NULL, $9,
				'queued', $10, $11, $11, $11
			)
			RETURNING id::text`,
			p.WorkspaceID, assignmentUUID, p.ObjectKind, p.ObjectID, p.ObjectName,
			p.Assignment.AgentID, delegatedBy, p.TriggerKind, autonomyMode,
			title, now).Scan(&incID)
		if err != nil {
			return Incident{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}

	projectID := ""
	if p.ObjectKind == ObjectProject {
		projectID = p.ObjectID
	}
	createdTopic, err := s.topics.CreateWithActor(ctx, p.WorkspaceID, topic.UserActor(delegatedBy), topic.CreateInput{
		Title:      title,
		Visibility: "public",
		Mode:       "directed",
		Owner:      &topic.ParticipantInput{Kind: "user", ID: delegatedBy},
		Participants: []topic.ParticipantInput{
			{Kind: "user", ID: delegatedBy},
			{Kind: "agent", ID: p.Assignment.AgentID},
		},
		ProjectID:              projectID,
		Hidden:                 true,
		SuppressWorkflowEvents: true,
		FirstMessage: topic.MessageInput{
			BodyFormat: "markdown",
			Body:       prompt,
			Mentions:   []string{p.Assignment.AgentID},
			Meta: map[string]any{
				"ops_incident_id": incID,
				"ops_trigger":     p.TriggerKind,
				"object_kind":     p.ObjectKind,
				"object_id":       p.ObjectID,
			},
		},
	}, topic.RequestMeta{RequestID: p.Meta.RequestID, TraceID: p.Meta.TraceID})
	if err != nil {
		// Release the reserved incident row on a detached context so caller timeouts never leave an orphan active row.
		cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cleanupCancel()
		_, _ = s.pool.Exec(cleanupCtx, `DELETE FROM agent_ops_incidents WHERE workspace_id = $1 AND id = $2`, p.WorkspaceID, incID)
		return Incident{}, err
	}

	linkCtx, linkCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer linkCancel()
	if _, err := s.pool.Exec(linkCtx, `
		UPDATE agent_ops_incidents SET topic_id = $1, updated_at = $2
		WHERE workspace_id = $3 AND id = $4`,
		createdTopic.ID, s.now(), p.WorkspaceID, incID); err != nil {
		return Incident{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if p.Alert != nil && p.Alert.EventID != "" {
		metaJSON, _ := json.Marshal(map[string]any{
			"incident_id":   incID,
			"agent_id":      p.Assignment.AgentID,
			"agent_name":    p.Assignment.AgentName,
			"topic_id":      createdTopic.ID,
			"autonomy_mode": p.Assignment.AutonomyMode,
		})
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO alert_event_activities (
				workspace_id, event_id, action, actor_kind, actor_id, actor_name, message, metadata, created_at
			) VALUES ($1, $2, 'agent_dispatched', 'agent', $3, $4, $5, $6, $7)`,
			p.WorkspaceID, p.Alert.EventID, p.Assignment.AgentID, p.Assignment.AgentName,
			p.Assignment.AutonomyMode, metaJSON, now)
	}

	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: p.WorkspaceID,
		ActorKind:   "system",
		ActorID:     delegatedBy,
		Action:      "ops.incident.dispatched",
		TargetKind:  p.ObjectKind,
		TargetID:    p.ObjectID,
		RequestID:   p.Meta.RequestID,
		TraceID:     p.Meta.TraceID,
		Details: map[string]any{
			"incident_id":  incID,
			"agent_id":     p.Assignment.AgentID,
			"trigger_kind": p.TriggerKind,
			"topic_id":     createdTopic.ID,
		},
	})

	return s.GetIncidentDetail(ctx, p.WorkspaceID, incID)
}

// RecordAgentAction persists an agent's platform API execution for audit & replay,
// links it to any active ops incident, and sends a completion notification when
// an autonomous pre-granted action succeeds.
func (s *Service) RecordAgentAction(ctx context.Context, in RecordActionInput) {
	if s == nil || s.pool == nil || in.WorkspaceID == "" || in.AgentID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
	defer cancel()

	// Only operations on managed objects belong to an active incident; a reply in the incident topic
	// is collaboration and closed incidents must not be mutated by follow-up actions.
	var incidentID, incidentState string
	if IsOpsPermissionPoint(in.PermissionPoint) {
		if in.RunID != "" {
			_ = s.pool.QueryRow(ctx, `
				SELECT id::text, state FROM agent_ops_incidents
				WHERE workspace_id = $1 AND run_id = $2
				  AND state IN ('queued', 'investigating', 'acting', 'awaiting_approval')
				ORDER BY created_at DESC LIMIT 1`, in.WorkspaceID, in.RunID).Scan(&incidentID, &incidentState)
		}
		if incidentID == "" && in.TopicID != "" {
			_ = s.pool.QueryRow(ctx, `
				SELECT id::text, state FROM agent_ops_incidents
				WHERE workspace_id = $1 AND topic_id = $2
				  AND state IN ('queued', 'investigating', 'acting', 'awaiting_approval')
				ORDER BY created_at DESC LIMIT 1`, in.WorkspaceID, in.TopicID).Scan(&incidentID, &incidentState)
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

	reqJSON, _ := json.Marshal(nonNilMap(in.RequestSummary))
	respJSON, _ := json.Marshal(nonNilMap(in.ResponseSummary))

	var runUUID, topicUUID, incUUID, delegatedUUID, objUUID, opUUID any
	if _, err := uuid.Parse(in.RunID); err == nil {
		runUUID = in.RunID
	}
	if _, err := uuid.Parse(in.TopicID); err == nil {
		topicUUID = in.TopicID
	}
	if _, err := uuid.Parse(incidentID); err == nil {
		incUUID = incidentID
	}
	if _, err := uuid.Parse(in.DelegatedBy); err == nil {
		delegatedUUID = in.DelegatedBy
	}
	if _, err := uuid.Parse(in.ObjectID); err == nil {
		objUUID = in.ObjectID
	}
	if _, err := uuid.Parse(in.OperationID); err == nil {
		opUUID = in.OperationID
	}

	// An active incident reports its outcome once; per-action receipts would duplicate that summary.
	shouldNotify := s.shouldNotifyAction(ctx, in, incidentState)
	now := s.now()
	var recordID string
	err := s.pool.QueryRow(ctx, `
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
		in.WorkspaceID, in.AgentID, runUUID, topicUUID, incUUID, delegatedUUID,
		in.PermissionPoint, in.HTTPMethod, in.TargetPath, in.ObjectKind, objUUID, objectName,
		actionLabel, authMode, opUUID, in.StatusCode, outcome,
		reqJSON, respJSON, in.DurationMS, shouldNotify, now).Scan(&recordID)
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
			  AND state IN ('queued', 'investigating', 'acting', 'awaiting_approval')`,
			in.WorkspaceID, incidentID, nextState, now)
	}

	if shouldNotify && s.notifier != nil {
		var agentName string
		_ = s.pool.QueryRow(ctx, `SELECT coalesce(name, '') FROM agents WHERE workspace_id = $1 AND id = $2`,
			in.WorkspaceID, in.AgentID).Scan(&agentName)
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
	// Only notify on real infrastructure and application mutations (including SSH/PodExec).
	switch in.HTTPMethod {
	case "POST", "PUT", "PATCH", "DELETE", "SSH":
	default:
		return false
	}
	if !IsOpsPermissionPoint(in.PermissionPoint) {
		return false
	}
	// Honor assignment notify_on_action toggle when an object assignment exists.
	if IsValidObjectKind(in.ObjectKind) && in.ObjectID != "" {
		var notify bool
		err := s.pool.QueryRow(ctx, `
			SELECT notify_on_action FROM object_agent_assignments
			WHERE workspace_id = $1 AND object_kind = $2 AND object_id = $3`,
			in.WorkspaceID, in.ObjectKind, in.ObjectID).Scan(&notify)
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
		var assignedBy string
		if err := s.pool.QueryRow(ctx, `
			SELECT assigned_by::text FROM object_agent_assignments
			WHERE workspace_id = $1 AND object_kind = $2 AND object_id = $3 AND notify_on_action = true`,
			in.WorkspaceID, in.ObjectKind, in.ObjectID).Scan(&assignedBy); err == nil && assignedBy != "" {
			if !slices.Contains(recipients, assignedBy) {
				recipients = append(recipients, assignedBy)
			}
		}
	}
	return recipients
}

// HumanizeActionLabel produces a readable short label for an agent HTTP operation
// using the contract permission catalog without exposing raw permission IDs.
func HumanizeActionLabel(permissionPoint, method, path string) string {
	return notification.LocalizedPermissionLabel("en", permissionPoint, "Operation")
}

func buildIncidentTitle(p dispatchParams) string {
	target := nonEmpty(p.ObjectName, p.ObjectID)
	if p.Alert != nil {
		return fmt.Sprintf("[Auto-Ops] %s · %s", p.Alert.RuleName, target)
	}
	return fmt.Sprintf("[Patrol] %s (%s)", target, p.ObjectKind)
}

func buildIncidentPrompt(p dispatchParams, granted []string) string {
	var b strings.Builder
	target := nonEmpty(p.ObjectName, p.ObjectID)
	if p.Alert != nil {
		b.WriteString(fmt.Sprintf("## Autonomous Alert Handling\n\n"))
		b.WriteString(fmt.Sprintf("- **Object**: `%s` · **%s** (`%s`)\n", p.ObjectKind, target, p.ObjectID))
		b.WriteString(fmt.Sprintf("- **Alert Rule**: %s (`%s`)\n", p.Alert.RuleName, strings.ToUpper(p.Alert.Severity)))
		if p.Alert.MetricName != "" {
			b.WriteString(fmt.Sprintf("- **Metric**: `%s` (%s %s %s)\n",
				p.Alert.MetricName, formatFloat(p.Alert.TriggerValue), p.Alert.Operator, formatFloat(p.Alert.Threshold)))
		}
		if p.Alert.Summary != "" {
			b.WriteString(fmt.Sprintf("- **Summary**: %s\n", p.Alert.Summary))
		}
		b.WriteString(fmt.Sprintf("- **Alert Event ID**: `%s`\n", p.Alert.EventID))
	} else {
		b.WriteString(fmt.Sprintf("## Autonomous Health Patrol\n\n"))
		b.WriteString(fmt.Sprintf("- **Object**: `%s` · **%s** (`%s`)\n", p.ObjectKind, target, p.ObjectID))
		if p.ManualNote != "" {
			b.WriteString(fmt.Sprintf("- **Focus**: %s\n", p.ManualNote))
		}
	}

	b.WriteString(fmt.Sprintf("- **Autonomy Mode**: `%s`\n", p.Assignment.AutonomyMode))
	if len(granted) > 0 {
		b.WriteString(fmt.Sprintf("- **Pre-granted Autonomous Permissions**: `%s`\n", strings.Join(granted, "`, `")))
	} else {
		b.WriteString("- **Pre-granted Autonomous Permissions**: none (mutating operations will require approval)\n")
	}
	if p.Assignment.Note != "" {
		b.WriteString(fmt.Sprintf("- **Runbook / Guardrails**: %s\n", p.Assignment.Note))
	}

	b.WriteString("\n### Instructions\n")
	if p.Assignment.AutonomyMode == AutonomyObserve {
		b.WriteString("1. Investigate the object's health, metrics, logs, and recent changes in read-only mode.\n")
		b.WriteString("2. Non-read-only API mutations and SSH/PodExec sessions are enforced as blocked in `observe` mode.\n")
		b.WriteString("3. Reply with a concise diagnosis and recommended remediation steps.\n")
	} else {
		b.WriteString("1. Investigate the object's status, logs, metrics, and recent changes.\n")
		b.WriteString("2. For operations within your pre-granted permissions, execute safe remediation directly without waiting for confirmation.\n")
		b.WriteString("3. Verify health after remediation and reply with a concise summary covering: root cause, actions executed, and current state.\n")
	}
	return b.String()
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

func alertSeverityRank(severity string) int {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical":
		return 3
	case "warning":
		return 2
	case "info":
		return 1
	default:
		return 0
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
	var name string
	switch kind {
	case ObjectIngress:
		_ = s.pool.QueryRow(ctx, `
			SELECT coalesce(host, '') || coalesce(path, '') FROM ingress_routes
			WHERE workspace_id = $1 AND id = $2`, workspaceID, objectID).Scan(&name)
	case ObjectCertificate:
		_ = s.pool.QueryRow(ctx, `
			SELECT coalesce(name, '') FROM certificates
			WHERE workspace_id = $1 AND id = $2`, workspaceID, objectID).Scan(&name)
	}
	return name
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func nonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
