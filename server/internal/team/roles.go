package team

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Role is a workspace role: a built-in preset or a custom permission set.
//
// Built-in roles derive their points from the contract; custom roles sit on the member tier.
type Role struct {
	ID               string      `json:"id"`
	Name             string      `json:"name"`
	Description      string      `json:"description"`
	Builtin          bool        `json:"builtin"`
	Tier             v1.UserRole `json:"tier"`
	PermissionPoints []string    `json:"permission_points"`
	MemberCount      int         `json:"member_count"`
	Version          int         `json:"version"`
	CreatedAt        *time.Time  `json:"created_at,omitempty"`
	UpdatedAt        *time.Time  `json:"updated_at,omitempty"`
}

// RoleWrite is the create/update payload for a custom role.
type RoleWrite struct {
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	PermissionPoints []string `json:"permission_points"`
}

// ListRoles returns built-in roles followed by custom roles with their member counts.
func (s *Service) ListRoles(ctx context.Context, workspaceID string) ([]Role, error) {
	var superadmins, admins, members int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE role = 'superadmin'),
		       count(*) FILTER (WHERE role = 'admin'),
		       count(*) FILTER (WHERE role = 'member' AND role_id IS NULL)
		FROM workspace_members
		WHERE workspace_id = $1 AND removed_at IS NULL`, workspaceID).
		Scan(&superadmins, &admins, &members); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	out := []Role{
		builtinRole(v1.RoleSuperAdmin, superadmins),
		builtinRole(v1.RoleAdmin, admins),
		builtinRole(v1.RoleMember, members),
	}
	custom, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT r.id, r.name, r.description, r.permission_points, r.version, r.created_at, r.updated_at,
		       coalesce(mc.member_count, 0)
		FROM workspace_roles r
		LEFT JOIN (
			SELECT role_id, count(*) AS member_count
			FROM workspace_members
			WHERE workspace_id = $1 AND role_id IS NOT NULL AND removed_at IS NULL
			GROUP BY role_id
		) mc ON mc.role_id = r.id
		WHERE r.workspace_id = $1
		ORDER BY r.created_at`, func(row sqlkit.Scanner) (Role, error) {
		var role Role
		if err := row.Scan(&role.ID, &role.Name, &role.Description, &role.PermissionPoints,
			&role.Version, &role.CreatedAt, &role.UpdatedAt, &role.MemberCount); err != nil {
			return Role{}, err
		}
		role.Tier = v1.RoleMember
		if role.PermissionPoints == nil {
			role.PermissionPoints = []string{}
		}
		return role, nil
	}, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return append(out, custom...), nil
}

func builtinRole(role v1.UserRole, count int) Role {
	return Role{
		ID:               string(role),
		Builtin:          true,
		Tier:             role,
		PermissionPoints: permissionStrings(v1.PresetPermissionPoints(role)),
		MemberCount:      count,
	}
}

// CreateRole creates a custom role bounded by the creator's own permissions.
func (s *Service) CreateRole(ctx context.Context, workspaceID, actorID string,
	actorPermissions []v1.PermissionPoint, in RoleWrite, meta RequestMeta) (Role, error) {
	name, description, points, err := normalizeRoleWrite(in, actorPermissions)
	if err != nil {
		return Role{}, err
	}
	return runTxValue(ctx, s, func(tx pgx.Tx) (Role, error) {
		role, err := sqlkit.QueryOne(ctx, tx, `
			INSERT INTO workspace_roles (id, workspace_id, name, description, permission_points)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id, name, description, permission_points, version, created_at, updated_at`,
			scanRole, uuid.NewString(), workspaceID, name, description, points)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return Role{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "role_name_taken"})
			}
			return Role{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.role.create", TargetKind: "role", TargetID: role.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": role.Name, "permission_points": role.PermissionPoints},
		}); err != nil {
			return Role{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return role, nil
	})
}

// UpdateRole replaces a custom role's name, description, and permission set.
func (s *Service) UpdateRole(ctx context.Context, workspaceID, roleID, actorID string,
	actorPermissions []v1.PermissionPoint, in RoleWrite, ifMatch *int, meta RequestMeta) (Role, error) {
	name, description, points, err := normalizeRoleWrite(in, actorPermissions)
	if err != nil {
		return Role{}, err
	}
	return runTxValue(ctx, s, func(tx pgx.Tx) (Role, error) {
		current, err := loadCustomRoleForUpdate(ctx, tx, workspaceID, roleID)
		if err != nil {
			return Role{}, err
		}
		if err := checkVersion(ifMatch, current.Version); err != nil {
			return Role{}, err
		}
		if err := requireRoleWithinActor(current.PermissionPoints, actorPermissions); err != nil {
			return Role{}, err
		}
		role, err := sqlkit.QueryOne(ctx, tx, `
			UPDATE workspace_roles
			SET name = $3, description = $4, permission_points = $5, version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2
			RETURNING id, name, description, permission_points, version, created_at, updated_at`,
			scanRole, workspaceID, roleID, name, description, points)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return Role{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "role_name_taken"})
			}
			return Role{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.role.update", TargetKind: "role", TargetID: role.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"name": role.Name, "permission_points": role.PermissionPoints,
				"previous_permission_points": current.PermissionPoints,
			},
		}); err != nil {
			return Role{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return role, nil
	})
}

