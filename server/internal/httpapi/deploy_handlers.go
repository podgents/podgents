package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/release"
)

func (s *Server) handleListAppGitBranches(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	items, err := s.App.ListGitBranches(r.Context(), wsID, appID)
	s.respondOK(w, r, items, err)
}

func (s *Server) handleListAppGitCommits(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 50 {
			limit = parsed
		}
	}
	result, err := s.App.ListGitCommits(r.Context(), wsID, appID, r.URL.Query().Get("branch"), limit)
	s.respondOK(w, r, result, err)
}

func (s *Server) handleCompareAppGitBranches(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	result, err := s.App.CompareGitBranches(r.Context(), wsID, appID, r.URL.Query().Get("base"), r.URL.Query().Get("head"))
	s.respondOK(w, r, result, err)
}

func (s *Server) handleCreateAppDeploy(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRelease, appID)
	if !ok {
		return
	}
	body, ok := decodeJSON[app.CreateDeployInput](s, w, r)
	if !ok {
		return
	}
	actor, ok := s.releaseActor(w, r)
	if !ok {
		return
	}
	created, err := s.App.CreateDeploy(r.Context(), wsID, appID,
		actor.Kind, actor.ID, actor.RunID, actor.UserID, body, requestMeta(r))
	s.respondAccepted(w, r, created, err)
}

func (s *Server) handleListAppDeploys(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]app.Deploy, error) {
		return s.App.ListDeploys(r.Context(), wsID, appID, r.URL.Query().Get("environment_id"), fetch)
	})
	if !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, items)
}

func (s *Server) handleGetAppDeploy(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	item, err := s.App.GetDeploy(r.Context(), wsID, appID, pathParam(r, "deploy_id"))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleResolveAppDeployConflict(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, principal, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRelease, appID)
	if !ok {
		return
	}
	body, ok := decodeJSON[app.ResolveConflictInput](s, w, r)
	if !ok {
		return
	}
	updated, err := s.App.ResolveDeployConflict(r.Context(), wsID, appID,
		pathParam(r, "deploy_id"), principal.UserID, body, requestMeta(r))
	s.respondAccepted(w, r, updated, err)
}

func (s *Server) handleRetryAppDeploy(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, principal, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRelease, appID)
	if !ok {
		return
	}
	created, err := s.App.RetryDeploy(r.Context(), wsID, appID,
		pathParam(r, "deploy_id"), principal.UserID, requestMeta(r))
	s.respondAccepted(w, r, created, err)
}

func (s *Server) handleCancelAppDeploy(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, principal, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRelease, appID)
	if !ok {
		return
	}
	cancelled, err := s.App.CancelDeploy(r.Context(), wsID, appID,
		pathParam(r, "deploy_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, cancelled, err)
}

// handleSaveAndRestartAppConfig saves environment config and rolls out the active app version with it.
func (s *Server) handleSaveAndRestartAppConfig(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, principal, ok := s.guardApp(w, r, s.App != nil && s.Release != nil, v1.PermAppConfigSave, appID)
	if !ok {
		return
	}
	if err := s.authorize(r, v1.PermAppRelease, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	// Run credentials pass PermAppRelease via agentRouteGuard; verify PermAppConfigSave as well.
	if principal.Run != nil && !s.agentHasPoint(r.Context(), principal.Run, v1.PermAppConfigSave, appID) {
		s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"permission_point": string(v1.PermAppConfigSave),
		}))
		return
	}
	type saveAndRestartBody struct {
		app.ConfigInput
		AcknowledgeScopeChange bool `json:"acknowledge_scope_change"`
	}
	body, ok := decodeJSON[saveAndRestartBody](s, w, r)
	if !ok {
		return
	}
	envID := pathParam(r, "environment_id")
	actor, ok := s.releaseActor(w, r)
	if !ok {
		return
	}
	if !body.AcknowledgeScopeChange && body.ClusterIDs != nil {
		if shrinks, exiting, sErr := s.Release.WouldShrinkEffectiveScope(r.Context(), wsID, appID, envID, *body.ClusterIDs); sErr != nil {
			s.failErr(w, r, sErr)
			return
		} else if shrinks {
			s.failErr(w, r, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason":         "scope_change_acknowledgement_required",
				"exited_targets": exiting,
			}))
			return
		}
	}

	saved, err := s.App.SaveConfig(r.Context(), wsID, appID, envID, principal.UserID, body.ConfigInput, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}

	versionID := saved.AppVersionID
	if versionID == "" {
		activeID, activeErr := s.Release.ActiveAppVersionID(r.Context(), wsID, appID, envID)
		if activeErr != nil {
			s.failErr(w, r, activeErr)
			return
		}
		versionID = activeID
	}
	if versionID == "" {
		s.respondJSON(w, r, http.StatusOK, map[string]any{"config": saved, "release": nil})
		return
	}

	rel, err := s.Release.Create(r.Context(), wsID, appID, release.CreateInput{
		EnvironmentID:          envID,
		AppVersionID:           versionID,
		AppConfigVersion:       saved.ConfigVersion,
		Intent:                 "deploy",
		ReplicaChoice:          "config",
		AcknowledgeScopeChange: body.AcknowledgeScopeChange,
		OverrideAppVersion:     true,
	}, actor, requestMeta(r))
	if err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) {
			details := make(map[string]any, len(apiErr.Details)+1)
			for k, v := range apiErr.Details {
				details[k] = v
			}
			details["config_version"] = saved.ConfigVersion
			err = v1.NewAPIError(apiErr.Code, details)
		}
		s.failErr(w, r, err)
		return
	}
	s.filterHealth(r, &rel)
	s.respondJSON(w, r, http.StatusOK, map[string]any{"config": saved, "release": rel})
}
