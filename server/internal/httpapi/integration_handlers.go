package httpapi

import (
	"io"
	"net/http"
	"strings"

	"github.com/podgents/podgents/server/internal/integration"
)

const maxFeishuCallbackBodyBytes = 2 << 20

func (s *Server) integrationActor(r *http.Request) integration.Actor {
	principal, _ := principalFrom(r.Context())
	if principal.Run != nil {
		return integration.Actor{
			Kind:       "agent",
			ID:         principal.Run.AgentID,
			UserID:     principal.Run.OriginUserID,
			RunID:      principal.Run.RunID,
			ManagesAny: false,
			Provenance: principal.Run.Provenance,
		}
	}
	return integration.UserActor(principal.UserID, s.canManageAgents(r))
}

func resolveIntegrationAgentID(r *http.Request) string {
	agentID := pathParam(r, "agent_id")
	if agentID == "self" {
		if principal, ok := principalFrom(r.Context()); ok && principal.Run != nil && principal.Run.AgentID != "" {
			return principal.Run.AgentID
		}
	}
	return agentID
}

// handleFeishuEventCallback receives HTTP event and interactive card callbacks from Feishu Open Platform.
func (s *Server) handleFeishuEventCallback(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxFeishuCallbackBodyBytes+1))
	if err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "unreadable_body"})
		return
	}
	if len(raw) > maxFeishuCallbackBodyBytes {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "payload_too_large"})
		return
	}
	respBody, status, handleErr := s.Integrations.HandleFeishuHTTPWebhook(r.Context(), pathParam(r, "path_token"), r.Header, raw)
	if handleErr != nil {
		s.failErr(w, r, handleErr)
		return
	}
	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if status <= 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write(respBody)
}

func (s *Server) handleIntegrationCatalog(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{"providers": s.Integrations.Catalog()})
}

func (s *Server) handleListAgentIntegrations(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	items, err := s.Integrations.ListForAgent(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), s.integrationActor(r))
	s.respondOK(w, r, map[string]any{"items": items, "providers": s.Integrations.Catalog()}, err)
}

func (s *Server) handleGetAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	item, err := s.Integrations.GetForAgent(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleCreateAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	body, ok := decodeJSON[integration.CreateInput](s, w, r)
	if !ok {
		return
	}
	created, err := s.Integrations.Create(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), s.integrationActor(r), body, requestMeta(r))
	s.respondCreated(w, r, created, err)
}

func (s *Server) handleUpdateAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[integration.UpdateInput](s, w, r)
	if !ok {
		return
	}
	body.IfMatch = ifMatch
	updated, err := s.Integrations.Update(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r), body, requestMeta(r))
	s.respondOK(w, r, updated, err)
}

func (s *Server) handleDeleteAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	s.respondNoContent(w, r, s.Integrations.Delete(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r), requestMeta(r)))
}

func (s *Server) handleTestAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	var body integration.TestInput
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeBody(r, &body)
	}
	res, err := s.Integrations.TestConnection(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r), body)
	s.respondOK(w, r, res, err)
}

func (s *Server) handleReconnectAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	err := s.Integrations.Reconnect(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r))
	s.respondOK(w, r, map[string]any{"ok": true}, err)
}

func (s *Server) handleSendAgentIntegrationMessage(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	body, ok := decodeJSON[integration.SendInput](s, w, r)
	if !ok {
		return
	}
	res, err := s.Integrations.SendMessage(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r), body)
	s.respondOK(w, r, res, err)
}

func (s *Server) handleListAgentIntegrationThreads(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	items, err := s.Integrations.ListThreads(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r))
	s.respondItems(w, r, items, err)
}

func (s *Server) handleUnbindAgentIntegrationThread(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	s.respondNoContent(w, r, s.Integrations.UnbindThread(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), pathParam(r, "thread_id"), s.integrationActor(r)))
}

func (s *Server) handleBeginFeishuQR(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	var body integration.QRBeginInput
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeBody(r, &body)
	}
	res, err := s.Integrations.BeginFeishuQR(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), s.integrationActor(r), body)
	s.respondOK(w, r, res, err)
}

func (s *Server) handlePollFeishuQR(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	body, ok := decodeJSON[integration.QRPollInput](s, w, r)
	if !ok {
		return
	}
	res, err := s.Integrations.PollFeishuQR(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), s.integrationActor(r), body, requestMeta(r))
	s.respondOK(w, r, res, err)
}

func (s *Server) handlePreviewIntegrationBind(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Integrations != nil) {
		return
	}
	preview, err := s.Integrations.PreviewBindToken(r.Context(), strings.TrimSpace(r.URL.Query().Get("token")))
	s.respondOK(w, r, preview, err)
}

func (s *Server) handleCompleteIntegrationBind(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Integrations != nil)
	if !ok {
		return
	}
	type bindBody struct {
		Token string `json:"token"`
	}
	body, ok := decodeJSON[bindBody](s, w, r)
	if !ok {
		return
	}
	bound, err := s.Integrations.CompleteBindToken(r.Context(), principal.UserID, body.Token)
	s.respondOK(w, r, bound, err)
}

func (s *Server) handleListMyExternalIdentities(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Integrations != nil)
	if !ok {
		return
	}
	items, err := s.Integrations.ListMyExternalIdentities(r.Context(), pathParam(r, "workspace_id"), principal.UserID)
	s.respondItems(w, r, items, err)
}

func (s *Server) handleDeleteMyExternalIdentity(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Integrations != nil)
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Integrations.DeleteMyExternalIdentity(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "identity_id")))
}

func (s *Server) handleGetMyPushChannel(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Integrations != nil)
	if !ok {
		return
	}
	ch, err := s.Integrations.GetMyPushChannel(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "provider"))
	s.respondOK(w, r, ch, err)
}

func (s *Server) handleSaveMyPushChannel(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Integrations != nil)
	if !ok {
		return
	}
	body, ok := decodeJSON[integration.UserPushChannelInput](s, w, r)
	if !ok {
		return
	}
	saved, err := s.Integrations.SaveMyPushChannel(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "provider"), body)
	s.respondOK(w, r, saved, err)
}

func (s *Server) handleDeleteMyPushChannel(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Integrations != nil)
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Integrations.DeleteMyPushChannel(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "provider")))
}

func (s *Server) handleTestMyPushChannel(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Integrations != nil)
	if !ok {
		return
	}
	s.respondOK(w, r, map[string]any{"ok": true},
		s.Integrations.TestMyPushChannel(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "provider")))
}