// DeleteRole removes an unused custom role and revokes its pending invitations.
func (s *Service) DeleteRole(ctx context.Context, workspaceID, roleID, actorID string,
	actorPermissions []v1.PermissionPoint, meta RequestMeta) error {
	return s.runTx(ctx, func(tx pgx.Tx) error {
		current, err := loadCustomRoleForUpdate(ctx, tx, workspaceID, roleID)
		if err != nil {
			return err
		}
		if err := requireRoleWithinActor(current.PermissionPoints, actorPermissions); err != nil {
			return err
		}
		inUse, err := sqlkit.QueryScalar[int](ctx, tx, `
			SELECT count(*) FROM workspace_members
			WHERE workspace_id = $1 AND role_id = $2 AND removed_at IS NULL`, workspaceID, roleID)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if inUse > 0 {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "role_in_use", "member_count": inUse})
		}
		var batch pgx.Batch
		batch.Queue(`
			UPDATE workspace_invitations SET revoked_at = now()
			WHERE workspace_id = $1 AND role_id = $2 AND accepted_at IS NULL AND revoked_at IS NULL`,
			workspaceID, roleID)
		batch.Queue(`DELETE FROM workspace_roles WHERE workspace_id = $1 AND id = $2`, workspaceID, roleID)
		if err := sqlkit.ExecBatch(ctx, tx, &batch); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.role.delete", TargetKind: "role", TargetID: roleID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": current.Name},
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
}

func scanRole(row sqlkit.Scanner) (Role, error) {
	var role Role
	if err := row.Scan(&role.ID, &role.Name, &role.Description, &role.PermissionPoints,
		&role.Version, &role.CreatedAt, &role.UpdatedAt); err != nil {
		return Role{}, err
	}
	role.Tier = v1.RoleMember
	if role.PermissionPoints == nil {
		role.PermissionPoints = []string{}
	}
	return role, nil
}

func loadCustomRoleForUpdate(ctx context.Context, tx pgx.Tx, workspaceID, roleID string) (Role, error) {
	role, err := sqlkit.QueryOneOrNotFound(ctx, tx, v1.NewAPIError(v1.ErrNotFound, nil), `
		SELECT id, name, description, permission_points, version, created_at, updated_at
		FROM workspace_roles WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		scanRole, workspaceID, roleID)
	if err != nil {
		return Role{}, dbOrAPI(err, v1.ErrUnavailable)
	}
	return role, nil
}

func normalizeRoleWrite(in RoleWrite, actorPermissions []v1.PermissionPoint) (string, string, []string, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 40 {
		return "", "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	description := strings.TrimSpace(in.Description)
	if len([]rune(description)) > 200 {
		return "", "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "description"})
	}
	points, err := v1.NormalizePermissionPoints(in.PermissionPoints)
	if err != nil {
		return "", "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "permission_points", "reason": "unknown_permission_point",
		})
	}
	out := make([]string, 0, len(points))
	for _, point := range points {
		if !v1.CustomRoleAllowed(point) {
			return "", "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "permission_points", "permission_point": string(point), "reason": "owner_only_permission",
			})
		}
		if !v1.HasPermission(actorPermissions, point) {
			return "", "", nil, v1.NewAPIError(v1.ErrRoleRequired, map[string]any{
				"field": "permission_points", "permission_point": string(point), "reason": "permission_not_in_role",
			})
		}
		out = append(out, string(point))
	}
	return name, description, out, nil
}

func requireRoleWithinActor(points []string, actorPermissions []v1.PermissionPoint) error {
	if roleWithinPermissions(points, actorPermissions) {
		return nil
	}
	return v1.NewAPIError(v1.ErrRoleRequired, map[string]any{"reason": "role_not_within_actor"})
}

func roleWithinPermissions(points []string, permissions []v1.PermissionPoint) bool {
	for _, point := range points {
		if !v1.HasPermission(permissions, v1.PermissionPoint(point)) {
			return false
		}
	}
	return true
}

// effectivePermissions uses the built-in preset unless a custom role is assigned.
func effectivePermissions(role v1.UserRole, roleID string, custom []string) []v1.PermissionPoint {
	if roleID == "" {
		return v1.PresetPermissionPoints(role)
	}
	out := make([]v1.PermissionPoint, 0, len(custom))
	for _, point := range custom {
		out = append(out, v1.PermissionPoint(point))
	}
	return out
}

func permissionStrings(points []v1.PermissionPoint) []string {
	out := make([]string, 0, len(points))
	for _, point := range points {
		out = append(out, string(point))
	}
	return out
}
