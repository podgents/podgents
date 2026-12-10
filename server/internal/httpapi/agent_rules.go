package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/ops"
)

// Protected routes declare their run-credential (Agent) policy on the line where they are registered (see s.route).
//
// Humans, Web, CLI and Agents share one route: registration declares the permission point the route requires,
// or declares that it accepts interactive sessions only (human). Run credentials therefore have no second
// hand-written endpoint list: credentials are not differentiated per command; what they can do is decided by the
// point and the initiating user's per-Agent authorization. New endpoints must declare their policy on the spot,
// so there is no dead end where a forgotten entry makes a command always 403.
//
// Every call still follows the same chain: run facts -> permission point -> single-use elevation.
type agentRule struct {
	point v1.PermissionPoint
	// altPoints lists alternative permission points that satisfy this route (with finer target-level enforcement in the handler).
	altPoints []v1.PermissionPoint
	// human means the actor must be a human: changing who can do what, approving elevation, credential and account lifecycle.
	human bool
	// blockExternal rejects runs triggered by untrusted external signals (watcher/webhook) before permission or elevation checks.
	blockExternal bool
}

// point declares the permission point this route requires for run credentials (shared with interactive sessions).
func point(p v1.PermissionPoint) agentRule { return agentRule{point: p} }

// anyPoint declares a primary permission point plus alternative points accepted on the same route.
func anyPoint(primary v1.PermissionPoint, alts ...v1.PermissionPoint) agentRule {
	return agentRule{point: primary, altPoints: alts}
}

// allPoints returns every permission point declared by this route rule.
func (r agentRule) allPoints() []v1.PermissionPoint {
	if r.point == "" {
		return nil
	}
	out := make([]v1.PermissionPoint, 0, 1+len(r.altPoints))
	out = append(out, r.point)
	out = append(out, r.altPoints...)
	return out
}

// noExternal declares the permission point and rejects runs whose provenance is watcher or webhook.
func noExternal(p v1.PermissionPoint) agentRule { return agentRule{point: p, blockExternal: true} }

// human declares the route accepts interactive sessions only: Agent credentials cannot change capabilities or approve their own elevation.
func human() agentRule { return agentRule{human: true} }

// route registers a protected route and declares its run-credential policy at the same time.
//
// Declaration and registration share a line on purpose: what an Agent can do depends only on what the route says,
// with no separate list maintained alongside the route table.
func (s *Server) route(router chi.Router, method, pattern string, rule agentRule, handler http.HandlerFunc) {
	if s.agentRules == nil {
		s.agentRules = map[string]agentRule{}
	}
	s.agentRules[strings.ToUpper(method)+" "+pattern] = rule
	router.Method(method, pattern, handler)
}

// agentRuleFor returns the route policy matching the request. It matches by template segments instead of chi's
// RoutePattern: group middleware cannot see the route template, so relying on it would invalidate every declaration (all 403).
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

// matchPattern compares a request path with a template: a {name} segment matches any single non-empty segment.
func matchPattern(pattern, path string) bool {
	want := strings.Split(strings.Trim(pattern, "/"), "/")
	got := strings.Split(strings.Trim(path, "/"), "/")
	if len(want) != len(got) {
		return false
	}
	for index, segment := range want {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			if got[index] == "" {
				return false
			}
			continue
		}
		if segment != got[index] {
			return false
		}
	}
	return true
}

