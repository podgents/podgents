package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/auth"
)

// appReady reports unavailable when App is not injected instead of returning empty data.
func (s *Server) appReady(w http.ResponseWriter, r *http.Request) bool {
	if s.App == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return false
	}
	return true
}

func (s *Server) handleListApps(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.App.List(r.Context(), pathParam(r, "workspace_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	counts := map[string]int{"all": len(items)}
	for _, item := range items {
		if item.Source == "git" {
			counts["git"]++
		}
		if item.Source == "image" {
			counts["image"]++
		}
	}
	setCountHeaders(w, counts)
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

func (s *Server) handleCreateApp(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermAppCreate, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body app.CreateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if len(body.ProjectIDs) > 0 {
		if err := s.authorizeProjectAssociation(r, principal); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	created, err := s.App.Create(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleGetApp(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.App.Get(r.Context(), pathParam(r, "workspace_id"), appID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleUpdateApp(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	manage, err := s.App.CanManage(r.Context(), workspaceID, appID, principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if !manage {
		s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_app_owner_or_admin"}))
		return
	}
	var body app.UpdateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if body.ProjectIDs != nil {
		existing, getErr := s.App.Get(r.Context(), workspaceID, appID)
		if getErr != nil {
			s.failErr(w, r, getErr)
			return
		}
		if !sameProjectIDSet(existing.ProjectIDs, *body.ProjectIDs) {
			if err := s.authorizeProjectAssociation(r, principal); err != nil {
				s.failErr(w, r, err)
				return
			}
		}
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	updated, err := s.App.Update(r.Context(), workspaceID, appID, principal.UserID, body, ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) authorizeProjectAssociation(r *http.Request, principal auth.Principal) error {
	if err := s.authorize(r, v1.PermProjectManage, ""); err != nil {
		return err
	}
	if principal.Run != nil && !s.agentHasPoint(r.Context(), principal.Run, v1.PermProjectManage, "") {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason":           "agent_permission_missing",
			"permission_point": string(v1.PermProjectManage),
		})
	}
	return nil
}

func sameProjectIDSet(a, b []string) bool {
	setA := map[string]bool{}
	for _, raw := range a {
		if id := strings.TrimSpace(raw); id != "" {
			setA[id] = true
		}
	}
	setB := map[string]bool{}
	for _, raw := range b {
		if id := strings.TrimSpace(raw); id != "" {
			setB[id] = true
		}
	}
	if len(setA) != len(setB) {
		return false
	}
	for id := range setA {
		if !setB[id] {
			return false
		}
	}
	return true
}

func (s *Server) handleListAppVersions(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]app.Version, error) {
		return s.App.ListVersions(r.Context(), pathParam(r, "workspace_id"), appID, fetch)
	})
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleGetAppVersion(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.App.GetVersion(r.Context(), pathParam(r, "workspace_id"), appID, pathParam(r, "version_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleCreateAppBuild(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppBuild, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body app.BuildInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if body.OriginRunID != nil && strings.TrimSpace(*body.OriginRunID) != "" {
		// The linked run must be visible to the caller via the runs module's own read path
		// (private topics treat non-participants as nonexistent); run visibility does not imply app visibility.
		originRunID := strings.TrimSpace(*body.OriginRunID)
		if _, err := uuid.Parse(originRunID); err != nil {
			// A malformed ID is a caller input error, not something to mask as "not found".
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "origin_run_id", "reason": "invalid",
			}))
			return
		}
		if s.Runs == nil {
			s.failErr(w, r, s.serviceUnavailable())
			return
		}
		if _, err := s.Runs.Get(r.Context(), pathParam(r, "workspace_id"),
			originRunID, principal.UserID); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	build, err := s.App.CreateBuild(r.Context(), pathParam(r, "workspace_id"), appID, principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, build)
}

func (s *Server) handleListAppBuilds(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]app.Build, error) {
		return s.App.ListBuilds(r.Context(), pathParam(r, "workspace_id"), appID,
			r.URL.Query().Get("origin_run_id"), fetch)
	})
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// buildDetail is the build detail: build fields are unchanged; the log window truncation
// state is appended so readers can page backward (log_before_seq) instead of treating
// the returned window as the complete log.
type buildDetail struct {
	app.Build
	LogsTruncated    bool   `json:"logs_truncated"`
	LogNextBeforeSeq *int64 `json:"log_next_before_seq,omitempty"`
}

func (s *Server) handleGetAppBuild(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	logLimit, err := parseLogLimit(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	beforeSeq, err := parseLogBeforeSeq(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.App.GetBuild(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "build_id"), 0)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	page, err := s.App.BuildLogs(r.Context(), item.ID, logLimit, beforeSeq)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	item.Logs = page.Logs
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, buildDetail{
		Build: item, LogsTruncated: page.Truncated, LogNextBeforeSeq: page.NextBeforeSeq,
	})
}

// parseLogLimit parses the build log window size (log_limit): default 200, explicit values must be 1–1000.
// Invalid values are rejected as invalid_argument instead of silently falling back to the default,
// so the caller never receives a different window than requested (matching log_before_seq / limit fail-closed semantics).
func parseLogLimit(r *http.Request) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("log_limit"))
	if raw == "" {
		return 200, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > 1000 {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "log_limit", "reason": "out_of_range", "min": 1, "max": 1000,
		})
	}
	return value, nil
}

// parseLogBeforeSeq parses the backward log cursor (log_before_seq).
// Empty means start from the newest; non-integers or negative values are rejected as invalid arguments rather than silently reading from the start.
func parseLogBeforeSeq(r *http.Request) (int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("log_before_seq"))
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "log_before_seq", "reason": "out_of_range",
		})
	}
	return value, nil
}

