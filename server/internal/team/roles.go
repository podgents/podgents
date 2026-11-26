package team

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// Role is a workspace role: a built-in preset or a custom permission set.
//
// Built-in roles are not stored and always derive their points from the contract.
// Custom roles sit on the member tier, so app-scoped points still require app grants.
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
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.name, r.description, r.permission_points, r.version, r.created_at, r.updated_at,
		       (SELECT count(*) FROM workspace_members m
		         WHERE m.workspace_id = r.workspace_id AND m.role_id = r.id AND m.removed_at IS NULL)
		FROM workspace_roles r
		WHERE r.workspace_id = $1
		ORDER BY r.created_at`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	for rows.Next() {
		var role Role
		if err := rows.Scan(&role.ID, &role.Name, &role.Description, &role.PermissionPoints,
			&role.Version, &role.CreatedAt, &role.UpdatedAt, &role.MemberCount); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		role.Builtin = false
		role.Tier = v1.RoleMember
		if role.PermissionPoints == nil {
			role.PermissionPoints = []string{}
		}
		out = append(out, role)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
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

// CreateRole creates a custom role. The points must be delegable and inside the creator's own permissions.
func (s *Service) CreateRole(ctx context.Context, workspaceID, actorID string,
	actorPermissions []v1.PermissionPoint, in RoleWrite, meta RequestMeta) (Role, error) {
	name, description, points, err := normalizeRoleWrite(in, actorPermissions)
	if err != nil {
		return Role{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Role{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	roleID := uuid.NewString()
	var role Role
	err = tx.QueryRow(ctx, `
		INSERT INTO workspace_roles (id, workspace_id, name, description, permission_points)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, name, description, permission_points, version, created_at, updated_at`,
		roleID, workspaceID, name, description, points,
	).Scan(&role.ID, &role.Name, &role.Description, &role.PermissionPoints,
		&role.Version, &role.CreatedAt, &role.UpdatedAt)
	if err != nil {
		if isRoleNameConflict(err) {
			return Role{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "role_name_taken"})
		}
		return Role{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	role.Tier = v1.RoleMember
	if role.PermissionPoints == nil {
		role.PermissionPoints = []string{}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.role.create", TargetKind: "role", TargetID: role.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": role.Name, "permission_points": role.PermissionPoints},
	}); err != nil {
		return Role{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Role{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return role, nil
}

// UpdateRole replaces a custom role's name, description and permission set.
func (s *Service) UpdateRole(ctx context.Context, workspaceID, roleID, actorID string,
	actorPermissions []v1.PermissionPoint, in RoleWrite, ifMatch *int, meta RequestMeta) (Role, error) {
	name, description, points, err := normalizeRoleWrite(in, actorPermissions)
	if err != nil {
		return Role{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Role{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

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
	var role Role
	err = tx.QueryRow(ctx, `
		UPDATE workspace_roles
		SET name = $3, description = $4, permission_points = $5, version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		RETURNING id, name, description, permission_points, version, created_at, updated_at`,
		workspaceID, roleID, name, description, points,
	).Scan(&role.ID, &role.Name, &role.Description, &role.PermissionPoints,
		&role.Version, &role.CreatedAt, &role.UpdatedAt)
	if err != nil {
		if isRoleNameConflict(err) {
			return Role{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "role_name_taken"})
		}
		return Role{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	role.Tier = v1.RoleMember
	if role.PermissionPoints == nil {
		role.PermissionPoints = []string{}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.role.update", TargetKind: "role", TargetID: role.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": role.Name, "permission_points": role.PermissionPoints,
			"previous_permission_points": current.PermissionPoints},
	}); err != nil {
		return Role{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Role{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return role, nil
}

// DeleteRole removes an unused custom role and revokes its pending invitations.
func (s *Service) DeleteRole(ctx context.Context, workspaceID, roleID, actorID string,
	actorPermissions []v1.PermissionPoint, meta RequestMeta) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := loadCustomRoleForUpdate(ctx, tx, workspaceID, roleID)
	if err != nil {
		return err
	}
	if err := requireRoleWithinActor(current.PermissionPoints, actorPermissions); err != nil {
		return err
	}
	var inUse int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM workspace_members
		WHERE workspace_id = $1 AND role_id = $2 AND removed_at IS NULL`, workspaceID, roleID).Scan(&inUse); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if inUse > 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "role_in_use", "member_count": inUse})
	}
	// Pending invitations cannot outlive their role.
	if _, err := tx.Exec(ctx, `
		UPDATE workspace_invitations SET revoked_at = now()
		WHERE workspace_id = $1 AND role_id = $2 AND accepted_at IS NULL AND revoked_at IS NULL`,
		workspaceID, roleID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workspace_roles WHERE workspace_id = $1 AND id = $2`,
		workspaceID, roleID); err != nil {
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
	return tx.Commit(ctx)
}

// UpdateMemberRole changes a member's role. Admin appointment stays with the superadmin.
func (s *Service) UpdateMemberRole(ctx context.Context, workspaceID, actorID, targetID, role, roleID string,
	actorRole v1.UserRole, actorPermissions []v1.PermissionPoint, ifMatch *int, meta RequestMeta) (Member, error) {
	if actorID == targetID {
		return Member{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "self_role_change"})
	}
	if role != string(v1.RoleAdmin) && role != string(v1.RoleMember) {
		return Member{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "role"})
	}
	if role == string(v1.RoleAdmin) && roleID != "" {
		return Member{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "role_id"})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Member{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := loadMemberForUpdate(ctx, tx, workspaceID, targetID)
	if err != nil {
		return Member{}, err
	}
	if err := checkVersion(ifMatch, current.Version); err != nil {
		return Member{}, err
	}
	if current.Role == v1.RoleSuperAdmin {
		return Member{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "superadmin_requires_transfer"})
	}
	// Appointing or removing a built-in admin stays with the superadmin.
	if role == string(v1.RoleAdmin) || current.Role == v1.RoleAdmin {
		if actorRole != v1.RoleSuperAdmin {
			return Member{}, v1.NewAPIError(v1.ErrRoleRequired, map[string]any{"reason": "superadmin_required"})
		}
	}
	// An assigner cannot change a member whose current role holds points the assigner lacks.
	currentPermissions, err := loadMemberPermissions(ctx, tx, workspaceID, targetID)
	if err != nil {
		return Member{}, err
	}
	if err := requireRoleWithinActor(permissionStrings(currentPermissions), actorPermissions); err != nil {
		return Member{}, err
	}
	roleName := ""
	if roleID == "" {
		if err := requireRoleWithinActor(permissionStrings(v1.PresetPermissionPoints(v1.UserRole(role))), actorPermissions); err != nil {
			return Member{}, err
		}
	} else {
		custom, err := loadCustomRoleForUpdate(ctx, tx, workspaceID, roleID)
		if err != nil {
			return Member{}, err
		}
		if err := requireRoleWithinActor(custom.PermissionPoints, actorPermissions); err != nil {
			return Member{}, err
		}
		roleName = custom.Name
	}
	var version int
	err = tx.QueryRow(ctx, `
		UPDATE workspace_members
		SET role = $3, role_id = $4, version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
		RETURNING version`, workspaceID, targetID, role, nullableRoleID(roleID)).Scan(&version)
	if err != nil {
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.member.role.update", TargetKind: "member", TargetID: targetID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"role": role, "role_id": roleID, "role_name": roleName,
			"previous_role": string(current.Role), "previous_role_id": current.RoleID},
	}); err != nil {
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	member, err := loadMemberForUpdate(ctx, tx, workspaceID, targetID)
	if err != nil {
		return Member{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return member, nil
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
	}
	out := make([]string, 0, len(points))
	for _, point := range points {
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

// loadMemberPermissions returns the effective permissions of an active member.
func loadMemberPermissions(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, workspaceID, userID string) ([]v1.PermissionPoint, error) {
	var role, roleID string
	var points []string
	err := q.QueryRow(ctx, `
		SELECT m.role, coalesce(m.role_id::text, ''), coalesce(r.permission_points, '{}')
		FROM workspace_members m
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL`,
		workspaceID, userID).Scan(&role, &roleID, &points)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return effectivePermissions(v1.UserRole(role), roleID, points), nil
}

func loadCustomRoleForUpdate(ctx context.Context, tx pgx.Tx, workspaceID, roleID string) (Role, error) {
	var role Role
	err := tx.QueryRow(ctx, `
		SELECT id, name, description, permission_points, version, created_at, updated_at
		FROM workspace_roles WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, roleID).
		Scan(&role.ID, &role.Name, &role.Description, &role.PermissionPoints,
			&role.Version, &role.CreatedAt, &role.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Role{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	role.Tier = v1.RoleMember
	if role.PermissionPoints == nil {
		role.PermissionPoints = []string{}
	}
	return role, nil
}

func nullableRoleID(roleID string) any {
	if roleID == "" {
		return nil
	}
	return roleID
}

func isRoleNameConflict(err error) bool {
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) && pgErr.SQLState() == "23505" {
		return true
	}
	return false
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
