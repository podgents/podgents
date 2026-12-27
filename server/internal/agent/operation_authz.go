package agent

import (
	"context"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Reason codes for read-only eligibility, aligned one-to-one with DecideOperation error outcomes.
const (
	decisionBlockedExpired          = "expired"
	decisionBlockedAlreadyDecided   = "already_decided"
	decisionBlockedAlreadyApplied   = "already_applied"
	decisionBlockedVoided           = "voided"
	decisionBlockedNotDecidable     = "not_decidable"
	decisionBlockedRoleInsufficient = "role_insufficient"
	decisionBlockedAppNotAuthorized = "app_not_authorized"
)

// operationActor holds caller facts for decision and eligibility checks without extra queries.
type operationActor struct {
	WorkspaceID string
	ActorID     string
	Role        v1.UserRole
	Permissions []v1.PermissionPoint
	AppIDs      []string
}

// operationEligibility evaluates whether an actor can decide an operation right now without IO or side effects.
func operationEligibility(op Operation, actor operationActor, now time.Time) (bool, string) {
	switch v1.OperationState(op.State) {
	case v1.OperationRequested:
		if !now.Before(op.ExpiresAt) {
			return false, decisionBlockedExpired
		}
		decision, ok := approverDecision(op, actor, now)
		if !ok {
			return false, decisionBlockedNotDecidable
		}
		if decision.Allowed {
			return true, ""
		}
		if decision.Code == v1.ErrAppNotAuthorized {
			return false, decisionBlockedAppNotAuthorized
		}
		return false, decisionBlockedRoleInsufficient
	case v1.OperationApproved, v1.OperationRejected:
		return false, decisionBlockedAlreadyDecided
	case v1.OperationApplied:
		return false, decisionBlockedAlreadyApplied
	case v1.OperationExpired:
		return false, decisionBlockedExpired
	case v1.OperationVoided:
		return false, decisionBlockedVoided
	default:
		return false, decisionBlockedNotDecidable
	}
}

// approverDecision evaluates approval qualification for both DecideOperation and read-only eligibility.
func approverDecision(op Operation, actor operationActor, now time.Time) (authz.Decision, bool) {
	spec, ok := v1.PermissionSpecFor(v1.PermissionPoint(op.PermissionPoint))
	if !ok {
		return authz.Decision{}, false
	}
	return authz.Decide(authz.Actor{
		Kind: authz.ActorUser, ID: actor.ActorID, WorkspaceID: actor.WorkspaceID,
		Role: actor.Role, Permissions: actor.Permissions, AppIDs: actor.AppIDs,
	}, authz.Request{
		WorkspaceID: actor.WorkspaceID, Point: spec.Point, AppID: op.AppID,
		Target: op.TargetResource, ParamsDigest: op.ParamsDigest,
	}, now), true
}

// ToolRequest is one permission check from the tool proxy. Non-empty OperationID uses an approved elevation.
type ToolRequest struct {
	WorkspaceID     string
	AgentID         string
	RunID           string
	TopicID         string
	AttemptID       string
	RequestedBy     string
	ArrangedByOwner bool
	Point           v1.PermissionPoint
	AppID           string
	Target          string
	Params          map[string]any
	SummaryKey      string
	OperationID     string
}

// ToolDecision is the authorization result for a tool request.
type ToolDecision struct {
	Allowed       bool
	Elevated      bool
	ConfigVersion int
	Operation     *Operation
	Decision      authz.Decision
}

// CheckPoint is a side-effect-free probe checking whether a user can have this agent execute a permission point.
func (s *Service) CheckPoint(ctx context.Context, workspaceID, agentID, userID string,
	point v1.PermissionPoint, appID string) (bool, error) {
	spec, ok := v1.PermissionSpecFor(point)
	if !ok {
		return false, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "permission_point", "reason": "unknown_permission_point",
		})
	}
	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return false, err
	}
	if !row.Enabled {
		return false, nil
	}
	role, permissions, appIDs, member, err := s.membership(ctx, workspaceID, userID)
	if err != nil || !member {
		return false, err
	}
	points, err := s.grantPoints(ctx, workspaceID, row.ID, userID)
	if err != nil {
		return false, err
	}
	return authz.Decide(authz.Actor{
		Kind: authz.ActorAgent, ID: row.ID, WorkspaceID: workspaceID,
		Role: role, Permissions: permissions, AppIDs: appIDs, Capabilities: toPermissionPoints(points),
	}, authz.Request{WorkspaceID: workspaceID, Point: spec.Point, AppID: appID}, s.now()).Allowed, nil
}