func (s *Server) handleRetryAppBuild(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppBuild, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	build, err := s.App.RetryBuild(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "build_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, build)
}

func (s *Server) handleGetAppConfig(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.App.GetConfig(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleSaveAppConfig(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppConfigSave, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body app.ConfigInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	saved, err := s.App.SaveConfig(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleListAppConfigVersions(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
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
		return s.App.ListConfigVersions(r.Context(), pathParam(r, "workspace_id"), appID,
			pathParam(r, "environment_id"), before, fetch)
	})
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleListAppEnvironments(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.App.ListAppEnvironments(r.Context(), pathParam(r, "workspace_id"), appID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleDiffAppConfigVersions(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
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
	item, err := s.App.DiffConfigVersions(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"), from, to)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleListAppConfigKeys(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.App.ListConfigKeys(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleVariableHistory(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.App.VariableHistory(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"), pathParam(r, "key"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleSecretHistory(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.App.SecretHistory(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"), pathParam(r, "key"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleSyncAppConfig(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, v1.PermAppConfigSave, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body app.ConfigSyncInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.App.SyncConfig(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleGetAppConfigVersion(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	version, err := strconv.Atoi(pathParam(r, "config_version"))
	if err != nil || version <= 0 {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config_version"}))
		return
	}
	item, err := s.App.GetConfigVersion(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"), version)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleGetBuildTarget(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	item, err := s.App.GetBuildTarget(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

type buildTargetRequest struct {
	Strategy string `json:"strategy"`
	// MachineIDs is required: only an explicit empty list clears the target, a missing field is a client bug.
	MachineIDs *[]string `json:"machine_ids"`
}

// handleSetBuildTarget lets admins configure the build execution target (reusing machine-connect permission).
func (s *Server) handleSetBuildTarget(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermMachineConnect, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body buildTargetRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if body.MachineIDs == nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_ids"}))
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.App.SetBuildTarget(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		app.SetBuildTargetInput{Strategy: body.Strategy, MachineIDs: *body.MachineIDs}, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// --- Executor build protocol (machine credential auth) ---

func (s *Server) handleClaimAppBuild(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	credential, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	build, err := s.App.ClaimBuild(r.Context(), credential.WorkspaceID, credential.MachineID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"build": build})
}

func (s *Server) handleAppBuildProgress(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	credential, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	var body app.BuildProgress
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.App.ReportBuildProgress(r.Context(), credential.WorkspaceID, credential.MachineID,
		pathParam(r, "build_id"), body); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAppBuildResult(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	credential, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	var body app.BuildResult
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	build, err := s.App.ReportBuildResult(r.Context(), credential.WorkspaceID, credential.MachineID,
		pathParam(r, "build_id"), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, build)
}
