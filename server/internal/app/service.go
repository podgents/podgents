// Package app implements applications, builds, deploys, and versioned environment configuration.
//
// Rules:
//   - An app is the sole owner of builds, image versions, environment config, and release
//     history; linking to multiple projects does not duplicate the app.
//   - Both delivery sources (git / image) produce the same immutable app_versions: source
//     builds pin a commit, existing images pin a digest; a failed build or push writes no
//     version, so there is no "failed but deployable" successful version.
//   - Builds run on user-connected machines: the control plane only queues, pins parameters,
//     records stages and logs, and validates reports; without a configured build executor it
//     rejects explicitly and never falls back to another machine or space credentials.
//   - Config versions are immutable; saving only creates a pending version and does not
//     modify deployment_targets (runtime state).
//   - Sensitive values are write-only: ciphertext goes to secrets, config versions store
//     only (secret_id, secret_version) references; responses, logs, errors, and events
//     never echo plaintext, and masked values are never treated as new secrets.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/infra"
	"github.com/podgents/podgents/server/internal/logstore"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/vault"
)

// listWindowMax is the technical upper bound for a list query, not a product row limit.
const listWindowMax = 10000

// RequestMeta carries the request ID used for auditing and event causality.
type RequestMeta = identity.RequestMeta

// Options holds instance-level configuration for the app module. Zero values are filled with safe defaults.
type Options struct {
	Logger *slog.Logger
	// BuildLeaseTTL is the lease after an executor claims a build; on timeout the build is marked unknown and no successful version is produced.
	BuildLeaseTTL time.Duration
	// MaxLogEntries is the maximum number of log entries kept per build (oldest runtime logs are dropped after that).
	MaxLogEntries int
}

// ScopeDirectory is the single source of truth for deployment scope.
// Scope intent when saving config goes through the same entry point, so the app module does not build a second set of scope rules.
type ScopeDirectory interface {
	SaveScope(ctx context.Context, workspaceID, appID, environmentID, actorID string,
		in infra.ScopeInput, meta RequestMeta) (infra.ScopeView, error)
	// SaveScopeTx writes the pending scope inside the caller's transaction so a config version and its scope commit together.
	SaveScopeTx(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID, actorID string,
		in infra.ScopeInput, meta RequestMeta) (infra.ScopeView, error)
	// GetScopeTx reads the scope inside the caller's transaction without borrowing a second pool connection.
	GetScopeTx(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID string) (infra.ScopeView, error)
	GetScope(ctx context.Context, workspaceID, appID, environmentID string) (infra.ScopeView, error)
}

// MachineDirectory provides online checks from the machine module so the app module does not duplicate offline threshold rules.
type MachineDirectory interface {
	List(ctx context.Context, workspaceID string) ([]machine.Machine, error)
}

// DeployReleaseRequest describes the release to launch once an app deploy's build succeeds.
type DeployReleaseRequest struct {
	WorkspaceID   string
	AppID         string
	EnvironmentID string
	// DeployID lets the release record which deploy produced it, so the pair resolves even when the
	// deploy step never returns.
	DeployID     string
	AppVersionID string
	ActorKind    string
	ActorID      string
	ActorRunID   string
	Meta         RequestMeta
}

// DeployReleaseOutcome reports the resulting release ID and terminal state.
type DeployReleaseOutcome struct {
	ReleaseID string
	State     string
	Error     *BuildFailure
}

// DeployReleaseFunc bridges app deploy orchestration into the release module without circular imports.
type DeployReleaseFunc func(ctx context.Context, req DeployReleaseRequest) (DeployReleaseOutcome, error)

// Service is the single entry point for apps, builds, versions, and environment config.
type Service struct {
	pool          *pgxpool.Pool
	vault         *vault.Vault
	pub           *events.Publisher
	machines      MachineDirectory
	scopes        ScopeDirectory
	logs          logstore.Store
	deployRelease DeployReleaseFunc
	onAppCreated  func(ctx context.Context, workspaceID, scopeKind, scopeID, targetName, creatorID string) error
	syncDeploy    bool
	opts          Options
	now           func() time.Time
	newID         func() string
}