// AppScopeForPoint reports whether an enabled agent can exercise an app-scoped permission point
// on behalf of userID, returning allApps=true for admins or the authorized app IDs for members.
func (s *Service) AppScopeForPoint(ctx context.Context, workspaceID, agentID, userID string,
	point v1.PermissionPoint) (allowed bool, allApps bool, appIDs []string, err error) {
	spec, ok := v1.PermissionSpecFor(point)
	if !ok {
		return false, false, nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "permission_point", "reason": "unknown_permission_point",
		})
	}
	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return false, false, nil, err
	}
	if !row.Enabled {
		return false, false, nil, nil
	}
	role, permissions, memberAppIDs, member, err := s.membership(ctx, workspaceID, userID)
	if err != nil || !member {
		return false, false, nil, err
	}
	points, err := s.grantPoints(ctx, workspaceID, row.ID, userID)
	if err != nil {
		return false, false, nil, err
	}
	actor := authz.Actor{
		Kind: authz.ActorAgent, ID: row.ID, WorkspaceID: workspaceID,
		Role: role, Permissions: permissions, AppIDs: memberAppIDs, Capabilities: toPermissionPoints(points),
	}
	if role != v1.RoleMember {
		if authz.Decide(actor, authz.Request{WorkspaceID: workspaceID, Point: spec.Point}, s.now()).Allowed {
			return true, true, nil, nil
		}
		return false, false, nil, nil
	}
	if len(memberAppIDs) == 0 {
		return false, false, nil, nil
	}
	if authz.Decide(actor, authz.Request{WorkspaceID: workspaceID, Point: spec.Point, AppID: memberAppIDs[0]}, s.now()).Allowed {
		return true, false, append([]string(nil), memberAppIDs...), nil
	}
	return false, false, nil, nil
}

