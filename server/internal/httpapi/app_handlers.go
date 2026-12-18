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

func (s *Server) appReady(w http.ResponseWriter, r *http.Request) bool {
	return s.ready(w, r, s.App != nil)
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
		if item.Source == "git" || item.Source == "image" {
			counts[item.Source]++
		}
	}
	setCountHeaders(w, counts)
	respondPaged(s, w, r, items, nil)
}

func (s *Server) handleCreateApp(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.App != nil, v1.PermAppCreate)
	if !ok {
		return
	}
	body, ok := decodeJSON[app.CreateInput](s, w, r)
	if !ok {
		return
	}
	if len(body.ProjectIDs) > 0 {
		if err := s.authorizeProjectAssociation(r, principal); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	created, err := s.App.Create(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, created, err)
}

func (s *Server) handleGetApp(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	item, err := s.App.Get(r.Context(), wsID, appID)
	s.respondOK(w, r, item, err)
}

func (s *Server) handleUpdateApp(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, principal, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	manage, err := s.App.CanManage(r.Context(), wsID, appID, principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if !manage {
		s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_app_owner_or_admin"}))
		return
	}
	body, ok := decodeJSON[app.UpdateInput](s, w, r)
	if !ok {
		return
	}
	if body.ProjectIDs != nil {
		existing, getErr := s.App.Get(r.Context(), wsID, appID)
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
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	updated, err := s.App.Update(r.Context(), wsID, appID, principal.UserID, body, ifMatch, requestMeta(r))
	s.respondOK(w, r, updated, err)
}

func (s *Server) authorizeProjectAssociation(r *http.Request, principal auth.Principal) error {
	if err := s.authorize(r, v1.PermProjectManage, ""); err != nil {
		return err
	}
	if principal.Run != nil && !s.agentHasPoint(r.Context(), principal.Run, v1.PermProjectManage, "") {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason": "agent_permission_missing", "permission_point": string(v1.PermProjectManage),
		})
	}
	return nil
}

func sameProjectIDSet(a, b []string) bool {
	setA, setB := map[string]bool{}, map[string]bool{}
	for _, raw := range a {
		if id := strings.TrimSpace(raw); id != "" {
			setA[id] = true
		}
	}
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
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]app.Version, error) {
		return s.App.ListVersions(r.Context(), wsID, appID, fetch)
	})
	if !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, items)
}

func (s *Server) handleGetAppVersion(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	item, err := s.App.GetVersion(r.Context(), wsID, appID, pathParam(r, "version_id"))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleCreateAppBuild(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, principal, ok := s.guardApp(w, r, s.App != nil, v1.PermAppBuild, appID)
	if !ok {
		return
	}
	body, ok := decodeJSON[app.BuildInput](s, w, r)
	if !ok {
		return
	}
	if body.OriginRunID != nil && strings.TrimSpace(*body.OriginRunID) != "" {
		originRunID := strings.TrimSpace(*body.OriginRunID)
		if _, err := uuid.Parse(originRunID); err != nil {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "origin_run_id", "reason": "invalid"}))
			return
		}
		if !s.ready(w, r, s.Runs != nil) {
			return
		}
		if _, err := s.Runs.Get(r.Context(), wsID, originRunID, principal.UserID); err != nil {
			s.failErr(w, r, err)
			return
		}
	}
	build, err := s.App.CreateBuild(r.Context(), wsID, appID, principal.UserID, body, requestMeta(r))
	s.respondAccepted(w, r, build, err)
}

func (s *Server) handleListAppBuilds(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
		return
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]app.Build, error) {
		return s.App.ListBuilds(r.Context(), wsID, appID, r.URL.Query().Get("origin_run_id"), fetch)
	})
	if !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, items)
}

type buildDetail struct {
	app.Build
	LogsTruncated    bool   `json:"logs_truncated"`
	LogNextBeforeSeq *int64 `json:"log_next_before_seq,omitempty"`
}

func (s *Server) handleGetAppBuild(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, _, ok := s.guardApp(w, r, s.App != nil, v1.PermAppRead, appID)
	if !ok {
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
	item, err := s.App.GetBuild(r.Context(), wsID, appID, pathParam(r, "build_id"), 0)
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
	s.respondJSON(w, r, http.StatusOK, buildDetail{Build: item, LogsTruncated: page.Truncated, LogNextBeforeSeq: page.NextBeforeSeq})
}

func parseLogLimit(r *http.Request) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("log_limit"))
	if raw == "" {
		return 200, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > 1000 {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "log_limit", "reason": "out_of_range", "min": 1, "max": 1000})
	}
	return value, nil
}

func parseLogBeforeSeq(r *http.Request) (int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("log_before_seq"))
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "log_before_seq", "reason": "out_of_range"})
	}
	return value, nil
}

func (s *Server) handleRetryAppBuild(w http.ResponseWriter, r *http.Request) {
	appID := pathParam(r, "app_id")
	wsID, principal, ok := s.guardApp(w, r, s.App != nil, v1.PermAppBuild, appID)
	if !ok {
		return
	}
	build, err := s.App.RetryBuild(r.Context(), wsID, appID, pathParam(r, "build_id"), principal.UserID, requestMeta(r))
	s.respondAccepted(w, r, build, err)
}

func (s *Server) handleGetBuildTarget(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	item, err := s.App.GetBuildTarget(r.Context(), pathParam(r, "workspace_id"))
	s.respondOK(w, r, item, err)
}

type buildTargetRequest struct {
	Strategy   string    `json:"strategy"`
	MachineIDs *[]string `json:"machine_ids"`
}

func (s *Server) handleSetBuildTarget(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.App != nil, v1.PermMachineConnect)
	if !ok {
		return
	}
	body, ok := decodeJSON[buildTargetRequest](s, w, r)
	if !ok {
		return
	}
	if body.MachineIDs == nil {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_ids"}))
		return
	}
	item, err := s.App.SetBuildTarget(r.Context(), wsID, principal.UserID,
		app.SetBuildTargetInput{Strategy: body.Strategy, MachineIDs: *body.MachineIDs}, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// --- Executor build protocol (machine credential auth) ---

func (s *Server) handleClaimAppBuild(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	cred, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	build, err := s.App.ClaimBuild(r.Context(), cred.WorkspaceID, cred.MachineID)
	s.respondOK(w, r, map[string]any{"build": build}, err)
}

func (s *Server) handleAppBuildProgress(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	cred, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[app.BuildProgress](s, w, r)
	if !ok {
		return
	}
	err := s.App.ReportBuildProgress(r.Context(), cred.WorkspaceID, cred.MachineID, pathParam(r, "build_id"), body)
	s.respondNoContent(w, r, err)
}

func (s *Server) handleAppBuildResult(w http.ResponseWriter, r *http.Request) {
	if !s.appReady(w, r) {
		return
	}
	cred, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[app.BuildResult](s, w, r)
	if !ok {
		return
	}
	build, err := s.App.ReportBuildResult(r.Context(), cred.WorkspaceID, cred.MachineID, pathParam(r, "build_id"), body)
	s.respondOK(w, r, build, err)
}
