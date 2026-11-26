package notification

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// HandleEvent turns a committed workspace event into personal notifications. It is called by the
// event publisher after the journal write, so notification delivery never changes the business result.
func (s *Service) HandleEvent(ctx context.Context, envelope v1.EventEnvelope) {
	if s == nil || s.pool == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	var err error
	switch envelope.Type {
	case v1.EventOperationRequested:
		err = s.onOperationRequested(ctx, envelope)
	case v1.EventOperationDecided:
		err = s.onOperationDecided(ctx, envelope)
	case v1.EventOperationExpired:
		err = s.onOperationExpired(ctx, envelope)
	case v1.EventRunSucceeded:
		err = s.onRunSucceeded(ctx, envelope)
	case v1.EventRunFailed:
		err = s.onRunFailed(ctx, envelope)
	case v1.EventRunResultUnknown:
		err = s.onRunResultUnknown(ctx, envelope)
	case v1.EventAppBuildFinished:
		err = s.onBuildFinished(ctx, envelope)
	case v1.EventReleaseFinished:
		err = s.onReleaseFinished(ctx, envelope)
	}
	if err != nil {
		s.logger.Error("notification_event_failed", "error", err,
			"workspace_id", envelope.WorkspaceID, "type", string(envelope.Type), "event_id", envelope.EventID)
	}
}

type operationInfo struct {
	RequestedBy string
	TopicID     string
	AgentName   string
	TopicTitle  string
	Visibility  string
}

