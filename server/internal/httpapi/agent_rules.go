package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
)

// agentRule declares the run-credential (Agent) policy for a protected route at registration time.
type agentRule struct {
	point         v1.PermissionPoint
	altPoints     []v1.PermissionPoint
	human         bool
	blockExternal bool
}

func point(p v1.PermissionPoint) agentRule { return agentRule{point: p} }

func anyPoint(primary v1.PermissionPoint, alts ...v1.PermissionPoint) agentRule {
	return agentRule{point: primary, altPoints: alts}
}

func (r agentRule) allPoints() []v1.PermissionPoint {
	if r.point == "" {
		return nil
	}
	out := make([]v1.PermissionPoint, 0, 1+len(r.altPoints))
	out = append(out, r.point)
	out = append(out, r.altPoints...)
	return out
}

func noExternal(p v1.PermissionPoint) agentRule { return agentRule{point: p, blockExternal: true} }

func human() agentRule { return agentRule{human: true} }

// route registers a protected route and records its run-credential policy in one place.
func (s *Server) route(router chi.Router, method, pattern string, rule agentRule, handler http.HandlerFunc) {
	if s.agentRules == nil {
		s.agentRules = map[string]agentRule{}
	}
	s.agentRules[strings.ToUpper(method)+" "+pattern] = rule
	router.Method(method, pattern, handler)
}

// agentRuleFor returns the route policy matching method and path by template segments.
func (s *Server) agentRuleFor(method, path string) (agentRule, bool) {
	path = strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1"), "/")
	method = strings.ToUpper(method)
	for key, rule := range s.agentRules {
		declaredMethod, pattern, _ := strings.Cut(key, " ")
		if declaredMethod != method {
			continue
		}
		if matchPattern(pattern, path) {
			return rule, true
		}
	}
	return agentRule{}, false
}

// matchPattern compares a request path with a template: {name} matches any single non-empty segment.
func matchPattern(pattern, path string) bool {
	p := strings.Trim(pattern, "/")
	g := strings.Trim(path, "/")
	for {
		var pSeg, gSeg string
		var pMore, gMore bool
		pSeg, p, pMore = strings.Cut(p, "/")
		gSeg, g, gMore = strings.Cut(g, "/")
		if len(pSeg) >= 2 && pSeg[0] == '{' && pSeg[len(pSeg)-1] == '}' {
			if gSeg == "" {
				return false
			}
		} else if pSeg != gSeg {
			return false
		}
		if pMore != gMore {
			return false
		}
		if !pMore {
			return true
		}
	}
}

// agentReleaseIntentPoint switches POST /releases to app.release.rollback when body.intent == "rollback".
func agentReleaseIntentPoint(r *http.Request, p v1.PermissionPoint) (v1.PermissionPoint, bool) {
	if r.Method != http.MethodPost || p != v1.PermAppRelease || r.Body == nil {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxElevationBodyBytes+1))
	remaining := r.Body
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), remaining))
	if err != nil || len(body) > maxElevationBodyBytes {
		return "", false
	}
	var probe struct {
		Intent string `json:"intent"`
	}
	if json.Unmarshal(body, &probe) != nil {
		return "", false
	}
	if strings.TrimSpace(probe.Intent) == "rollback" {
		return v1.PermAppRollback, true
	}
	return "", false
}

// resolveAgentInfraPoint maps dynamic infrastructure routes to the exact permission point required for the target.
func (s *Server) resolveAgentInfraPoint(r *http.Request, run *auth.RunActor, pattern string, declared v1.PermissionPoint) (v1.PermissionPoint, bool) {
	trimmed := strings.Trim(strings.TrimPrefix(pattern, "/api/v1"), "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) < 4 || parts[0] != "workspaces" {
		return "", false
	}
	workspaceID := parts[1]
	if run == nil || workspaceID != run.WorkspaceID {
		return "", false
	}

	if r.Method == http.MethodPost && len(parts) == 5 && parts[2] == "infra-operations" && (parts[4] == "retry" || parts[4] == "cancel") {
		if s.Infra == nil {
			return "", false
		}
		op, err := s.Infra.GetOperation(r.Context(), workspaceID, parts[3])
		if err != nil {
			return "", false
		}
		if p := permissionForOperation(op.Kind); p != "" {
			return p, true
		}
		return "", false
	}

	if r.Method == http.MethodPut && len(parts) == 5 && parts[2] == "clusters" && parts[4] == "credential" && declared == v1.PermClusterAdopt {
		if s.Infra == nil {
			return "", false
		}
		cluster, err := s.Infra.GetCluster(r.Context(), workspaceID, parts[3])
		if err != nil || cluster.Origin != "created" {
			return "", false
		}
		if !s.agentHasPoint(r.Context(), run, v1.PermClusterAdopt, "") && s.agentHasPoint(r.Context(), run, v1.PermClusterCreate, "") {
			return v1.PermClusterCreate, true
		}
		return "", false
	}

	if r.Method == http.MethodDelete && len(parts) == 7 && parts[2] == "apps" && parts[4] == "environments" && parts[6] == "scope" && declared == v1.PermEnvManage {
		appID := parts[3]
		if !s.agentHasPoint(r.Context(), run, v1.PermEnvManage, "") && s.agentHasPoint(r.Context(), run, v1.PermAppConfigSave, appID) {
			return v1.PermAppConfigSave, true
		}
		return "", false
	}

	return "", false
}

