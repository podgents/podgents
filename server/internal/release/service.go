package release

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/infra"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Service is the entry point for releases, rollbacks, basic operations, and runtime observation.
type Service struct {
	pool        *pgxpool.Pool
	pub         *events.Publisher
	apps        *app.Service
	infra       *infra.Service
	opts        Options
	now         func() time.Time
	newID       func() string
	healthQueue chan string
}

// New constructs the release service and applies safe defaults to unset options.
func New(pool *pgxpool.Pool, pub *events.Publisher, apps *app.Service, infraService *infra.Service,
	opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.HealthWindow <= 0 {
		opts.HealthWindow = 2 * time.Minute
	}
	if opts.RolloutTimeout <= 0 {
		opts.RolloutTimeout = 2 * time.Minute
	}
	if opts.RolloutPollInterval <= 0 {
		opts.RolloutPollInterval = 2 * time.Second
	}
	if opts.MetricsSampleTTL <= 0 {
		opts.MetricsSampleTTL = 2 * time.Minute
	}
	if opts.MaxLogLines <= 0 {
		opts.MaxLogLines = 1000
	}
	if opts.LogRetentionNote == "" {
		opts.LogRetentionNote = "日志来自实例（kubelet）本地文件，保留受节点轮转策略限制，平台不承诺无限历史"
	}
	if opts.LogFollowHeartbeat <= 0 {
		opts.LogFollowHeartbeat = 15 * time.Second
	}
	return &Service{
		pool: pool, pub: pub, apps: apps, infra: infraService, opts: opts,
		now:         func() time.Time { return time.Now().UTC() },
		newID:       func() string { return uuid.NewString() },
		healthQueue: make(chan string, 256),
	}
}

func errInvalid(field, reason string) error {
	details := map[string]any{}
	if field != "" {
		details["field"] = field
	}
	if reason != "" {
		details["reason"] = reason
	}
	return v1.NewAPIError(v1.ErrInvalidArgument, details)
}

func errNotFound(reason string) error {
	details := map[string]any{}
	if reason != "" {
		details["reason"] = reason
	}
	return v1.NewAPIError(v1.ErrNotFound, details)
}

func errUnavailable(reason string) error {
	details := map[string]any{}
	if reason != "" {
		details["reason"] = reason
	}
	return v1.NewAPIError(v1.ErrUnavailable, details)
}

func errConflict(reason string, extra map[string]any) error {
	details := map[string]any{"reason": reason}
	for key, value := range extra {
		details[key] = value
	}
	return v1.NewAPIError(v1.ErrConflict, details)
}

func apiReason(err error, fallback string) string {
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		if reason, ok := apiErr.Details["reason"].(string); ok && reason != "" {
			return reason
		}
		if apiErr.Code != "" {
			return string(apiErr.Code)
		}
	}
	return fallback
}

func (s *Service) emit(ctx context.Context, envelope v1.EventEnvelope) {
	if s.pub == nil {
		return
	}
	envelope.EventID = s.newID()
	envelope.SchemaVersion = v1.SchemaVersion
	envelope.OccurredAt = s.now()
	if envelope.Source.Kind == "" || envelope.Source.ID == "" {
		envelope.Source = v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"}
	}
	if envelope.Causality.TraceID == "" {
		envelope.Causality.TraceID = s.newID()
	}
	if _, err := s.pub.Append(ctx, envelope); err != nil {
		s.opts.Logger.Error("release_event_failed", "error", err,
			"workspace_id", envelope.WorkspaceID, "type", string(envelope.Type))
	}
}

func mustPayload(value any) json.RawMessage {
	return json.RawMessage(sqlkit.MarshalJSONOr(value, []byte(`{}`)))
}

