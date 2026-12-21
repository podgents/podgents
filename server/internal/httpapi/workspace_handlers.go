package httpapi

import (
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// handleListWorkspaces returns the workspaces visible to the current user.
func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Team != nil)
	if !ok {
		return
	}
	items, err := s.Team.List(r.Context(), principal.UserID)
	s.respondItems(w, r, boundWorkspaces(principal, items), err)
}

// handleCreateWorkspace creates a workspace; the creator becomes super admin.
func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Team != nil)
	if !ok {
		return
	}
	type createBody struct {
		Name string `json:"name"`
	}
	body, ok := decodeJSON[createBody](s, w, r)
	if !ok {
		return
	}
	workspace, err := s.Team.Create(r.Context(), principal.UserID, body.Name, reqMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.invalidateAuthUser(principal.UserID)
	s.respondJSON(w, r, http.StatusCreated, workspace)
}

// handleGetWorkspace returns workspace details and the current role.
func (s *Server) handleGetWorkspace(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Team != nil)
	if !ok {
		return
	}
	workspace, err := s.Team.Get(r.Context(), pathParam(r, "workspace_id"), principal.UserID)
	s.respondOK(w, r, workspace, err)
}

// handleUpdateWorkspace updates workspace settings; super admin only.
func (s *Server) handleUpdateWorkspace(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Team != nil, v1.PermWorkspaceSettings)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	type updateBody struct {
		Name     *string        `json:"name"`
		Settings map[string]any `json:"settings"`
	}
	body, ok := decodeJSON[updateBody](s, w, r)
	if !ok {
		return
	}
	workspace, err := s.Team.Update(r.Context(), wsID, principal.UserID, body.Name, body.Settings, ifMatch, reqMeta(r))
	s.respondOK(w, r, workspace, err)
}

// handleDeletionImpact reports the scope and blockers of a deletion.
func (s *Server) handleDeletionImpact(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Team != nil, v1.PermWorkspaceDelete)
	if !ok {
		return
	}
	impact, err := s.Team.ImpactFor(r.Context(), wsID)
	s.respondOK(w, r, impact, err)
}

// handleDeleteWorkspace starts a workspace deletion after confirming the workspace name.
func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Team != nil, v1.PermWorkspaceDelete)
	if !ok {
		return
	}
	type deleteBody struct {
		ConfirmName string `json:"confirm_name"`
	}
	body, ok := decodeJSON[deleteBody](s, w, r)
	if !ok {
		return
	}
	deletion, err := s.Team.RequestDeletion(r.Context(), wsID, principal.UserID, body.ConfirmName, reqMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.invalidateAuthWorkspace(wsID)
	s.respondJSON(w, r, http.StatusAccepted, deletion)
}

// handleGetDeletion returns the latest deletion process and each module's completion result.
func (s *Server) handleGetDeletion(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Team != nil)
	if !ok {
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	if _, isMember := membershipFrom(r); isMember {
		if err := s.authorize(r, v1.PermWorkspaceDelete, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
		deletion, err := s.Team.LatestDeletion(r.Context(), workspaceID)
		s.respondOK(w, r, deletion, err)
		return
	}
	deletion, err := s.Team.LatestDeletion(r.Context(), workspaceID)
	if err != nil || deletion.RequestedBy != principal.UserID {
		s.fail(w, r, codeWorkspaceScope, nil)
		return
	}
	s.respondJSON(w, r, http.StatusOK, deletion)
}

// handleListMembers returns workspace members.
func (s *Server) handleListMembers(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guardAny(w, r, s.Team != nil,
		v1.PermMemberInvite, v1.PermMemberGrantApp, v1.PermMemberRole, v1.PermMemberRemove)
	if !ok {
		return
	}
	members, err := s.Team.ListMembers(r.Context(), wsID)
	respondPaged(s, w, r, members, err)
}

// handleUpdateMember updates a member's app grants and invalidates cached auth state.
func (s *Server) handleUpdateMember(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Team != nil, v1.PermMemberGrantApp)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	type patchBody struct {
		AppIDs *[]string `json:"app_ids"`
	}
	body, ok := decodeJSON[patchBody](s, w, r)
	if !ok {
		return
	}
	if body.AppIDs == nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "empty_patch"})
		return
	}
	targetID := pathParam(r, "user_id")
	member, err := s.Team.UpdateMember(r.Context(), wsID, principal.UserID, targetID, *body.AppIDs, ifMatch, reqMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.invalidateAuthUser(targetID)
	s.respondJSON(w, r, http.StatusOK, member)
}