// AuthorizeTool evaluates real-time tool permissions against current grants and opens an elevation
// request when permitted.
func (s *Service) AuthorizeTool(ctx context.Context, in ToolRequest, meta RequestMeta) (ToolDecision, error) {
	spec, ok := v1.PermissionSpecFor(in.Point)
	if !ok {
		return ToolDecision{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "permission_point", "reason": "unknown_permission_point",
		})
	}
	if _, err := uuid.Parse(in.RequestedBy); err != nil {
		return ToolDecision{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "requested_by"})
	}
	role, permissions, appIDs, member, err := s.membership(ctx, in.WorkspaceID, in.RequestedBy)
	if err != nil {
		return ToolDecision{}, err
	}
	if !member {
		return ToolDecision{}, v1.NewAPIError(v1.ErrWorkspaceScope, map[string]any{"reason": "requester is not an active member"})
	}
	row, err := s.loadAgent(ctx, in.WorkspaceID, in.AgentID)
	if err != nil {
		return ToolDecision{}, err
	}
	if !row.Enabled {
		return ToolDecision{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_disabled"})
	}
	cfg, err := s.loadConfig(ctx, row.ID, row.ConfigVersion)
	if err != nil {
		return ToolDecision{}, err
	}
	points, err := s.grantPoints(ctx, in.WorkspaceID, row.ID, in.RequestedBy)
	if err != nil {
		return ToolDecision{}, err
	}
	digest := Digest(in.Params)
	actor := authz.Actor{
		Kind: authz.ActorAgent, ID: row.ID, WorkspaceID: in.WorkspaceID,
		Role: role, Permissions: permissions, AppIDs: appIDs, Capabilities: toPermissionPoints(points),
	}

	if in.OperationID != "" {
		op, err := s.loadOperation(ctx, in.WorkspaceID, in.OperationID)
		if err != nil {
			return ToolDecision{}, err
		}
		if op.RunID != in.RunID || op.AgentID != in.AgentID {
			return ToolDecision{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{
				"reason": "operation_bound_to_other_run", "operation_id": op.ID,
			})
		}
		switch v1.OperationState(op.State) {
		case v1.OperationRequested:
			if !s.now().Before(op.ExpiresAt) {
				if _, err := s.expireOperation(ctx, in.WorkspaceID, op.ID, "ttl", meta); err != nil {
					return ToolDecision{}, err
				}
				return ToolDecision{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{"operation_id": op.ID})
			}
			return ToolDecision{ConfigVersion: cfg.Version, Operation: &op, Decision: authz.Decision{
				ElevationRequired: true, Code: v1.ErrElevationRequired,
			}}, nil
		case v1.OperationRejected:
			return ToolDecision{}, v1.NewAPIError(v1.ErrElevationDenied, map[string]any{
				"operation_id": op.ID, "reason": "operation_rejected",
			})
		case v1.OperationExpired:
			return ToolDecision{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{"operation_id": op.ID})
		case v1.OperationVoided:
			return ToolDecision{}, v1.NewAPIError(v1.ErrOperationVoided, map[string]any{"operation_id": op.ID})
		case v1.OperationApplied:
			return ToolDecision{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "operation_already_applied", "operation_id": op.ID,
			})
		case v1.OperationFailed:
			return ToolDecision{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "operation_failed", "operation_id": op.ID,
			})
		case v1.OperationUnknown:
			return ToolDecision{}, v1.NewAPIError(v1.ErrResultUnknown, map[string]any{"operation_id": op.ID})
		}
		decision := authz.Decide(actor, authz.Request{
			WorkspaceID: in.WorkspaceID, Point: spec.Point, AppID: in.AppID,
			Target: in.Target, ParamsDigest: digest,
			Grant: &authz.ElevationGrant{
				OperationID: op.ID, WorkspaceID: in.WorkspaceID, Point: spec.Point,
				Target: op.TargetResource, ParamsDigest: op.ParamsDigest,
				State: v1.OperationState(op.State), ExpiresAt: op.ExpiresAt,
			},
		}, s.now())
		if !decision.Allowed {
			return ToolDecision{}, decisionError(decision, op.ID)
		}
		return ToolDecision{Allowed: true, Elevated: decision.Elevated, ConfigVersion: cfg.Version, Decision: decision}, nil
	}

	decision := authz.Decide(actor, authz.Request{
		WorkspaceID: in.WorkspaceID, Point: spec.Point, AppID: in.AppID,
		Target: in.Target, ParamsDigest: digest,
	}, s.now())
	if decision.Allowed {
		return ToolDecision{Allowed: true, Elevated: decision.Elevated, ConfigVersion: cfg.Version, Decision: decision}, nil
	}
	if !decision.ElevationRequired {
		return ToolDecision{}, decisionError(decision, "")
	}
	op, err := s.RequestOperation(ctx, OperationRequest{
		WorkspaceID: in.WorkspaceID, RunID: in.RunID, TopicID: in.TopicID, AgentID: in.AgentID,
		AttemptID: in.AttemptID, RequestedBy: in.RequestedBy, ArrangedByOwner: in.ArrangedByOwner,
		Point: spec.Point, AppID: in.AppID, Target: in.Target, Params: in.Params, SummaryKey: in.SummaryKey,
	}, meta)
	if err != nil {
		return ToolDecision{}, err
	}
	switch v1.OperationState(op.State) {
	case v1.OperationRequested:
		return ToolDecision{ConfigVersion: cfg.Version, Operation: &op, Decision: decision}, nil
	case v1.OperationApproved:
		if !s.now().Before(op.ExpiresAt) {
			if _, err := s.expireOperation(ctx, in.WorkspaceID, op.ID, "ttl", meta); err != nil {
				return ToolDecision{}, err
			}
			return ToolDecision{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{"operation_id": op.ID})
		}
		return ToolDecision{
			Allowed: true, Elevated: true, ConfigVersion: cfg.Version, Operation: &op,
			Decision: authz.Decision{Allowed: true, Elevated: true},
		}, nil
	case v1.OperationRejected:
		return ToolDecision{}, v1.NewAPIError(v1.ErrElevationDenied, map[string]any{
			"operation_id": op.ID, "reason": "operation_rejected",
		})
	case v1.OperationApplied:
		return ToolDecision{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "operation_already_applied", "operation_id": op.ID,
		})
	default:
		return ToolDecision{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "operation_state_blocks_retry", "state": op.State, "operation_id": op.ID,
		})
	}
}