// ResolveActor validates the change origin and resolves the accountable workspace user.
func (s *Service) ResolveActor(ctx context.Context, workspaceID string, actor Actor) (Actor, error) {
	actor.Kind = strings.TrimSpace(actor.Kind)
	actor.ID = strings.TrimSpace(actor.ID)
	actor.RunID = strings.TrimSpace(actor.RunID)
	if actor.Kind == "" {
		actor.Kind = "user"
	}
	if !isUUID(actor.ID) {
		return Actor{}, errInvalid("actor.id", "invalid_uuid")
	}
	switch actor.Kind {
	case "user":
		actor.UserID = actor.ID
		actor.RunID = ""
		return actor, nil
	case "agent":
		if !isUUID(actor.RunID) {
			return Actor{}, errInvalid("actor", "agent_run_not_found")
		}
		originUserID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
			SELECT r.origin_user_id::text
			FROM runs r JOIN agents a ON a.id = r.agent_id AND a.workspace_id = r.workspace_id
			WHERE r.workspace_id = $1 AND r.id = $2::uuid AND r.agent_id = $3::uuid`,
			workspaceID, actor.RunID, actor.ID)
		if sqlkit.IsNotFound(err) {
			return Actor{}, errInvalid("actor", "agent_run_not_found")
		}
		if err != nil {
			return Actor{}, errUnavailable("")
		}
		if actor.UserID != "" && actor.UserID != originUserID {
			return Actor{}, errInvalid("actor", "agent_run_not_found")
		}
		actor.UserID = originUserID
		return actor, nil
	default:
		return Actor{}, errInvalid("actor.kind", "must_be_user_or_agent")
	}
}

func (s *Service) insertChange(ctx context.Context, q sqlkit.Querier, changeID, workspaceID, appID, environmentID, kind, releaseID string,
	actor Actor, target map[string]any, meta RequestMeta) error {
	_, err := q.Exec(ctx, `
		INSERT INTO app_env_changes (id, workspace_id, app_id, environment_id, kind, state, release_id,
		                             actor_kind, actor_id, agent_run_id, target, trace_id, started_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,'running',NULLIF($6,'')::uuid,$7,$8,NULLIF($9,'')::uuid,$10,$11,$12,$12)`,
		changeID, workspaceID, appID, environmentID, kind, releaseID, actor.Kind, actor.ID, actor.RunID,
		marshaled(target), traceOr(meta.TraceID, meta.RequestID), s.now())
	return err
}

// beginChange claims the serialized running change slot for (app, environment).
func (s *Service) beginChange(ctx context.Context, workspaceID, appID, environmentID, kind, releaseID string,
	actor Actor, target map[string]any, meta RequestMeta) (string, error) {
	changeID := s.newID()
	err := s.insertChange(ctx, s.pool, changeID, workspaceID, appID, environmentID, kind, releaseID, actor, target, meta)
	if err != nil {
		if sqlkit.IsUniqueViolation(err) {
			var inFlight Change
			queryErr := s.pool.QueryRow(ctx, `
				SELECT id, kind, state, started_at FROM app_env_changes
				WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND state = 'running'`,
				workspaceID, appID, environmentID).Scan(&inFlight.ID, &inFlight.Kind, &inFlight.State, &inFlight.StartedAt)
			if queryErr == nil {
				return "", v1.NewAPIError(v1.ErrOperationInFlight, map[string]any{
					"reason":       "change_in_flight",
					"operation_id": inFlight.ID, "kind": inFlight.Kind,
					"started_at": inFlight.StartedAt.UTC().Format(time.RFC3339),
					"detail":     "同一应用环境已有在途变更（发布/回滚/重启/副本），请等待其结束或查看该记录",
				})
			}
			return "", v1.NewAPIError(v1.ErrOperationInFlight, map[string]any{
				"operation_id": changeID, "detail": "同一应用环境已有在途变更",
			})
		}
		return "", errUnavailable("")
	}
	return changeID, nil
}

// finishChange writes the change's terminal state once, ignoring duplicate terminal writes.
func (s *Service) finishChange(ctx context.Context, changeID, state string, result map[string]any) {
	now := s.now()
	if result == nil {
		result = map[string]any{}
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE app_env_changes
		SET state = $2, result = $3, finished_at = $4, updated_at = $4
		WHERE id = $1 AND state = 'running'`, changeID, state, marshaled(result), now); err != nil {
		s.opts.Logger.Error("release_change_finish_failed", "error", err, "change_id", changeID)
	}
}

// auditChange records the change origin and summary without exposing secret values.
func (s *Service) auditChange(ctx context.Context, workspaceID, action, targetKind, targetID string,
	actor Actor, meta RequestMeta, details map[string]any) {
	if err := audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actor.Kind, ActorID: actor.ID,
		Action: action, TargetKind: targetKind, TargetID: targetID,
		RequestID: meta.RequestID, TraceID: meta.TraceID, Details: details,
	}); err != nil {
		s.opts.Logger.Error("release_audit_failed", "error", err, "action", action, "target_id", targetID)
	}
}

func isUUID(value string) bool {
	_, err := uuid.Parse(strings.TrimSpace(value))
	return err == nil
}

func uniqueUUIDs(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if canon, ok := sqlkit.CanonicalUUID(value); ok {
			out = append(out, canon)
		}
	}
	return sqlkit.UniqueNonEmpty(out)
}

func marshaled(value any) []byte {
	if value == nil {
		return []byte("{}")
	}
	return sqlkit.MarshalJSONOr(value, []byte("{}"))
}

func unmarshaledMap(payload []byte) map[string]any {
	return sqlkit.UnmarshalJSONOr(payload, map[string]any{})
}

func traceOr(traceID, requestID string) string {
	if strings.TrimSpace(traceID) != "" {
		return traceID
	}
	return requestID
}

func utcPointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	utc := value.UTC()
	return &utc
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func mergeEvidence(base map[string]any, extra map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range base {
		out[key] = value
	}
	for key, value := range extra {
		out[key] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
