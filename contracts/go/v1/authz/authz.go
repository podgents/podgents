// Package authz is the reference implementation of unified authorization: the control plane, CLI and tool proxy must all apply the same rules.
// The package only makes pure function decisions; it does not query storage or cache. Real servers add resource visibility and database facts on top.
//
// Decision order (must not be reordered):
//  1. Workspace scope: the actor's workspace must match the target resource workspace, otherwise workspace_scope_mismatch.
//  2. Direct user action: the role's permission set contains the point; app-scoped actions also require the app authorization.
//  3. Agent execution: a point in the user's personal grant is checked against the user's own permissions and app
//     authorization; a point outside the grant may request a one-time elevation, which the approver still
//     checks against their own eligibility.
//
// Public agents share only usage eligibility, not the owner's or other users' authorizations; every trigger of a
// private agent must verify the original user's usage eligibility.
package authz

import (
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// ActorKind distinguishes the two authorization chains.
type ActorKind string

const (
	ActorUser  ActorKind = "user"
	ActorAgent ActorKind = "agent"
)

// Actor is the principal initiating an action.
//
// For ActorAgent the ID is the agent, but Role, Permissions and AppIDs belong to the **run initiator**:
// Capabilities holds only that initiator's personal authorization for this agent, and the decision checks the
// initiator's own permissions and app authorization once more, so the authorization cannot exceed what the user can do themselves.
type Actor struct {
	Kind ActorKind `json:"kind"`
	ID   string    `json:"id"`
	// WorkspaceID is the actor's workspace; agents also have their own workspace.
	WorkspaceID string      `json:"workspace_id"`
	Role        v1.UserRole `json:"role,omitempty"`
	// AppIDs are app authorizations a member holds directly; super admins and admins pass by role and do not depend on this list.
	// For agent execution it is the initiator's app authorization, not the configurer's.
	AppIDs []string `json:"app_ids,omitempty"`
	// Permissions is the role's effective permission set: the built-in preset or a custom role's points.
	Permissions  []v1.PermissionPoint `json:"permissions,omitempty"`
	Capabilities []v1.PermissionPoint `json:"capabilities,omitempty"`
}

// Request is one authorization decision request.
type Request struct {
	// WorkspaceID is the workspace owning the target resource.
	WorkspaceID string
	Point       v1.PermissionPoint
	// AppID is required only when the point is AppScoped.
	AppID string
	// Target and ParamsDigest bind the elevation check (e.g. app/env/cluster plus params digest).
	Target       string
	ParamsDigest string
	// Grant is the elevation credential carried by this action; nil when no elevation.
	Grant *ElevationGrant
}

// ElevationGrant binds a one-time elevation. An approval is valid only for the single logical operation described here.
type ElevationGrant struct {
	OperationID  string
	WorkspaceID  string
	Point        v1.PermissionPoint
	Target       string
	ParamsDigest string
	State        v1.OperationState
	ExpiresAt    time.Time
}

// Decision is the outcome. When Allowed is false, Code gives the reason;
// ElevationRequired being true means a one-time elevation may be requested, which differs from a rejection.
type Decision struct {
	Allowed           bool
	Code              v1.ErrorCode
	ElevationRequired bool
	// Elevated means this allow came from a one-time elevation, not a standing permission.
	Elevated bool
	Reason   string
}

func allow() Decision { return Decision{Allowed: true} }

func deny(code v1.ErrorCode, reason string) Decision {
	return Decision{Code: code, Reason: reason}
}

// Decide evaluates one action against the contract.
func Decide(actor Actor, req Request, now time.Time) Decision {
	if actor.WorkspaceID == "" || req.WorkspaceID == "" || actor.WorkspaceID != req.WorkspaceID {
		return deny(v1.ErrWorkspaceScope, "actor workspace does not own the target resource")
	}
	spec, ok := v1.PermissionSpecFor(req.Point)
	if !ok {
		return deny(v1.ErrInvalidArgument, "unknown permission point")
	}

	switch actor.Kind {
	case ActorUser:
		return decideUser(actor, spec, req)
	case ActorAgent:
		return decideAgent(actor, spec, req, now)
	default:
		return deny(v1.ErrForbidden, "unknown actor kind")
	}
}

func decideUser(actor Actor, spec v1.PermissionSpec, req Request) Decision {
	if !v1.HasPermission(actor.Permissions, spec.Point) {
		return deny(v1.ErrRoleRequired, "role does not include this permission point")
	}
	if spec.AppScoped && actor.Role == v1.RoleMember {
		if !contains(actor.AppIDs, req.AppID) {
			return deny(v1.ErrAppNotAuthorized, "member lacks app authorization")
		}
	}
	return allow()
}

func decideAgent(actor Actor, spec v1.PermissionSpec, req Request, now time.Time) Decision {
	// The personal authorization is the standing capability: a granted point is checked against the user's own
	// permissions and app authorization, so an agent can never amplify what the user may do themselves.
	// A point outside the grant is not a hard rejection: the caller may request one-time elevation, and only a
	// valid grant bound to this exact target and params digest passes. Insufficient eligibility is a plain
	// denial, not an elevation: the approval cannot lift the user's own permissions or app authorization.
	if containsPoint(actor.Capabilities, req.Point) {
		if !v1.HasPermission(actor.Permissions, spec.Point) {
			return deny(v1.ErrRoleRequired, "role does not include this permission point")
		}
		if spec.AppScoped && actor.Role == v1.RoleMember && !contains(actor.AppIDs, req.AppID) {
			return deny(v1.ErrAppNotAuthorized, "member lacks app authorization")
		}
		return allow()
	}
	if req.Grant != nil {
		if grantValid(*req.Grant, req, now) {
			return Decision{Allowed: true, Elevated: true}
		}
		// A grant is present but no longer valid: report it explicitly rather than falling back to elevation-required.
		return deny(v1.ErrElevationExpired, "elevation grant expired, voided or bound to another operation")
	}
	if spec.Elevatable {
		return Decision{Code: v1.ErrElevationRequired, ElevationRequired: true,
			Reason: "permission point is not granted; request a one-time elevation"}
	}
	return deny(v1.ErrForbidden, "permission point is not granted to this user for the agent")
}

func grantValid(grant ElevationGrant, req Request, now time.Time) bool {
	if grant.OperationID == "" || grant.Point != req.Point {
		return false
	}
	if grant.WorkspaceID != req.WorkspaceID {
		return false
	}
	if grant.Target != req.Target || grant.ParamsDigest != req.ParamsDigest {
		return false
	}
	switch grant.State {
	case v1.OperationApproved, v1.OperationApplied:
	default:
		return false
	}
	return now.Before(grant.ExpiresAt)
}

// UsageEligibility decides whether a user may trigger an agent (separate from agent permission points).
type UsageEligibility struct {
	AgentWorkspaceID string
	AgentPublic      bool
	AgentOwnerID     string
	// ArrangedByOwner means the owner explicitly assigned this work to the agent;
	// other members' messages cannot start a private agent merely because it joined a topic or group.
	ArrangedByOwner    bool
	RequestUserID      string
	RequestWorkspaceID string
}

// CanUseAgent returns the usage eligibility decision.
func CanUseAgent(u UsageEligibility) Decision {
	if u.RequestWorkspaceID == "" || u.RequestWorkspaceID != u.AgentWorkspaceID {
		return deny(v1.ErrWorkspaceScope, "agent belongs to another workspace")
	}
	if u.AgentPublic {
		return allow()
	}
	if u.RequestUserID == u.AgentOwnerID || u.ArrangedByOwner {
		return allow()
	}
	return deny(v1.ErrAgentUsageDenied, "private agent can only be triggered by its owner's arranged work")
}

func contains(list []string, want string) bool {
	for _, value := range list {
		if value == want {
			return true
		}
	}
	return false
}

func containsPoint(list []v1.PermissionPoint, want v1.PermissionPoint) bool {
	for _, value := range list {
		if value == want {
			return true
		}
	}
	return false
}
