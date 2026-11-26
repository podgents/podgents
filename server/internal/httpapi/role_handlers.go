package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/team"
)

// handleListRoles returns built-in presets and custom roles.
func (s *Server) handleListRoles(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	// Role choices are part of member management; inviters also need the catalog.
	if !s.canAny(r, v1.PermMemberRole, v1.PermMemberInvite, v1.PermRoleManage) {
		s.failErr(w, r, v1.NewAPIError(v1.ErrRoleRequired, map[string]any{"permission_point": string(v1.PermMemberRole)}))
		return
	}
	items, err := s.Team.ListRoles(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// handleCreateRole creates a custom role inside the caller's own permissions.
func (s *Server) handleCreateRole(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermRoleManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body team.RoleWrite
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	membership, _ := membershipFrom(r)
	role, err := s.Team.CreateRole(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		membership.Permissions, body, identity.RequestMeta{
			RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
		})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, role)
}

// handleUpdateRole replaces a custom role's name, description and permission set.
func (s *Server) handleUpdateRole(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermRoleManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body team.RoleWrite
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	membership, _ := membershipFrom(r)
	role, err := s.Team.UpdateRole(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "role_id"),
		principal.UserID, membership.Permissions, body, ifMatch, identity.RequestMeta{
			RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
		})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, role)
}

// handleDeleteRole removes an unused custom role.
func (s *Server) handleDeleteRole(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermRoleManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	membership, _ := membershipFrom(r)
	if err := s.Team.DeleteRole(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "role_id"),
		principal.UserID, membership.Permissions, identity.RequestMeta{
			RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
		}); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}
