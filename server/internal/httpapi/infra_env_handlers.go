package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/infra"
)

func (s *Server) handleListEnvironments(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	items, err := s.Infra.ListEnvironments(r.Context(), wsID)
	respondPaged(s, w, r, items, err)
}

func (s *Server) handleGetEnvironment(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	env, err := s.Infra.GetEnvironment(r.Context(), wsID, pathParam(r, "environment_id"))
	s.respondOK(w, r, env, err)
}

func (s *Server) handleCreateEnvironment(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermEnvManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.EnvironmentInput](s, w, r)
	if !ok {
		return
	}
	env, err := s.Infra.CreateEnvironment(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, env, err)
}

func (s *Server) handleUpdateEnvironment(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermEnvManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.EnvironmentInput](s, w, r)
	if !ok {
		return
	}
	env, err := s.Infra.UpdateEnvironment(r.Context(), wsID, pathParam(r, "environment_id"), principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, env, err)
}

func (s *Server) handleDeleteEnvironment(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermEnvManage)
	if !ok {
		return
	}
	err := s.Infra.DeleteEnvironment(r.Context(), wsID, pathParam(r, "environment_id"), principal.UserID, requestMeta(r))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleAddEnvironmentCluster(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermEnvManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.EnvironmentClusterInput](s, w, r)
	if !ok {
		return
	}
	env, err := s.Infra.AddEnvironmentCluster(r.Context(), wsID, pathParam(r, "environment_id"), principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, env, err)
}

func (s *Server) handleRemoveEnvironmentCluster(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermEnvManage)
	if !ok {
		return
	}
	env, err := s.Infra.RemoveEnvironmentCluster(r.Context(), wsID, pathParam(r, "environment_id"), pathParam(r, "cluster_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, env, err)
}

func (s *Server) handleListScopes(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	rows, err := s.Infra.ListEnvironmentScopes(r.Context(), wsID, pathParam(r, "environment_id"))
	respondPaged(s, w, r, rows, err)
}

func (s *Server) handleListDeploymentTargets(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	items, err := s.Infra.ListDeploymentTargets(r.Context(), wsID, pathParam(r, "environment_id"))
	respondPaged(s, w, r, items, err)
}

func (s *Server) handleGetScope(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.Infra != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	scope, err := s.Infra.GetScope(r.Context(), wsID, appID, pathParam(r, "environment_id"))
	s.respondOK(w, r, scope, err)
}

func (s *Server) handleSaveScope(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, principal, ok := s.guardApp(w, r, s.Infra != nil, v1.PermAppConfigSave, appID)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.ScopeInput](s, w, r)
	if !ok {
		return
	}
	scope, err := s.Infra.SaveScope(r.Context(), wsID, appID, pathParam(r, "environment_id"), principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, scope, err)
}

func (s *Server) handleDeleteScope(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermEnvManage, ""); err != nil {
		if s.authorize(r, v1.PermAppConfigSave, appID) != nil {
			s.failErr(w, r, err)
			return
		}
	}
	principal, _ := principalFrom(r.Context())
	err := s.Infra.DeleteScope(r.Context(), pathParam(r, "workspace_id"), appID, pathParam(r, "environment_id"), principal.UserID, requestMeta(r))
	s.respondNoContent(w, r, err)
}
