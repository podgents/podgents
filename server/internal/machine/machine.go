package machine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/team"
)

// Service is the sole entry point for machine registration.
type Service struct {
	pool              *pgxpool.Pool
	opts              Options
	now               func() time.Time
	newID             func() string
	notifier          Notifier
	collectorResolver func(ctx context.Context, workspaceID, machineID string, base *v1.CollectorConfig) (*v1.CollectorConfig, error)
	alertProvisioner  func(ctx context.Context, workspaceID, scopeKind, scopeID, targetName, creatorID string) error
}

// SetCollectorResolver registers a resolver that merges workspace/scope monitoring configs into heartbeat collector settings.
func (s *Service) SetCollectorResolver(fn func(ctx context.Context, workspaceID, machineID string, base *v1.CollectorConfig) (*v1.CollectorConfig, error)) {
	s.collectorResolver = fn
}

// SetAlertProvisioner registers a callback invoked after machine enrollment to provision built-in alert rules.
func (s *Service) SetAlertProvisioner(fn func(ctx context.Context, workspaceID, scopeKind, scopeID, targetName, creatorID string) error) {
	s.alertProvisioner = fn
}

// New constructs the machine service; defaults are chosen to fail safe.
func New(pool *pgxpool.Pool, opts Options) *Service {
	if opts.ConnectTokenTTL <= 0 {
		opts.ConnectTokenTTL = 30 * time.Minute
	}
	if opts.HeartbeatInterval <= 0 {
		opts.HeartbeatInterval = 30 * time.Second
	}
	if opts.OfflineAfter <= 0 {
		opts.OfflineAfter = 3 * opts.HeartbeatInterval
	}
	return &Service{
		pool:  pool,
		opts:  opts,
		now:   func() time.Time { return time.Now().UTC() },
		newID: randomToken,
	}
}

// SetClock lets tests control time.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// Options returns the effective instance configuration.
func (s *Service) Options() Options { return s.opts }

func wrapAPIError(err error, fallback v1.ErrorCode) error {
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return apiErr
	}
	return v1.NewAPIError(fallback, nil)
}

// CreateConnectToken generates a time-limited, workspace-bound connect instruction.
func (s *Service) CreateConnectToken(ctx context.Context, workspaceID, actorID string, meta RequestMeta) (ConnectToken, error) {
	if s.opts.Installer == nil || !s.opts.Installer.Configured() {
		return ConnectToken{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "artifact_source_unconfigured",
		})
	}
	token := s.newID()
	hash := hashToken(token)
	expiresAt := s.now().Add(s.opts.ConnectTokenTTL)
	command, err := s.opts.Installer.InstallCommand(workspaceID, token)
	if err != nil {
		return ConnectToken{}, err
	}

	sessionID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO machine_connect_tokens (workspace_id, token_hash, created_by, expires_at, artifacts_version, kind)
			VALUES ($1, $2, $3, $4, $5, 'user') RETURNING id`,
			workspaceID, hash, actorID, expiresAt, s.opts.Installer.Version())
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "machine.connect_token.create", TargetKind: "workspace", TargetID: workspaceID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"expires_at": expiresAt, "ttl_seconds": int(s.opts.ConnectTokenTTL.Seconds())},
		}); err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		return id, nil
	})
	if err != nil {
		return ConnectToken{}, wrapAPIError(err, v1.ErrUnavailable)
	}
	return ConnectToken{
		Token:          token,
		ExpiresAt:      expiresAt,
		SessionID:      sessionID,
		InstallCommand: command,
		InstallerURL:   s.opts.Installer.InstallerURL(),
		Platforms:      s.opts.Installer.Platforms(),
		Artifacts: ArtifactsInfo{
			Version:     s.opts.Installer.Version(),
			ManifestURL: s.opts.Installer.ManifestURL(),
		},
	}, nil
}

// Reaper plugs the machine module into workspace deletion: unbind only, never destroy.
type Reaper struct{}

// Name implements team.Reaper.
func (Reaper) Name() string { return "machines" }

// Inventory counts still-active machine registrations and marks them as external resources to unbind.
func (Reaper) Inventory(ctx context.Context, db *pgxpool.Pool, workspaceID string) (team.Inventory, error) {
	external, err := sqlkit.QueryAll(ctx, db, `
		SELECT id, name FROM machines
		WHERE workspace_id = $1 AND revoked_at IS NULL
		ORDER BY created_at`,
		func(sc sqlkit.Scanner) (team.ExternalResource, error) {
			var item team.ExternalResource
			item.Kind = "machine"
			item.Action = "unbind"
			return item, sc.Scan(&item.ID, &item.Name)
		}, workspaceID)
	if err != nil {
		return team.Inventory{}, err
	}
	return team.Inventory{External: external}, nil
}

// Detach revokes machine credentials and registrations in the same transaction; it does not touch the real machine.
func (Reaper) Detach(ctx context.Context, tx pgx.Tx, workspaceID string) (team.ReapResult, error) {
	if _, err := tx.Exec(ctx, `
		UPDATE machine_connect_tokens SET used_at = coalesce(used_at, now())
		WHERE workspace_id = $1 AND used_at IS NULL`, workspaceID); err != nil {
		return team.ReapResult{}, fmt.Errorf("invalidate connect tokens: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE machine_credentials SET revoked_at = coalesce(revoked_at, now())
		WHERE workspace_id = $1`, workspaceID); err != nil {
		return team.ReapResult{}, fmt.Errorf("revoke machine credentials: %w", err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE machines SET revoked_at = coalesce(revoked_at, now()), daemon_state = 'offline',
		       version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND revoked_at IS NULL`, workspaceID)
	if err != nil {
		return team.ReapResult{}, fmt.Errorf("unbind machines: %w", err)
	}
	return team.ReapResult{
		Resource: "machines",
		State:    "detached",
		Affected: int(tag.RowsAffected()),
		Detail:   "已解除平台绑定并撤销机器凭据；真实机器未被销毁",
	}, nil
}
