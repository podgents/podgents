package ops

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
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

	if snap.EventID != "" {
		existing, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
			SELECT EXISTS (
				SELECT 1 FROM agent_ops_incidents
				WHERE workspace_id = $1 AND alert_event_id = $2
				  AND state IN `+activeIncidentStatesSQL+`
			)`, snap.WorkspaceID, snap.EventID)
		if err == nil && existing {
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

	matchCol := "ae.rule_name"
	matchVal := snap.RuleName
	if ruleID := strings.TrimSpace(snap.RuleID); nullableUUID(ruleID) != nil {
		matchCol = "ae.rule_id"
		matchVal = ruleID
	}
	found, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
		SELECT EXISTS (
			SELECT 1
			FROM agent_ops_incidents i
			JOIN alert_events ae ON ae.id = i.alert_event_id AND ae.workspace_id = i.workspace_id
			WHERE i.workspace_id = $1 AND i.object_kind = $2 AND i.object_id = $3
			  AND i.trigger_kind = 'alert' AND i.created_at >= $4
			  AND `+matchCol+` = $5
			  AND (CASE lower(ae.severity) WHEN 'critical' THEN 3 WHEN 'warning' THEN 2 WHEN 'info' THEN 1 ELSE 0 END) >= $6
		)`, workspaceID, objectKind, objectID, cutoff, matchVal, incomingRank)
	return err == nil && found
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
	if sqlkit.IsNotFound(err) {
		return Incident{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Incident{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	snap.WorkspaceID = workspaceID
	snap.Labels = sqlkit.UnmarshalJSONOr[map[string]string](labelsJSON, nil)
	anns := sqlkit.UnmarshalJSONOr[map[string]string](annsJSON, nil)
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
	assignmentUUID := nullableUUID(p.Assignment.ID)
	var alertUUID any
	if p.Alert != nil {
		alertUUID = nullableUUID(p.Alert.EventID)
	}

	// Reserve the incident row before creating the hidden topic so concurrent dispatches cannot spawn duplicates.
	incID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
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
			  AND state IN `+activeIncidentStatesSQL+`
		DO NOTHING
		RETURNING id::text`,
		p.WorkspaceID, assignmentUUID, p.ObjectKind, p.ObjectID, p.ObjectName,
		p.Assignment.AgentID, delegatedBy, p.TriggerKind, alertUUID, autonomyMode,
		title, now)
	if sqlkit.IsNotFound(err) && alertUUID != nil {
		existingID, qerr := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT id::text FROM agent_ops_incidents
			WHERE workspace_id = $1 AND alert_event_id = $2
			  AND state IN `+activeIncidentStatesSQL+`
			ORDER BY created_at DESC LIMIT 1`,
			p.WorkspaceID, alertUUID)
		if qerr == nil && existingID != "" {
			return s.GetIncidentDetail(ctx, p.WorkspaceID, existingID)
		}
		return Incident{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "incident_already_active"})
	}
	if err != nil {
		return Incident{}, v1.NewAPIError(v1.ErrInternal, nil)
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
		metaJSON := sqlkit.MarshalJSONOr(map[string]any{
			"incident_id":   incID,
			"agent_id":      p.Assignment.AgentID,
			"agent_name":    p.Assignment.AgentName,
			"topic_id":      createdTopic.ID,
			"autonomy_mode": p.Assignment.AutonomyMode,
		}, []byte("{}"))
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
