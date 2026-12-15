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

// handleFeishuEventCallback receives unauthenticated HTTP event and interactive card callbacks
// from Feishu Open Platform for a per-integration path token.
func (s *Server) handleFeishuEventCallback(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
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
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"providers": s.Integrations.Catalog(),
	})
}

func (s *Server) handleListAgentIntegrations(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Integrations.ListForAgent(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), s.integrationActor(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"items":     items,
		"providers": s.Integrations.Catalog(),
	})
}

func (s *Server) handleGetAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	item, err := s.Integrations.GetForAgent(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleCreateAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body integration.CreateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	created, err := s.Integrations.Create(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), s.integrationActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body integration.UpdateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	body.IfMatch = ifMatch
	updated, err := s.Integrations.Update(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.Integrations.Delete(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r), requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body integration.TestInput
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeBody(r, &body)
	}
	res, err := s.Integrations.TestConnection(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleReconnectAgentIntegration(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.Integrations.Reconnect(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSendAgentIntegrationMessage(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body integration.SendInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	res, err := s.Integrations.SendMessage(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListAgentIntegrationThreads(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Integrations.ListThreads(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), s.integrationActor(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleUnbindAgentIntegrationThread(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.Integrations.UnbindThread(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), pathParam(r, "integration_id"), pathParam(r, "thread_id"), s.integrationActor(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleBeginFeishuQR(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body integration.QRBeginInput
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeBody(r, &body)
	}
	res, err := s.Integrations.BeginFeishuQR(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), s.integrationActor(r), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handlePollFeishuQR(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	var body integration.QRPollInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	res, err := s.Integrations.PollFeishuQR(r.Context(), pathParam(r, "workspace_id"), resolveIntegrationAgentID(r), s.integrationActor(r), body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handlePreviewIntegrationBind(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	preview, err := s.Integrations.PreviewBindToken(r.Context(), token)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleCompleteIntegrationBind(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	bound, err := s.Integrations.CompleteBindToken(r.Context(), principal.UserID, body.Token)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, bound)
}

func (s *Server) handleListMyExternalIdentities(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	items, err := s.Integrations.ListMyExternalIdentities(r.Context(), pathParam(r, "workspace_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleDeleteMyExternalIdentity(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	if err := s.Integrations.DeleteMyExternalIdentity(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "identity_id")); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetMyPushChannel(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	ch, err := s.Integrations.GetMyPushChannel(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "provider"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) handleSaveMyPushChannel(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body integration.UserPushChannelInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	saved, err := s.Integrations.SaveMyPushChannel(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "provider"), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteMyPushChannel(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	if err := s.Integrations.DeleteMyPushChannel(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "provider")); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestMyPushChannel(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	if err := s.Integrations.TestMyPushChannel(r.Context(), pathParam(r, "workspace_id"), principal.UserID, pathParam(r, "provider")); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