// agentClusterCreateIntentPoint switches POST /clusters between adopt and create points based on body.source.
func agentClusterCreateIntentPoint(r *http.Request, pattern string, p v1.PermissionPoint) (v1.PermissionPoint, bool) {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(pattern, "/api/v1"), "/")
	if r.Method != http.MethodPost || p != v1.PermClusterCreate || !matchPattern("/workspaces/{workspace_id}/clusters", trimmed) {
		return "", false
	}
	if r.Body == nil {
		return v1.PermClusterAdopt, true
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxElevationBodyBytes+1))
	remaining := r.Body
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), remaining))
	if err != nil || len(body) > maxElevationBodyBytes {
		return "", false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return v1.PermClusterAdopt, true
	}
	var probe struct {
		Source string `json:"source"`
	}
	if json.Unmarshal(body, &probe) != nil {
		return "", false
	}
	switch strings.TrimSpace(probe.Source) {
	case "adopted", "":
		return v1.PermClusterAdopt, true
	case "created":
		return v1.PermClusterCreate, true
	default:
		return "", false
	}
}

// extractPathParam extracts a single {param} segment from a request path matching pattern.
func extractPathParam(pattern, path, name string) (string, bool) {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1"), "/")
	want := strings.Split(strings.Trim(pattern, "/"), "/")
	got := strings.Split(strings.Trim(trimmed, "/"), "/")
	if len(want) != len(got) {
		return "", false
	}
	target := "{" + name + "}"
	value := ""
	found := false
	for index, segment := range want {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			if got[index] == "" {
				return "", false
			}
			if segment == target {
				value = got[index]
				found = true
			}
			continue
		}
		if segment != got[index] {
			return "", false
		}
	}
	return value, found
}

// isObserveModeAllowedHTTP reports whether an HTTP request is permitted when the run belongs to a read-only observe-mode incident.
func isObserveModeAllowedHTTP(method, path, incidentTopicID string) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead:
		return true
	case http.MethodPost:
		trimmed := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1"), "/")
		if topicID, ok := extractPathParam("/workspaces/{workspace_id}/topics/{topic_id}/messages", trimmed, "topic_id"); ok {
			return incidentTopicID != "" && topicID == incidentTopicID
		}
		if matchPattern("/workspaces/{workspace_id}/monitoring/configs/validate", trimmed) ||
			matchPattern("/workspaces/{workspace_id}/alerting/rules/preview", trimmed) ||
			matchPattern("/workspaces/{workspace_id}/agents/{agent_id}/bot/memory/recall", trimmed) {
			return true
		}
		return false
	default:
		return false
	}
}

// isReadOnlyPermissionPoint reports whether a permission point is strictly read-only for observe-mode checks.
func isReadOnlyPermissionPoint(p v1.PermissionPoint) bool {
	switch p {
	case v1.PermInfraRead, v1.PermAppRead, v1.PermAppLogs, v1.PermAppMetrics,
		v1.PermProjectRead, v1.PermEventRead, v1.PermStatsRead, v1.PermRepoRead,
		v1.PermFileDownload, v1.PermAuditRead:
		return true
	default:
		return false
	}
}

// isObserveModeRun checks whether the run or topic belongs to an observe-mode ops incident.
func (s *Server) isObserveModeRun(ctx context.Context, workspaceID, runID, topicID string) (bool, error) {
	if s.ObserveModeCheck != nil {
		return s.ObserveModeCheck(ctx, workspaceID, runID, topicID)
	}
	if s.Ops == nil {
		return false, nil
	}
	return s.Ops.IsObserveModeRun(ctx, workspaceID, runID, topicID)
}