// agentReleaseIntentPoint handles the only route in the repo that switches points by request body: release creation.
//
// Rollback is not a separate endpoint in the contract; it is POST /releases + intent=rollback, so the route can
// only declare the release point. Run credentials switch to app.release.rollback based on intent here; both
// directions must hold:
//   - an Agent with only app.release.rollback is not blocked by the release point;
//   - an Agent with only the release point cannot use the same route for rollback (it lacks the rollback point and can request separate elevation).
//
// The body is put back unchanged after reading (including the part beyond the elevation limit): the later digest and handler see the same request.
func agentReleaseIntentPoint(r *http.Request, point v1.PermissionPoint) (v1.PermissionPoint, bool) {
	if r.Method != http.MethodPost || point != v1.PermAppRelease || r.Body == nil {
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

// resolveAgentInfraPoint maps dynamic infrastructure routes to the exact permission point
// required for the target cluster, scope, or operation kind.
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

	// Retry / cancel infra operations dynamically match the operation kind's permission point.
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

	// Self-hosted (created) clusters allow credential rotation with PermClusterCreate when PermClusterAdopt is not held.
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

	// App-scoped owners holding PermAppConfigSave may delete an app's environment scope without PermEnvManage.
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
//
// Adopting an existing cluster (source="adopted" or omitted) requires infra.cluster.adopt, while provisioning
// a new cluster (source="created") requires infra.cluster.create. Both directions must hold so neither point
// can be used to bypass the other, and the request body is restored unchanged for later digesting and decoding.
func agentClusterCreateIntentPoint(r *http.Request, pattern string, point v1.PermissionPoint) (v1.PermissionPoint, bool) {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(pattern, "/api/v1"), "/")
	if r.Method != http.MethodPost || point != v1.PermClusterCreate || !matchPattern("/workspaces/{workspace_id}/clusters", trimmed) {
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

// isObserveModeAllowedHTTP reports whether an HTTP request is permitted when the run belongs to
// an autonomous ops incident operating in read-only observe mode.
func isObserveModeAllowedHTTP(method, path, incidentTopicID string) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead:
		return true
	case http.MethodPost:
		trimmed := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1"), "/")
		// Allow posting the diagnosis reply back to the incident's own topic.
		if topicID, ok := extractPathParam("/workspaces/{workspace_id}/topics/{topic_id}/messages", trimmed, "topic_id"); ok {
			return incidentTopicID != "" && topicID == incidentTopicID
		}
		// Allow pure read-only query/validation endpoints.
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

// isReadOnlyPermissionPoint reports whether a permission point is strictly read-only for observe-mode tool proxy checks.
func isReadOnlyPermissionPoint(point v1.PermissionPoint) bool {
	switch point {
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

// operationHeader lets an Agent retry the same operation after approval.
const operationHeader = "X-PodGents-Operation-Id"

// maxElevationBodyBytes is the request body limit for elevation binding.
// Above the limit the approval cannot be bound to a specific body, so elevation is rejected rather than
// leaving an approval valid for any body.
const maxElevationBodyBytes = 1 << 20

// agentRouteGuard is the entry check for run credentials: first resolve the route declaration to a permission
// point or human-only rule, then check run facts (terminal state, current attempt, lease) and the Agent's current
// point in real time, creating a single-use elevation when missing. Interactive sessions and delegated
// credentials skip this.
func (s *Server) agentRouteGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok || principal.Run == nil {
			next.ServeHTTP(w, r)
			return
		}
		// Use the concrete path as target: retries of the same operation share it, and different targets never reuse an approval.
		pattern := r.URL.Path
		rule, declared := s.agentRuleFor(r.Method, pattern)
		if !declared {
			// All protected routes are registered through s.route; reaching here means a route bypassed declaration, so fail closed.
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"reason": "agent_route_undeclared", "method": r.Method, "pattern": pattern,
			}))
			return
		}
		if rule.human {
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"reason": "agent_human_only", "method": r.Method, "pattern": pattern,
			}))
			return
		}
		point := rule.point
		if intentPoint, isIntent := agentReleaseIntentPoint(r, point); isIntent {
			point = intentPoint
		} else if clusterPoint, isCluster := agentClusterCreateIntentPoint(r, pattern, point); isCluster {
			point = clusterPoint
		}
		startedAt := time.Now()
		usedOperation, topicID, provenance, resolvedPoint, err := s.authorizeAgentRequest(r, principal, rule, point, pattern)
		if resolvedPoint != "" {
			point = resolvedPoint
		}
		if err != nil {
			s.recordAgentMutation(r, principal.Run, topicID, point, pattern, usedOperation, 0, err, time.Since(startedAt))
			s.failErr(w, r, err)
			return
		}
		if provenance != "" {
			runCopy := *principal.Run
			runCopy.Provenance = provenance
			principal.Run = &runCopy
			r = r.WithContext(context.WithValue(r.Context(), contextKeyPrincipal, principal))
		}
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		if usedOperation != "" && status < http.StatusBadRequest {
			// Single-use elevation is redeemed once: a successful call marks applied, and the same operation_id cannot be replayed.
			s.applyOperation(r, principal.Run.WorkspaceID, usedOperation)
		}
		s.recordAgentMutation(r, principal.Run, topicID, point, pattern, usedOperation, status, nil, time.Since(startedAt))
	})
}

