package monitoring

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/vault"
)

// Settings stores workspace-level retention policy and default collection interval.
type Settings struct {
	RetentionDays          int        `json:"retention_days"`
	DefaultIntervalSeconds int        `json:"default_interval_seconds"`
	UpdatedAt              *time.Time `json:"updated_at,omitempty"`
}

// Config represents a persisted Categraf collection configuration rule.
// Secret fields and credential-bearing TOML lines are masked in API responses.
type Config struct {
	ID              string            `json:"id"`
	WorkspaceID     string            `json:"workspace_id"`
	Name            string            `json:"name"`
	ScopeKind       string            `json:"scope_kind"` // workspace, machine, cluster, app
	ScopeID         string            `json:"scope_id,omitempty"`
	Plugin          string            `json:"plugin"`
	Mode            string            `json:"mode"` // form, raw
	Enabled         bool              `json:"enabled"`
	IntervalSeconds int               `json:"interval_seconds"`
	Labels          map[string]string `json:"labels"`
	FormValues      map[string]any    `json:"form_values"`
	RawTOML         string            `json:"raw_toml"`
	HasSecrets      bool              `json:"has_secrets"`
	Revision        int64             `json:"revision"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

// ConfigInput carries fields for creating or updating a collection configuration.
type ConfigInput struct {
	Name            string            `json:"name"`
	ScopeKind       string            `json:"scope_kind"`
	ScopeID         string            `json:"scope_id,omitempty"`
	Plugin          string            `json:"plugin"`
	Mode            string            `json:"mode"`
	Enabled         *bool             `json:"enabled,omitempty"`
	IntervalSeconds int               `json:"interval_seconds"`
	Labels          map[string]string `json:"labels,omitempty"`
	FormValues      map[string]any    `json:"form_values,omitempty"`
	RawTOML         string            `json:"raw_toml,omitempty"`
}

// RequestMeta carries request correlation identifiers for audit logging.
type RequestMeta struct {
	RequestID string
	TraceID   string
}

type sealedConfigPayload struct {
	FormValues map[string]any `json:"form_values"`
	RawTOML    string         `json:"raw_toml"`
}

// Service manages monitoring settings, collection configs, metrics queries, and daemon dispatch compilation.
type Service struct {
	pool   *pgxpool.Pool
	store  *PGStore
	vault  *vault.Vault
	logger *slog.Logger
	now    func() time.Time
}

// New constructs a monitoring Service. A non-nil vault is required to store configs containing secrets.
func New(pool *pgxpool.Pool, store *PGStore, secretVault *vault.Vault, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	if store == nil && pool != nil {
		store = NewPGStore(pool, logger)
	}
	return &Service{
		pool:   pool,
		store:  store,
		vault:  secretVault,
		logger: logger,
		now:    func() time.Time { return time.Now().UTC() },
	}
}

// Store returns the underlying PostgreSQL time-series store.
func (s *Service) Store() *PGStore {
	return s.store
}

// GetSettings returns workspace monitoring settings, filling built-in defaults when no row exists.
func (s *Service) GetSettings(ctx context.Context, workspaceID string) (Settings, error) {
	out := Settings{
		RetentionDays:          DefaultRetentionDays,
		DefaultIntervalSeconds: 15,
	}
	var updated time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT retention_days, default_interval_seconds, updated_at
		FROM monitoring_settings
		WHERE workspace_id = $1`, workspaceID).Scan(
		&out.RetentionDays, &out.DefaultIntervalSeconds, &updated)
	if sqlkit.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return out, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	utc := updated.UTC()
	out.UpdatedAt = &utc
	return out, nil
}

// UpdateSettings saves workspace retention and default interval settings.
func (s *Service) UpdateSettings(ctx context.Context, workspaceID, actorKind, actorID string, in Settings, meta RequestMeta) (Settings, error) {
	if in.RetentionDays < MinRetentionDays || in.RetentionDays > MaxRetentionDays {
		return Settings{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "retention_days"})
	}
	if in.DefaultIntervalSeconds < 5 || in.DefaultIntervalSeconds > 3600 {
		return Settings{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "default_interval_seconds"})
	}
	now := s.now()
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO monitoring_settings (workspace_id, retention_days, default_interval_seconds, updated_at)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (workspace_id) DO UPDATE SET
				retention_days = EXCLUDED.retention_days,
				default_interval_seconds = EXCLUDED.default_interval_seconds,
				updated_at = EXCLUDED.updated_at`,
			workspaceID, in.RetentionDays, in.DefaultIntervalSeconds, now); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "monitoring.settings.update", TargetKind: "workspace", TargetID: workspaceID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		return Settings{}, mapTxError(err)
	}
	in.UpdatedAt = &now
	return in, nil
}

func parseActorUUID(actorID string) any {
	if _, err := uuid.Parse(actorID); err == nil {
		return actorID
	}
	return nil
}

func mapTxError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	return v1.NewAPIError(v1.ErrInternal, nil)
}
