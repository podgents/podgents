package notification

import (
	"context"
	"encoding/json"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
		err = s.onRunOutcome(ctx, envelope, TypeRunSucceeded)
	case v1.EventRunFailed:
		err = s.onRunFailed(ctx, envelope)
	case v1.EventRunResultUnknown:
		err = s.onRunOutcome(ctx, envelope, TypeRunResultUnknown)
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
	info, err := sqlkit.QueryOne(ctx, s.pool, `
		SELECT coalesce(op.requested_by::text, ''), coalesce(op.topic_id::text, ''),
		       coalesce(a.name, ''), coalesce(t.title, ''), coalesce(t.visibility, '')
		FROM operation_journal op
		LEFT JOIN agents a ON a.id = op.agent_id AND a.workspace_id = op.workspace_id
		LEFT JOIN topics t ON t.id = op.topic_id AND t.workspace_id = op.workspace_id
		WHERE op.workspace_id = $1 AND op.id = $2`,
		func(s sqlkit.Scanner) (operationInfo, error) {
			var info operationInfo
			err := s.Scan(&info.RequestedBy, &info.TopicID, &info.AgentName, &info.TopicTitle, &info.Visibility)
			return info, err
		}, workspaceID, operationID)
	if sqlkit.IsNotFound(err) {
		return operationInfo{}, false, nil
	}
	if err != nil {
		return operationInfo{}, false, err
	}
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
	info, err := sqlkit.QueryOne(ctx, s.pool, `
		SELECT r.origin_user_id::text, r.state, coalesce(a.name, ''), coalesce(t.title, ''),
		       coalesce(r.failure_stage, ''), coalesce(r.failure_reason, '')
		FROM runs r
		LEFT JOIN agents a ON a.id = r.agent_id AND a.workspace_id = r.workspace_id
		LEFT JOIN topics t ON t.id = r.topic_id AND t.workspace_id = r.workspace_id
		WHERE r.workspace_id = $1 AND r.id = $2`,
		func(s sqlkit.Scanner) (runInfo, error) {
			var info runInfo
			err := s.Scan(&info.OriginUserID, &info.State, &info.AgentName, &info.TopicTitle, &info.FailureStage, &info.FailureReason)
			return info, err
		}, workspaceID, runID)
	if sqlkit.IsNotFound(err) {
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

func (s *Service) onRunOutcome(ctx context.Context, envelope v1.EventEnvelope, typeKey string) error {
	if envelope.Subject.RunID == "" {
		return nil
	}
	info, ok, err := s.loadRun(ctx, envelope.WorkspaceID, envelope.Subject.RunID)
	if err != nil || !ok {
		return err
	}
	return s.Publish(ctx, Input{
		WorkspaceID: envelope.WorkspaceID, Type: typeKey,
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

// topicAdmins returns active admins who may see the topic. Private topics must not notify
// admins who are not participants: the notification links to content they cannot open.
func (s *Service) topicAdmins(ctx context.Context, workspaceID, topicID, visibility string) ([]string, error) {
	if visibility != "private" || topicID == "" {
		return s.Admins(ctx, workspaceID)
	}
	return sqlkit.QueryScalars[string](ctx, s.pool, `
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
}
