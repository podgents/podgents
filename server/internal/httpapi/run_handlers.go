package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/topic"
)

// requireMachineCredential parses and validates a machine credential. Daemon
// endpoints accept only machine tokens, not user sessions, and never treat
// machine identity as user permission.
func (s *Server) requireMachineCredential(r *http.Request) (machine.Credential, error) {
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		return machine.Credential{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_token_missing"})
	}
	return s.Machines.Authenticate(r.Context(), token)
}

// requireIdempotency requires an idempotency key on Daemon writes so transport-layer retries are identifiable.
func (s *Server) requireIdempotency(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := s.idempotencyKey(r); !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return false
	}
	return true
}

// handleClaimRun is the only entry point for a Daemon to claim work: the control plane handles capacity queuing, input delivery and context assembly.
func (s *Server) handleClaimRun(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if !s.requireIdempotency(w, r) {
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body v1.RunClaimRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Runs.Claim(r.Context(), credential, body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	// The run credential is issued once with the lease: the agent uses it to act on the platform under the run initiator's personal authorization (CLI channel).
	s.mintRunToken(result.Lease, credential.WorkspaceID)
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleRenewRunLease renews the lease. A lost lease returns lease_lost and the executor must stop advancing.
func (s *Server) handleRenewRunLease(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if !s.requireIdempotency(w, r) {
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body v1.RunLeaseRenewRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Runs.RenewLease(r.Context(), credential, pathParam(r, "run_id"), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleRunStarted records that execution actually began and verifies the session/directory continuation decision.
func (s *Server) handleRunStarted(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if !s.requireIdempotency(w, r) {
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body v1.RunStartedRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Runs.Started(r.Context(), credential, pathParam(r, "run_id"), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleRunProgress records visible progress (tool calls/phases) and does not accept hidden reasoning content.
func (s *Server) handleRunProgress(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if !s.requireIdempotency(w, r) {
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body v1.RunProgressRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.Runs.Progress(r.Context(), credential, pathParam(r, "run_id"), body); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true})
}

// handleRunInputs returns the additional inputs not yet consumed by this run.
func (s *Server) handleRunInputs(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	inputs, err := s.Runs.Inputs(r.Context(), credential, pathParam(r, "run_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, inputs)
}

// handleConsumeRunInput confirms an additional input was processed: closes the work item and advances the watermark.
func (s *Server) handleConsumeRunInput(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if !s.requireIdempotency(w, r) {
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.Runs.ConsumeInput(r.Context(), credential, pathParam(r, "run_id"),
		pathParam(r, "work_id")); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, map[string]any{"consumed": true})
}

// handleRunResult persists the execution result; a repeated submission for the same attempt returns the first result.
func (s *Server) handleRunResult(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if !s.requireIdempotency(w, r) {
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body v1.RunResultRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Runs.ReportResult(r.Context(), credential, pathParam(r, "run_id"), body,
		run.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleRunReconcile reconciles state after a reconnect; the control plane returns the only permitted action.
func (s *Server) handleRunReconcile(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if !s.requireIdempotency(w, r) {
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body v1.RunReconcileRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Runs.Reconcile(r.Context(), credential, pathParam(r, "run_id"), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleRunToolRequest authorizes run-bound tool proxying against the latest config version and current permissions.
func (s *Server) handleRunToolRequest(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if !s.requireIdempotency(w, r) {
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body v1.RunToolRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	runID := pathParam(r, "run_id")
	if !isReadOnlyPermissionPoint(v1.PermissionPoint(body.PermissionPoint)) {
		topicID := ""
		if tid, ok, topicErr := s.Runs.TopicForRun(r.Context(), credential.WorkspaceID, runID); topicErr == nil && ok {
			topicID = tid
		}
		observe, obsErr := s.isObserveModeRun(r.Context(), credential.WorkspaceID, runID, topicID)
		if obsErr != nil {
			s.failErr(w, r, obsErr)
			return
		}
		if observe {
			s.failErr(w, r, v1.NewAPIError(v1.ErrForbidden, map[string]any{
				"reason":           "ops_observe_mode_read_only",
				"permission_point": body.PermissionPoint,
			}))
			return
		}
	}
	result, err := s.Runs.AuthorizeTool(r.Context(), credential, runID, body,
		run.RequestMeta{RequestID: requestID(r.Context()), TraceID: traceID(r.Context())})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleGetRun returns run details; non-participants of a private topic are treated as not found.
// runDetail is the run detail: the run object fields are unchanged, with the caller-visible linked builds appended at the end.
// Builds come from the explicit origin_run_id link, not from guessing by time window; invisible apps are omitted entirely.
type runDetail struct {
	run.Run
	Artifacts []app.Build `json:"artifacts"`
	// ResultMessage is the reply referenced by result_message_id, including attachments.
	// The message window is bounded, so replies from old runs may no longer be in the latest window; this reads
	// back by id so the page need not treat "not in window" as "no reply". Omitted when there is no reply or the message is not visible.
	ResultMessage *topic.Message `json:"result_message,omitempty"`
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	workspaceID := pathParam(r, "workspace_id")
	item, err := s.Runs.Get(r.Context(), workspaceID,
		pathParam(r, "run_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	artifacts, err := s.runArtifacts(r, workspaceID, item.ID, principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	detail := runDetail{Run: item, Artifacts: artifacts}
	if s.Topics != nil && item.ResultMessageID != "" {
		// Runs.Get already checked run visibility; the message is checked again against topic permissions.
		if reply, err := s.Topics.GetMessage(r.Context(), workspaceID, item.TopicID, item.ResultMessageID, principal.UserID); err == nil {
			detail.ResultMessage = &reply
		}
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, detail)
}

// runArtifacts returns the builds explicitly linked to the run that the caller can currently see.
// The visible app set comes from the app directory (members see only authorized apps, admins see all),
// so being able to view a run does not leak builds from unrelated apps.
func (s *Server) runArtifacts(r *http.Request, workspaceID, runID, viewerID string) ([]app.Build, error) {
	if s.App == nil {
		return []app.Build{}, nil
	}
	apps, err := s.App.List(r.Context(), workspaceID, viewerID)
	if err != nil {
		return nil, err
	}
	visible := make([]string, 0, len(apps))
	for _, item := range apps {
		visible = append(visible, item.ID)
	}
	return s.App.ListBuildsByOriginRun(r.Context(), workspaceID, runID, visible, 50)
}

// handleListTopicRuns returns the runs under a topic visible to the caller, newest first.
func (s *Server) handleListTopicRuns(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	principal, _ := principalFrom(r.Context())
	items, err := s.Runs.ListTopicRuns(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "topic_id"), principal.UserID, queryLimit(r.URL.Query().Get("limit")), r.URL.Query().Get("before_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// handleCancelRun lets a user abort a run.
//
// Unlike ending the current round, which only cancels replies not yet started, this aborts the running execution itself.
// A running executor ends its process at the next control-plane poll and reports cancelled; queued runs settle immediately.
func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermTopicMessage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	workspaceID, runID := pathParam(r, "workspace_id"), pathParam(r, "run_id")
	if _, settled, err := s.Runs.Cancel(r.Context(), workspaceID, runID, principal.UserID); err != nil {
		s.failErr(w, r, err)
		return
	} else {
		// Return the full snapshot (attempts and runtime output) so the UI needs no extra request after an abort.
		detail, err := s.Runs.Get(r.Context(), workspaceID, runID, principal.UserID)
		if err != nil {
			s.failErr(w, r, err)
			return
		}
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusOK, map[string]any{"run": detail, "settled": settled})
	}
}

// handleRetryRun queues a failed or unverified run again with a new attempt.
//
// Retrying keeps the same logical work and input watermark: it is not a new execution of
// duplicated work, and the run keeps its history. Repeated requests on an active run return
// the current snapshot without starting anything.
func (s *Server) handleRetryRun(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermTopicMessage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	workspaceID, runID := pathParam(r, "workspace_id"), pathParam(r, "run_id")
	if _, err := s.Runs.Retry(r.Context(), workspaceID, runID, principal.UserID); err != nil {
		s.failErr(w, r, err)
		return
	}
	// Return the full snapshot so the UI switches straight from the failure to the new attempt.
	detail, err := s.Runs.Get(r.Context(), workspaceID, runID, principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"run": detail})
}

// handleCancelTopic requests cancellation of all current free-discussion work.
func (s *Server) handleCancelTopic(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermTopicMessage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Runs.CancelTopic(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "topic_id"), principal.UserID); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"cancel_requested": true})
}

// handleRunControl is the executor's control-plane query: it only answers whether to abort and does not write the lease.
func (s *Server) handleRunControl(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	result, err := s.Runs.Control(r.Context(), credential, pathParam(r, "run_id"),
		r.URL.Query().Get("attempt_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// handleRunAttachment delivers attachment contents from the run context to the executor (machine credential).
// The executor writes images/files to its local working directory so tools read them as local files instead of guessing attachment names.
func (s *Server) handleRunAttachment(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil || s.Files == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	fileID := pathParam(r, "file_id")
	if err := s.Runs.AuthorizeAttachment(r.Context(), credential, pathParam(r, "run_id"), fileID); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, handle, err := s.Files.Open(r.Context(), credential.WorkspaceID, fileID)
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

// handleAppendRunLogs receives batches of runtime log chunks uploaded by the executor.
// Logs are not business facts: a write failure does not affect the run result, and the executor reports on a best-effort basis.
func (s *Server) handleAppendRunLogs(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if !s.requireIdempotency(w, r) {
		return
	}
	credential, err := s.requireMachineCredential(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body v1.RunLogAppendRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	accepted, err := s.Runs.AppendLogs(r.Context(), credential, pathParam(r, "run_id"), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": accepted})
}

// handleRunLogs returns one page of run logs. The first open uses tail=true for the latest chunks; later fetches pull increments by cursor.
func (s *Server) handleRunLogs(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermTopicMessage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	query := r.URL.Query()
	after, _ := strconv.ParseInt(query.Get("after"), 10, 64)
	tail := query.Get("tail") == "1" || query.Get("tail") == "true"
	limit := 0
	if raw := query.Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	page, err := s.Runs.Logs(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "run_id"),
		principal.UserID, after, tail, limit)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, page)
}

// logStreamReplayMax is the maximum number of chunks replayed per reconnect. Beyond it,
// chunks are no longer replayed one by one; a stream.reset is sent so the UI refetches the latest page:
// logs are a debugging aid and not worth inflating reconnect cost.
const logStreamReplayMax = 2000

// handleStreamRunLogs serves the SSE stream of runtime logs.
//
// Uses the same cursor semantics as the workspace event stream: subscribe first, replay by after, then switch to live.
// Frame types: `chunk` (id is the chunk id), `heartbeat`, and `stream.reset` (cursor is untrusted and must be re-read).
func (s *Server) handleStreamRunLogs(w http.ResponseWriter, r *http.Request) {
	if s.Runs == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermTopicMessage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	workspaceID := pathParam(r, "workspace_id")
	runID := pathParam(r, "run_id")
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if after < 0 {
		after = 0
	}
	if !supportsStreaming(w) {
		s.fail(w, r, codeUnsupported, map[string]any{
			"reason":       v1.DetailsReasonStreamingUnsupported,
			"operation_id": operationID(r),
		})
		return
	}
	if err := s.Runs.CanViewLogs(r.Context(), workspaceID, runID, principal.UserID); err != nil {
		s.failErr(w, r, err)
		return
	}
	stream := s.Runs.LogStreams()
	if stream == nil {
		s.fail(w, r, codeInternal, map[string]any{"reason": "log_stream_unavailable"})
		return
	}
	controller := http.NewResponseController(w)
	// Subscribe before writing response headers: when the client sees the connection established, the subscription
	// is already registered, so no following chunk is missed.
	subscription := stream.Subscribe(runID)
	defer stream.Unsubscribe(subscription)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusOK)
	// Flush a comment frame immediately so the client can confirm the connection is established. Without it the
	// response headers stay buffered until the first chunk or heartbeat, and the client may think it cannot connect.
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		return
	}
	if err := controller.Flush(); err != nil {
		return
	}

	writeChunk := func(chunk v1.RunLogChunk) error {
		data, err := json.Marshal(chunk)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: chunk\nid: %d\ndata: %s\n\n", chunk.ID, data); err != nil {
			return err
		}
		return controller.Flush()
	}
	writeFrame := func(frame string, payload any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", frame, data); err != nil {
			return err
		}
		return controller.Flush()
	}

	// No gap between replay and live: duplicate chunks are deduplicated by id.
	lastSent := after
	if after > 0 {
		for {
			page, err := s.Runs.Logs(r.Context(), workspaceID, runID, principal.UserID, lastSent, false, 500)
			if err != nil {
				s.failErr(w, r, err)
				return
			}
			for _, chunk := range page.Items {
				if chunk.ID <= lastSent {
					continue
				}
				if err := writeChunk(chunk); err != nil {
					return
				}
				lastSent = chunk.ID
			}
			if !page.HasMore || len(page.Items) == 0 {
				break
			}
			if lastSent-after >= logStreamReplayMax {
				if err := writeFrame("stream.reset", map[string]any{"reason": "cursor_expired"}); err != nil {
					return
				}
				return
			}
		}
	}

	heartbeat := s.Config.EffectiveEventStreamHeartbeat()
	if heartbeat <= 0 {
		heartbeat = 15 * time.Second
	}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case chunk, open := <-subscription.Chunks:
			if !open {
				return
			}
			if chunk.ID <= lastSent {
				continue
			}
			if err := writeChunk(chunk); err != nil {
				return
			}
			lastSent = chunk.ID
			if subscription.Overflowed() {
				_ = writeFrame("stream.reset", map[string]any{"reason": "subscriber_overflow"})
				return
			}
		case <-ticker.C:
			if err := writeFrame("heartbeat", map[string]any{"last_id": lastSent}); err != nil {
				return
			}
		}
	}
}
