// Package release implements multi-target release, rollback, basic operations,
// and runtime observation against Kubernetes clusters.
//
// Core invariants:
//   - A release snapshot is immutable once created; retries and rollbacks only read the snapshot.
//   - Effective state is recorded in deployment_targets only after real cluster read-back succeeds.
//   - Changes for the same (app, environment) are serialized via a single running slot.
//   - Unreadable cluster state is reported as unknown rather than healthy or zero.
//   - Secret plaintext only exists in memory when writing cluster Secrets.
//   - Rollback restores image and runtime config only, not database migrations or external side effects.
package release

import (
	"context"
	"log/slog"
	"time"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/infra"
)

// RequestMeta carries the request identifiers used for audit and event causality.
type RequestMeta = identity.RequestMeta

// Options configures the release service. Zero values receive safe defaults.
type Options struct {
	Logger       *slog.Logger
	HealthWindow time.Duration
	PostNotice   func(ctx context.Context, workspaceID, topicID, causedBy, key, body string, meta map[string]any) error
	// RolloutTimeout is the maximum time to wait for a single target's rolling update to become ready.
	RolloutTimeout time.Duration
	// RolloutPollInterval is the polling interval for rollout status.
	RolloutPollInterval time.Duration
	// MetricsSampleTTL marks resource samples older than this as stale.
	MetricsSampleTTL time.Duration
	// MaxLogLines is the maximum number of lines returned by one log query.
	MaxLogLines int
	// LogRetentionNote describes the instance-local log retention boundary.
	LogRetentionNote string
	// LogFollowHeartbeat is the heartbeat interval for followed log streams.
	LogFollowHeartbeat time.Duration
	// IngressNamespaces lists additional Kubernetes namespaces allowed by the environment NetworkPolicy.
	IngressNamespaces []string
}

// Actor identifies who initiated a change. Agent changes carry a run ID and resolve to the run initiator.
type Actor struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	RunID string `json:"run_id,omitempty"`
	// UserID is the accountable workspace user used for audit and infra operations.
	UserID string `json:"-"`
}

// Reason is a machine-readable reason code with optional target/field context.
type Reason struct {
	Code   string `json:"code"`
	Target string `json:"target,omitempty"`
	Field  string `json:"field,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Snapshot is the immutable specification frozen when a release is created.
type Snapshot struct {
	AppID         string `json:"app_id"`
	EnvironmentID string `json:"environment_id"`
	AppVersionID  string `json:"app_version_id"`
	ImageRef      string `json:"image_ref"`
	ImageDigest   string `json:"image_digest"`
	// ConfigVersion maps to app_env_configs.config_version.
	ConfigVersion  int               `json:"app_config_version"`
	Config         SnapshotSpec      `json:"config"`
	SecretRefs     []string          `json:"secret_refs"`
	SecretBindings []app.SecretRef   `json:"secret_bindings,omitempty"`
	Targets        []TargetSpec      `json:"targets"`
	ExitedTargets  []string          `json:"exited_targets"`
	Scope          infra.ScopeDeltas `json:"scope"`
	// ReplicaChoice records the replica source used: config, baseline, or snapshot.
	ReplicaChoice   string         `json:"replica_choice,omitempty"`
	ReplicaBaseline map[string]int `json:"replica_baseline,omitempty"`
	DatabaseNotice  string         `json:"database_notice,omitempty"`
	SnapshotDigest  string         `json:"snapshot_digest"`
}

// TargetSpec describes one target cluster and its desired replica count.
type TargetSpec struct {
	ClusterID string `json:"cluster_id"`
	Replicas  int    `json:"replicas"`
}

// SnapshotSpec is the immutable runtime configuration fixed at release time.
type SnapshotSpec struct {
	ServicePort          int                   `json:"service_port"`
	ServiceName          string                `json:"service_name,omitempty"`
	WorkloadKind         string                `json:"workload_kind,omitempty"`
	RegistryConnectionID string                `json:"registry_connection_id,omitempty"`
	Command              []string              `json:"command"`
	Args                 []string              `json:"args"`
	PreDeployCommand     []string              `json:"pre_deploy_command,omitempty"`
	Resources            app.Resources         `json:"resources"`
	HealthCheck          app.HealthCheck       `json:"health_check"`
	Env                  map[string]string     `json:"env"`
	Replicas             int                   `json:"replicas"`
	Ports                []app.ServicePort     `json:"ports,omitempty"`
	Cluster              app.ClusterTopology   `json:"cluster,omitempty"`
	Volumes              []app.VolumeClaim     `json:"volumes,omitempty"`
	Components           []app.ComponentConfig `json:"components,omitempty"`
	ServiceLinks         []app.ServiceLink     `json:"service_links,omitempty"`
}

// Target holds per-cluster rollout state, instance health, and ingress readiness.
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

// Failure is the structured error recorded on a failed target.
type Failure struct {
	Stage   string    `json:"stage"`
	Code    string    `json:"code"`
	Message string    `json:"message,omitempty"`
	At      time.Time `json:"at"`
}

// Release is the full view of a release, rollback, or failed-target retry.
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

// ReleaseSummary is a compact list entry for release history.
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

// Change is a serialized change record (release, rollback, retry, restart, or scale).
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

// CreateInput is the request to start a deploy release or rollback.
type CreateInput struct {
	EnvironmentID          string `json:"environment_id"`
	AppVersionID           string `json:"app_version_id"`
	AppConfigVersion       int    `json:"app_config_version"`
	Intent                 string `json:"intent"`
	RollbackOfReleaseID    string `json:"rollback_of_release_id"`
	HealthReceiptID        string `json:"health_receipt_id,omitempty"`
	AcknowledgeScopeChange bool   `json:"acknowledge_scope_change"`
	ReplicaChoice          string `json:"replica_choice"`
	OverrideAppVersion     bool   `json:"override_app_version,omitempty"`

	// deployID links the release to the unified app deploy that triggered it.
	deployID string
}
