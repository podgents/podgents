package topic

import (
	"context"
	"errors"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// memberRole returns the user's effective workspace role, or empty if not a member.
func memberRole(ctx context.Context, q sqlkit.Querier, workspaceID, userID string) (string, error) {
	role, err := sqlkit.QueryScalar[string](ctx, q, `
		SELECT role FROM workspace_members
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL`,
		workspaceID, userID)
	if sqlkit.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return role, nil
}

// memberAccess returns the member's effective role, permissions, and app grants.
func memberAccess(ctx context.Context, q sqlkit.Querier, workspaceID, userID string) (string, []v1.PermissionPoint, []string, error) {
	var role, roleID string
	var appIDs, points []string
	err := q.QueryRow(ctx, `
		SELECT m.role, coalesce(m.role_id::text, ''), m.app_ids, coalesce(r.permission_points, '{}')
		FROM workspace_members m
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL`,
		workspaceID, userID).Scan(&role, &roleID, &appIDs, &points)
	if sqlkit.IsNotFound(err) {
		return "", nil, nil, nil
	}
	if err != nil {
		return "", nil, nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if appIDs == nil {
		appIDs = []string{}
	}
	return role, effectivePermissions(v1.UserRole(role), roleID, points), appIDs, nil
}

func effectivePermissions(role v1.UserRole, roleID string, custom []string) []v1.PermissionPoint {
	if roleID == "" {
		return v1.PresetPermissionPoints(role)
	}
	return grantPoints(custom)
}

func requireMember(ctx context.Context, q sqlkit.Querier, workspaceID, userID string) error {
	role, err := memberRole(ctx, q, workspaceID, userID)
	if err != nil {
		return err
	}
	if role == "" {
		return v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	return nil
}

// loadActiveMembers batch-checks which userIDs are active workspace members.
func loadActiveMembers(ctx context.Context, q sqlkit.Querier, workspaceID string, userIDs []string) (map[string]bool, error) {
	ids := sqlkit.UniqueNonEmpty(userIDs)
	if len(ids) == 0 {
		return map[string]bool{}, nil
	}
	found, err := sqlkit.QueryScalars[string](ctx, q, `
		SELECT user_id::text FROM workspace_members
		WHERE workspace_id = $1 AND user_id = ANY($2::uuid[]) AND removed_at IS NULL`,
		workspaceID, ids)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	out := make(map[string]bool, len(found))
	for _, id := range found {
		out[id] = true
	}
	return out, nil
}

// authorizeActor validates the write actor and returns the originating user ID.
func (s *Service) authorizeActor(ctx context.Context, q sqlkit.Querier, workspaceID string, actor Actor, point v1.PermissionPoint) (string, error) {
	if actor.Kind == "" {
		return "", invalid("actor", "missing_actor")
	}
	switch actor.Kind {
	case "user":
		if actor.ID == "" {
			return "", invalid("actor", "missing_actor")
		}
		role, permissions, _, err := memberAccess(ctx, q, workspaceID, actor.ID)
		if err != nil {
			return "", err
		}
		if role == "" {
			return "", v1.NewAPIError(v1.ErrWorkspaceScope, nil)
		}
		decision := authz.Decide(authz.Actor{
			Kind: authz.ActorUser, ID: actor.ID, WorkspaceID: workspaceID,
			Role: v1.UserRole(role), Permissions: permissions,
		}, authz.Request{WorkspaceID: workspaceID, Point: point}, s.now())
		if !decision.Allowed {
			return "", deniedError(decision)
		}
		return actor.ID, nil
	case "agent":
		if actor.ID == "" || actor.UserID == "" {
			return "", invalid("actor", "missing_original_user")
		}
		role, permissions, appIDs, err := memberAccess(ctx, q, workspaceID, actor.UserID)
		if err != nil {
			return "", err
		}
		if role == "" {
			return "", v1.NewAPIError(v1.ErrWorkspaceScope, nil)
		}
		enabled, kind, err := loadAgentStatus(ctx, q, workspaceID, actor.ID)
		if err != nil {
			return "", err
		}
		if !enabled {
			return "", v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_disabled"})
		}
		var points []string
		if kind == "direct_model" {
			points = directModelGrantPoints(permissions)
		} else {
			points, err = loadAgentGrant(ctx, q, workspaceID, actor.ID, actor.UserID)
			if err != nil {
				return "", err
			}
		}
		decision := authz.Decide(authz.Actor{
			Kind: authz.ActorAgent, ID: actor.ID, WorkspaceID: workspaceID,
			Role: v1.UserRole(role), Permissions: permissions, AppIDs: appIDs,
			Capabilities: grantPoints(points),
		}, authz.Request{WorkspaceID: workspaceID, Point: point}, s.now())
		if !decision.Allowed {
			return "", deniedError(decision)
		}
		return actor.UserID, nil
	default:
		return "", invalid("actor", "unknown_actor_kind")
	}
}

func deniedError(decision authz.Decision) error {
	code := decision.Code
	if code == "" {
		code = v1.ErrForbidden
	}
	return v1.NewAPIError(code, map[string]any{"reason": decision.Reason})
}

var directModelBasePermissions = []v1.PermissionPoint{
	v1.PermTopicMessage,
	v1.PermTopicManage,
	v1.PermFileUpload,
	v1.PermFileDownload,
}

func directModelGrantPoints(permissions []v1.PermissionPoint) []string {
	out := make([]string, 0, len(directModelBasePermissions))
	for _, point := range directModelBasePermissions {
		if v1.HasPermission(permissions, point) {
			out = append(out, string(point))
		}
	}
	return out
}

func loadAgentStatus(ctx context.Context, q sqlkit.Querier, workspaceID, agentID string) (bool, string, error) {
	var enabled bool
	var kind string
	err := q.QueryRow(ctx, `
		SELECT enabled, kind FROM agents
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, agentID).Scan(&enabled, &kind)
	if sqlkit.IsNotFound(err) {
		return false, "", v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return false, "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return enabled, kind, nil
}

func loadAgentGrant(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, userID string) ([]string, error) {
	var points []string
	err := q.QueryRow(ctx, `
		SELECT permission_points FROM agent_permission_grants
		WHERE workspace_id = $1 AND agent_id = $2 AND user_id = $3`,
		workspaceID, agentID, userID).Scan(&points)
	if sqlkit.IsNotFound(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if points == nil {
		return []string{}, nil
	}
	return points, nil
}

func grantPoints(points []string) []v1.PermissionPoint {
	out := make([]v1.PermissionPoint, 0, len(points))
	for _, point := range points {
		out = append(out, v1.PermissionPoint(point))
	}
	return out
}

// agentBrief holds agent metadata needed to validate participants and rosters.
type agentBrief struct {
	ID        string
	Kind      string
	Name      string
	CreatedBy string
	Enabled   bool
	Deleted   bool
}

func loadAgentBrief(ctx context.Context, q sqlkit.Querier, workspaceID, agentID string) (agentBrief, error) {
	brief, err := sqlkit.QueryOne(ctx, q, `
		SELECT id::text, kind, name, created_by::text, enabled, deleted_at IS NOT NULL
		FROM agents WHERE workspace_id = $1 AND id = $2`,
		func(s sqlkit.Scanner) (agentBrief, error) {
			var b agentBrief
			err := s.Scan(&b.ID, &b.Kind, &b.Name, &b.CreatedBy, &b.Enabled, &b.Deleted)
			return b, err
		}, workspaceID, agentID)
	if sqlkit.IsNotFound(err) {
		return agentBrief{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "agent_id", "reason": "agent_not_found", "agent_id": agentID,
		})
	}
	if err != nil {
		return agentBrief{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return brief, nil
}

// loadAgentBriefs batch-loads agent metadata for a set of agent IDs.
func loadAgentBriefs(ctx context.Context, q sqlkit.Querier, workspaceID string, agentIDs []string) (map[string]agentBrief, error) {
	ids := sqlkit.UniqueNonEmpty(agentIDs)
	if len(ids) == 0 {
		return map[string]agentBrief{}, nil
	}
	briefs, err := sqlkit.QueryMap(ctx, q, `
		SELECT id::text, kind, name, created_by::text, enabled, deleted_at IS NOT NULL
		FROM agents WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
		func(s sqlkit.Scanner) (string, agentBrief, error) {
			var b agentBrief
			err := s.Scan(&b.ID, &b.Kind, &b.Name, &b.CreatedBy, &b.Enabled, &b.Deleted)
			return b.ID, b, err
		}, workspaceID, ids)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return briefs, nil
}

// canUse reports whether userID may currently trigger agentID.
func (d deps) canUse(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, userID string, arranged bool) (bool, error) {
	if d.usage == nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "agent_usage_unavailable"})
	}
	decision, err := d.usage.CheckUsageWith(ctx, q, workspaceID, agentID, userID, arranged)
	if err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) && (apiErr.Code == v1.ErrNotFound || apiErr.Code == v1.ErrAgentUsageDenied) {
			return false, nil
		}
		return false, err
	}
	return decision.Allowed, nil
}

