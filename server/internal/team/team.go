// Package team implements workspaces, members, roles, app authorization, invitations and workspace lifecycle.
//
// Rules:
//   - Roles apply only within their workspace; removing a member or revoking an app authorization takes effect immediately.
//   - A workspace has at most one active superadmin; superadmin identity changes only through atomic transfer.
//   - An invitation grants no membership until accepted; only a digest of the token is stored.
//   - Workspace deletion summarizes impact and blockers first, then detaches each resource module without destroying external resources.
package team

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// RequestMeta carries request identifiers for auditing.
type RequestMeta = identity.RequestMeta

// Workspace is the workspace details.
type Workspace struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Role          v1.UserRole    `json:"role"`
	RoleID        string         `json:"role_id,omitempty"`
	RoleName      string         `json:"role_name,omitempty"`
	Permissions   []string       `json:"permissions"`
	MemberCount   int            `json:"member_count"`
	Version       int            `json:"version"`
	Settings      map[string]any `json:"settings"`
	DeletionState string         `json:"deletion_state"`
	CreatedAt     time.Time      `json:"created_at"`
}

// Summary is a workspace list item.
type Summary struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Role        v1.UserRole `json:"role"`
	RoleID      string      `json:"role_id,omitempty"`
	RoleName    string      `json:"role_name,omitempty"`
	Permissions []string    `json:"permissions"`
	MemberCount int         `json:"member_count"`
}

// Service is the sole entry point for workspaces and members.
type Service struct {
	pool          *pgxpool.Pool
	now           func() time.Time
	invitationTTL time.Duration
	reapers       *Registry
	blobCleaner   BlobCleaner
}

// New constructs the workspace service. reapers must include at least the core data reaper.
func New(pool *pgxpool.Pool, invitationTTL time.Duration, reapers *Registry) *Service {
	if reapers == nil {
		reapers = NewRegistry()
	}
	return &Service{
		pool:          pool,
		now:           func() time.Time { return time.Now().UTC() },
		invitationTTL: invitationTTL,
		reapers:       reapers,
	}
}

// Reapers exposes the reaper registry so machine/cluster/app modules can register.
func (s *Service) Reapers() *Registry { return s.reapers }

// List returns workspaces visible to the user (deleted workspaces are excluded).
func (s *Service) List(ctx context.Context, userID string) ([]Summary, error) {
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT w.id, w.name, m.role, coalesce(m.role_id::text, ''), coalesce(r.name, ''),
		       coalesce(r.permission_points, '{}'),
		       (SELECT count(*) FROM workspace_members wm
		         WHERE wm.workspace_id = w.id AND wm.removed_at IS NULL)
		FROM workspace_members m
		JOIN workspaces w ON w.id = m.workspace_id
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.user_id = $1 AND m.removed_at IS NULL AND w.deleted_at IS NULL
		ORDER BY m.joined_at`, func(row sqlkit.Scanner) (Summary, error) {
		var item Summary
		var role string
		var points []string
		if err := row.Scan(&item.ID, &item.Name, &role, &item.RoleID, &item.RoleName, &points, &item.MemberCount); err != nil {
			return Summary{}, err
		}
		item.Role = v1.UserRole(role)
		item.Permissions = permissionStrings(effectivePermissions(item.Role, item.RoleID, points))
		return item, nil
	}, userID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return items, nil
}

// Create creates a workspace; the creator becomes superadmin.
func (s *Service) Create(ctx context.Context, userID, name string, meta RequestMeta) (Workspace, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return Workspace{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	return runTxValue(ctx, s, func(tx pgx.Tx) (Workspace, error) {
		var workspace Workspace
		var settings []byte
		err := tx.QueryRow(ctx, `
			INSERT INTO workspaces (name) VALUES ($1)
			RETURNING id, name, version, settings, deletion_state, created_at`, name,
		).Scan(&workspace.ID, &workspace.Name, &workspace.Version, &settings, &workspace.DeletionState, &workspace.CreatedAt)
		if err != nil {
			return Workspace{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'superadmin')`,
			workspace.ID, userID); err != nil {
			return Workspace{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			ActorKind: "user", ActorID: userID, Action: "workspace.create",
			TargetKind: "workspace", TargetID: workspace.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return Workspace{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		workspace.Role = v1.RoleSuperAdmin
		workspace.Permissions = permissionStrings(v1.PresetPermissionPoints(v1.RoleSuperAdmin))
		workspace.MemberCount = 1
		workspace.Settings = decodeSettings(settings)
		return workspace, nil
	})
}

