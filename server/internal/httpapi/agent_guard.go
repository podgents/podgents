package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/ops"
)

const (
	// operationHeader lets an Agent retry an operation after single-use elevation approval.
	operationHeader = "X-PodGents-Operation-Id"
	// maxElevationBodyBytes caps the request body hashed into an elevation approval binding.
	maxElevationBodyBytes = 1 << 20
)

// agentRouteGuard enforces run-credential authorization, single-use elevation, and ops action recording.
func (s *Server) agentRouteGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok || principal.Run == nil {
			next.ServeHTTP(w, r)
			return
		}
		pattern := r.URL.Path
		rule, declared := s.agentRuleFor(r.Method, pattern)
		if !declared {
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
		p := rule.point
		if intentPoint, isIntent := agentReleaseIntentPoint(r, p); isIntent {
			p = intentPoint
		} else if clusterPoint, isCluster := agentClusterCreateIntentPoint(r, pattern, p); isCluster {
			p = clusterPoint
		}
		startedAt := time.Now()
		usedOperation, topicID, provenance, resolvedPoint, err := s.authorizeAgentRequest(r, principal, rule, p, pattern)
		if resolvedPoint != "" {
			p = resolvedPoint
		}
		if err != nil {
			s.recordAgentMutation(r, principal.Run, topicID, p, pattern, usedOperation, 0, err, time.Since(startedAt))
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
			s.applyOperation(r, principal.Run.WorkspaceID, usedOperation)
		}
		s.recordAgentMutation(r, principal.Run, topicID, p, pattern, usedOperation, status, nil, time.Since(startedAt))
	})
}

// recordAgentMutation records mutating platform API calls performed by an agent run.
func (s *Server) recordAgentMutation(
	r *http.Request, run *auth.RunActor, topicID string,
	p v1.PermissionPoint, pattern, usedOperation string,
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
		PermissionPoint: string(p),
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

// authorizeAgentRequest checks run facts, provenance/observe isolation, permission points, and single-use elevation.
func (s *Server) authorizeAgentRequest(r *http.Request, principal auth.Principal,
	rule agentRule, p v1.PermissionPoint, pattern string) (string, string, string, v1.PermissionPoint, error) {
	if s.Runs == nil || s.Agents == nil {
		return "", "", "", p, s.serviceUnavailable()
	}
	run := principal.Run
	subject, err := s.Runs.AuthorizeCredential(r.Context(), run.WorkspaceID, run.RunID, run.AttemptID)
	if err != nil {
		return "", "", "", p, err
	}
	if rule.blockExternal && auth.IsExternalProvenance(subject.Provenance) {
		return "", subject.TopicID, subject.Provenance, p, v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason":     "external_provenance_restricted",
			"provenance": subject.Provenance,
			"method":     r.Method,
			"pattern":    pattern,
		})
	}
	if !isObserveModeAllowedHTTP(r.Method, pattern, subject.TopicID) {
		observe, obsErr := s.isObserveModeRun(r.Context(), run.WorkspaceID, run.RunID, subject.TopicID)
		if obsErr != nil {
			return "", subject.TopicID, subject.Provenance, p, obsErr
		}
		if observe {
			return "", subject.TopicID, subject.Provenance, p, v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"reason":  "ops_observe_mode_read_only",
				"method":  r.Method,
				"pattern": pattern,
			})
		}
	}
	if infraPoint, ok := s.resolveAgentInfraPoint(r, run, pattern, p); ok {
		p = infraPoint
	}
	opID := strings.TrimSpace(r.Header.Get(operationHeader))
	appID := pathParam(r, "app_id")
	if appID == "" {
		if parts := strings.Split(strings.Trim(strings.TrimPrefix(pattern, "/api/v1"), "/"), "/"); len(parts) >= 4 && parts[0] == "workspaces" && parts[2] == "apps" {
			appID = parts[3]
		}
	}
	if appID == "" && p == v1.PermAppLogs {
		src := strings.TrimSpace(r.URL.Query().Get("source"))
		if src == "" || src == "app" {
			appID = strings.TrimSpace(r.URL.Query().Get("resource_id"))
		}
	}
	var params map[string]any
	if opID == "" && len(rule.altPoints) > 0 {
		if s.agentHasPoint(r.Context(), run, p, appID) {
			return "", subject.TopicID, subject.Provenance, p, nil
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
	if opID != "" || !s.agentHasPoint(r.Context(), run, p, appID) {
		params, err = agentRequestParams(r)
		if err != nil {
			return "", subject.TopicID, subject.Provenance, p, err
		}
	}
	decision, err := s.Agents.AuthorizeTool(r.Context(), agent.ToolRequest{
		WorkspaceID: run.WorkspaceID,
		AgentID:     run.AgentID,
		RunID:       run.RunID,
		TopicID:     subject.TopicID,
		AttemptID:   run.AttemptID,
		RequestedBy: run.OriginUserID,
		Point:       p,
		AppID:       appID,
		Target:      pattern,
		Params:      params,
		SummaryKey:  "agent.http." + string(p),
		OperationID: opID,
	}, agent.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())})
	if err != nil {
		return "", subject.TopicID, subject.Provenance, p, err
	}
	if decision.Operation != nil && !decision.Allowed {
		return "", subject.TopicID, subject.Provenance, p, v1.NewAPIError(v1.ErrElevationRequired, map[string]any{
			"operation_id":     decision.Operation.ID,
			"permission_point": string(p),
		})
	}
	if !decision.Elevated {
		return "", subject.TopicID, subject.Provenance, p, nil
	}
	if opID != "" {
		return opID, subject.TopicID, subject.Provenance, p, nil
	}
	if decision.Operation != nil {
		return decision.Operation.ID, subject.TopicID, subject.Provenance, p, nil
	}
	return "", subject.TopicID, subject.Provenance, p, nil
}

// applyOperation marks a single-use elevation approval as applied.
func (s *Server) applyOperation(r *http.Request, workspaceID, opID string) {
	if s.Agents == nil {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	if _, err := s.Agents.RecordResult(ctx, agent.ResultInput{
		WorkspaceID: workspaceID, OperationID: opID, State: string(v1.OperationApplied),
	}, agent.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())}); err != nil {
		s.Logger.Error("agent_operation_apply_failed", "error", err,
			"operation_id", opID, "request_id", requestID(r.Context()))
	}
}

// agentRequestParams digests the query string and body so an elevation approval binds to the exact request.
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
	r.Body = io.NopCloser(bytes.NewReader(body))
	if len(body) == 0 {
		return params, nil
	}
	sum := sha256.Sum256(body)
	params["body_sha256"] = hex.EncodeToString(sum[:])
	params["body_bytes"] = len(body)
	return params, nil
}

// agentHasPoint checks whether an Agent currently holds a permission point without creating an elevation.
func (s *Server) agentHasPoint(ctx context.Context, run *auth.RunActor, p v1.PermissionPoint, appID string) bool {
	if s.Agents == nil {
		return false
	}
	allowed, err := s.Agents.CheckPoint(ctx, run.WorkspaceID, run.AgentID, run.OriginUserID, p, appID)
	return err == nil && allowed
}