// authorizeVisible verifies workspace membership and topic visibility; invisible topics return not_found.
func (s *Service) authorizeVisible(ctx context.Context, q sqlkit.Querier, topic topicRow, userID string) error {
	if err := requireMember(ctx, q, topic.WorkspaceID, userID); err != nil {
		return err
	}
	if topic.Visibility == "public" {
		return nil
	}
	ok, err := isParticipant(ctx, q, topic.WorkspaceID, topic.ID, "user", userID)
	if err != nil {
		return err
	}
	if !ok {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}

// authorizeActorVisible checks topic visibility for a user or agent actor.
func (s *Service) authorizeActorVisible(ctx context.Context, q sqlkit.Querier, topic topicRow, actor Actor, actorUserID string) error {
	if actor.Kind != "agent" {
		return s.authorizeVisible(ctx, q, topic, actorUserID)
	}
	if err := requireMember(ctx, q, topic.WorkspaceID, actorUserID); err != nil {
		return err
	}
	if topic.Visibility == "public" {
		return nil
	}
	ok, err := isParticipant(ctx, q, topic.WorkspaceID, topic.ID, "agent", actor.ID)
	if err != nil {
		return err
	}
	if !ok {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}

// requireAgentParticipant requires an agent actor to be an active topic participant.
func (s *Service) requireAgentParticipant(ctx context.Context, q sqlkit.Querier, topic topicRow, actor Actor) error {
	if actor.Kind != "agent" {
		return nil
	}
	ok, err := isParticipant(ctx, q, topic.WorkspaceID, topic.ID, "agent", actor.ID)
	if err != nil {
		return err
	}
	if !ok {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_not_participant"})
	}
	return nil
}

func participantIsAgent(actor Actor, actorUserID string) (string, string) {
	if actor.Kind == "agent" {
		return "agent", actor.ID
	}
	return "user", actorUserID
}

func isParticipant(ctx context.Context, q sqlkit.Querier, workspaceID, topicID, kind, id string) (bool, error) {
	exists, err := sqlkit.QueryScalar[bool](ctx, q, `
		SELECT EXISTS (
			SELECT 1 FROM topic_participants
			WHERE workspace_id = $1 AND topic_id = $2 AND participant_kind = $3
			  AND participant_id = $4 AND removed_at IS NULL)`,
		workspaceID, topicID, kind, id)
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return exists, nil
}

// canManage reports whether actor may change participants, visibility, mode, and owner.
func (s *Service) canManage(ctx context.Context, q sqlkit.Querier, topic topicRow, actor Actor) (bool, error) {
	if actor.Kind == "agent" {
		if actor.ID != topic.OwnerID && actor.ID != topic.DirectModelAgentID {
			row, err := loadAgentBrief(ctx, q, topic.WorkspaceID, actor.ID)
			if err != nil {
				return false, err
			}
			if row.CreatedBy != topic.OwnerID {
				return false, nil
			}
		}
		return isParticipant(ctx, q, topic.WorkspaceID, topic.ID, "agent", actor.ID)
	}
	ok, err := isParticipant(ctx, q, topic.WorkspaceID, topic.ID, "user", actor.ID)
	if err != nil || ok {
		return ok, err
	}
	if topic.OwnerKind == "agent" {
		brief, err := loadAgentBrief(ctx, q, topic.WorkspaceID, topic.OwnerID)
		if err != nil {
			return false, err
		}
		return brief.CreatedBy == actor.ID, nil
	}
	return false, nil
}
