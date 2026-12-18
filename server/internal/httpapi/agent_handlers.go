package httpapi

import (
	"net/http"
	"strconv"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/auth"
)

// canManageAgents reports whether the current user may manage other users' Agents.
func (s *Server) canManageAgents(r *http.Request) bool {
	principal, ok := principalFrom(r.Context())
	if !ok {
		return false
	}
	membership, ok := membershipFrom(r)
	if !ok {
		return false
	}
	return authz.Decide(authz.Actor{
		Kind: authz.ActorUser, ID: principal.UserID, WorkspaceID: membership.WorkspaceID,
		Role: membership.Role, Permissions: membership.Permissions, AppIDs: membership.AppIDs,
	}, authz.Request{WorkspaceID: membership.WorkspaceID, Point: v1.PermAgentManageAny}, s.now()).Allowed
}

func (s *Server) authorizeAgentEdit(w http.ResponseWriter, r *http.Request, allowRunBypass bool) (string, string, auth.Principal, bool) {
	wsID, principal, ok := s.guard(w, r, s.Agents != nil, "")
	if !ok {
		return "", "", auth.Principal{}, false
	}
	agentID := pathParam(r, "agent_id")
	managesAny := s.canManageAgents(r)
	if allowRunBypass && principal.Run != nil {
		managesAny = true
	}
	current, err := s.Agents.Get(r.Context(), wsID, agentID, principal.UserID, managesAny)
	if err != nil {
		s.failErr(w, r, err)
		return "", "", auth.Principal{}, false
	}
	if (!allowRunBypass || principal.Run == nil) && current.CreatedBy != principal.UserID {
		if err := s.authorize(r, v1.PermAgentManageAny, ""); err != nil {
			s.failErr(w, r, err)
			return "", "", auth.Principal{}, false
		}
	}
	return wsID, agentID, principal, true
}

// handleListAgents returns Agents visible to the caller along with filter count headers.
func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Agents != nil, "")
	if !ok {
		return
	}
	managesAny := s.canManageAgents(r)
	archived := r.URL.Query().Get("archived") == "true"
	items, err := s.Agents.List(r.Context(), wsID, principal.UserID, managesAny, archived)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	archivedTotal, err := s.Agents.CountArchived(r.Context(), wsID, principal.UserID, managesAny)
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
	respondPaged(s, w, r, items, nil)
}

// handleCreateAgent creates the caller's own Agent.
func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Agents != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[agent.Write](s, w, r)
	if !ok {
		return
	}
	item, err := s.Agents.Create(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

// handleGetAgent returns Agent details; invisible Agents are treated as missing.
func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Agents != nil, "")
	if !ok {
		return
	}
	item, err := s.Agents.Get(r.Context(), wsID, pathParam(r, "agent_id"), principal.UserID, s.canManageAgents(r))
	s.respondOK(w, r, item, err)
}

// handleUpdateAgent replaces the Agent config wholesale and creates a new version.
func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, principal, ok := s.authorizeAgentEdit(w, r, true)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[agent.Write](s, w, r)
	if !ok {
		return
	}
	item, err := s.Agents.Update(r.Context(), wsID, principal.UserID, agentID, body, ifMatch, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleArchiveAgent archives an Agent or restores it.
func (s *Server) handleArchiveAgent(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, principal, ok := s.authorizeAgentEdit(w, r, true)
	if !ok {
		return
	}
	type archiveBody struct {
		Archived *bool `json:"archived"`
	}
	body, ok := decodeJSON[archiveBody](s, w, r)
	if !ok {
		return
	}
	if body.Archived == nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "archived"}))
		return
	}
	item, err := s.Agents.SetArchived(r.Context(), wsID, principal.UserID, agentID, *body.Archived, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleGetPermissionGrant returns the caller's own operation grant for this Agent.
func (s *Server) handleGetPermissionGrant(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Agents != nil, "")
	if !ok {
		return
	}
	item, err := s.Agents.PermissionGrant(r.Context(), wsID, pathParam(r, "agent_id"), principal.UserID, s.canManageAgents(r))
	s.respondOK(w, r, item, err)
}

// handlePutPermissionGrant overwrites the caller's own grant for this Agent.
func (s *Server) handlePutPermissionGrant(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Agents != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[agent.GrantWrite](s, w, r)
	if !ok {
		return
	}
	item, err := s.Agents.SetPermissionGrant(r.Context(), wsID, pathParam(r, "agent_id"), principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleListAgentVersions returns the Agent's config version history.
func (s *Server) handleListAgentVersions(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Agents != nil, "")
	if !ok {
		return
	}
	items, err := s.Agents.ListVersions(r.Context(), wsID, pathParam(r, "agent_id"), principal.UserID, s.canManageAgents(r))
	s.respondOK(w, r, items, err)
}

// handleRestoreAgentVersion creates a new version from a historical config.
func (s *Server) handleRestoreAgentVersion(w http.ResponseWriter, r *http.Request) {
	wsID, agentID, principal, ok := s.authorizeAgentEdit(w, r, false)
	if !ok {
		return
	}
	version, convErr := strconv.Atoi(pathParam(r, "version"))
	if convErr != nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "version"}))
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	result, err := s.Agents.RestoreVersion(r.Context(), wsID, principal.UserID, agentID, version, ifMatch, requestMeta(r))
	s.respondOK(w, r, result, err)
}

// handleListRunOperations returns elevation requests for a run.
func (s *Server) handleListRunOperations(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Agents != nil, "")
	if !ok {
		return
	}
	membership, _ := membershipFrom(r)
	items, err := s.Agents.ListOperations(r.Context(), wsID, pathParam(r, "run_id"),
		principal.UserID, membership.Role, membership.Permissions, membership.AppIDs)
	respondPaged(s, w, r, items, err)
}

type operationDecisionBody struct {
	Decision     string `json:"decision"`
	ParamsDigest string `json:"params_digest"`
	Note         string `json:"note"`
}

// handleDecideOperation approves or rejects an elevation request.
func (s *Server) handleDecideOperation(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Agents != nil, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[operationDecisionBody](s, w, r)
	if !ok {
		return
	}
	membership, _ := membershipFrom(r)
	item, err := s.Agents.DecideOperation(r.Context(), agent.DecisionInput{
		WorkspaceID: wsID, OperationID: pathParam(r, "operation_id"), ActorID: principal.UserID,
		Role: membership.Role, Permissions: membership.Permissions, AppIDs: membership.AppIDs,
		Decision: body.Decision, ParamsDigest: body.ParamsDigest, Note: body.Note,
	}, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleDuplicateAgent copies an Agent's saved configuration into a new Agent owned by the caller.
func (s *Server) handleDuplicateAgent(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Agents != nil, "")
	if !ok {
		return
	}
	item, err := s.Agents.Duplicate(r.Context(), wsID, principal.UserID, pathParam(r, "agent_id"), s.canManageAgents(r), requestMeta(r))
	s.respondCreated(w, r, item, err)
}