// Get returns workspace details; the caller must have already verified workspace membership.
func (s *Service) Get(ctx context.Context, workspaceID, userID string) (Workspace, error) {
	ws, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil), `
		SELECT w.id, w.name, m.role, coalesce(m.role_id::text, ''), coalesce(r.name, ''),
		       coalesce(r.permission_points, '{}'), w.version, w.settings, w.deletion_state, w.created_at,
		       (SELECT count(*) FROM workspace_members wm
		         WHERE wm.workspace_id = w.id AND wm.removed_at IS NULL)
		FROM workspaces w
		JOIN workspace_members m ON m.workspace_id = w.id
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE w.id = $1 AND w.deleted_at IS NULL AND m.user_id = $2 AND m.removed_at IS NULL`,
		func(row sqlkit.Scanner) (Workspace, error) {
			var workspace Workspace
			var role string
			var points []string
			var settings []byte
			if err := row.Scan(&workspace.ID, &workspace.Name, &role, &workspace.RoleID, &workspace.RoleName,
				&points, &workspace.Version, &settings, &workspace.DeletionState, &workspace.CreatedAt,
				&workspace.MemberCount); err != nil {
				return Workspace{}, err
			}
			workspace.Role = v1.UserRole(role)
			workspace.Permissions = permissionStrings(effectivePermissions(workspace.Role, workspace.RoleID, points))
			workspace.Settings = decodeSettings(settings)
			return workspace, nil
		}, workspaceID, userID)
	if err != nil {
		return Workspace{}, dbOrAPI(err, v1.ErrUnavailable)
	}
	return ws, nil
}

// Update modifies workspace settings (superadmin). version is used for optimistic concurrency.
func (s *Service) Update(ctx context.Context, workspaceID, actorID string, name *string, settings map[string]any, ifMatch *int, meta RequestMeta) (Workspace, error) {
	current, err := s.Get(ctx, workspaceID, actorID)
	if err != nil {
		return Workspace{}, err
	}
	if err := checkVersion(ifMatch, current.Version); err != nil {
		return Workspace{}, err
	}
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if trimmed == "" || len([]rune(trimmed)) > 80 {
			return Workspace{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
		}
		current.Name = trimmed
	}
	if settings != nil {
		current.Settings = settings
	}
	encodedSettings, err := json.Marshal(current.Settings)
	if err != nil {
		return Workspace{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "settings"})
	}
	return runTxValue(ctx, s, func(tx pgx.Tx) (Workspace, error) {
		version, err := sqlkit.QueryScalar[int](ctx, tx, `
			UPDATE workspaces SET name = $2, settings = $3, version = version + 1, updated_at = now()
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING version`, workspaceID, current.Name, encodedSettings)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return Workspace{}, v1.NewAPIError(v1.ErrNotFound, nil)
			}
			return Workspace{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.settings.update", TargetKind: "workspace", TargetID: workspaceID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return Workspace{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		current.Version = version
		return current, nil
	})
}

func (s *Service) runTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	var fnErr error
	started := false
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		started = true
		fnErr = fn(tx)
		return fnErr
	})
	if fnErr != nil {
		return fnErr
	}
	if err != nil {
		if !started {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func runTxValue[T any](ctx context.Context, s *Service, fn func(tx pgx.Tx) (T, error)) (T, error) {
	var fnErr error
	started := false
	val, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (T, error) {
		started = true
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
		if !started {
			return zero, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		return zero, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return val, nil
}

func dbOrAPI(err error, fallback v1.ErrorCode) error {
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	return v1.NewAPIError(fallback, nil)
}

func checkVersion(ifMatch *int, actual int) error {
	if ifMatch == nil || *ifMatch == actual {
		return nil
	}
	return v1.NewAPIError(v1.ErrPrecondition, map[string]any{
		"expected": actual, "actual": *ifMatch,
	})
}

func decodeSettings(raw []byte) map[string]any {
	out := sqlkit.UnmarshalJSONOr(raw, map[string]any{})
	if out == nil {
		return map[string]any{}
	}
	return out
}
