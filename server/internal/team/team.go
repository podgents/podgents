// Package team implements workspaces, members, roles, app authorization, invitations and workspace lifecycle.
//
// Rules:
//   - Roles apply only within their workspace; removing a member or revoking an app authorization takes effect immediately for subsequent requests.
//   - A workspace has at most one active superadmin; superadmin identity changes only through atomic transfer.
//   - An invitation grants no membership until accepted; only a digest of the token is stored.
//   - Workspace deletion first summarizes impact and blockers, then closes out each resource module; external machines/clusters are only unbound, never destroyed.
package team

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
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
	rows, err := s.pool.Query(ctx, `
		SELECT w.id, w.name, m.role, coalesce(m.role_id::text, ''), coalesce(r.name, ''),
		       coalesce(r.permission_points, '{}'),
		       (SELECT count(*) FROM workspace_members wm
		         WHERE wm.workspace_id = w.id AND wm.removed_at IS NULL)
		FROM workspace_members m
		JOIN workspaces w ON w.id = m.workspace_id
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.user_id = $1 AND m.removed_at IS NULL AND w.deleted_at IS NULL
		ORDER BY m.joined_at`, userID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]Summary, 0)
	for rows.Next() {
		var item Summary
		var role, roleID, roleName string
		var points []string
		if err := rows.Scan(&item.ID, &item.Name, &role, &roleID, &roleName, &points, &item.MemberCount); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.Role = v1.UserRole(role)
		item.RoleID = roleID
		item.RoleName = roleName
		item.Permissions = permissionStrings(effectivePermissions(item.Role, roleID, points))
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// Create creates a workspace; the creator becomes superadmin.
func (s *Service) Create(ctx context.Context, userID, name string, meta RequestMeta) (Workspace, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return Workspace{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Workspace{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var workspace Workspace
	var settings []byte
	err = tx.QueryRow(ctx, `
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
	if err := tx.Commit(ctx); err != nil {
		return Workspace{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	workspace.Role = v1.RoleSuperAdmin
	workspace.Permissions = permissionStrings(v1.PresetPermissionPoints(v1.RoleSuperAdmin))
	workspace.MemberCount = 1
	workspace.Settings = decodeSettings(settings)
	return workspace, nil
}

// Get returns workspace details; the caller must have already verified workspace membership.
func (s *Service) Get(ctx context.Context, workspaceID, userID string) (Workspace, error) {
	var workspace Workspace
	var role, roleID, roleName string
	var points []string
	var settings []byte
	err := s.pool.QueryRow(ctx, `
		SELECT w.id, w.name, m.role, coalesce(m.role_id::text, ''), coalesce(r.name, ''),
		       coalesce(r.permission_points, '{}'), w.version, w.settings, w.deletion_state, w.created_at,
		       (SELECT count(*) FROM workspace_members wm
		         WHERE wm.workspace_id = w.id AND wm.removed_at IS NULL)
		FROM workspaces w
		JOIN workspace_members m ON m.workspace_id = w.id
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE w.id = $1 AND w.deleted_at IS NULL AND m.user_id = $2 AND m.removed_at IS NULL`,
		workspaceID, userID,
	).Scan(&workspace.ID, &workspace.Name, &role, &roleID, &roleName, &points,
		&workspace.Version, &settings, &workspace.DeletionState, &workspace.CreatedAt, &workspace.MemberCount)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Workspace{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Workspace{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	workspace.Role = v1.UserRole(role)
	workspace.RoleID = roleID
	workspace.RoleName = roleName
	workspace.Permissions = permissionStrings(effectivePermissions(workspace.Role, roleID, points))
	workspace.Settings = decodeSettings(settings)
	return workspace, nil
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Workspace{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var version int
	err = tx.QueryRow(ctx, `
		UPDATE workspaces SET name = $2, settings = $3, version = version + 1, updated_at = now()
		WHERE id = $1 AND deleted_at IS NULL
		RETURNING version`, workspaceID, current.Name, encodedSettings).Scan(&version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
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
	if err := tx.Commit(ctx); err != nil {
		return Workspace{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	current.Version = version
	return current, nil
}

// ListMembers returns active members (removed ones excluded).
func (s *Service) ListMembers(ctx context.Context, workspaceID string) ([]Member, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.user_id, u.display_name, u.email, u.locale, coalesce(u.avatar, ''), coalesce(u.avatar_color, ''),
		       m.role, coalesce(m.role_id::text, ''), coalesce(r.name, ''), m.app_ids, m.version, m.joined_at
		FROM workspace_members m
		JOIN users u ON u.id = m.user_id
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND m.removed_at IS NULL
		ORDER BY m.joined_at`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]Member, 0)
	for rows.Next() {
		member, err := scanMember(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, member)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// UpdateMember changes app authorizations. Role changes go through UpdateMemberRole.
func (s *Service) UpdateMember(ctx context.Context, workspaceID, actorID, targetID string, appIDs []string, ifMatch *int, meta RequestMeta) (Member, error) {
	if actorID == targetID {
		return Member{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "self_grant_change"})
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
	current.AppIDs = normalizeAppIDs(appIDs)
	var version int
	err = tx.QueryRow(ctx, `
		UPDATE workspace_members
		SET app_ids = $3, version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
		RETURNING version`, workspaceID, targetID, current.AppIDs).Scan(&version)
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
	if err := tx.Commit(ctx); err != nil {
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	current.Version = version
	return current, nil
}

// RemoveMember removes a member or lets them leave. Superadmin must transfer first.
func (s *Service) RemoveMember(ctx context.Context, workspaceID, actorID, targetID string, meta RequestMeta) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	current, err := loadMemberForUpdate(ctx, tx, workspaceID, targetID)
	if err != nil {
		return err
	}
	if current.Role == v1.RoleSuperAdmin {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "superadmin_requires_transfer"})
	}
	if _, err := tx.Exec(ctx, `
		UPDATE workspace_members SET removed_at = now(), version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL`, workspaceID, targetID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	// Personal grants are cleared with the membership: rejoining is a new identity and must not carry over old agent grants.
	if _, err := tx.Exec(ctx, `
		DELETE FROM agent_permission_grants WHERE workspace_id = $1 AND user_id = $2`,
		workspaceID, targetID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	// Pending invitations for this member are also revoked so an old link cannot be used after removal.
	if _, err := tx.Exec(ctx, `
		UPDATE workspace_invitations SET revoked_at = now()
		WHERE workspace_id = $1 AND lower(email) = lower($2)
		  AND accepted_at IS NULL AND revoked_at IS NULL`, workspaceID, current.Email); err != nil {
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
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// TransferSuperAdmin transfers superadmin within a single transaction.
func (s *Service) TransferSuperAdmin(ctx context.Context, workspaceID, actorID, targetID string, meta RequestMeta) (Member, error) {
	if actorID == targetID {
		current, err := s.member(ctx, workspaceID, targetID)
		if err != nil {
			return Member{}, err
		}
		return current, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Member{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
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
	var version int
	if err := tx.QueryRow(ctx,
		`UPDATE workspace_members SET role = 'superadmin', role_id = NULL, version = version + 1, updated_at = now()
		 WHERE workspace_id = $1 AND user_id = $2 RETURNING version`, workspaceID, targetID,
	).Scan(&version); err != nil {
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.role.transfer", TargetKind: "member", TargetID: targetID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	target.Role = v1.RoleSuperAdmin
	target.Version = version
	return target, nil
}

// CreateInvitation creates an invitation. It grants no access; membership begins after acceptance.
// Without an email it creates a share-link invitation that can be accepted repeatedly.
// The invited role must fit inside the inviter's own permissions; admin appointment stays with the superadmin.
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

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CreatedInvitation{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if email != "" {
		var existingMember bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM workspace_members m JOIN users u ON u.id = m.user_id
				WHERE m.workspace_id = $1 AND lower(u.email) = $2 AND m.removed_at IS NULL
			)`, workspaceID, email).Scan(&existingMember); err != nil {
			return CreatedInvitation{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if existingMember {
			return CreatedInvitation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "already_member"})
		}
		// An expired invitation is neither listed nor usable, but it still holds the pending slot
		// for its email: end it so the address can be invited again.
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
		workspaceID, email, role, nullableRoleID(roleID), digest, actorID, expires,
	).Scan(&invitation.ID, &invitation.Email, &roleValue, &invitation.RoleID,
		&invitation.InvitedBy, &invitation.CreatedAt, &invitation.ExpiresAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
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
	if err := tx.Commit(ctx); err != nil {
		return CreatedInvitation{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return CreatedInvitation{
		Invitation: invitation,
		Token:      token,
		AcceptPath: "/invitations/accept",
	}, nil
}

// ListInvitations returns pending invitations; tokens are never echoed back.
func (s *Service) ListInvitations(ctx context.Context, workspaceID string) ([]Invitation, error) {
	rows, err := s.pool.Query(ctx, `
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
		ORDER BY i.created_at DESC`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]Invitation, 0)
	for rows.Next() {
		var item Invitation
		var role, state string
		if err := rows.Scan(&item.ID, &item.Email, &role, &item.RoleID, &item.RoleName,
			&item.InvitedBy, &item.CreatedAt, &item.ExpiresAt, &state); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.Role = v1.UserRole(role)
		item.State = state
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// RevokeInvitation revokes a pending invitation.
func (s *Service) RevokeInvitation(ctx context.Context, workspaceID, actorID, invitationID string, meta RequestMeta) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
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
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// PreviewInvitation describes a valid invitation so the invitee can decide whether to join.
// A share link stays available after each acceptance; an email invitation is single use.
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
		if errors.Is(err, pgx.ErrNoRows) {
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

// AcceptInvitation validates the token and creates membership. Email invitations also
// require the signed-in email to match; share links join whoever accepts them.
func (s *Service) AcceptInvitation(ctx context.Context, token, userID string, meta RequestMeta) (Member, error) {
	if strings.TrimSpace(token) == "" {
		return Member{}, v1.NewAPIError(v1.ErrInvitationInvalid, nil)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Member{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var invitation Invitation
	var workspaceID, role string
	var expiresAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT i.id, i.workspace_id, coalesce(i.email, ''), i.role, coalesce(i.role_id::text, ''), coalesce(r.name, ''), i.expires_at
		FROM workspace_invitations i
		LEFT JOIN workspace_roles r ON r.id = i.role_id AND r.workspace_id = i.workspace_id
		WHERE i.token_hash = $1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL
		FOR UPDATE OF i`, invitationDigest(token),
	).Scan(&invitation.ID, &workspaceID, &invitation.Email, &role, &invitation.RoleID,
		&invitation.RoleName, &expiresAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Member{}, v1.NewAPIError(v1.ErrInvitationInvalid, nil)
		}
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if !s.now().Before(expiresAt.UTC()) {
		return Member{}, v1.NewAPIError(v1.ErrInvitationInvalid, map[string]any{"reason": "invitation_expired"})
	}
	var userEmail string
	if err := tx.QueryRow(ctx, `SELECT email FROM users WHERE id = $1 AND disabled_at IS NULL`, userID).Scan(&userEmail); err != nil {
		return Member{}, v1.NewAPIError(v1.ErrUnauthorized, nil)
	}
	if invitation.Email != "" && identity.NormalizeEmail(userEmail) != identity.NormalizeEmail(invitation.Email) {
		return Member{}, v1.NewAPIError(v1.ErrInvitationInvalid, map[string]any{"reason": "email_mismatch"})
	}

	// Following a share link while already a member is a no-op that keeps the current role and app access.
	if invitation.Email == "" {
		var alreadyMember bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM workspace_members
				WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
			)`, workspaceID, userID).Scan(&alreadyMember); err != nil {
			return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if alreadyMember {
			member, err := loadMemberForUpdate(ctx, tx, workspaceID, userID)
			if err != nil {
				return Member{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			return member, nil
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
		workspaceID, userID, role, nullableRoleID(invitation.RoleID)); err != nil {
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	// Email invitations are single use; share links stay pending for the next visitor.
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
	member, err := loadMemberForUpdate(ctx, tx, workspaceID, userID)
	if err != nil {
		return Member{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return member, nil
}

func (s *Service) member(ctx context.Context, workspaceID, userID string) (Member, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT m.user_id, u.display_name, u.email, u.locale, coalesce(u.avatar, ''), coalesce(u.avatar_color, ''),
		       m.role, coalesce(m.role_id::text, ''), coalesce(r.name, ''), m.app_ids, m.version, m.joined_at
		FROM workspace_members m
		JOIN users u ON u.id = m.user_id
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL`, workspaceID, userID)
	member, err := scanMember(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Member{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return member, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanMember(row scanner) (Member, error) {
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
	row := tx.QueryRow(ctx, `
		SELECT m.user_id, u.display_name, u.email, u.locale, coalesce(u.avatar, ''), coalesce(u.avatar_color, ''),
		       m.role, coalesce(m.role_id::text, ''), coalesce(r.name, ''), m.app_ids, m.version, m.joined_at
		FROM workspace_members m
		JOIN users u ON u.id = m.user_id
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL
		FOR UPDATE OF m`, workspaceID, userID)
	member, err := scanMember(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Member{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Member{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return member, nil
}

func checkVersion(ifMatch *int, actual int) error {
	if ifMatch == nil || *ifMatch == actual {
		return nil
	}
	return v1.NewAPIError(v1.ErrPrecondition, map[string]any{
		"expected": actual, "actual": *ifMatch,
	})
}

func normalizeAppIDs(appIDs []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(appIDs))
	for _, appID := range appIDs {
		appID = strings.TrimSpace(appID)
		if appID == "" || len(appID) > 200 || seen[appID] || len(out) >= 500 {
			continue
		}
		seen[appID] = true
		out = append(out, appID)
	}
	return out
}

func decodeSettings(raw []byte) map[string]any {
	out := map[string]any{}
	if len(raw) == 0 {
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	return out
}

// newInvitationToken uses the same implementation as identity tokens to keep entropy and prefix style consistent.
func newInvitationToken() (string, []byte, error) {
	return identity.NewToken(identity.InvitationTokenPrefix)
}

func invitationDigest(token string) []byte {
	return identity.TokenDigest(token)
}
