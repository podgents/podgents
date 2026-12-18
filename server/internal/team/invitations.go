package team

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Invitation is a pending invitation (without the token). An empty email marks a
// share-link invitation that any signed-in visitor can accept more than once.
type Invitation struct {
	ID        string      `json:"id"`
	Email     string      `json:"email,omitempty"`
	Role      v1.UserRole `json:"role"`
	RoleID    string      `json:"role_id,omitempty"`
	RoleName  string      `json:"role_name,omitempty"`
	State     string      `json:"state"`
	InvitedBy string      `json:"invited_by"`
	CreatedAt time.Time   `json:"created_at"`
	ExpiresAt time.Time   `json:"expires_at"`
}

// InvitationPreview describes an invitation to a visitor who is about to join.
type InvitationPreview struct {
	WorkspaceID   string      `json:"workspace_id"`
	WorkspaceName string      `json:"workspace_name"`
	Role          v1.UserRole `json:"role"`
	RoleID        string      `json:"role_id,omitempty"`
	RoleName      string      `json:"role_name,omitempty"`
	InvitedByName string      `json:"invited_by_name"`
	Kind          string      `json:"kind"`
	ExpiresAt     time.Time   `json:"expires_at"`
}

// CreatedInvitation carries the token once in the create response.
type CreatedInvitation struct {
	Invitation
	Token      string `json:"token"`
	AcceptPath string `json:"accept_path"`
}