// recordAgentMutation records mutating platform API calls performed by an agent run for audit, replay, and post-action notification.
func (s *Server) recordAgentMutation(
	r *http.Request, run *auth.RunActor, topicID string,
	point v1.PermissionPoint, pattern, usedOperation string,
	status int, authErr error, elapsed time.Duration,
) {
	if s.Ops == nil || run == nil {
		return
	}
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return
	}
	objKind, objID := inferOpsTarget(pattern)
	authMode := ops.AuthPregranted
	opID := usedOperation
	if usedOperation != "" {
		authMode = ops.AuthElevated
	}
	outcome := ops.OutcomeSucceeded
	if authErr != nil {
		var apiErr v1.APIError
		if errors.As(authErr, &apiErr) {
			if spec, ok := v1.Spec(apiErr.Code); ok {
				status = spec.HTTPStatus
			}
			if apiErr.Code == v1.ErrElevationRequired {
				outcome = ops.OutcomeAwaitingApproval
				if rawOp, ok := apiErr.Details["operation_id"].(string); ok {
					opID = rawOp
				}
			} else {
				outcome = ops.OutcomeDenied
			}
		} else {
			outcome = ops.OutcomeDenied
		}
	} else if status >= http.StatusBadRequest {
		outcome = ops.OutcomeFailed
	}
	reqSummary := map[string]any{"method": r.Method, "path": pattern}
	if r.URL.RawQuery != "" {
		reqSummary["query"] = r.URL.RawQuery
	}
	s.Ops.RecordAgentAction(r.Context(), ops.RecordActionInput{
		WorkspaceID:     run.WorkspaceID,
		AgentID:         run.AgentID,
		RunID:           run.RunID,
		TopicID:         topicID,
		DelegatedBy:     run.OriginUserID,
		PermissionPoint: string(point),
		HTTPMethod:      r.Method,
		TargetPath:      pattern,
		ObjectKind:      objKind,
		ObjectID:        objID,
		AuthMode:        authMode,
		OperationID:     opID,
		StatusCode:      status,
		Outcome:         outcome,
		RequestSummary:  reqSummary,
		ResponseSummary: map[string]any{"status_code": status},
		DurationMS:      int(elapsed.Milliseconds()),
		RequestID:       requestID(r.Context()),
		TraceID:         traceID(r.Context()),
	})
}

// authorizeAgentRequest is the full run-credential check: run facts -> provenance/observe isolation -> permission point -> single-use elevation.
// It returns the approved operation_id used by this call (empty when no elevation was used), topic_id, live run provenance, and effective permission point.
func (s *Server) authorizeAgentRequest(r *http.Request, principal auth.Principal,
	rule agentRule, point v1.PermissionPoint, pattern string) (string, string, string, v1.PermissionPoint, error) {
	if s.Runs == nil || s.Agents == nil {
		return "", "", "", point, s.serviceUnavailable()
	}
	run := principal.Run
	// Tokens are stateless signatures with no revocation: re-check run facts on every request and reject once the run ends or the lease expires.
	subject, err := s.Runs.AuthorizeCredential(r.Context(), run.WorkspaceID, run.RunID, run.AttemptID)
	if err != nil {
		return "", "", "", point, err
	}
	if rule.blockExternal && auth.IsExternalProvenance(subject.Provenance) {
		return "", subject.TopicID, subject.Provenance, point, v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason":     "external_provenance_restricted",
			"provenance": subject.Provenance,
			"method":     r.Method,
			"pattern":    pattern,
		})
	}
	if !isObserveModeAllowedHTTP(r.Method, pattern, subject.TopicID) {
		observe, obsErr := s.isObserveModeRun(r.Context(), run.WorkspaceID, run.RunID, subject.TopicID)
		if obsErr != nil {
			return "", subject.TopicID, subject.Provenance, point, obsErr
		}
		if observe {
			return "", subject.TopicID, subject.Provenance, point, v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"reason":  "ops_observe_mode_read_only",
				"method":  r.Method,
				"pattern": pattern,
			})
		}
	}
	if infraPoint, ok := s.resolveAgentInfraPoint(r, run, pattern, point); ok {
		point = infraPoint
	}
	// Only the elevation path needs the body in the digest: calls that already have the point do not read the
	// body, avoiding buffering large uploads that cannot require elevation.
	operationID := strings.TrimSpace(r.Header.Get(operationHeader))
	appID := pathParam(r, "app_id")
	if appID == "" {
		if parts := strings.Split(strings.Trim(strings.TrimPrefix(pattern, "/api/v1"), "/"), "/"); len(parts) >= 4 && parts[0] == "workspaces" && parts[2] == "apps" {
			appID = parts[3]
		}
	}
	if appID == "" && point == v1.PermAppLogs {
		src := strings.TrimSpace(r.URL.Query().Get("source"))
		if src == "" || src == "app" {
			appID = strings.TrimSpace(r.URL.Query().Get("resource_id"))
		}
	}
	var params map[string]any
	if operationID == "" && len(rule.altPoints) > 0 {
		if s.agentHasPoint(r.Context(), run, point, appID) {
			return "", subject.TopicID, subject.Provenance, point, nil
		}
		for _, alt := range rule.altPoints {
			spec, ok := v1.PermissionSpecFor(alt)
			if !ok {
				continue
			}
			if spec.AppScoped {
				if appID != "" {
					if s.agentHasPoint(r.Context(), run, alt, appID) {
						return "", subject.TopicID, subject.Provenance, alt, nil
					}
					continue
				}
				if allowed, _, _, scopeErr := s.Agents.AppScopeForPoint(r.Context(), run.WorkspaceID, run.AgentID, run.OriginUserID, alt); scopeErr == nil && allowed {
					return "", subject.TopicID, subject.Provenance, alt, nil
				}
			} else if s.agentHasPoint(r.Context(), run, alt, "") {
				return "", subject.TopicID, subject.Provenance, alt, nil
			}
		}
	}
	if operationID != "" || !s.agentHasPoint(r.Context(), run, point, appID) {
		params, err = agentRequestParams(r)
		if err != nil {
			return "", subject.TopicID, subject.Provenance, point, err
		}
	}
	decision, err := s.Agents.AuthorizeTool(r.Context(), agent.ToolRequest{
		WorkspaceID: run.WorkspaceID,
		AgentID:     run.AgentID,
		RunID:       run.RunID,
		TopicID:     subject.TopicID,
		AttemptID:   run.AttemptID,
		RequestedBy: run.OriginUserID,
		Point:       point,
		AppID:       appID,
		Target:      pattern,
		Params:      params,
		SummaryKey:  "agent.http." + string(point),
		OperationID: operationID,
	}, agent.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())})
	if err != nil {
		return "", subject.TopicID, subject.Provenance, point, err
	}
	if decision.Operation != nil && !decision.Allowed {
		// An elevation request was created or reused: return the operation_id so the Agent can retry with the header after approval.
		return "", subject.TopicID, subject.Provenance, point, v1.NewAPIError(v1.ErrElevationRequired, map[string]any{
			"operation_id":     decision.Operation.ID,
			"permission_point": string(point),
		})
	}
	if !decision.Elevated {
		return "", subject.TopicID, subject.Provenance, point, nil
	}
	// A retry with the header is redeemed by the approved operation itself; a retry without it reuses an approval for the same target and digest.
	if operationID != "" {
		return operationID, subject.TopicID, subject.Provenance, point, nil
	}
	if decision.Operation != nil {
		return decision.Operation.ID, subject.TopicID, subject.Provenance, point, nil
	}
	return "", subject.TopicID, subject.Provenance, point, nil
}

