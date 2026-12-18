package team

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Member is a workspace member (with role and app authorizations).
type Member struct {
	UserID      string      `json:"user_id"`
	DisplayName string      `json:"display_name"`
	Email       string      `json:"email"`
	Locale      string      `json:"locale"`
	Avatar      string      `json:"avatar"`
	AvatarColor string      `json:"avatar_color"`
	Role        v1.UserRole `json:"role"`
	RoleID      string      `json:"role_id,omitempty"`
	RoleName    string      `json:"role_name,omitempty"`
	AppIDs      []string    `json:"app_ids"`
	Version     int         `json:"version"`
	JoinedAt    time.Time   `json:"joined_at"`
}

const memberSelectFrom = `
	SELECT m.user_id, u.display_name, u.email, u.locale, coalesce(u.avatar, ''), coalesce(u.avatar_color, ''),
	       m.role, coalesce(m.role_id::text, ''), coalesce(r.name, ''), m.app_ids, m.version, m.joined_at
	FROM workspace_members m
	JOIN users u ON u.id = m.user_id
	LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id`

// ListMembers returns active members (removed ones excluded).
func (s *Service) ListMembers(ctx context.Context, workspaceID string) ([]Member, error) {
	items, err := sqlkit.QueryAll(ctx, s.pool, memberSelectFrom+`
		WHERE m.workspace_id = $1 AND m.removed_at IS NULL
		ORDER BY m.joined_at`, scanMember, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return items, nil
}

// UpdateMember changes app authorizations. Role changes go through UpdateMemberRole.
func (s *Service) UpdateMember(ctx context.Context, workspaceID, actorID, targetID string, appIDs []string, ifMatch *int, meta RequestMeta) (Member, error) {
	if actorID == targetID {
		return Member{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "self_grant_change"})
	}
	return runTxValue(ctx, s, func(tx pgx.Tx) (Member, error) {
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
		current.AppIDs = normalizeAppIDs(appIDs)
		version, err := sqlkit.QueryScalar[int](ctx, tx, `
			UPDATE workspace_members
			SET app_ids = $3, version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
			RETURNING version`, workspaceID, targetID, current.AppIDs)
		if err != nil {
			return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.member.update", TargetKind: "member", TargetID: targetID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"app_ids": current.AppIDs},
		}); err != nil {
			return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		current.Version = version
		return current, nil
	})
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
	return runTxValue(ctx, s, func(tx pgx.Tx) (Member, error) {
		current, currentPermissions, err := loadMemberWithPermsForUpdate(ctx, tx, workspaceID, targetID)
		if err != nil {
			return Member{}, err
		}
		if err := checkVersion(ifMatch, current.Version); err != nil {
			return Member{}, err
		}
		if current.Role == v1.RoleSuperAdmin {
			return Member{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "superadmin_requires_transfer"})
		}
		if (role == string(v1.RoleAdmin) || current.Role == v1.RoleAdmin) && actorRole != v1.RoleSuperAdmin {
			return Member{}, v1.NewAPIError(v1.ErrRoleRequired, map[string]any{"reason": "superadmin_required"})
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
		version, err := sqlkit.QueryScalar[int](ctx, tx, `
			UPDATE workspace_members
			SET role = $3, role_id = $4, version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
			RETURNING version`, workspaceID, targetID, role, sqlkit.NullString(roleID))
		if err != nil {
			return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.member.role.update", TargetKind: "member", TargetID: targetID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"role": role, "role_id": roleID, "role_name": roleName,
				"previous_role": string(current.Role), "previous_role_id": current.RoleID,
			},
		}); err != nil {
			return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		current.Role = v1.UserRole(role)
		current.RoleID = roleID
		current.RoleName = roleName
		current.Version = version
		return current, nil
	})
}

// RemoveMember removes a member or lets them leave. Superadmin must transfer first.
func (s *Service) RemoveMember(ctx context.Context, workspaceID, actorID, targetID string, meta RequestMeta) error {
	return s.runTx(ctx, func(tx pgx.Tx) error {
		current, err := loadMemberForUpdate(ctx, tx, workspaceID, targetID)
		if err != nil {
			return err
		}
		if current.Role == v1.RoleSuperAdmin {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "superadmin_requires_transfer"})
		}
		var batch pgx.Batch
		batch.Queue(`
			UPDATE workspace_members SET removed_at = now(), version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL`, workspaceID, targetID)
		// Clear personal agent grants and pending email invitations alongside the membership.
		batch.Queue(`
			DELETE FROM agent_permission_grants WHERE workspace_id = $1 AND user_id = $2`,
			workspaceID, targetID)
		batch.Queue(`
			UPDATE workspace_invitations SET revoked_at = now()
			WHERE workspace_id = $1 AND lower(email) = lower($2)
			  AND accepted_at IS NULL AND revoked_at IS NULL`, workspaceID, current.Email)
		if err := sqlkit.ExecBatch(ctx, tx, &batch); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.member.remove", TargetKind: "member", TargetID: targetID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"self": actorID == targetID},
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
}

