package httpapi

import (
	"net/http"
	"strconv"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
)

func (s *Server) handleGetAppConfig(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	item, err := s.App.GetConfig(r.Context(), wsID, appID, pathParam(r, "environment_id"))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleSaveAppConfig(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, principal, ok := s.guardApp(w, r, s.App != nil, v1.PermAppConfigSave, appID)
	if !ok {
		return
	}
	body, ok := decodeJSON[app.ConfigInput](s, w, r)
	if !ok {
		return
	}
	saved, err := s.App.SaveConfig(r.Context(), wsID, appID, pathParam(r, "environment_id"), principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, saved, err)
}

func (s *Server) handleListAppConfigVersions(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	before := 0
	if raw := r.URL.Query().Get("before"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "before"}))
			return
		}
		before = parsed
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]app.ConfigVersionSummary, error) {
		return s.App.ListConfigVersions(r.Context(), wsID, appID, pathParam(r, "environment_id"), before, fetch)
	})
	if !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, items)
}

func (s *Server) handleListAppEnvironments(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	items, err := s.App.ListAppEnvironments(r.Context(), wsID, appID)
	s.respondOK(w, r, items, err)
}

func (s *Server) handleDiffAppConfigVersions(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	parse := func(name string) (int, bool) {
		raw, present := r.URL.Query()[name]
		if !present || len(raw) == 0 || raw[0] == "" {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": name}))
			return 0, false
		}
		value, err := strconv.Atoi(raw[0])
		if err != nil || value < 0 {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": name}))
			return 0, false
		}
		return value, true
	}
	from, ok := parse("from")
	if !ok {
		return
	}
	to, ok := parse("to")
	if !ok || to <= 0 {
		if ok {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "to"}))
		}
		return
	}
	item, err := s.App.DiffConfigVersions(r.Context(), wsID, appID, pathParam(r, "environment_id"), from, to)
	s.respondOK(w, r, item, err)
}

func (s *Server) handleListAppConfigKeys(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	items, err := s.App.ListConfigKeys(r.Context(), wsID, appID, pathParam(r, "environment_id"))
	s.respondOK(w, r, items, err)
}

func (s *Server) handleVariableHistory(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	items, err := s.App.VariableHistory(r.Context(), wsID, appID, pathParam(r, "environment_id"), pathParam(r, "key"))
	s.respondOK(w, r, items, err)
}

func (s *Server) handleSecretHistory(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	items, err := s.App.SecretHistory(r.Context(), wsID, appID, pathParam(r, "environment_id"), pathParam(r, "key"))
	s.respondOK(w, r, items, err)
}

func (s *Server) handleSyncAppConfig(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, principal, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	if err := s.authorize(r, v1.PermAppConfigSave, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	body, ok := decodeJSON[app.ConfigSyncInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.App.SyncConfig(r.Context(), wsID, appID, pathParam(r, "environment_id"), principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleGetAppConfigVersion(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	version, err := strconv.Atoi(pathParam(r, "config_version"))
	if err != nil || version <= 0 {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config_version"}))
		return
	}
	item, err := s.App.GetConfigVersion(r.Context(), wsID, appID, pathParam(r, "environment_id"), version)
	s.respondOK(w, r, item, err)
}
