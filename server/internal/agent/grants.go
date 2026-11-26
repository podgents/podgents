package agent

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/audit"
)

// Agent operation grants are stored per (agent, user).
//
// Rules:
//   - Grants follow the user: for the same agent, each user only sees and edits their own;
//     the creator's grant is not shared publicly, other users must grant themselves.
//   - A grant cannot exceed the user's own permissions: points must be in the user's effective role permissions;
//     app-related points are checked again against the user's app grant at execution time,
//     and missing qualification goes through one-time escalation.
//   - Grants are not part of config versions: revocation applies to subsequent tool requests
//     immediately; config versions describe the execution surface only.
type PermissionGrant struct {
	AgentID string `json:"agent_id"`
	UserID  string `json:"user_id"`
	// PermissionPoints is the user's grant for this agent; empty when not granted.
	PermissionPoints []string `json:"permission_points"`
	// GrantablePermissionPoints lists points the user's role may select; the UI uses it to disable points outside the user's permissions.
	GrantablePermissionPoints []string `json:"grantable_permission_points"`
	// CanUse reports whether the user can trigger this agent (public in the same workspace / private creator or work assigned by the creator).
	CanUse    bool       `json:"can_use"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// GrantWrite is the request body for updating the user's own grant.
type GrantWrite struct {
	PermissionPoints []string `json:"permission_points"`
}

// PermissionGrant returns the caller's own grant for this agent.
func (s *Service) PermissionGrant(ctx context.Context, workspaceID, agentID, userID string, managesAny bool) (PermissionGrant, error) {
	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return PermissionGrant{}, err
	}
	if row.Visibility != "public" && row.CreatedBy != userID && !managesAny {
		return PermissionGrant{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	_, permissions, _, member, err := s.membership(ctx, workspaceID, userID)
	if err != nil {
		return PermissionGrant{}, err
	}
	if !member {
		return PermissionGrant{}, v1.NewAPIError(v1.ErrWorkspaceScope, map[string]any{
			"reason": "requester is not an active member",
		})
	}
	points, updatedAt, err := s.loadGrant(ctx, s.pool, workspaceID, row.ID, userID)
	if err != nil {
		return PermissionGrant{}, err
	}
	return PermissionGrant{
		AgentID:                   row.ID,
		UserID:                    userID,
		PermissionPoints:          points,
		GrantablePermissionPoints: grantablePoints(permissions),
		CanUse:                    canUseAgent(row, userID),
		UpdatedAt:                 updatedAt,
	}, nil
}

// SetPermissionGrant overwrites the user's own grant for this agent; it only changes the caller's own grant and cannot exceed the caller's role.
func (s *Service) SetPermissionGrant(ctx context.Context, workspaceID, agentID, userID string,
	in GrantWrite, meta RequestMeta) (PermissionGrant, error) {
	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return PermissionGrant{}, err
	}
	_, permissions, _, member, err := s.membership(ctx, workspaceID, userID)
	if err != nil {
		return PermissionGrant{}, err
	}
	if !member {
		return PermissionGrant{}, v1.NewAPIError(v1.ErrWorkspaceScope, map[string]any{
			"reason": "requester is not an active member",
		})
	}
	// The grant UI assigns the user's own permissions: anyone who cannot use this agent (admins included) has nothing to grant.
	if !canUseAgent(row, userID) {
		return PermissionGrant{}, v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{
			"reason": "agent_usage_denied",
		})
	}
	points, err := normalizePermissionPoints(in.PermissionPoints)
	if err != nil {
		return PermissionGrant{}, err
	}
	if err := requireGrantable(permissions, points); err != nil {
		return PermissionGrant{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PermissionGrant{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var updatedAt time.Time
	if err := tx.QueryRow(ctx, `
		INSERT INTO agent_permission_grants (workspace_id, agent_id, user_id, permission_points)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (agent_id, user_id) DO UPDATE
		SET permission_points = EXCLUDED.permission_points, updated_at = now()
		RETURNING updated_at`, workspaceID, row.ID, userID, points).Scan(&updatedAt); err != nil {
		return PermissionGrant{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: userID,
		Action: "agent.permission_grant.update", TargetKind: "agent", TargetID: row.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"permission_points": points, "count": len(points)},
	}); err != nil {
		return PermissionGrant{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	// Revoking a point immediately voids pending escalation requests for it: a late approval cannot revive them.
	voided, err := voidRevokedOperations(ctx, tx, workspaceID, row.ID, userID, points, row.Enabled)
	if err != nil {
		return PermissionGrant{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return PermissionGrant{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitVoided(ctx, workspaceID, voided, "permission_revoked", meta)

	return PermissionGrant{
		AgentID:                   row.ID,
		UserID:                    userID,
		PermissionPoints:          points,
		GrantablePermissionPoints: grantablePoints(permissions),
		CanUse:                    true,
		UpdatedAt:                 &updatedAt,
	}, nil
}

// grantPoints returns a user's personal grant for an agent; empty slice when there is no record.
func (s *Service) grantPoints(ctx context.Context, workspaceID, agentID, userID string) ([]string, error) {
	points, _, err := s.loadGrant(ctx, s.pool, workspaceID, agentID, userID)
	if err != nil {
		return nil, err
	}
	return points, nil
}

// grantsFor returns the user's grants for all agents in the workspace, keyed by agent_id.
func (s *Service) grantsFor(ctx context.Context, workspaceID, userID string) (map[string][]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT agent_id::text, permission_points FROM agent_permission_grants
		WHERE workspace_id = $1 AND user_id = $2`, workspaceID, userID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make(map[string][]string)
	for rows.Next() {
		var agentID string
		var points []string
		if err := rows.Scan(&agentID, &points); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if points == nil {
			points = []string{}
		}
		out[agentID] = points
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// grantQuerier lets the same read logic work over the pool and a transaction.
type grantQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Service) loadGrant(ctx context.Context, db grantQuerier, workspaceID, agentID, userID string) ([]string, *time.Time, error) {
	var points []string
	var updatedAt time.Time
	err := db.QueryRow(ctx, `
		SELECT permission_points, updated_at FROM agent_permission_grants
		WHERE workspace_id = $1 AND agent_id = $2 AND user_id = $3`, workspaceID, agentID, userID).
		Scan(&points, &updatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return []string{}, nil, nil
		}
		return nil, nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if points == nil {
		points = []string{}
	}
	return points, &updatedAt, nil
}

// membership reads the member's effective role, permissions and app grants; removed members lose access immediately.
func (s *Service) membership(ctx context.Context, workspaceID, userID string) (v1.UserRole, []v1.PermissionPoint, []string, bool, error) {
	if userID == "" {
		return "", nil, nil, false, nil
	}
	var role, roleID string
	var appIDs []string
	var points []string
	err := s.pool.QueryRow(ctx, `
		SELECT m.role, coalesce(m.role_id::text, ''), m.app_ids, coalesce(r.permission_points, '{}')
		FROM workspace_members m
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL`, workspaceID, userID).
		Scan(&role, &roleID, &appIDs, &points)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil, nil, false, nil
		}
		return "", nil, nil, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if appIDs == nil {
		appIDs = []string{}
	}
	return v1.UserRole(role), effectivePermissions(v1.UserRole(role), roleID, points), appIDs, true, nil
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

// canUseAgent is the display-time usage eligibility: public agents are usable in the same
// workspace, private agents only by the creator.
// Run triggering additionally considers work assigned by the creator (CheckUsage); not guessed here.
func canUseAgent(row agentRow, userID string) bool {
	return authz.CanUseAgent(authz.UsageEligibility{
		AgentWorkspaceID: row.WorkspaceID, AgentPublic: row.Visibility == "public",
		AgentOwnerID: row.CreatedBy, RequestUserID: userID, RequestWorkspaceID: row.WorkspaceID,
	}).Allowed
}

func grantablePoints(permissions []v1.PermissionPoint) []string {
	out := make([]string, 0, len(permissions))
	for _, point := range permissions {
		out = append(out, string(point))
	}
	return out
}

// requireGrantable rejects points outside the user's own permissions: a grant must not become a path to privilege escalation.
func requireGrantable(permissions []v1.PermissionPoint, points []string) error {
	for _, raw := range points {
		if _, ok := v1.PermissionSpecFor(v1.PermissionPoint(raw)); !ok {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "permission_points", "reason": "unknown_permission_point", "point": raw,
			})
		}
		if !v1.HasPermission(permissions, v1.PermissionPoint(raw)) {
			return v1.NewAPIError(v1.ErrRoleRequired, map[string]any{
				"field": "permission_points", "permission_point": raw,
				"reason": "permission_not_in_role",
			})
		}
	}
	return nil
}

