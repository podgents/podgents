package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// registerAccountAndWorkspaceRoutes mounts user account, workspace administration, files, search, events, notifications, skills, and model routes.
func (s *Server) registerAccountAndWorkspaceRoutes(protected chi.Router, ws wsRoutes) {
	s.route(protected, http.MethodGet, "/auth/session", human(), s.handleSession)
	s.route(protected.With(s.idempotent("auth")), http.MethodPost, "/automation-tokens", human(), s.handleCreateAutomationToken)
	s.route(protected, http.MethodGet, "/automation-tokens", human(), s.handleListAutomationTokens)
	s.route(protected, http.MethodDelete, "/automation-tokens/{token_id}", human(), s.handleRevokeAutomationToken)
	s.route(protected.With(s.idempotent("auth")), http.MethodPost, "/auth/cli/sessions", human(), s.handleCreateCLISession)
	s.route(protected.With(s.idempotent("user")), http.MethodDelete, "/auth/session", human(), s.handleLogout)
	s.route(protected, http.MethodGet, "/me", human(), s.handleMe)
	s.route(protected.With(s.idempotent("user")), http.MethodPatch, "/me", human(), s.handleUpdateMe)
	s.route(protected.With(s.idempotent("user")), http.MethodPost, "/auth/invitations/accept", human(), s.handleAcceptInvitation)
	s.route(protected, http.MethodGet, "/integrations/bind/preview", human(), s.handlePreviewIntegrationBind)
	s.route(protected.With(s.idempotent("user")), http.MethodPost, "/integrations/bind/complete", human(), s.handleCompleteIntegrationBind)
	s.route(protected.With(s.idempotent("user")), http.MethodPost, "/workspaces", human(), s.handleCreateWorkspace)
	s.route(protected, http.MethodGet, "/workspaces", human(), s.handleListWorkspaces)
	s.route(protected, http.MethodGet, "/workspaces/{workspace_id}/deletion", human(), s.handleGetDeletion)
	s.route(protected, http.MethodGet, "/install/sessions/{session_id}", human(), s.handleInstallSession)

	ws.postScoped("/shell/tickets", human(), s.handleCreateShellTicket)
	ws.get("", point(v1.PermWorkspaceSettings), s.handleGetWorkspace)
	ws.patch("", point(v1.PermWorkspaceSettings), s.handleUpdateWorkspace)
	ws.del("", point(v1.PermWorkspaceDelete), s.handleDeleteWorkspace)
	ws.get("/deletion-impact", point(v1.PermWorkspaceDelete), s.handleDeletionImpact)

	ws.get("/members", point(v1.PermMemberInvite), s.handleListMembers)
	ws.patch("/members/{user_id}", point(v1.PermMemberGrantApp), s.handleUpdateMember)
	ws.put("/members/{user_id}/role", human(), s.handleUpdateMemberRole)
	ws.del("/members/{user_id}", point(v1.PermMemberRemove), s.handleRemoveMember)
	ws.post("/transfer-superadmin", human(), s.handleTransferSuperAdmin)

	ws.get("/roles", point(v1.PermMemberRole), s.handleListRoles)
	ws.post("/roles", human(), s.handleCreateRole)
	ws.put("/roles/{role_id}", human(), s.handleUpdateRole)
	ws.del("/roles/{role_id}", human(), s.handleDeleteRole)

	ws.get("/invitations", point(v1.PermMemberInvite), s.handleListInvitations)
	ws.post("/invitations", point(v1.PermMemberInvite), s.handleCreateInvitation)
	ws.del("/invitations/{invitation_id}", point(v1.PermMemberInvite), s.handleRevokeInvitation)

	ws.get("/connections", point(v1.PermConnectionManage), s.handleListConnections)
	ws.post("/connections", point(v1.PermConnectionManage), s.handleCreateConnection)
	ws.patch("/connections/{connection_id}", point(v1.PermConnectionManage), s.handleUpdateConnection)
	ws.del("/connections/{connection_id}", point(v1.PermConnectionManage), s.handleDeleteConnection)

	ws.postScoped("/files", point(v1.PermFileUpload), s.handleUploadFile)
	ws.get("/files/{file_id}", point(v1.PermFileDownload), s.handleGetFile)
	ws.get("/files/{file_id}/content", point(v1.PermFileDownload), s.handleDownloadFile)

	ws.get("/search", point(v1.PermTopicMessage), s.handleWorkspaceSearch)
	ws.get("/triage", human(), s.handleListTriage)
	ws.post("/triage/failures/dismiss", human(), s.handleDismissTriageFailure)
	ws.get("/repos", point(v1.PermRepoRead), s.handleListRepositories)

	ws.get("/fields", point(v1.PermFieldDefine), s.handleListFields)
	ws.post("/fields", point(v1.PermFieldDefine), s.handleCreateField)
	ws.patch("/fields/{field_id}", point(v1.PermFieldDefine), s.handleUpdateField)
	ws.del("/fields/{field_id}", point(v1.PermFieldDefine), s.handleDeleteField)

	ws.get("/events", point(v1.PermEventRead), s.handleListEvents)
	ws.get("/events/stream", point(v1.PermEventRead), s.handleStreamEvents)
	ws.get("/audit-logs", point(v1.PermAuditRead), s.handleListAuditLogs)

	ws.get("/notifications", human(), s.handleListNotifications)
	ws.post("/notifications/read", human(), s.handleMarkNotificationsRead)
	ws.post("/notifications/read-by-link", human(), s.handleMarkNotificationsReadByLink)
	ws.get("/notifications/stream", human(), s.handleStreamNotifications)
	ws.get("/notification-preferences", human(), s.handleGetNotificationPreferences)
	ws.put("/notification-preferences", human(), s.handleSaveNotificationPreferences)
	ws.get("/external-identities", human(), s.handleListMyExternalIdentities)
	ws.del("/external-identities/{identity_id}", human(), s.handleDeleteMyExternalIdentity)
	ws.get("/notification-channels/{provider}", human(), s.handleGetMyPushChannel)
	ws.put("/notification-channels/{provider}", human(), s.handleSaveMyPushChannel)
	ws.del("/notification-channels/{provider}", human(), s.handleDeleteMyPushChannel)
	ws.post("/notification-channels/{provider}/test", human(), s.handleTestMyPushChannel)

	ws.get("/skills", point(v1.PermSkillManage), s.handleListSkills)
	ws.get("/skills/{skill_id}", point(v1.PermSkillManage), s.handleGetSkill)
	ws.post("/skills", point(v1.PermSkillManage), s.handleCreateSkill)
	ws.patch("/skills/{skill_id}", point(v1.PermSkillManage), s.handleUpdateSkill)
	ws.del("/skills/{skill_id}", point(v1.PermSkillManage), s.handleDeleteSkill)
	ws.post("/skills/import", point(v1.PermSkillManage), s.handleImportSkill)
	ws.post("/skills/check-updates", point(v1.PermSkillManage), s.handleCheckSkillUpdates)
	ws.post("/skills/{skill_id}/check-update", point(v1.PermSkillManage), s.handleCheckSkillUpdate)
	ws.post("/skills/{skill_id}/update", point(v1.PermSkillManage), s.handleApplySkillUpdate)
	ws.put("/skills/{skill_id}/source", point(v1.PermSkillManage), s.handleLinkSkillSource)

	ws.get("/model-service", point(v1.PermAgentManageAny), s.handleGetModelService)
	ws.put("/model-service", point(v1.PermWorkspaceSettings), s.handleSaveModelService)
	ws.post("/model-service/test", point(v1.PermWorkspaceSettings), s.handleTestModelService)
	ws.get("/direct-models", point(v1.PermTopicCreate), s.handleGetDirectModels)
	ws.put("/direct-models", point(v1.PermWorkspaceSettings), s.handleSaveDirectModels)
	ws.get("/model-usage", point(v1.PermWorkspaceSettings), s.handleGetModelUsage)
	ws.put("/model-quota", point(v1.PermWorkspaceSettings), s.handleSaveModelQuota)
}
