// Package release implements multi-target release, rollback and basic operations
// (DP-01..DP-07, IF-06/07 runtime hooks, AP-07/08 runtime hooks, E2E-08/09/11).
//
// Rules:
//   - The release snapshot is fixed at creation: image version and digest, config version,
//     secret refs (secret_id + version), target cluster set and exited target set;
//     retries and rollbacks read only the snapshot, never the current edit.
//   - The effective version is written to deployment_targets only when every target succeeds
//     on the real cluster with observational evidence (Deployment/Service/Pod/Ingress read-back);
//     partial success always counts as failure.
//   - Release/rollback/retry/restart/replica changes for the same (app, environment) are
//     serialized; conflicting requests return the in-flight record.
//   - "Unknown" is neither healthy nor zero: when cluster state cannot be read the target is
//     unknown, not ready.
//   - Secret values exist in memory only while building the cluster Secret; responses, events,
//     audit records and logs never contain plaintext.
//   - Rollback restores only image and runtime config; it does not revert DB migrations,
//     persistent data or third-party side effects.
package release

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/infra"
)

// RequestMeta carries the request identifiers used for audit and the event causality chain.
type RequestMeta = identity.RequestMeta

// Options is the instance-level configuration for the release module. Zero values are filled with safe defaults.
type Options struct {
	Logger       *slog.Logger
	HealthWindow time.Duration
	PostNotice   func(ctx context.Context, workspaceID, topicID, causedBy, key, body string, meta map[string]any) error
	// RolloutTimeout is the maximum time to wait for a single target's rolling update to become ready.
	RolloutTimeout time.Duration
	// RolloutPollInterval is the polling interval for rollout status.
	RolloutPollInterval time.Duration
	// MetricsSampleTTL marks resource samples older than this as stale; they are not treated as current values.
	MetricsSampleTTL time.Duration
	// MaxLogLines is the maximum number of lines returned by one log query (excess is marked truncated; unlimited history is not promised).
	MaxLogLines int
	// LogRetentionNote describes the log retention boundary (kubelet rotation; not managed by the platform).
	LogRetentionNote string
	// LogFollowHeartbeat is the heartbeat interval for followed log streams.
	LogFollowHeartbeat time.Duration
	// IngressNamespaces lists additional Kubernetes namespaces allowed by the environment NetworkPolicy.
	IngressNamespaces []string
}

// Actor is the origin of a change. Agent-initiated changes must carry a run ID;
// the platform authorizes based on the run initiator's personal grants for that agent and their own eligibility (AG-04, ADR-0010).
type Actor struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	RunID string `json:"run_id,omitempty"`
	// UserID is the accountable workspace user: the run initiator for agent-initiated changes.
	// Infra external actions (infra_operations.created_by) and audit use this; agent attribution is recorded separately.
	UserID string `json:"-"`
}

// Service is the single entry point for release, rollback, restart, replicas and runtime observation.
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

// New constructs the release service. The app and infra services are required dependencies:
// startup fails when they are unset rather than falling back to an empty implementation.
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