// applyOperation marks a single-use approval as applied; failures are only logged and do not change the
// returned result, but later replays of the same operation_id are rejected by the state machine.
func (s *Server) applyOperation(r *http.Request, workspaceID, operationID string) {
	if s.Agents == nil {
		return
	}
	// The handler has returned and the request context may be canceled if the client disconnects, so persisting state must not depend on it.
	ctx := context.WithoutCancel(r.Context())
	if _, err := s.Agents.RecordResult(ctx, agent.ResultInput{
		WorkspaceID: workspaceID, OperationID: operationID, State: string(v1.OperationApplied),
	}, agent.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())}); err != nil {
		s.Logger.Error("agent_operation_apply_failed", "error", err,
			"operation_id", operationID, "request_id", requestID(r.Context()))
	}
}

// agentRequestParams builds the signature params for this HTTP call: the query string and body beyond the target
// resource are digested, so an approval binds to this exact request and a replay with a different body is a different operation.
func agentRequestParams(r *http.Request) (map[string]any, error) {
	params := map[string]any{"method": r.Method}
	if raw := r.URL.RawQuery; raw != "" {
		params["query"] = raw
	}
	if r.Body == nil {
		return params, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxElevationBodyBytes+1))
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "request_body_unreadable"})
	}
	if len(body) > maxElevationBodyBytes {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"reason": "request_body_too_large_for_elevation", "limit_bytes": maxElevationBodyBytes,
		})
	}
	// Always put the body back: the later handler still parses the same request body.
	r.Body = io.NopCloser(bytes.NewReader(body))
	if len(body) == 0 {
		return params, nil
	}
	sum := sha256.Sum256(body)
	params["body_sha256"] = hex.EncodeToString(sum[:])
	params["body_bytes"] = len(body)
	return params, nil
}

// Used for read-only capability probes: whether an Agent has a point, without creating an elevation request.
func (s *Server) agentHasPoint(ctx context.Context, run *auth.RunActor, point v1.PermissionPoint, appID string) bool {
	if s.Agents == nil {
		return false
	}
	allowed, err := s.Agents.CheckPoint(ctx, run.WorkspaceID, run.AgentID, run.OriginUserID, point, appID)
	return err == nil && allowed
}
