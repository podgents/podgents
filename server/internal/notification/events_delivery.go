package notification

import (
	"context"
	"encoding/json"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
	info, err := sqlkit.QueryOne(ctx, s.pool, `
		SELECT b.created_by::text, b.app_id::text, coalesce(a.name, ''), b.state, b.stage
		FROM app_builds b
		JOIN apps a ON a.id = b.app_id AND a.workspace_id = b.workspace_id
		WHERE b.workspace_id = $1 AND b.id = $2`,
		func(s sqlkit.Scanner) (buildInfo, error) {
			var info buildInfo
			err := s.Scan(&info.CreatedBy, &info.AppID, &info.AppName, &info.State, &info.Stage)
			return info, err
		}, envelope.WorkspaceID, envelope.Subject.BuildID)
	if sqlkit.IsNotFound(err) {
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
	info, err := sqlkit.QueryOne(ctx, s.pool, `
		SELECT r.app_id::text, coalesce(a.name, ''), coalesce(e.name, ''),
		       r.actor_kind, r.actor_id::text, coalesce(r.agent_run_id::text, ''), r.state
		FROM releases r
		JOIN apps a ON a.id = r.app_id AND a.workspace_id = r.workspace_id
		LEFT JOIN environments e ON e.id = r.environment_id AND e.workspace_id = r.workspace_id
		WHERE r.workspace_id = $1 AND r.id = $2`,
		func(s sqlkit.Scanner) (releaseInfo, error) {
			var info releaseInfo
			err := s.Scan(&info.AppID, &info.AppName, &info.Environment, &info.ActorKind, &info.ActorID, &info.AgentRunID, &info.State)
			return info, err
		}, envelope.WorkspaceID, envelope.Subject.ReleaseID)
	if sqlkit.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	recipients := []string{}
	if info.ActorKind == "user" {
		recipients = append(recipients, info.ActorID)
	} else if info.ActorKind == "agent" && info.AgentRunID != "" {
		if origin, err := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT origin_user_id::text FROM runs WHERE workspace_id = $1 AND id = $2`,
			envelope.WorkspaceID, info.AgentRunID); err == nil {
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
