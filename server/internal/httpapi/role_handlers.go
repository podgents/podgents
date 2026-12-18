package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/team"
)

// handleListRoles returns built-in presets and custom roles.
func (s *Server) handleListRoles(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guardAny(w, r, s.Team != nil, v1.PermMemberRole, v1.PermMemberInvite, v1.PermRoleManage)
	if !ok {
		return
	}
	items, err := s.Team.ListRoles(r.Context(), wsID)
	s.respondOK(w, r, items, err)
}

// handleCreateRole creates a custom role inside the caller's own permissions.
func (s *Server) handleCreateRole(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Team != nil, v1.PermRoleManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[team.RoleWrite](s, w, r)
	if !ok {
		return
	}
	membership, _ := membershipFrom(r)
	role, err := s.Team.CreateRole(r.Context(), wsID, principal.UserID, membership.Permissions, body, reqMeta(r))
	s.respondCreated(w, r, role, err)
}

// handleUpdateRole replaces a custom role and invalidates cached auth state for the workspace.
func (s *Server) handleUpdateRole(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Team != nil, v1.PermRoleManage)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[team.RoleWrite](s, w, r)
	if !ok {
		return
	}
	membership, _ := membershipFrom(r)
	role, err := s.Team.UpdateRole(r.Context(), wsID, pathParam(r, "role_id"), principal.UserID, membership.Permissions, body, ifMatch, reqMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.invalidateAuthWorkspace(wsID)
	s.respondJSON(w, r, http.StatusOK, role)
}

// handleDeleteRole removes an unused custom role and invalidates cached auth state for the workspace.
func (s *Server) handleDeleteRole(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Team != nil, v1.PermRoleManage)
	if !ok {
		return
	}
	membership, _ := membershipFrom(r)
	if err := s.Team.DeleteRole(r.Context(), wsID, pathParam(r, "role_id"), principal.UserID, membership.Permissions, reqMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	s.invalidateAuthWorkspace(wsID)
	s.respondNoContent(w, r, nil)
}