// Reason is a locatable reason code. Stable error codes are defined in contracts/errors/v1/codes.json;
// all UI text maps from the code and never parses the human description.
type Reason struct {
	Code   string `json:"code"`
	Target string `json:"target,omitempty"`
	Field  string `json:"field,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Snapshot is the immutable snapshot of a release. Current edits and secrets are never read after creation.
type Snapshot struct {
	AppID         string `json:"app_id"`
	EnvironmentID string `json:"environment_id"`
	AppVersionID  string `json:"app_version_id"`
	ImageRef      string `json:"image_ref"`
	ImageDigest   string `json:"image_digest"`
	// ConfigVersion maps to app_env_configs.config_version (OpenAPI field name app_config_version).
	ConfigVersion int          `json:"app_config_version"`
	Config        SnapshotSpec `json:"config"`
	// SecretRefs are the stable reference strings in the contract (key@version); SecretBindings are the full refs used for injection.
	SecretRefs     []string        `json:"secret_refs"`
	SecretBindings []app.SecretRef `json:"secret_bindings,omitempty"`
	// Targets are this release's target clusters; ExitedTargets are clusters to wind down after a scope reduction.
	Targets       []TargetSpec      `json:"targets"`
	ExitedTargets []string          `json:"exited_targets"`
	Scope         infra.ScopeDeltas `json:"scope"`
	// ReplicaChoice records the replica source used: config / baseline / snapshot.
	ReplicaChoice   string         `json:"replica_choice,omitempty"`
	ReplicaBaseline map[string]int `json:"replica_baseline,omitempty"`
	// DatabaseNotice states that rollback does not revert DB migrations or third-party side effects (DP-07).
	DatabaseNotice string `json:"database_notice,omitempty"`
	SnapshotDigest string `json:"snapshot_digest"`
}

// TargetSpec is one target cluster and the replica count used for this release.
type TargetSpec struct {
	ClusterID string `json:"cluster_id"`
	Replicas  int    `json:"replicas"`
}

// SnapshotSpec is the runtime config fixed at release time (immutable).
type SnapshotSpec struct {
	ServicePort          int               `json:"service_port"`
	ServiceName          string            `json:"service_name,omitempty"`
	WorkloadKind         string            `json:"workload_kind,omitempty"`
	RegistryConnectionID string            `json:"registry_connection_id,omitempty"`
	Command              []string          `json:"command"`
	Args                 []string          `json:"args"`
	PreDeployCommand     []string          `json:"pre_deploy_command,omitempty"`
	Resources            app.Resources     `json:"resources"`
	HealthCheck          app.HealthCheck   `json:"health_check"`
	Env                  map[string]string `json:"env"`
	// Replicas is the per-cluster replica count from the config version (the pending-deploy edit value).
	Replicas     int                   `json:"replicas"`
	Ports        []app.ServicePort     `json:"ports,omitempty"`
	Cluster      app.ClusterTopology   `json:"cluster,omitempty"`
	Volumes      []app.VolumeClaim     `json:"volumes,omitempty"`
	Components   []app.ComponentConfig `json:"components,omitempty"`
	ServiceLinks []app.ServiceLink     `json:"service_links,omitempty"`
}

// Target is the per-target result: state, instance health and ingress readiness are three independent layers.
type Target struct {
	ID            string         `json:"target_id"`
	ClusterID     string         `json:"cluster_id"`
	ClusterName   string         `json:"cluster_name"`
	Namespace     string         `json:"namespace"`
	State         string         `json:"state"`
	Health        string         `json:"health"`
	Ingress       string         `json:"ingress"`
	Detail        string         `json:"detail,omitempty"`
	ConfigVersion int            `json:"config_version"`
	Replicas      int            `json:"replicas"`
	Workload      map[string]any `json:"workload,omitempty"`
	Evidence      map[string]any `json:"evidence,omitempty"`
	Error         *Failure       `json:"error,omitempty"`
	Attempt       int            `json:"attempt"`
	StartedAt     *time.Time     `json:"started_at,omitempty"`
	FinishedAt    *time.Time     `json:"finished_at,omitempty"`
}

// Failure is the stable structure for a target failure; raw cluster response bodies are never exposed to clients.
type Failure struct {
	Stage   string    `json:"stage"`
	Code    string    `json:"code"`
	Message string    `json:"message,omitempty"`
	At      time.Time `json:"at"`
}

// Release is the full view of a release, rollback or failed-target retry.
type Release struct {
	ID             string            `json:"id"`
	AppID          string            `json:"app_id"`
	EnvironmentID  string            `json:"environment_id"`
	State          string            `json:"state"`
	Intent         string            `json:"intent"`
	AppVersionID   string            `json:"app_version_id"`
	ConfigVersion  int               `json:"app_config_version"`
	ImageRef       string            `json:"image_ref"`
	ImageDigest    string            `json:"image_digest"`
	Snapshot       Snapshot          `json:"snapshot"`
	SnapshotDigest string            `json:"snapshot_digest"`
	RollbackOf     string            `json:"rollback_of_release_id,omitempty"`
	RetryOf        string            `json:"retry_of_release_id,omitempty"`
	Reasons        []Reason          `json:"reasons"`
	Actor          Actor             `json:"actor"`
	Targets        []Target          `json:"targets"`
	ExitedTargets  []Target          `json:"exited_targets,omitempty"`
	Scope          infra.ScopeDeltas `json:"scope"`
	TraceID        string            `json:"trace_id,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	FinishedAt     *time.Time        `json:"finished_at,omitempty"`
	Summary        ReleaseSummary    `json:"summary"`
	HealthReceipt  *HealthReceipt    `json:"health_receipt,omitempty"`
}