// TransferSuperAdmin transfers superadmin within a single transaction.
func (s *Service) TransferSuperAdmin(ctx context.Context, workspaceID, actorID, targetID string, meta RequestMeta) (Member, error) {
	if actorID == targetID {
		return s.member(ctx, workspaceID, targetID)
	}
	return runTxValue(ctx, s, func(tx pgx.Tx) (Member, error) {
		actor, err := loadMemberForUpdate(ctx, tx, workspaceID, actorID)
		if err != nil {
			return Member{}, err
		}
		if actor.Role != v1.RoleSuperAdmin {
			return Member{}, v1.NewAPIError(v1.ErrRoleRequired, nil)
		}
		target, err := loadMemberForUpdate(ctx, tx, workspaceID, targetID)
		if err != nil {
			return Member{}, err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE workspace_members SET role = 'admin', role_id = NULL, version = version + 1, updated_at = now()
			 WHERE workspace_id = $1 AND user_id = $2`, workspaceID, actorID); err != nil {
			return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		version, err := sqlkit.QueryScalar[int](ctx, tx,
			`UPDATE workspace_members SET role = 'superadmin', role_id = NULL, version = version + 1, updated_at = now()
			 WHERE workspace_id = $1 AND user_id = $2 RETURNING version`, workspaceID, targetID)
		if err != nil {
			return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.role.transfer", TargetKind: "member", TargetID: targetID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		target.Role = v1.RoleSuperAdmin
		target.RoleID = ""
		target.RoleName = ""
		target.Version = version
		return target, nil
	})
}

func (s *Service) member(ctx context.Context, workspaceID, userID string) (Member, error) {
	item, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil), memberSelectFrom+`
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL`,
		scanMember, workspaceID, userID)
	if err != nil {
		return Member{}, dbOrAPI(err, v1.ErrInternal)
	}
	return item, nil
}

func scanMember(row sqlkit.Scanner) (Member, error) {
	var member Member
	var role string
	if err := row.Scan(&member.UserID, &member.DisplayName, &member.Email, &member.Locale,
		&member.Avatar, &member.AvatarColor, &role, &member.RoleID, &member.RoleName,
		&member.AppIDs, &member.Version, &member.JoinedAt); err != nil {
		return Member{}, err
	}
	member.Role = v1.UserRole(role)
	return member, nil
}

func loadMemberForUpdate(ctx context.Context, tx pgx.Tx, workspaceID, userID string) (Member, error) {
	item, err := sqlkit.QueryOneOrNotFound(ctx, tx, v1.NewAPIError(v1.ErrNotFound, nil), memberSelectFrom+`
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL
		FOR UPDATE OF m`, scanMember, workspaceID, userID)
	if err != nil {
		return Member{}, dbOrAPI(err, v1.ErrInternal)
	}
	return item, nil
}

// loadMemberWithPermsForUpdate locks the member row and resolves effective permissions in a single query.
func loadMemberWithPermsForUpdate(ctx context.Context, tx pgx.Tx, workspaceID, userID string) (Member, []v1.PermissionPoint, error) {
	var member Member
	var role string
	var points []string
	err := tx.QueryRow(ctx, `
		SELECT m.user_id, u.display_name, u.email, u.locale, coalesce(u.avatar, ''), coalesce(u.avatar_color, ''),
		       m.role, coalesce(m.role_id::text, ''), coalesce(r.name, ''), m.app_ids, m.version, m.joined_at,
		       coalesce(r.permission_points, '{}')
		FROM workspace_members m
		JOIN users u ON u.id = m.user_id
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL
		FOR UPDATE OF m`, workspaceID, userID).Scan(
		&member.UserID, &member.DisplayName, &member.Email, &member.Locale,
		&member.Avatar, &member.AvatarColor, &role, &member.RoleID, &member.RoleName,
		&member.AppIDs, &member.Version, &member.JoinedAt, &points)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return Member{}, nil, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Member{}, nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	member.Role = v1.UserRole(role)
	return member, effectivePermissions(member.Role, member.RoleID, points), nil
}

func normalizeAppIDs(appIDs []string) []string {
	seen := make(map[string]struct{}, len(appIDs))
	out := make([]string, 0, len(appIDs))
	for _, appID := range appIDs {
		appID = strings.TrimSpace(appID)
		if appID == "" || len(appID) > 200 || len(out) >= 500 {
			continue
		}
		if _, ok := seen[appID]; ok {
			continue
		}
		seen[appID] = struct{}{}
		out = append(out, appID)
	}
	return out
}