// viewerAccess holds the caller's workspace eligibility and per-agent grants for one read.
// It is only used to build responses, not for authorization: tool requests are still checked live per call.
type viewerAccess struct {
	workspaceID string
	userID      string
	member      bool
	grantable   []string
	grants      map[string][]string
}

func (s *Service) viewerAccess(ctx context.Context, workspaceID, userID string) (viewerAccess, error) {
	_, permissions, _, member, err := s.membership(ctx, workspaceID, userID)
	if err != nil {
		return viewerAccess{}, err
	}
	grants, err := s.grantsFor(ctx, workspaceID, userID)
	if err != nil {
		return viewerAccess{}, err
	}
	return viewerAccess{
		workspaceID: workspaceID, userID: userID, member: member,
		grantable: grantablePoints(permissions), grants: grants,
	}, nil
}

// agentAccess is the display-time view of a single agent for the current caller.
type agentAccess struct {
	points    []string
	grantable []string
	canUse    bool
}

func (a viewerAccess) forAgent(agentID, ownerID, visibility string) agentAccess {
	points := a.grants[agentID]
	if points == nil {
		points = []string{}
	}
	return agentAccess{
		points:    points,
		grantable: a.grantable,
		canUse: a.member && authz.CanUseAgent(authz.UsageEligibility{
			AgentWorkspaceID: a.workspaceID, AgentPublic: visibility == "public",
			AgentOwnerID: ownerID, RequestUserID: a.userID,
			RequestWorkspaceID: a.workspaceID,
		}).Allowed,
	}
}
