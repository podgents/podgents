package httpapi

import (
	"net/http"
	"strconv"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/agent"
)

// canManageAgents reports whether the current user may manage other users' Agents (`workspace.agent.manage_any`).
// Uses the shared decision path like other endpoints; no separate role rules.
func (s *Server) canManageAgents(r *http.Request) bool {
	principal, ok := principalFrom(r.Context())
	if !ok {
		return false
	}
	membership, ok := membershipFrom(r)
	if !ok {
		return false
	}
	decision := authz.Decide(authz.Actor{
		Kind: authz.ActorUser, ID: principal.UserID, WorkspaceID: membership.WorkspaceID,
		Role: membership.Role, Permissions: membership.Permissions, AppIDs: membership.AppIDs,
	}, authz.Request{WorkspaceID: membership.WorkspaceID, Point: v1.PermAgentManageAny}, s.now())
	return decision.Allowed
}

// handleListAgents returns Agents visible to the caller: public, created by the caller, or all Agents when the caller can manage them.
func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	managesAny := s.canManageAgents(r)
	// The archived list is a separate view; the default list only carries agents in use.
	archived := r.URL.Query().Get("archived") == "true"
	items, err := s.Agents.List(r.Context(), pathParam(r, "workspace_id"), principal.UserID, managesAny, archived)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	archivedTotal, err := s.Agents.CountArchived(r.Context(), pathParam(r, "workspace_id"), principal.UserID, managesAny)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	counts := map[string]int{"all": len(items), "archived": archivedTotal}
	for _, item := range items {
		if item.CreatedBy == principal.UserID {
			counts["mine"]++
		}
		if item.Public {
			counts["public"]++
		} else {
			counts["private"]++
		}
		if item.Bot != nil && item.Bot.Enabled {
			counts["bot"]++
		}
	}
	if r.URL.Query().Get("bot") == "true" {
		filtered := make([]agent.Agent, 0, counts["bot"])
		for _, item := range items {
			if item.Bot != nil && item.Bot.Enabled {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	setCountHeaders(w, counts)
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

// handleCreateAgent creates the caller's own Agent; members need no extra permission point.
func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body agent.Write
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Agents.Create(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

// handleGetAgent returns Agent details (including the effective config version); invisible Agents are treated as missing.
func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Agents.Get(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		principal.UserID, s.canManageAgents(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleUpdateAgent replaces the config wholesale and creates a new version.
// A public Agent does not grant other regular members edit rights: only the creator or a role that can manage all Agents may save.
// Config no longer carries operation permissions: grants are stored per user (see handleGetPermissionGrant).
func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	agentID := pathParam(r, "agent_id")
	principal, _ := principalFrom(r.Context())
	// The write scope of a run credential is determined by the permission point (workspace.agent.manage_any) and the guard; reading the target config
	// is not filtered by the caller's visibility, otherwise editing someone else's Agent would incidentally fail whenever it is invisible.
	managesAny := s.canManageAgents(r)
	if principal.Run != nil {
		managesAny = true
	}
	current, err := s.Agents.Get(r.Context(), workspaceID, agentID, principal.UserID, managesAny)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if principal.Run == nil && current.CreatedBy != principal.UserID {
		if err := s.authorize(r, v1.PermAgentManageAny, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body agent.Write
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Agents.Update(r.Context(), workspaceID, principal.UserID, agentID, body, ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleArchiveAgent archives an agent or restores it.
//
// Who may archive follows the edit rule: the creator, or a role that manages every agent.
func (s *Server) handleArchiveAgent(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	agentID := pathParam(r, "agent_id")
	principal, _ := principalFrom(r.Context())
	managesAny := s.canManageAgents(r)
	if principal.Run != nil {
		managesAny = true
	}
	current, err := s.Agents.Get(r.Context(), workspaceID, agentID, principal.UserID, managesAny)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if principal.Run == nil && current.CreatedBy != principal.UserID {
		if err := s.authorize(r, v1.PermAgentManageAny, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	var body struct {
		Archived *bool `json:"archived"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if body.Archived == nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "archived"}))
		return
	}
	item, err := s.Agents.SetArchived(r.Context(), workspaceID, principal.UserID, agentID, *body.Archived, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleGetPermissionGrant returns the caller's own operation grant for this Agent.
//
// Only the caller's own grant is returned: other users' grants for the same Agent are never shown or shared.
func (s *Server) handleGetPermissionGrant(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Agents.PermissionGrant(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "agent_id"), principal.UserID, s.canManageAgents(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handlePutPermissionGrant overwrites the caller's own grant for this Agent.
//
// The grant screen grants one's own permissions: other users' grants cannot be written, and points cannot exceed the caller's role;
// app-related points are evaluated against the caller's app grants at execution time, and missing entitlement goes through single-use elevation.
func (s *Server) handlePutPermissionGrant(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body agent.GrantWrite
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Agents.SetPermissionGrant(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "agent_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleListAgentVersions returns the Agent's config version history (without config bodies or sensitive values).
//
// Version history is closer to "who changed what" than Agent details; visibility matches Agent details rather than a separate rule set.
func (s *Server) handleListAgentVersions(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.Agents.ListVersions(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "agent_id"),
		principal.UserID, s.canManageAgents(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// handleRestoreAgentVersion creates a new version from a historical config (append-only).
//
// Permissions match saving config: the creator, or a role that can manage all Agents; restore is not a separate shortcut.
func (s *Server) handleRestoreAgentVersion(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	agentID := pathParam(r, "agent_id")
	principal, _ := principalFrom(r.Context())
	current, err := s.Agents.Get(r.Context(), workspaceID, agentID, principal.UserID, s.canManageAgents(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if current.CreatedBy != principal.UserID {
		if err := s.authorize(r, v1.PermAgentManageAny, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	version, convErr := strconv.Atoi(pathParam(r, "version"))
	if convErr != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "version"}))
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Agents.RestoreVersion(r.Context(), workspaceID, principal.UserID, agentID, version, ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleListRunOperations returns elevation requests for a run; run visibility is decided by rules injected by the run module.
func (s *Server) handleListRunOperations(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	membership, _ := membershipFrom(r)
	items, err := s.Agents.ListOperations(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "run_id"), principal.UserID, membership.Role, membership.Permissions, membership.AppIDs)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

type operationDecisionBody struct {
	Decision     string `json:"decision"`
	ParamsDigest string `json:"params_digest"`
	Note         string `json:"note"`
}

// handleDecideOperation approves or rejects an elevation request.
// Approval eligibility is re-evaluated from the approver's permission points and app grants and validates the requester and view rights; approval does not change long-term permissions.
func (s *Server) handleDecideOperation(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body operationDecisionBody
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	membership, _ := membershipFrom(r)
	item, err := s.Agents.DecideOperation(r.Context(), agent.DecisionInput{
		WorkspaceID:  pathParam(r, "workspace_id"),
		OperationID:  pathParam(r, "operation_id"),
		ActorID:      principal.UserID,
		Role:         membership.Role,
		Permissions:  membership.Permissions,
		AppIDs:       membership.AppIDs,
		Decision:     body.Decision,
		ParamsDigest: body.ParamsDigest,
		Note:         body.Note,
	}, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleDuplicateAgent copies an Agent's saved configuration into a new Agent owned by the caller.
func (s *Server) handleDuplicateAgent(w http.ResponseWriter, r *http.Request) {
	if s.Agents == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Agents.Duplicate(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		pathParam(r, "agent_id"), s.canManageAgents(r), requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}