// CreateInvitation creates an email or reusable share-link invitation bounded by the actor's permissions.
func (s *Service) CreateInvitation(ctx context.Context, workspaceID, actorID, email, role, roleID string,
	actorRole v1.UserRole, actorPermissions []v1.PermissionPoint, meta RequestMeta) (CreatedInvitation, error) {
	email = identity.NormalizeEmail(email)
	if email != "" {
		if err := identity.ValidateEmail(email); err != nil {
			return CreatedInvitation{}, err
		}
	}
	switch role {
	case string(v1.RoleAdmin), string(v1.RoleMember):
	case string(v1.RoleSuperAdmin):
		return CreatedInvitation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "role", "reason": "superadmin_requires_transfer",
		})
	default:
		return CreatedInvitation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "role"})
	}
	if role == string(v1.RoleAdmin) {
		if roleID != "" {
			return CreatedInvitation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "role_id"})
		}
		if actorRole != v1.RoleSuperAdmin {
			return CreatedInvitation{}, v1.NewAPIError(v1.ErrRoleRequired, map[string]any{"reason": "superadmin_required"})
		}
	}

	return runTxValue(ctx, s, func(tx pgx.Tx) (CreatedInvitation, error) {
		if email != "" {
			existingMember, err := sqlkit.QueryScalar[bool](ctx, tx, `
				SELECT EXISTS (
					SELECT 1 FROM workspace_members m JOIN users u ON u.id = m.user_id
					WHERE m.workspace_id = $1 AND lower(u.email) = $2 AND m.removed_at IS NULL
				)`, workspaceID, email)
			if err != nil {
				return CreatedInvitation{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if existingMember {
				return CreatedInvitation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "already_member"})
			}
			// Retire expired pending invitations for this email so it can be re-invited.
			if _, err := tx.Exec(ctx, `
				UPDATE workspace_invitations SET revoked_at = now()
				WHERE workspace_id = $1 AND lower(email) = $2
				  AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at <= now()`,
				workspaceID, email); err != nil {
				return CreatedInvitation{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}

		roleName := ""
		if roleID == "" {
			if err := requireRoleWithinActor(permissionStrings(v1.PresetPermissionPoints(v1.UserRole(role))), actorPermissions); err != nil {
				return CreatedInvitation{}, err
			}
		} else {
			custom, err := loadCustomRoleForUpdate(ctx, tx, workspaceID, roleID)
			if err != nil {
				return CreatedInvitation{}, err
			}
			if err := requireRoleWithinActor(custom.PermissionPoints, actorPermissions); err != nil {
				return CreatedInvitation{}, err
			}
			roleName = custom.Name
		}

		token, digest, err := newInvitationToken()
		if err != nil {
			return CreatedInvitation{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		expires := s.now().Add(s.invitationTTL)
		var invitation Invitation
		var roleValue string
		err = tx.QueryRow(ctx, `
			INSERT INTO workspace_invitations (workspace_id, email, role, role_id, token_hash, invited_by, expires_at)
			VALUES ($1, NULLIF($2, ''), $3, $4, $5, $6, $7)
			RETURNING id, coalesce(email, ''), role, coalesce(role_id::text, ''), invited_by, created_at, expires_at`,
			workspaceID, email, role, sqlkit.NullString(roleID), digest, actorID, expires,
		).Scan(&invitation.ID, &invitation.Email, &roleValue, &invitation.RoleID,
			&invitation.InvitedBy, &invitation.CreatedAt, &invitation.ExpiresAt)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return CreatedInvitation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "invitation_exists"})
			}
			return CreatedInvitation{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		invitation.Role = v1.UserRole(roleValue)
		invitation.RoleName = roleName
		invitation.State = "pending"
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.invitation.create", TargetKind: "invitation", TargetID: invitation.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"role": role, "role_id": roleID, "link": email == ""},
		}); err != nil {
			return CreatedInvitation{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return CreatedInvitation{
			Invitation: invitation,
			Token:      token,
			AcceptPath: "/invitations/accept",
		}, nil
	})
}

// ListInvitations returns pending invitations; tokens are never echoed back.
func (s *Service) ListInvitations(ctx context.Context, workspaceID string) ([]Invitation, error) {
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT i.id, coalesce(i.email, ''), i.role, coalesce(i.role_id::text, ''), coalesce(r.name, ''),
		       i.invited_by, i.created_at, i.expires_at,
		       CASE
		         WHEN i.revoked_at IS NOT NULL THEN 'revoked'
		         WHEN i.accepted_at IS NOT NULL THEN 'accepted'
		         WHEN i.expires_at <= now() THEN 'expired'
		         ELSE 'pending'
		       END
		FROM workspace_invitations i
		LEFT JOIN workspace_roles r ON r.id = i.role_id AND r.workspace_id = i.workspace_id
		WHERE i.workspace_id = $1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > now()
		ORDER BY i.created_at DESC`, func(row sqlkit.Scanner) (Invitation, error) {
		var item Invitation
		var role string
		if err := row.Scan(&item.ID, &item.Email, &role, &item.RoleID, &item.RoleName,
			&item.InvitedBy, &item.CreatedAt, &item.ExpiresAt, &item.State); err != nil {
			return Invitation{}, err
		}
		item.Role = v1.UserRole(role)
		return item, nil
	}, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return items, nil
}

// RevokeInvitation revokes a pending invitation.
func (s *Service) RevokeInvitation(ctx context.Context, workspaceID, actorID, invitationID string, meta RequestMeta) error {
	return s.runTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE workspace_invitations SET revoked_at = now()
			WHERE id = $1 AND workspace_id = $2 AND accepted_at IS NULL AND revoked_at IS NULL`,
			invitationID, workspaceID)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if tag.RowsAffected() == 0 {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.invitation.revoke", TargetKind: "invitation", TargetID: invitationID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
}

// PreviewInvitation describes a valid invitation so the invitee can decide whether to join.
func (s *Service) PreviewInvitation(ctx context.Context, token string) (InvitationPreview, error) {
	if strings.TrimSpace(token) == "" {
		return InvitationPreview{}, v1.NewAPIError(v1.ErrInvitationInvalid, nil)
	}
	var preview InvitationPreview
	var role, email string
	var acceptedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT i.workspace_id, w.name, i.role, coalesce(i.role_id::text, ''), coalesce(r.name, ''),
		       coalesce(u.display_name, ''), coalesce(i.email, ''), i.accepted_at, i.expires_at
		FROM workspace_invitations i
		JOIN workspaces w ON w.id = i.workspace_id
		JOIN users u ON u.id = i.invited_by
		LEFT JOIN workspace_roles r ON r.id = i.role_id AND r.workspace_id = i.workspace_id
		WHERE i.token_hash = $1 AND i.revoked_at IS NULL AND w.deleted_at IS NULL`,
		invitationDigest(token),
	).Scan(&preview.WorkspaceID, &preview.WorkspaceName, &role, &preview.RoleID, &preview.RoleName,
		&preview.InvitedByName, &email, &acceptedAt, &preview.ExpiresAt)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return InvitationPreview{}, v1.NewAPIError(v1.ErrInvitationInvalid, nil)
		}
		return InvitationPreview{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if !s.now().Before(preview.ExpiresAt.UTC()) {
		return InvitationPreview{}, v1.NewAPIError(v1.ErrInvitationInvalid, map[string]any{"reason": "invitation_expired"})
	}
	if preview.RoleID != "" && preview.RoleName == "" {
		return InvitationPreview{}, v1.NewAPIError(v1.ErrInvitationInvalid, map[string]any{"reason": "role_deleted"})
	}
	preview.Role = v1.UserRole(role)
	preview.Kind = "link"
	if email != "" {
		preview.Kind = "email"
		if acceptedAt != nil {
			return InvitationPreview{}, v1.NewAPIError(v1.ErrInvitationInvalid, nil)
		}
	}
	return preview, nil
}

// AcceptInvitation validates the token and creates membership.
func (s *Service) AcceptInvitation(ctx context.Context, token, userID string, meta RequestMeta) (Member, error) {
	if strings.TrimSpace(token) == "" {
		return Member{}, v1.NewAPIError(v1.ErrInvitationInvalid, nil)
	}
	return runTxValue(ctx, s, func(tx pgx.Tx) (Member, error) {
		var invitation Invitation
		var workspaceID, role string
		var expiresAt time.Time
		err := tx.QueryRow(ctx, `
			SELECT i.id, i.workspace_id, coalesce(i.email, ''), i.role, coalesce(i.role_id::text, ''), coalesce(r.name, ''), i.expires_at
			FROM workspace_invitations i
			LEFT JOIN workspace_roles r ON r.id = i.role_id AND r.workspace_id = i.workspace_id
			WHERE i.token_hash = $1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL
			FOR UPDATE OF i`, invitationDigest(token),
		).Scan(&invitation.ID, &workspaceID, &invitation.Email, &role, &invitation.RoleID,
			&invitation.RoleName, &expiresAt)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return Member{}, v1.NewAPIError(v1.ErrInvitationInvalid, nil)
			}
			return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if !s.now().Before(expiresAt.UTC()) {
			return Member{}, v1.NewAPIError(v1.ErrInvitationInvalid, map[string]any{"reason": "invitation_expired"})
		}
		userEmail, err := sqlkit.QueryScalar[string](ctx, tx, `SELECT email FROM users WHERE id = $1 AND disabled_at IS NULL`, userID)
		if err != nil {
			return Member{}, v1.NewAPIError(v1.ErrUnauthorized, nil)
		}
		if invitation.Email != "" && identity.NormalizeEmail(userEmail) != identity.NormalizeEmail(invitation.Email) {
			return Member{}, v1.NewAPIError(v1.ErrInvitationInvalid, map[string]any{"reason": "email_mismatch"})
		}

		// Following a share link while already a member preserves the existing role and app access.
		if invitation.Email == "" {
			existing, err := loadMemberForUpdate(ctx, tx, workspaceID, userID)
			if err == nil {
				return existing, nil
			}
			var apiErr v1.APIError
			if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrNotFound {
				return Member{}, err
			}
		}

		if invitation.RoleID != "" && invitation.RoleName == "" {
			return Member{}, v1.NewAPIError(v1.ErrInvitationInvalid, map[string]any{"reason": "role_deleted"})
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO workspace_members (workspace_id, user_id, role, role_id)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (workspace_id, user_id) DO UPDATE
			SET removed_at = NULL, role = EXCLUDED.role, role_id = EXCLUDED.role_id, app_ids = '{}',
			    version = workspace_members.version + 1, joined_at = now(), updated_at = now()`,
			workspaceID, userID, role, sqlkit.NullString(invitation.RoleID)); err != nil {
			return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if invitation.Email != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE workspace_invitations SET accepted_at = now(), accepted_user_id = $2 WHERE id = $1`,
				invitation.ID, userID); err != nil {
				return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: userID,
			Action: "workspace.invitation.accept", TargetKind: "invitation", TargetID: invitation.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return loadMemberForUpdate(ctx, tx, workspaceID, userID)
	})
}

func newInvitationToken() (string, []byte, error) {
	return identity.NewToken(identity.InvitationTokenPrefix)
}

func invitationDigest(token string) []byte {
	return identity.TokenDigest(token)
}