// handleUpdateMemberRole changes a member's built-in or custom role and invalidates cached auth state.
func (s *Server) handleUpdateMemberRole(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Team != nil, v1.PermMemberRole)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	type roleBody struct {
		Role   string  `json:"role"`
		RoleID *string `json:"role_id"`
	}
	body, ok := decodeJSON[roleBody](s, w, r)
	if !ok {
		return
	}
	roleID := ""
	if body.RoleID != nil {
		roleID = strings.TrimSpace(*body.RoleID)
	}
	membership, _ := membershipFrom(r)
	targetID := pathParam(r, "user_id")
	member, err := s.Team.UpdateMemberRole(r.Context(), wsID, principal.UserID, targetID, body.Role, roleID,
		membership.Role, membership.Permissions, ifMatch, reqMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.invalidateAuthUser(targetID)
	s.respondJSON(w, r, http.StatusOK, member)
}

// handleRemoveMember removes a member or lets them leave; takes effect immediately.
func (s *Server) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Team != nil)
	if !ok {
		return
	}
	targetID := pathParam(r, "user_id")
	if targetID != principal.UserID {
		if err := s.authorize(r, v1.PermMemberRemove, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	if err := s.Team.RemoveMember(r.Context(), pathParam(r, "workspace_id"), principal.UserID, targetID, reqMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	s.invalidateAuthUser(targetID)
	s.respondNoContent(w, r, nil)
}

// handleTransferSuperAdmin atomically transfers the top admin role.
func (s *Server) handleTransferSuperAdmin(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Team != nil, v1.PermRoleTransfer)
	if !ok {
		return
	}
	type transferBody struct {
		UserID string `json:"user_id"`
	}
	body, ok := decodeJSON[transferBody](s, w, r)
	if !ok {
		return
	}
	if strings.TrimSpace(body.UserID) == "" {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "user_id"})
		return
	}
	member, err := s.Team.TransferSuperAdmin(r.Context(), wsID, principal.UserID, body.UserID, reqMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.invalidateAuthUser(principal.UserID)
	s.invalidateAuthUser(body.UserID)
	s.respondJSON(w, r, http.StatusOK, member)
}

// handleListInvitations returns pending invitations without tokens.
func (s *Server) handleListInvitations(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Team != nil, v1.PermMemberInvite)
	if !ok {
		return
	}
	items, err := s.Team.ListInvitations(r.Context(), wsID)
	respondPaged(s, w, r, items, err)
}

// handleCreateInvitation creates an invitation and emails it when mail is configured.
func (s *Server) handleCreateInvitation(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Team != nil, v1.PermMemberInvite)
	if !ok {
		return
	}
	type inviteBody struct {
		Email  string  `json:"email"`
		Role   string  `json:"role"`
		RoleID *string `json:"role_id"`
	}
	body, ok := decodeJSON[inviteBody](s, w, r)
	if !ok {
		return
	}
	roleID := ""
	if body.RoleID != nil {
		roleID = strings.TrimSpace(*body.RoleID)
	}
	membership, _ := membershipFrom(r)
	invitation, err := s.Team.CreateInvitation(r.Context(), wsID, principal.UserID,
		body.Email, body.Role, roleID, membership.Role, membership.Permissions, reqMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if invitation.Email != "" && s.Mailer != nil && s.Mailer.Configured() {
		link := strings.TrimSuffix(s.Config.HTTP.PublicURL, "/") + invitation.AcceptPath + "?token=" + invitation.Token
		if sendErr := s.Mailer.Send(r.Context(), invitation.Email,
			"PodGents 空间邀请 / Workspace invitation",
			"你被邀请加入 PodGents 空间。接受链接（"+s.Config.Auth.InvitationTTL.String()+" 内有效）：\n"+link); sendErr != nil {
			s.Logger.Error("invitation_mail_failed", "error_kind", "delivery",
				"invitation_id", invitation.ID, "request_id", requestID(r.Context()), "trace_id", traceID(r.Context()))
		}
	}
	s.respondJSON(w, r, http.StatusCreated, invitation)
}

// handleRevokeInvitation revokes a pending invitation.
func (s *Server) handleRevokeInvitation(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Team != nil, v1.PermMemberInvite)
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Team.RevokeInvitation(r.Context(), wsID, principal.UserID, pathParam(r, "invitation_id"), reqMeta(r)))
}
