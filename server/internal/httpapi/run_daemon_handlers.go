package httpapi

import (
	"fmt"
	"io"
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/run"
)

func (s *Server) requireMachineCredential(r *http.Request) (machine.Credential, error) {
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		return machine.Credential{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_token_missing"})
	}
	return s.Machines.Authenticate(r.Context(), token)
}

func (s *Server) requireIdempotency(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return false
	}
	return true
}

func (s *Server) guardRunDaemon(w http.ResponseWriter, r *http.Request, requireIdem bool) (machine.Credential, bool) {
	if !s.ready(w, r, s.Runs != nil) {
		return machine.Credential{}, false
	}
	if requireIdem && !s.requireIdempotency(w, r) {
		return machine.Credential{}, false
	}
	cred, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return machine.Credential{}, false
	}
	return cred, true
}

func (s *Server) handleClaimRun(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.guardRunDaemon(w, r, true)
	if !ok {
		return
	}
	body, ok := decodeJSON[v1.RunClaimRequest](s, w, r)
	if !ok {
		return
	}
	result, err := s.Runs.Claim(r.Context(), cred, body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.mintRunToken(result.Lease, cred.WorkspaceID)
	s.respondJSON(w, r, http.StatusOK, result)
}

func (s *Server) handleRenewRunLease(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.guardRunDaemon(w, r, true)
	if !ok {
		return
	}
	body, ok := decodeJSON[v1.RunLeaseRenewRequest](s, w, r)
	if !ok {
		return
	}
	result, err := s.Runs.RenewLease(r.Context(), cred, pathParam(r, "run_id"), body)
	s.respondOK(w, r, result, err)
}

func (s *Server) handleRunStarted(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.guardRunDaemon(w, r, true)
	if !ok {
		return
	}
	body, ok := decodeJSON[v1.RunStartedRequest](s, w, r)
	if !ok {
		return
	}
	result, err := s.Runs.Started(r.Context(), cred, pathParam(r, "run_id"), body)
	s.respondOK(w, r, result, err)
}

func (s *Server) handleRunProgress(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.guardRunDaemon(w, r, true)
	if !ok {
		return
	}
	body, ok := decodeJSON[v1.RunProgressRequest](s, w, r)
	if !ok {
		return
	}
	err := s.Runs.Progress(r.Context(), cred, pathParam(r, "run_id"), body)
	s.respondAccepted(w, r, map[string]any{"accepted": true}, err)
}

func (s *Server) handleRunInputs(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.guardRunDaemon(w, r, false)
	if !ok {
		return
	}
	inputs, err := s.Runs.Inputs(r.Context(), cred, pathParam(r, "run_id"))
	s.respondOK(w, r, inputs, err)
}

func (s *Server) handleConsumeRunInput(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.guardRunDaemon(w, r, true)
	if !ok {
		return
	}
	err := s.Runs.ConsumeInput(r.Context(), cred, pathParam(r, "run_id"), pathParam(r, "work_id"))
	s.respondAccepted(w, r, map[string]any{"consumed": true}, err)
}

func (s *Server) handleRunResult(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.guardRunDaemon(w, r, true)
	if !ok {
		return
	}
	body, ok := decodeJSON[v1.RunResultRequest](s, w, r)
	if !ok {
		return
	}
	result, err := s.Runs.ReportResult(r.Context(), cred, pathParam(r, "run_id"), body,
		run.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())})
	s.respondOK(w, r, result, err)
}

func (s *Server) handleRunReconcile(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.guardRunDaemon(w, r, true)
	if !ok {
		return
	}
	body, ok := decodeJSON[v1.RunReconcileRequest](s, w, r)
	if !ok {
		return
	}
	result, err := s.Runs.Reconcile(r.Context(), cred, pathParam(r, "run_id"), body)
	s.respondOK(w, r, result, err)
}

func (s *Server) handleRunToolRequest(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.guardRunDaemon(w, r, true)
	if !ok {
		return
	}
	body, ok := decodeJSON[v1.RunToolRequest](s, w, r)
	if !ok {
		return
	}
	runID := pathParam(r, "run_id")
	if !isReadOnlyPermissionPoint(v1.PermissionPoint(body.PermissionPoint)) {
		topicID := ""
		if tid, found, topicErr := s.Runs.TopicForRun(r.Context(), cred.WorkspaceID, runID); topicErr == nil && found {
			topicID = tid
		}
		observe, obsErr := s.isObserveModeRun(r.Context(), cred.WorkspaceID, runID, topicID)
		if obsErr != nil {
			s.failErr(w, r, obsErr)
			return
		}
		if observe {
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"reason": "ops_observe_mode_read_only", "permission_point": body.PermissionPoint,
			}))
			return
		}
	}
	result, err := s.Runs.AuthorizeTool(r.Context(), cred, runID, body,
		run.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())})
	s.respondOK(w, r, result, err)
}

func (s *Server) handleRunControl(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.guardRunDaemon(w, r, false)
	if !ok {
		return
	}
	result, err := s.Runs.Control(r.Context(), cred, pathParam(r, "run_id"), r.URL.Query().Get("attempt_id"))
	s.respondOK(w, r, result, err)
}

func (s *Server) handleRunAttachment(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Runs != nil && s.Files != nil) {
		return
	}
	cred, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	fileID := pathParam(r, "file_id")
	if err := s.Runs.AuthorizeAttachment(r.Context(), cred, pathParam(r, "run_id"), fileID); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, handle, err := s.Files.Open(r.Context(), cred.WorkspaceID, fileID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	defer func() { _ = handle.Close() }()
	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", item.ContentType)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", item.SizeBytes))
	w.Header().Set("Content-Disposition", contentDisposition(item.Name))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, handle)
}

func (s *Server) handleAppendRunLogs(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.guardRunDaemon(w, r, true)
	if !ok {
		return
	}
	body, ok := decodeJSON[v1.RunLogAppendRequest](s, w, r)
	if !ok {
		return
	}
	accepted, err := s.Runs.AppendLogs(r.Context(), cred, pathParam(r, "run_id"), body)
	s.respondAccepted(w, r, map[string]any{"accepted": accepted}, err)
}
