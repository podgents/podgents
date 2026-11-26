package httpapi

import (
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/identity"
)

// handleListWorkspaces returns the workspaces visible to the current user.
func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	items, err := s.Team.List(r.Context(), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"items": boundWorkspaces(principal, items)})
}

// handleCreateWorkspace creates a workspace; the creator becomes super admin.
func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	workspace, err := s.Team.Create(r.Context(), principal.UserID, body.Name, identity.RequestMeta{
		RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, workspace)
}

// handleGetWorkspace returns workspace details and the current role.
func (s *Server) handleGetWorkspace(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	workspace, err := s.Team.Get(r.Context(), pathParam(r, "workspace_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, workspace)
}

// handleUpdateWorkspace updates workspace settings; super admin only.
func (s *Server) handleUpdateWorkspace(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermWorkspaceSettings, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Name     *string        `json:"name"`
		Settings map[string]any `json:"settings"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	workspace, err := s.Team.Update(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		body.Name, body.Settings, ifMatch, identity.RequestMeta{
			RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
		})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, workspace)
}

// handleDeletionImpact reports the scope and blockers of a deletion.
func (s *Server) handleDeletionImpact(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermWorkspaceDelete, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	impact, err := s.Team.ImpactFor(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, impact)
}

// handleDeleteWorkspace starts a workspace deletion; the name must be confirmed and nothing destructive runs while blockers exist.
func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermWorkspaceDelete, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		ConfirmName string `json:"confirm_name"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	deletion, err := s.Team.RequestDeletion(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		body.ConfirmName, identity.RequestMeta{
			RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
		})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, deletion)
}

// handleGetDeletion returns the latest deletion process and each module's completion result.
//
// Deleting a workspace revokes membership, so this endpoint does not use requireWorkspace:
// undeleted workspaces are checked by workspace.delete; for a deleted workspace only the
// requester of that deletion can read the record, and everyone else gets the same result as
// "workspace not found", so existence is not leaked.
func (s *Server) handleGetDeletion(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	if _, isMember := membershipFrom(r); isMember {
		if err := s.authorize(r, v1.PermWorkspaceDelete, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
	} else {
		deletion, err := s.Team.LatestDeletion(r.Context(), workspaceID)
		if err != nil || deletion.RequestedBy != principal.UserID {
			s.fail(w, r, codeWorkspaceScope, nil)
			return
		}
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusOK, deletion)
		return
	}
	deletion, err := s.Team.LatestDeletion(r.Context(), workspaceID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, deletion)
}

// handleListMembers returns workspace members, including language for the member table.
func (s *Server) handleListMembers(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	// Member management needs the roster; app grants, invitations and role assignment are separate capabilities.
	if !s.canAny(r, v1.PermMemberInvite, v1.PermMemberGrantApp, v1.PermMemberRole, v1.PermMemberRemove) {
		s.failErr(w, r, v1.NewAPIError(v1.ErrRoleRequired, map[string]any{"permission_point": string(v1.PermMemberInvite)}))
		return
	}
	members, err := s.Team.ListMembers(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(members))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, members[start:end])
}

// handleUpdateMember updates a member's app grants.
func (s *Server) handleUpdateMember(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermMemberGrantApp, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		AppIDs *[]string `json:"app_ids"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if body.AppIDs == nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "empty_patch"})
		return
	}
	principal, _ := principalFrom(r.Context())
	member, err := s.Team.UpdateMember(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		pathParam(r, "user_id"), *body.AppIDs, ifMatch, identity.RequestMeta{
			RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
		})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, member)
}

// handleUpdateMemberRole changes a member's built-in or custom role.
func (s *Server) handleUpdateMemberRole(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermMemberRole, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Role   string  `json:"role"`
		RoleID *string `json:"role_id"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	roleID := ""
	if body.RoleID != nil {
		roleID = strings.TrimSpace(*body.RoleID)
	}
	principal, _ := principalFrom(r.Context())
	membership, _ := membershipFrom(r)
	member, err := s.Team.UpdateMemberRole(r.Context(), pathParam(r, "workspace_id"),
		principal.UserID, pathParam(r, "user_id"), body.Role, roleID,
		membership.Role, membership.Permissions, ifMatch, identity.RequestMeta{
			RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
		})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, member)
}

// handleRemoveMember removes a member or lets them leave; both take effect immediately.
func (s *Server) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	targetID := pathParam(r, "user_id")
	if targetID != principal.UserID {
		if err := s.authorize(r, v1.PermMemberRemove, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	if err := s.Team.RemoveMember(r.Context(), pathParam(r, "workspace_id"), principal.UserID, targetID,
		identity.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())}); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// handleTransferSuperAdmin atomically transfers the top admin role.
func (s *Server) handleTransferSuperAdmin(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermRoleTransfer, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		UserID string `json:"user_id"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if strings.TrimSpace(body.UserID) == "" {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "user_id"})
		return
	}
	principal, _ := principalFrom(r.Context())
	member, err := s.Team.TransferSuperAdmin(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		body.UserID, identity.RequestMeta{
			RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
		})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, member)
}

// handleListInvitations returns pending invitations without tokens.
func (s *Server) handleListInvitations(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermMemberInvite, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Team.ListInvitations(r.Context(), pathParam(r, "workspace_id"))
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

// handleCreateInvitation creates an invitation. An email invitation is also delivered when a mail
// channel is configured; without an email the response token backs a share link.
func (s *Server) handleCreateInvitation(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermMemberInvite, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Email  string  `json:"email"`
		Role   string  `json:"role"`
		RoleID *string `json:"role_id"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	roleID := ""
	if body.RoleID != nil {
		roleID = strings.TrimSpace(*body.RoleID)
	}
	principal, _ := principalFrom(r.Context())
	membership, _ := membershipFrom(r)
	workspaceID := pathParam(r, "workspace_id")
	invitation, err := s.Team.CreateInvitation(r.Context(), workspaceID, principal.UserID,
		body.Email, body.Role, roleID, membership.Role, membership.Permissions, identity.RequestMeta{
			RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
		})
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
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, invitation)
}

// handleRevokeInvitation revokes a pending invitation.
func (s *Server) handleRevokeInvitation(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermMemberInvite, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Team.RevokeInvitation(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		pathParam(r, "invitation_id"), identity.RequestMeta{
			RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
		}); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}