func (s *Service) loadOperation(ctx context.Context, workspaceID, operationID string) (operationInfo, bool, error) {
	var info operationInfo
	var requestedBy string
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(op.requested_by::text, ''), coalesce(op.topic_id::text, ''),
		       coalesce(a.name, ''), coalesce(t.title, ''), coalesce(t.visibility, '')
		FROM operation_journal op
		LEFT JOIN agents a ON a.id = op.agent_id AND a.workspace_id = op.workspace_id
		LEFT JOIN topics t ON t.id = op.topic_id AND t.workspace_id = op.workspace_id
		WHERE op.workspace_id = $1 AND op.id = $2`, workspaceID, operationID).Scan(
		&requestedBy, &info.TopicID, &info.AgentName, &info.TopicTitle, &info.Visibility)
	if errors.Is(err, pgx.ErrNoRows) {
		return operationInfo{}, false, nil
	}
	if err != nil {
		return operationInfo{}, false, err
	}
	info.RequestedBy = requestedBy
	return info, true, nil
}

func (s *Service) onOperationRequested(ctx context.Context, envelope v1.EventEnvelope) error {
	if envelope.Subject.OperationID == "" {
		return nil
	}
	info, ok, err := s.loadOperation(ctx, envelope.WorkspaceID, envelope.Subject.OperationID)
	if err != nil || !ok {
		return err
	}
	recipients := make([]string, 0, 2)
	if info.RequestedBy != "" {
		recipients = append(recipients, info.RequestedBy)
	}
	admins, err := s.topicAdmins(ctx, envelope.WorkspaceID, info.TopicID, info.Visibility)
	if err != nil {
		return err
	}
	recipients = append(recipients, admins...)
	return s.Publish(ctx, Input{
		WorkspaceID: envelope.WorkspaceID, Type: TypeOperationRequested,
		Recipients: recipients, Link: topicLink(info.TopicID), EventID: envelope.EventID,
		Metadata: map[string]any{
			"operation_id": envelope.Subject.OperationID,
			"run_id":       envelope.Subject.RunID,
			"topic_id":     info.TopicID,
			"agent_name":   info.AgentName,
			"topic_title":  info.TopicTitle,
		},
	})
}

func (s *Service) onOperationDecided(ctx context.Context, envelope v1.EventEnvelope) error {
	if envelope.Subject.OperationID == "" {
		return nil
	}
	var payload v1.OperationDecidedPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return err
	}
	info, ok, err := s.loadOperation(ctx, envelope.WorkspaceID, envelope.Subject.OperationID)
	if err != nil || !ok || info.RequestedBy == "" {
		return err
	}
	severity := "warning"
	if payload.Decision == "approved" {
		severity = "success"
	}
	return s.Publish(ctx, Input{
		WorkspaceID: envelope.WorkspaceID, Type: TypeOperationDecided, Severity: severity,
		Recipients: []string{info.RequestedBy}, Link: topicLink(info.TopicID), EventID: envelope.EventID,
		Metadata: map[string]any{
			"operation_id": envelope.Subject.OperationID,
			"topic_id":     info.TopicID,
			"agent_name":   info.AgentName,
			"topic_title":  info.TopicTitle,
			"decision":     payload.Decision,
		},
	})
}

func (s *Service) onOperationExpired(ctx context.Context, envelope v1.EventEnvelope) error {
	if envelope.Subject.OperationID == "" {
		return nil
	}
	info, ok, err := s.loadOperation(ctx, envelope.WorkspaceID, envelope.Subject.OperationID)
	if err != nil || !ok || info.RequestedBy == "" {
		return err
	}
	return s.Publish(ctx, Input{
		WorkspaceID: envelope.WorkspaceID, Type: TypeOperationExpired,
		Recipients: []string{info.RequestedBy}, Link: topicLink(info.TopicID), EventID: envelope.EventID,
		Metadata: map[string]any{
			"operation_id": envelope.Subject.OperationID,
			"topic_id":     info.TopicID,
			"agent_name":   info.AgentName,
			"topic_title":  info.TopicTitle,
		},
	})
}

type runInfo struct {
	OriginUserID  string
	State         string
	AgentName     string
	TopicTitle    string
	FailureStage  string
	FailureReason string
}

func (s *Service) loadRun(ctx context.Context, workspaceID, runID string) (runInfo, bool, error) {
	var info runInfo
	err := s.pool.QueryRow(ctx, `
		SELECT r.origin_user_id::text, r.state, coalesce(a.name, ''), coalesce(t.title, ''),
		       coalesce(r.failure_stage, ''), coalesce(r.failure_reason, '')
		FROM runs r
		LEFT JOIN agents a ON a.id = r.agent_id AND a.workspace_id = r.workspace_id
		LEFT JOIN topics t ON t.id = r.topic_id AND t.workspace_id = r.workspace_id
		WHERE r.workspace_id = $1 AND r.id = $2`, workspaceID, runID).Scan(
		&info.OriginUserID, &info.State, &info.AgentName, &info.TopicTitle, &info.FailureStage, &info.FailureReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return runInfo{}, false, nil
	}
	if err != nil {
		return runInfo{}, false, err
	}
	return info, true, nil
}

func topicLink(topicID string) string {
	if topicID == "" {
		return "topics"
	}
	return "topics/" + topicID
}

func (s *Service) onRunSucceeded(ctx context.Context, envelope v1.EventEnvelope) error {
	if envelope.Subject.RunID == "" {
		return nil
	}
	info, ok, err := s.loadRun(ctx, envelope.WorkspaceID, envelope.Subject.RunID)
	if err != nil || !ok {
		return err
	}
	return s.Publish(ctx, Input{
		WorkspaceID: envelope.WorkspaceID, Type: TypeRunSucceeded,
		Recipients: []string{info.OriginUserID}, Link: topicLink(envelope.Subject.TopicID), EventID: envelope.EventID,
		Metadata: map[string]any{
			"run_id":      envelope.Subject.RunID,
			"topic_id":    envelope.Subject.TopicID,
			"agent_name":  info.AgentName,
			"topic_title": info.TopicTitle,
		},
	})
}

func (s *Service) onRunFailed(ctx context.Context, envelope v1.EventEnvelope) error {
	if envelope.Subject.RunID == "" {
		return nil
	}
	var payload v1.RunFailedPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return err
	}
	info, ok, err := s.loadRun(ctx, envelope.WorkspaceID, envelope.Subject.RunID)
	if err != nil || !ok {
		return err
	}
	// Retryable attempts emit run.failed before the run returns to queued; only the terminal
	// failure should reach the user, otherwise one run would produce a notification per attempt.
	if info.State != "failed" {
		return nil
	}
	return s.Publish(ctx, Input{
		WorkspaceID: envelope.WorkspaceID, Type: TypeRunFailed,
		Recipients: []string{info.OriginUserID}, Link: topicLink(envelope.Subject.TopicID), EventID: envelope.EventID,
		Metadata: map[string]any{
			"run_id":         envelope.Subject.RunID,
			"topic_id":       envelope.Subject.TopicID,
			"agent_name":     info.AgentName,
			"topic_title":    info.TopicTitle,
			"failure_stage":  payload.FailureStage,
			"failure_reason": info.FailureReason,
		},
	})
}

func (s *Service) onRunResultUnknown(ctx context.Context, envelope v1.EventEnvelope) error {
	if envelope.Subject.RunID == "" {
		return nil
	}
	info, ok, err := s.loadRun(ctx, envelope.WorkspaceID, envelope.Subject.RunID)
	if err != nil || !ok {
		return err
	}
	return s.Publish(ctx, Input{
		WorkspaceID: envelope.WorkspaceID, Type: TypeRunResultUnknown,
		Recipients: []string{info.OriginUserID}, Link: topicLink(envelope.Subject.TopicID), EventID: envelope.EventID,
		Metadata: map[string]any{
			"run_id":      envelope.Subject.RunID,
			"topic_id":    envelope.Subject.TopicID,
			"agent_name":  info.AgentName,
			"topic_title": info.TopicTitle,
		},
	})
}

type buildInfo struct {
	CreatedBy string
	AppID     string
	AppName   string
	State     string
	Stage     string
}

func (s *Service) onBuildFinished(ctx context.Context, envelope v1.EventEnvelope) error {
	if envelope.Subject.BuildID == "" {
		return nil
	}
	var payload v1.AppBuildFinishedPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return err
	}
	var info buildInfo
	err := s.pool.QueryRow(ctx, `
		SELECT b.created_by::text, b.app_id::text, coalesce(a.name, ''), b.state, b.stage
		FROM app_builds b
		JOIN apps a ON a.id = b.app_id AND a.workspace_id = b.workspace_id
		WHERE b.workspace_id = $1 AND b.id = $2`, envelope.WorkspaceID, envelope.Subject.BuildID).Scan(
		&info.CreatedBy, &info.AppID, &info.AppName, &info.State, &info.Stage)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	severity := "info"
	switch info.State {
	case "succeeded":
		severity = "success"
	case "failed":
		severity = "error"
	case "unknown":
		severity = "warning"
	}
	metadata := map[string]any{
		"build_id": envelope.Subject.BuildID,
		"app_id":   info.AppID,
		"app_name": info.AppName,
		"state":    info.State,
		"stage":    info.Stage,
	}
	if payload.Message != "" {
		metadata["error"] = payload.Message
	}
	return s.Publish(ctx, Input{
		WorkspaceID: envelope.WorkspaceID, Type: TypeBuildFinished, Severity: severity,
		Recipients: []string{info.CreatedBy}, Link: "apps/" + info.AppID + "/versions",
		EventID: envelope.EventID, Metadata: metadata,
	})
}

type releaseInfo struct {
	AppID       string
	AppName     string
	Environment string
	ActorKind   string
	ActorID     string
	AgentRunID  string
	State       string
}

func (s *Service) onReleaseFinished(ctx context.Context, envelope v1.EventEnvelope) error {
	if envelope.Subject.ReleaseID == "" {
		return nil
	}
	var payload v1.ReleaseFinishedPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return err
	}
	var info releaseInfo
	err := s.pool.QueryRow(ctx, `
		SELECT r.app_id::text, coalesce(a.name, ''), coalesce(e.name, ''),
		       r.actor_kind, r.actor_id::text, coalesce(r.agent_run_id::text, ''), r.state
		FROM releases r
		JOIN apps a ON a.id = r.app_id AND a.workspace_id = r.workspace_id
		LEFT JOIN environments e ON e.id = r.environment_id AND e.workspace_id = r.workspace_id
		WHERE r.workspace_id = $1 AND r.id = $2`, envelope.WorkspaceID, envelope.Subject.ReleaseID).Scan(
		&info.AppID, &info.AppName, &info.Environment, &info.ActorKind, &info.ActorID,
		&info.AgentRunID, &info.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	recipients := []string{}
	if info.ActorKind == "user" {
		recipients = append(recipients, info.ActorID)
	} else if info.ActorKind == "agent" && info.AgentRunID != "" {
		var origin string
		if err := s.pool.QueryRow(ctx, `
			SELECT origin_user_id::text FROM runs WHERE workspace_id = $1 AND id = $2`,
			envelope.WorkspaceID, info.AgentRunID).Scan(&origin); err == nil {
			recipients = append(recipients, origin)
		}
	}
	if len(recipients) == 0 {
		return nil
	}
	severity := "info"
	switch string(payload.State) {
	case "succeeded":
		severity = "success"
	case "partial":
		severity = "warning"
	case "failed":
		severity = "error"
	}
	return s.Publish(ctx, Input{
		WorkspaceID: envelope.WorkspaceID, Type: TypeReleaseFinished, Severity: severity,
		Recipients: recipients, Link: "apps/" + info.AppID + "/release",
		EventID: envelope.EventID, Metadata: map[string]any{
			"release_id":       envelope.Subject.ReleaseID,
			"app_id":           info.AppID,
			"app_name":         info.AppName,
			"environment_name": info.Environment,
			"state":            string(payload.State),
		},
	})
}

// EventTypes are the workspace events that produce notifications. Exported for tests and docs.
var EventTypes = []v1.EventType{
	v1.EventOperationRequested,
	v1.EventOperationDecided,
	v1.EventOperationExpired,
	v1.EventRunSucceeded,
	v1.EventRunFailed,
	v1.EventRunResultUnknown,
	v1.EventAppBuildFinished,
	v1.EventReleaseFinished,
}

// topicAdmins returns active admins who may see the topic. Private topics must not notify
// admins who are not participants: the notification links to content they cannot open.
func (s *Service) topicAdmins(ctx context.Context, workspaceID, topicID, visibility string) ([]string, error) {
	if visibility != "private" || topicID == "" {
		return s.Admins(ctx, workspaceID)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT wm.user_id::text
		FROM workspace_members wm
		JOIN topic_participants tp
		  ON tp.workspace_id = wm.workspace_id
		 AND tp.topic_id = $2
		 AND tp.participant_kind = 'user'
		 AND tp.participant_id = wm.user_id
		 AND tp.removed_at IS NULL
		WHERE wm.workspace_id = $1 AND wm.removed_at IS NULL
		  AND wm.role IN ('admin', 'superadmin')
		ORDER BY wm.user_id`, workspaceID, topicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