// ReleaseSummary is a list item.
type ReleaseSummary struct {
	ID            string     `json:"id"`
	AppID         string     `json:"app_id"`
	EnvironmentID string     `json:"environment_id"`
	State         string     `json:"state"`
	Intent        string     `json:"intent"`
	AppVersionID  string     `json:"app_version_id"`
	ConfigVersion int        `json:"app_config_version"`
	Source        string     `json:"source,omitempty"`
	Branch        string     `json:"branch,omitempty"`
	MergeBranches []string   `json:"merge_branches,omitempty"`
	ImageRef      string     `json:"image_ref,omitempty"`
	ImageDigest   string     `json:"image_digest"`
	CommitSHA     string     `json:"commit_sha,omitempty"`
	CommitMessage string     `json:"commit_message,omitempty"`
	CommitAuthor  string     `json:"commit_author,omitempty"`
	CommitAt      *time.Time `json:"commit_at,omitempty"`
	Actor         Actor      `json:"actor"`
	TargetsTotal  int        `json:"targets_total"`
	TargetsOK     int        `json:"targets_ok"`
	TargetsFailed int        `json:"targets_failed"`
	CreatedAt     time.Time  `json:"created_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

// Change is a serialized change record (release/rollback/retry/restart/replicas).
type Change struct {
	ID            string         `json:"id"`
	AppID         string         `json:"app_id"`
	EnvironmentID string         `json:"environment_id"`
	Kind          string         `json:"kind"`
	State         string         `json:"state"`
	ReleaseID     string         `json:"release_id,omitempty"`
	Actor         Actor          `json:"actor"`
	Target        map[string]any `json:"target"`
	Result        map[string]any `json:"result"`
	TraceID       string         `json:"trace_id,omitempty"`
	StartedAt     time.Time      `json:"started_at"`
	FinishedAt    *time.Time     `json:"finished_at,omitempty"`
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
	payload, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return payload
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
		var originUserID string
		err := s.pool.QueryRow(ctx, `
			SELECT r.origin_user_id::text
			FROM runs r JOIN agents a ON a.id = r.agent_id AND a.workspace_id = r.workspace_id
			WHERE r.workspace_id = $1 AND r.id = $2::uuid AND r.agent_id = $3::uuid`,
			workspaceID, actor.RunID, actor.ID).Scan(&originUserID)
		if errors.Is(err, pgx.ErrNoRows) {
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

type changeExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func (s *Service) insertChange(ctx context.Context, q changeExecutor, changeID, workspaceID, appID, environmentID, kind, releaseID string,
	actor Actor, target map[string]any, meta RequestMeta) error {
	_, err := q.Exec(ctx, `
		INSERT INTO app_env_changes (id, workspace_id, app_id, environment_id, kind, state, release_id,
		                             actor_kind, actor_id, agent_run_id, target, trace_id, started_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,'running',NULLIF($6,'')::uuid,$7,$8,NULLIF($9,'')::uuid,$10,$11,$12,$12)`,
		changeID, workspaceID, appID, environmentID, kind, releaseID, actor.Kind, actor.ID, actor.RunID,
		marshaled(target), traceOr(meta.TraceID, meta.RequestID), s.now())
	return err
}

// beginChange claims the change slot for (app, environment). Only one in-flight change is allowed at a time;
// on conflict it returns the in-flight record so callers can report "operations are serialized or explicitly conflicting"
// instead of running external actions in parallel.
func (s *Service) beginChange(ctx context.Context, workspaceID, appID, environmentID, kind, releaseID string,
	actor Actor, target map[string]any, meta RequestMeta) (string, error) {
	changeID := s.newID()
	err := s.insertChange(ctx, s.pool, changeID, workspaceID, appID, environmentID, kind, releaseID, actor, target, meta)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			var inFlight Change
			queryErr := s.pool.QueryRow(ctx, `
				SELECT id, kind, state, started_at FROM app_env_changes
				WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND state = 'running'`,
				workspaceID, appID, environmentID).Scan(&inFlight.ID, &inFlight.Kind, &inFlight.State, &inFlight.StartedAt)
			if queryErr == nil {
				// A change is already in flight for this (app, environment): return the in-flight record so callers can show why operations are serialized.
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

// finishChange writes the change's terminal state. States other than running reject a second write,
// so late results cannot overwrite.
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

// auditChange records the change origin and result; it never writes secrets or raw cluster response bodies.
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

func marshaled(value any) []byte {
	if value == nil {
		return []byte("{}")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return []byte("{}")
	}
	return raw
}

func unmarshaledMap(payload []byte) map[string]any {
	out := map[string]any{}
	if len(payload) == 0 {
		return out
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return map[string]any{}
	}
	return out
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