// SetLogStore attaches the unified log store so build logs are also indexed in log_entries.
func (s *Service) SetLogStore(store logstore.Store) {
	s.logs = store
}

// SetDeployReleaseFunc attaches the release execution callback for unified app deploys.
func (s *Service) SetDeployReleaseFunc(fn DeployReleaseFunc) {
	s.deployRelease = fn
}

// SetAlertProvisioner registers a callback invoked after a new app is created to provision built-in alert rules.
func (s *Service) SetAlertProvisioner(fn func(ctx context.Context, workspaceID, scopeKind, scopeID, targetName, creatorID string) error) {
	s.onAppCreated = fn
}

// New constructs the app service. When vault is nil, sensitive writes are rejected so plaintext never silently reaches the database without key configuration.
func New(pool *pgxpool.Pool, store *vault.Vault, pub *events.Publisher,
	machines MachineDirectory, scopes ScopeDirectory, opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.BuildLeaseTTL <= 0 {
		opts.BuildLeaseTTL = 2 * time.Minute
	}
	if opts.MaxLogEntries <= 0 {
		opts.MaxLogEntries = 2000
	}
	return &Service{
		pool:     pool,
		vault:    store,
		pub:      pub,
		machines: machines,
		scopes:   scopes,
		opts:     opts,
		now:      func() time.Time { return time.Now().UTC() },
		newID:    func() string { return uuid.NewString() },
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

func errConflict(reason string) error {
	details := map[string]any{}
	if reason != "" {
		details["reason"] = reason
	}
	return v1.NewAPIError(v1.ErrConflict, details)
}

func errPrecondition(expected, actual int) error {
	return v1.NewAPIError(v1.ErrPrecondition, map[string]any{"expected": expected, "actual": actual})
}

// dbOrAPI preserves structured API errors and maps unexpected database errors to ErrUnavailable.
func dbOrAPI(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *v1.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	return errUnavailable("")
}

// runTx executes fn inside a transaction, preserving errors from fn and mapping begin/commit failures to ErrUnavailable.
func (s *Service) runTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	var fnErr error
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		fnErr = fn(tx)
		return fnErr
	})
	if fnErr != nil {
		return fnErr
	}
	if err != nil {
		return errUnavailable("")
	}
	return nil
}

// runTxValue executes fn inside a transaction and returns its value, mapping begin/commit failures to ErrUnavailable.
func runTxValue[T any](ctx context.Context, s *Service, fn func(tx pgx.Tx) (T, error)) (T, error) {
	var fnErr error
	val, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (T, error) {
		out, err := fn(tx)
		fnErr = err
		return out, err
	})
	if fnErr != nil {
		var zero T
		return zero, fnErr
	}
	if err != nil {
		var zero T
		return zero, errUnavailable("")
	}
	return val, nil
}

// emit appends to the event log and broadcasts. Event failures do not roll back the business operation but are logged.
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
		s.opts.Logger.Error("app_event_failed", "error", err,
			"workspace_id", envelope.WorkspaceID, "type", string(envelope.Type))
	}
}

func mustPayload(value any) json.RawMessage {
	return json.RawMessage(sqlkit.MarshalJSONOr(value, []byte(`{}`)))
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}

func nonNilSlice[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

func sortedCopy(values []string) []string {
	out := append([]string{}, values...)
	sort.Strings(out)
	return out
}

func sortedMapKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func stringSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		out[value] = true
	}
	return out
}

func cloneStringMap(values map[string]string) map[string]string {
	out := make(map[string]string, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func traceOr(values ...string) string {
	if v := firstNonEmptyStr(values...); v != "" {
		return v
	}
	return uuid.NewString()
}

func shortSHA(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}