func decisionError(decision authz.Decision, operationID string) error {
	details := map[string]any{"reason": decision.Reason}
	if operationID != "" {
		details["operation_id"] = operationID
	}
	code := decision.Code
	if code == "" {
		code = v1.ErrForbidden
	}
	return v1.NewAPIError(code, details)
}

// CheckUsage verifies whether a user can trigger an agent.
func (s *Service) CheckUsage(ctx context.Context, workspaceID, agentID, userID string, arrangedByOwner bool) (authz.Decision, error) {
	return s.CheckUsageWith(ctx, s.pool, workspaceID, agentID, userID, arrangedByOwner)
}

// CheckUsageWith checks the agent and requester on the caller's connection.
func (s *Service) CheckUsageWith(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, userID string, arrangedByOwner bool) (authz.Decision, error) {
	row, err := loadAgent(ctx, q, workspaceID, agentID)
	if err != nil {
		return authz.Decision{}, err
	}
	return checkUsageForRow(ctx, q, row, userID, arrangedByOwner)
}

func checkUsageForRow(ctx context.Context, q sqlkit.Querier, row agentRow, userID string, arrangedByOwner bool) (authz.Decision, error) {
	if !row.Enabled {
		return authz.Decision{Code: v1.ErrConflict, Reason: "agent_disabled"}, nil
	}
	_, _, _, member, err := membership(ctx, q, row.WorkspaceID, userID)
	if err != nil {
		return authz.Decision{}, err
	}
	if !member {
		return authz.Decision{Code: v1.ErrWorkspaceScope, Reason: "requester is not an active member"}, nil
	}
	return authz.CanUseAgent(authz.UsageEligibility{
		AgentWorkspaceID: row.WorkspaceID, AgentPublic: row.Visibility == "public",
		AgentOwnerID: row.CreatedBy, ArrangedByOwner: arrangedByOwner,
		RequestUserID: userID, RequestWorkspaceID: row.WorkspaceID,
	}), nil
}

func (s *Service) requireUsage(ctx context.Context, row agentRow, userID string, arrangedByOwner bool) error {
	decision, err := checkUsageForRow(ctx, s.pool, row, userID, arrangedByOwner)
	if err != nil {
		return err
	}
	if decision.Allowed {
		return nil
	}
	if decision.Code == v1.ErrConflict {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_disabled"})
	}
	code := decision.Code
	if code == "" {
		code = v1.ErrAgentUsageDenied
	}
	return v1.NewAPIError(code, map[string]any{"reason": decision.Reason})
}

func (s *Service) canViewRun(ctx context.Context, workspaceID, runID, userID, requester string) (bool, error) {
	if s.opts.RunVisibility != nil {
		visible, err := s.opts.RunVisibility.Visible(ctx, workspaceID, runID, userID)
		if err != nil {
			return false, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		return visible, nil
	}
	return userID != "" && userID == requester, nil
}
