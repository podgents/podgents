package run

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/topic"
)

// maxFailureDetailRunes caps failure diagnostic text; it is supplementary human-readable info, not used for decisions.
const maxFailureDetailRunes = 500

// RenewLease extends the lease and refreshes the heartbeat.
//
// The lease is a liveness hint, not an ownership lock: renewal succeeds as long as
// this attempt is still current and the run has not been finalized. An expired lease
// only means the executor could not renew for a while and is not itself a reason to
// reject; otherwise tens of seconds of unreachability during a deploy would be frozen
// into a terminal run state the moment the lease expires. The real upper bound is the
// reconnect grace period (see the reconcile timeout in recover.go).
func (s *Service) RenewLease(ctx context.Context, m machine.Credential, runID string,
	req v1.RunLeaseRenewRequest) (v1.RunLeaseRenewResponse, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.RunLeaseRenewResponse{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	run, err := s.requireOwnedRun(ctx, tx, m, runID, true)
	if err != nil {
		return v1.RunLeaseRenewResponse{}, err
	}
	attempt, err := s.requireCurrentAttempt(ctx, tx, run, req.AttemptID, req.DaemonInstance)
	if err != nil {
		return v1.RunLeaseRenewResponse{}, err
	}
	now := s.now()
	if v1.IsTerminalRun(v1.RunState(run.State)) || attempt.State == "abandoned" {
		return v1.RunLeaseRenewResponse{}, leaseLost(run.ID)
	}
	expiresAt := now.Add(s.opts.HeartbeatTimeout)
	if _, err := tx.Exec(ctx, `
		UPDATE run_attempts SET lease_expires_at = $3, last_heartbeat_at = $4, updated_at = $4
		WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, attempt.ID, expiresAt, now); err != nil {
		return v1.RunLeaseRenewResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	// Reconcile recovery: a heartbeat means the executor is still alive; waiting/reconciling returns to the actual state.
	nextState := run.State
	if attempt.State == "running" {
		nextState = string(v1.RunRunning)
	} else {
		nextState = string(v1.RunLeased)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE runs SET state = $3, waiting_reason = '', updated_at = $4
		WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, run.ID, nextState, now); err != nil {
		return v1.RunLeaseRenewResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.RunLeaseRenewResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return v1.RunLeaseRenewResponse{
		LeaseExpiresAt: expiresAt, RunState: nextState,
		CancelRequested: run.CancelRequestedAt != nil,
	}, nil
}

// Started records the actual start of execution and verifies session and directory reuse.
//
// Verification rules (EX-06):
//   - The directory reference must equal the canonical one issued at claim time; a mismatch means the executor switched directories and is rejected.
//   - A resumed session must match the recorded session; otherwise return session_unavailable so the executor rebuilds and discloses.
//   - rebuilt/recreated (or history existing before the first attempt) requires a context_gap; silent rebuilds are not allowed.
func (s *Service) Started(ctx context.Context, m machine.Credential, runID string,
	req v1.RunStartedRequest) (v1.RunStartedResponse, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.RunStartedResponse{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	run, err := s.requireOwnedRun(ctx, tx, m, runID, true)
	if err != nil {
		return v1.RunStartedResponse{}, err
	}
	attempt, err := s.requireCurrentAttempt(ctx, tx, run, req.AttemptID, req.DaemonInstance)
	if err != nil {
		return v1.RunStartedResponse{}, err
	}
	now := s.now()
	if v1.IsTerminalRun(v1.RunState(run.State)) {
		return v1.RunStartedResponse{}, leaseLost(run.ID)
	}
	if attempt.State != "leased" && attempt.State != "running" {
		return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "attempt_not_startable", "state": attempt.State,
		})
	}
	// As in RenewLease, an expired lease is not a rejection reason. The executor may spend
	// tens of seconds preparing the workspace, attachments, and skills before starting; the
	// attempt is still current and not reclaimed, so no second executor can start.
	if req.Tool != attempt.Tool {
		return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "tool", "reason": "tool_mismatch", "expected": attempt.Tool, "actual": req.Tool,
		})
	}
	switch req.SessionReuse {
	case "resumed", "rebuilt", "new":
	default:
		return v1.RunStartedResponse{}, invalid("session_reuse", "invalid_value")
	}
	switch req.DirReuse {
	case "resumed", "recreated", "new":
	default:
		return v1.RunStartedResponse{}, invalid("dir_reuse", "invalid_value")
	}
	storedContext, err := s.loadContextRow(ctx, tx, m.WorkspaceID, run.TopicID, run.AgentID, attempt.Tool)
	if err != nil {
		return v1.RunStartedResponse{}, err
	}
	dirRef := strings.TrimSpace(req.DirRef)
	if dirRef == "" || dirRef != attempt.DirRef {
		// Silent use of a wrong directory is not allowed: the control plane issues the canonical dir ref per workspace/topic/agent.
		return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "dir_ref", "reason": "dir_ref_mismatch",
			"expected": attempt.DirRef, "actual": dirRef,
		})
	}
	sessionRef := strings.TrimSpace(req.SessionRef)
	contextGap := strings.TrimSpace(req.ContextGap)
	if len(req.ContextGap) > 2000 || strings.ContainsRune(req.ContextGap, 0) {
		return v1.RunStartedResponse{}, invalid("context_gap", "too_long")
	}

	// Restore or extend lease_expires_at so a running attempt always carries a valid lease even
	// after ReapWorkspace or Reconcile cleared lease_expires_at prior to a retry.
	leaseExpiresAt := now.Add(s.opts.HeartbeatTimeout)
	if attempt.LeaseExpiresAt != nil && attempt.LeaseExpiresAt.After(leaseExpiresAt) {
		leaseExpiresAt = *attempt.LeaseExpiresAt
	}

	// An idempotent retry of an already-started attempt with identical start metadata only restores
	// the lease and running state without overwriting start metadata or re-emitting run.started.
	if attempt.State == "running" &&
		req.SessionReuse == attempt.SessionReuse &&
		req.DirReuse == attempt.DirReuse &&
		sessionRef == attempt.SessionRef &&
		contextGap == attempt.ContextGap {
		if _, err := tx.Exec(ctx, `
			UPDATE run_attempts
			SET lease_expires_at = $3, last_heartbeat_at = $4, updated_at = $4
			WHERE workspace_id = $1 AND id = $2`,
			m.WorkspaceID, attempt.ID, leaseExpiresAt, now); err != nil {
			return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'running', waiting_reason = '', updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, run.ID, now); err != nil {
			return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return v1.RunStartedResponse{
			RunState: string(v1.RunRunning), ConfigVersion: attempt.ConfigVersion,
			LeaseExpiresAt: leaseExpiresAt,
		}, nil
	}

	if req.SessionReuse == "resumed" {
		if storedContext.SessionRef == "" || sessionRef != storedContext.SessionRef {
			return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrSessionUnavailable, map[string]any{
				"reason": "session_not_recorded", "run_id": run.ID,
				"detail": "没有可核验的会话记录；请在重建背景后以 session_reuse=rebuilt 并披露 context_gap 重试",
			})
		}
	} else {
		if storedContext.SessionRef != "" && contextGap == "" {
			return v1.RunStartedResponse{}, invalid("context_gap", "required_when_rebuilding_session")
		}
		if req.SessionReuse == "new" && storedContext.SessionRef != "" {
			return v1.RunStartedResponse{}, invalid("session_reuse", "must_disclose_rebuild")
		}
	}
	if req.DirReuse == "resumed" && (storedContext.DirRef == "" || storedContext.DirRef != dirRef) {
		return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrWorkspaceDirMissing, map[string]any{
			"reason": "dir_not_recorded", "dir_ref": dirRef,
			"detail": "没有可核验的目录记录；请在重建目录后以 dir_reuse=recreated 并披露 context_gap 重试",
		})
	}
	if req.DirReuse != "resumed" && storedContext.DirRef != "" && contextGap == "" {
		return v1.RunStartedResponse{}, invalid("context_gap", "required_when_recreating_dir")
	}

	startedAt := req.StartedAt.UTC()
	if req.StartedAt.IsZero() || startedAt.After(now.Add(time.Minute)) {
		startedAt = now
	}
	if _, err := tx.Exec(ctx, `
		UPDATE run_attempts
		SET state = 'running', tool_version = $3, model = $4, session_ref = $5,
		    session_reuse = $6, dir_reuse = $7, context_gap = $8,
		    started_at = coalesce(started_at, $9),
		    lease_expires_at = $11,
		    last_heartbeat_at = $10, updated_at = $10
		WHERE workspace_id = $1 AND id = $2`,
		m.WorkspaceID, attempt.ID, req.ToolVersion, req.Model, sessionRef,
		req.SessionReuse, req.DirReuse, contextGap, startedAt, now, leaseExpiresAt); err != nil {
		return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE runs SET state = 'running', waiting_reason = '', updated_at = $3
		WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, run.ID, now); err != nil {
		return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	attemptEpoch := attempt.SessionEpoch
	if attemptEpoch < 1 {
		attemptEpoch = 1
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO run_contexts (workspace_id, topic_id, agent_id, tool, session_ref,
			session_epoch, session_updated_at, dir_ref, dir_updated_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$8,$6,$7,$6,$6)
		ON CONFLICT (workspace_id, topic_id, agent_id, tool) DO UPDATE
		SET session_ref = CASE WHEN run_contexts.pending_rotation_reason = '' AND EXCLUDED.session_ref <> '' THEN EXCLUDED.session_ref
		                       ELSE run_contexts.session_ref END,
		    session_updated_at = CASE WHEN run_contexts.pending_rotation_reason = '' AND EXCLUDED.session_ref <> '' THEN EXCLUDED.session_updated_at
		                              ELSE run_contexts.session_updated_at END,
		    dir_ref = EXCLUDED.dir_ref, dir_updated_at = EXCLUDED.dir_updated_at,
		    updated_at = EXCLUDED.updated_at
		WHERE run_contexts.session_epoch = $8`,
		m.WorkspaceID, run.TopicID, run.AgentID, attempt.Tool, sessionRef, now, dirRef, attemptEpoch); err != nil {
		return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.RunStartedResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if attempt.State != "running" {
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: m.WorkspaceID,
			Type:        v1.EventRunStarted,
			Source:      v1.EventSource{Kind: v1.SourceKindDaemon, ID: req.DaemonInstance},
			Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
				AgentID: run.AgentID, AttemptID: attempt.ID, MachineID: m.MachineID},
			Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID,
				InputWatermark: run.InputWatermark},
			Versions: v1.Versions{AgentConfigVersion: int64(attempt.ConfigVersion), Tool: req.Tool},
			Payload: mustPayload(v1.RunStartedPayload{
				Tool: req.Tool, ToolVersion: req.ToolVersion, Model: req.Model,
				SessionReuse: req.SessionReuse, DirReuse: req.DirReuse,
				ContextGap: strings.TrimSpace(req.ContextGap),
			}),
		})
	}
	return v1.RunStartedResponse{
		RunState: string(v1.RunRunning), ConfigVersion: attempt.ConfigVersion,
		LeaseExpiresAt: leaseExpiresAt,
	}, nil
}

// Progress records a visible progress step. It exposes only tool calls and phases, never hidden reasoning (EX-11).
func (s *Service) Progress(ctx context.Context, m machine.Credential, runID string,
	req v1.RunProgressRequest) error {
	switch req.Phase {
	case "thinking", "tool_call", "tool_result":
	default:
		return invalid("phase", "invalid_value")
	}
	if len(req.ToolName) > 120 || len(req.SummaryKey) > 120 || len(req.ToolCallID) > 120 {
		return invalid("progress", "field_too_long")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	run, err := s.requireOwnedRun(ctx, tx, m, runID, true)
	if err != nil {
		return err
	}
	attempt, err := s.requireCurrentAttempt(ctx, tx, run, req.AttemptID, req.DaemonInstance)
	if err != nil {
		return err
	}
	now := s.now()
	if attempt.LeaseExpiresAt != nil && !now.Before(*attempt.LeaseExpiresAt) {
		return leaseLost(run.ID)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE run_attempts SET last_heartbeat_at = $3, updated_at = $3
		WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, attempt.ID, now); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: m.WorkspaceID,
		Type:        v1.EventRunProgress,
		Source:      v1.EventSource{Kind: v1.SourceKindDaemon, ID: attempt.DaemonInstance},
		Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
			AgentID: run.AgentID, AttemptID: attempt.ID, MachineID: m.MachineID},
		Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID},
		Payload: mustPayload(v1.RunProgressPayload{
			Phase: req.Phase, ToolCallID: req.ToolCallID, ToolName: req.ToolName,
			SummaryKey: req.SummaryKey, ElapsedMS: req.ElapsedMS,
		}),
	})
	return nil
}

// Inputs returns inputs not yet consumed by this run. A daemon only polls runs it owns.
func (s *Service) Inputs(ctx context.Context, m machine.Credential, runID string) ([]v1.RunInput, error) {
	run, err := s.loadRun(ctx, s.pool, m.WorkspaceID, runID, false)
	if err != nil {
		return nil, err
	}
	if run.MachineID != "" && run.MachineID != m.MachineID {
		return nil, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "run_machine_mismatch"})
	}
	return s.inputsForLease(ctx, m.WorkspaceID, runID)
}

// ConsumeInput confirms an appended input was handled by the current execution: it finishes
// the work item and advances the input watermark. Unconfirmed inputs return to the queue when
// the run ends and are picked up by a later run (no input is lost).
func (s *Service) ConsumeInput(ctx context.Context, m machine.Credential, runID, workID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	run, err := s.requireOwnedRun(ctx, tx, m, runID, true)
	if err != nil {
		return err
	}
	var inputID, state string
	err = tx.QueryRow(ctx, `
		SELECT id, state FROM run_inputs
		WHERE workspace_id = $1 AND run_id = $2 AND work_item_id = $3 FOR UPDATE`,
		m.WorkspaceID, runID, workID).Scan(&inputID, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return unavailable()
	}
	if state == "consumed" {
		return nil
	}
	if state != "delivered" {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "input_not_delivered", "state": state})
	}
	if _, err := tx.Exec(ctx, `
		UPDATE run_inputs SET state = 'consumed', consumed_at = now()
		WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, inputID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := s.topics.ConsumeWork(ctx, m.WorkspaceID, topic.ConsumeWorkInput{
		TopicID: run.TopicID, AgentID: run.AgentID, WorkID: workID, RunID: run.ID,
	}, RequestMeta{}); err != nil {
		return err
	}
	return nil
}

// ReportResult persists the execution result. Duplicate submissions for the same attempt are
// idempotent updates and do not duplicate messages or side effects.
//
// Order: write the visible reply keyed by dedupe_key=attempt_id (T07 idempotency) first, then
// persist the run/attempt terminal state. If the second step fails, a daemon retry returns the
// first result by dedupe key instead of creating a second message.
func (s *Service) ReportResult(ctx context.Context, m machine.Credential, runID string,
	req v1.RunResultRequest, meta RequestMeta) (v1.RunResultResponse, error) {
	switch req.State {
	case v1.AttemptResultSucceeded, v1.AttemptResultFailed, v1.AttemptResultCancelled, v1.AttemptResultUnknown:
	default:
		return v1.RunResultResponse{}, invalid("state", "invalid_value")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.RunResultResponse{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	run, err := s.requireOwnedRun(ctx, tx, m, runID, true)
	if err != nil {
		return v1.RunResultResponse{}, err
	}
	attempt, err := s.requireCurrentAttempt(ctx, tx, run, req.AttemptID, req.DaemonInstance)
	if err != nil {
		return v1.RunResultResponse{}, err
	}
	if v1.IsTerminalRun(v1.RunState(run.State)) && attempt.State != "leased" && attempt.State != "running" {
		// Duplicate report for the same attempt: return the stored result without overwriting or double counting.
		return v1.RunResultResponse{
			RunID: run.ID, AttemptID: attempt.ID, State: run.State,
			Outcome: run.ResultOutcome, ResultMessageID: run.ResultMessageID, Duplicate: true,
		}, nil
	}
	now := s.now()
	if req.DurationMS < 0 {
		return v1.RunResultResponse{}, invalid("duration_ms", "negative")
	}
	toolCallsJSON, _ := json.Marshal(req.ToolCalls)
	usageJSON, _ := json.Marshal(req.Usage)
	// File change stats (ART-02) are advisory metadata. Invalid data is dropped as a whole
	// and logged so a stats anomaly cannot turn a completed result report into a failure;
	// absence stays "unknown".
	resultJSON, changesAccepted := encodeFileChanges(req.FileChanges)
	if req.FileChanges != nil && !changesAccepted {
		s.logger().Warn("file_changes_rejected", "run_id", run.ID, "attempt_id", attempt.ID,
			"reason", "invalid_payload")
	}

	// Persist the attempt state first so a failed message write cannot leave the attempt looking continuable.
	if _, err := tx.Exec(ctx, `
		UPDATE run_attempts
		SET state = $3, usage = $4, tool_calls = $5, failure_stage = $6, retryable = $7,
		    continue_key = $8, session_ref = coalesce(nullif($9, ''), session_ref),
		    failure_reason = $11, failure_detail = $12,
		    finished_at = $10, updated_at = $10, lease_expires_at = NULL,
		    result = coalesce($13::jsonb, result)
		WHERE workspace_id = $1 AND id = $2`,
		m.WorkspaceID, attempt.ID, attemptStateFor(req.State), usageJSON, toolCallsJSON,
		failureStage(req), failureRetryable(req), failureContinueKey(req),
		strings.TrimSpace(req.SessionRef), now, failureReason(req), failureDetail(req),
		resultJSON); err != nil {
		return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	// Session recovery failures invalidate the broken session reference so the immediate retry
	// cleanly rotates to a compacted fresh session without putting a healthy slot in cooldown.
	attemptEpoch := attempt.SessionEpoch
	if attemptEpoch < 1 {
		attemptEpoch = 1
	}
	failReason := failureReason(req)
	if req.State == v1.AttemptResultFailed && isSessionRecoveryReason(failReason) {
		rotReason := rotationReasonForFailure(failReason)
		if _, err := tx.Exec(ctx, `
			UPDATE run_contexts
			SET session_ref = '',
			    pending_rotation_reason = $5,
			    updated_at = $6
			WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND tool = $4
			  AND session_epoch = $7`,
			m.WorkspaceID, run.TopicID, run.AgentID, attempt.Tool, rotReason, now, attemptEpoch); err != nil {
			return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	} else if req.State != v1.AttemptResultSucceeded {
		if sessionRef := strings.TrimSpace(req.SessionRef); sessionRef != "" {
			dirRef := strings.TrimSpace(req.DirRef)
			if dirRef == "" {
				dirRef = attempt.DirRef
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO run_contexts (workspace_id, topic_id, agent_id, tool, session_ref,
					session_epoch, session_updated_at, dir_ref, dir_updated_at, updated_at)
				VALUES ($1,$2,$3,$4,$5,$8,$6,$7,$6,$6)
				ON CONFLICT (workspace_id, topic_id, agent_id, tool) DO UPDATE
				SET session_ref = EXCLUDED.session_ref, session_updated_at = EXCLUDED.session_updated_at,
				    dir_ref = EXCLUDED.dir_ref, dir_updated_at = EXCLUDED.dir_updated_at,
				    updated_at = EXCLUDED.updated_at
				WHERE run_contexts.session_epoch = $8 AND run_contexts.pending_rotation_reason = ''`,
				m.WorkspaceID, run.TopicID, run.AgentID, attempt.Tool, sessionRef, now, dirRef, attemptEpoch); err != nil {
				return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
	}

	resultMessageID := ""
	terminalState := string(v1.RunSucceeded)
	outcome := strings.TrimSpace(req.Outcome)
	if req.State == v1.AttemptResultFailed {
		terminalState = string(v1.RunFailed)
		outcome = ""
	}
	if req.State == v1.AttemptResultUnknown {
		terminalState = string(v1.RunUnknown)
		outcome = ""
	}
	if req.State == v1.AttemptResultCancelled {
		terminalState = string(v1.RunCancelled)
		outcome = ""
	}
	// A run that spoke for itself with its own credential already has a reply: the tool's final
	// output is then a summary of work it reported, and appending it would post twice.
	var posted topic.Message
	spoke := false
	if req.State == v1.AttemptResultSucceeded {
		if posted, spoke, err = s.topics.RunReply(ctx, m.WorkspaceID, run.TopicID, run.ID); err != nil {
			return v1.RunResultResponse{}, err
		}
	}
	// Visible replies and no-reply are handled as the same logical work: commit the message, then the run terminal state.
	if req.State == v1.AttemptResultSucceeded && outcome == "replied" && !spoke {
		if req.Reply == nil || strings.TrimSpace(req.Reply.Body) == "" {
			return v1.RunResultResponse{}, invalid("reply", "required_when_replied")
		}
		// The executor detects NO_REPLY itself; this catches older executors so it never becomes a chat message.
		if isNoReplyToken(req.Reply.Body) {
			outcome = "no_reply"
		}
	}
	if req.State == v1.AttemptResultSucceeded {
		if err := s.recordSlotSuccessTx(ctx, tx, m.WorkspaceID, run.AgentID, attempt.SlotID, now); err != nil {
			return v1.RunResultResponse{}, err
		}
	}

	failoverQueued := false
	prevAttemptedSlots := make([]string, len(run.AttemptedSlotIDs))
	copy(prevAttemptedSlots, run.AttemptedSlotIDs)
	attemptedSlots := make([]string, len(run.AttemptedSlotIDs))
	copy(attemptedSlots, run.AttemptedSlotIDs)
	if req.State == v1.AttemptResultFailed {
		reason := failureReason(req)
		if attempt.SlotID != "" {
			seenSlot := false
			for _, id := range attemptedSlots {
				if id == attempt.SlotID {
					seenSlot = true
					break
				}
			}
			if !seenSlot {
				attemptedSlots = append(attemptedSlots, attempt.SlotID)
			}
		}
		eligibleForFailover := !isSessionRecoveryReason(reason) && (isFailoverReason(reason) || failureRetryable(req))
		hasBackup, policy, err := s.hasFailoverCandidateTx(ctx, tx, m.WorkspaceID, run.AgentID, attemptedSlots, now)
		if err != nil {
			return v1.RunResultResponse{}, err
		}
		if attempt.SlotID != "" && eligibleForFailover && hasBackup && policy.Enabled {
			if err := s.recordSlotFailureTx(ctx, tx, m.WorkspaceID, run.AgentID, attempt.SlotID, reason, policy.CooldownSeconds, now); err != nil {
				return v1.RunResultResponse{}, err
			}
		}
		maxFailover := s.opts.RetryMaxAttempts
		if policy.MaxAttempts > maxFailover {
			maxFailover = policy.MaxAttempts
		}
		if hasBackup && policy.Enabled && eligibleForFailover && run.AttemptCount < maxFailover {
			failoverQueued = true
		}
	}
	retryQueued := req.State == v1.AttemptResultFailed && !failoverQueued && autoRetryable(req) && run.AttemptCount < s.opts.RetryMaxAttempts

	var replySequence int64
	if req.State == v1.AttemptResultSucceeded && spoke {
		outcome = "replied"
		resultMessageID = posted.ID
		replySequence = posted.Sequence
		// The message is already the visible reply; close the work item and mark the triggering
		// message processed here, exactly as the fallback reply path does through AppendAgentMessage.
		if err := s.topics.CompleteRunReply(ctx, m.WorkspaceID, topic.CompleteRunReplyInput{
			TopicID: run.TopicID, AgentID: run.AgentID, WorkID: run.WorkItemID, RunID: run.ID,
		}, topic.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID}); err != nil {
			return v1.RunResultResponse{}, err
		}
	} else if req.State == v1.AttemptResultSucceeded && outcome == "replied" {
		message, err := s.topics.AppendAgentMessage(ctx, m.WorkspaceID, topic.AgentMessageInput{
			TopicID: run.TopicID, AgentID: run.AgentID, WorkID: run.WorkItemID, RunID: run.ID,
			BodyFormat: req.Reply.BodyFormat, Body: fallbackReplyBody(req.Reply.Body),
			Mentions: req.Reply.Mentions, AttachmentIDs: req.Reply.AttachmentIDs,
			DedupeKey: "run:" + attempt.ID, RequestedBy: run.OriginUserID,
		}, topic.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
		if err != nil {
			return v1.RunResultResponse{}, err
		}
		resultMessageID = message.ID
		replySequence = message.Sequence
	} else if req.State == v1.AttemptResultSucceeded && outcome == "no_reply" {
		if _, err := s.topics.RecordNoReply(ctx, m.WorkspaceID, topic.NoReplyInput{
			TopicID: run.TopicID, AgentID: run.AgentID, WorkID: run.WorkItemID, RunID: run.ID,
		}, topic.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID}); err != nil {
			return v1.RunResultResponse{}, err
		}
	} else if req.State == v1.AttemptResultCancelled {
		// User abort: close the work item as cancelled; it is not treated as a failure or queued for retry.
		if err := s.topics.CancelWorkTx(ctx, tx, m.WorkspaceID, run.WorkItemID); err != nil {
			return v1.RunResultResponse{}, err
		}
	} else if req.State == v1.AttemptResultSucceeded {
		return v1.RunResultResponse{}, invalid("outcome", "required_when_succeeded")
	} else if !failoverQueued && !retryQueued {
		// Terminal failure/unknown result: close the work item as terminally failed instead of leaving it claimed forever.
		if err := s.topics.FailWorkTx(ctx, tx, m.WorkspaceID, run.WorkItemID, false); err != nil {
			return v1.RunResultResponse{}, err
		}
	}

	if req.State == v1.AttemptResultSucceeded {
		syncedSeq := run.InputWatermark
		var maxConsumed int64
		if err := tx.QueryRow(ctx, `
			SELECT coalesce(max(watermark), 0)
			FROM run_inputs
			WHERE workspace_id = $1 AND run_id = $2 AND state = 'consumed'`,
			m.WorkspaceID, run.ID).Scan(&maxConsumed); err == nil && maxConsumed > syncedSeq {
			syncedSeq = maxConsumed
		}
		if replySequence > syncedSeq {
			// Only advance past replySequence when no unconsumed intervening message arrived
			// while this run was executing; otherwise keep syncedSeq at the consumed watermark
			// so the concurrent message is never skipped by the next resumed delta prompt.
			var hasIntervening bool
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM topic_messages
					WHERE workspace_id = $1 AND topic_id = $2
					  AND sequence > $3 AND sequence < $4
				)`, m.WorkspaceID, run.TopicID, syncedSeq, replySequence).Scan(&hasIntervening); err == nil && !hasIntervening {
				syncedSeq = replySequence
			}
		}
		prevCtx, prevErr := s.loadContextRow(ctx, tx, m.WorkspaceID, run.TopicID, run.AgentID, attempt.Tool)
		if prevErr != nil {
			return v1.RunResultResponse{}, prevErr
		}
		var topicKind string
		if kErr := tx.QueryRow(ctx, `SELECT kind FROM topics WHERE workspace_id = $1 AND id = $2`,
			m.WorkspaceID, run.TopicID).Scan(&topicKind); kErr != nil {
			return v1.RunResultResponse{}, unavailable()
		}
		memHash, todosHash, digestErr := s.computeCurrentBotDigestsTx(ctx, tx, m.WorkspaceID, run.AgentID)
		if digestErr != nil {
			return v1.RunResultResponse{}, digestErr
		}
		isResumed := attempt.SessionReuse == "resumed"
		usageObs := extractUsageObservation(req.Usage, len(req.ToolCalls), prevCtx.ContextTokens)
		liveCtx := usageObs.ContextTokens
		ctxWin := usageObs.ContextWindow
		obsTTL := usageObs.ObservedTierTTLSeconds
		if isResumed {
			if ctxWin == 0 {
				ctxWin = prevCtx.ContextWindow
			}
			if obsTTL == 0 {
				obsTTL = prevCtx.ObservedCacheTTLSeconds
			}
		}
		replyTokens := int64(0)
		if spoke && posted.Body != "" {
			replyTokens = int64(estimateTokens(posted.Body))
		} else if req.Reply != nil && req.Reply.Body != "" {
			replyTokens = int64(estimateTokens(req.Reply.Body))
		}
		estTokens := attempt.BootstrapTokens + int64(len(req.ToolCalls))*estimatedTokensPerToolUse + replyTokens
		turnCount := 1
		sessionStartedAt := now.UTC()
		lastBootstrapTokens := attempt.BootstrapTokens
		if isResumed {
			turnCount = prevCtx.TurnCount + 1
			if prevCtx.SessionStartedAt != nil && !prevCtx.SessionStartedAt.IsZero() {
				sessionStartedAt = prevCtx.SessionStartedAt.UTC()
			}
			estTokens = prevCtx.EstimatedTokens + attempt.DeltaTokens + int64(len(req.ToolCalls))*estimatedTokensPerToolUse + replyTokens
			if prevCtx.LastBootstrapTokens > 0 {
				lastBootstrapTokens = prevCtx.LastBootstrapTokens
			}
		}
		sessionStartSeq := prevCtx.SessionStartSequence
		if sessionStartSeq <= 0 && syncedSeq > 0 {
			sessionStartSeq = 1
		}
		dirRef := strings.TrimSpace(req.DirRef)
		if dirRef == "" {
			dirRef = attempt.DirRef
		}
		sessionRef := strings.TrimSpace(req.SessionRef)
		// Guard against stale attempts from an older session_epoch or pending recovery rotation.
		if _, err := tx.Exec(ctx, `
			INSERT INTO run_contexts (
				workspace_id, topic_id, agent_id, tool, session_ref, session_epoch, session_updated_at,
				dir_ref, dir_updated_at, config_version, model, prefix_hash, topic_state_hash,
				last_synced_sequence, session_start_sequence, session_started_at, last_activity_at,
				turn_count, context_tokens, context_window, estimated_tokens,
				observed_cache_ttl_seconds, last_bootstrap_tokens,
				memory_hash, todos_hash, pending_rotation_reason, updated_at)
			VALUES ($1, $2, $3, $4, $5, $15, $6, $7, $6, $8, $9, $10, $16, $11, $17, $18, $6, $19, $20, $21, $22, $23, $24, $12, $13, '', $6)
			ON CONFLICT (workspace_id, topic_id, agent_id, tool) DO UPDATE
			SET session_ref = CASE WHEN run_contexts.pending_rotation_reason <> '' THEN run_contexts.session_ref
			                       ELSE coalesce(nullif(EXCLUDED.session_ref, ''), run_contexts.session_ref) END,
			    session_updated_at = CASE WHEN run_contexts.pending_rotation_reason = '' AND EXCLUDED.session_ref <> '' THEN EXCLUDED.session_updated_at
			                              ELSE run_contexts.session_updated_at END,
			    dir_ref = EXCLUDED.dir_ref,
			    dir_updated_at = EXCLUDED.dir_updated_at,
			    config_version = EXCLUDED.config_version,
			    model = CASE WHEN EXCLUDED.model <> '' THEN EXCLUDED.model ELSE run_contexts.model END,
			    prefix_hash = EXCLUDED.prefix_hash,
			    topic_state_hash = EXCLUDED.topic_state_hash,
			    last_synced_sequence = CASE WHEN $14 THEN GREATEST(run_contexts.last_synced_sequence, EXCLUDED.last_synced_sequence)
			                                ELSE EXCLUDED.last_synced_sequence END,
			    session_start_sequence = CASE WHEN run_contexts.session_start_sequence > 0 THEN run_contexts.session_start_sequence
			                                  ELSE EXCLUDED.session_start_sequence END,
			    session_started_at = CASE WHEN $14 AND run_contexts.session_started_at IS NOT NULL THEN run_contexts.session_started_at
			                              ELSE EXCLUDED.session_started_at END,
			    last_activity_at = EXCLUDED.last_activity_at,
			    turn_count = EXCLUDED.turn_count,
			    context_tokens = CASE WHEN EXCLUDED.context_tokens > 0 THEN EXCLUDED.context_tokens
			                          WHEN $14 THEN run_contexts.context_tokens
			                          ELSE 0 END,
			    context_window = CASE WHEN EXCLUDED.context_window > 0 THEN EXCLUDED.context_window
			                          WHEN $14 THEN run_contexts.context_window
			                          ELSE 0 END,
			    estimated_tokens = EXCLUDED.estimated_tokens,
			    observed_cache_ttl_seconds = CASE WHEN EXCLUDED.observed_cache_ttl_seconds > 0 THEN EXCLUDED.observed_cache_ttl_seconds
			                                      WHEN $14 THEN run_contexts.observed_cache_ttl_seconds
			                                      ELSE 0 END,
			    last_bootstrap_tokens = CASE WHEN EXCLUDED.last_bootstrap_tokens > 0 THEN EXCLUDED.last_bootstrap_tokens
			                                 ELSE run_contexts.last_bootstrap_tokens END,
			    memory_hash = EXCLUDED.memory_hash,
			    todos_hash = EXCLUDED.todos_hash,
			    pending_rotation_reason = run_contexts.pending_rotation_reason,
			    updated_at = EXCLUDED.updated_at
			WHERE run_contexts.session_epoch = $15`,
			m.WorkspaceID, run.TopicID, run.AgentID, attempt.Tool, sessionRef, now, dirRef,
			attempt.ConfigVersion, attempt.Model, attempt.PrefixHash,
			syncedSeq, memHash, todosHash, isResumed, attemptEpoch, attempt.TopicStateHash,
			sessionStartSeq, sessionStartedAt, turnCount, liveCtx, ctxWin, estTokens, obsTTL, lastBootstrapTokens); err != nil {
			return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}

		if topicKind == "bot_home" && prevCtx.SessionEpoch == attemptEpoch && (usageObs.ObservedTierTTLSeconds > 0 || (isResumed && usageObs.HasInitialSample)) {
			idleSec := -1
			if prevCtx.LastActivityAt != nil && !prevCtx.LastActivityAt.IsZero() {
				attemptStart := attempt.CreatedAt
				if attempt.StartedAt != nil && !attempt.StartedAt.IsZero() {
					attemptStart = *attempt.StartedAt
				}
				idleSec = int(attemptStart.Sub(*prevCtx.LastActivityAt).Seconds())
				if idleSec < 0 {
					idleSec = 0
				}
			}
			effectiveModel := strings.TrimSpace(attempt.Model)
			if effectiveModel == "" {
				effectiveModel = strings.TrimSpace(prevCtx.Model)
			}
			scopeKey := cacheScopeKey(run.AgentID, attempt.SlotID)
			profile, profErr := s.loadCacheTTLProfileTx(ctx, tx, m.WorkspaceID, scopeKey, attempt.Tool, effectiveModel)
			if profErr != nil {
				return v1.RunResultResponse{}, profErr
			}
			probe := cacheProbeObservation{
				IsResumed:              isResumed,
				PrefixChanged:          prevCtx.PrefixHash != "" && attempt.PrefixHash != "" && prevCtx.PrefixHash != attempt.PrefixHash,
				IdleSeconds:            idleSec,
				PrevContextTokens:      prevCtx.ContextTokens,
				InitialInputTokens:     usageObs.InitialInputTokens,
				InitialCacheReadTokens: usageObs.InitialCacheReadTokens,
				HasInitialSample:       usageObs.HasInitialSample,
				ObservedTierTTLSeconds: usageObs.ObservedTierTTLSeconds,
			}
			updatedProfile := updateCacheTTLProfile(profile, probe, defaultProviderTTLSeconds(attempt.Tool, effectiveModel, ""))
			if updatedProfile != profile {
				if err := s.upsertCacheTTLProfileTx(ctx, tx, updatedProfile, now); err != nil {
					return v1.RunResultResponse{}, err
				}
			}
		}
	}

	if err := s.requeueInputsTx(ctx, tx, run); err != nil {
		return v1.RunResultResponse{}, err
	}

	if failoverQueued {
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'queued', waiting_reason = '', machine_id = NULL,
			       target_slot_id = '', attempted_slot_ids = $10, current_attempt_id = NULL,
			       failure_stage = $3, retryable = true, continue_key = $4,
			       failure_reason = $8, failure_detail = $9,
			       next_attempt_at = $5, usage = $6, updated_at = $7
			WHERE workspace_id = $1 AND id = $2`,
			m.WorkspaceID, run.ID, failureStage(req), failureContinueKey(req), now,
			usageJSON, now, failureReason(req), failureDetail(req), attemptedSlots); err != nil {
			return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		terminalState = string(v1.RunQueued)
	} else if retryQueued {
		// Bounded retry: keep prevAttemptedSlots (without excluding the retrying slot itself) and clear target_slot_id.
		// Session recovery retries run immediately with a freshly rotated session.
		nextAttemptAt := now.Add(s.retryBackoff(run.AttemptCount))
		if isSessionRecoveryReason(failReason) {
			nextAttemptAt = now
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'queued', waiting_reason = '', target_slot_id = '', current_attempt_id = NULL,
			       attempted_slot_ids = $10,
			       failure_stage = $3, retryable = true, continue_key = $4,
			       failure_reason = $8, failure_detail = $9,
			       next_attempt_at = $5, usage = $6, updated_at = $7
			WHERE workspace_id = $1 AND id = $2`,
			m.WorkspaceID, run.ID, failureStage(req), failureContinueKey(req), nextAttemptAt,
			usageJSON, now, failureReason(req), failureDetail(req), prevAttemptedSlots); err != nil {
			return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		terminalState = string(v1.RunQueued)
	} else {
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = $3, waiting_reason = '', result_outcome = $4,
			       result_message_id = NULLIF($5, '')::uuid, failure_stage = $6,
			       retryable = $7, continue_key = $8, usage = $9,
			       attempted_slot_ids = $13,
			       failure_reason = $11, failure_detail = $12, updated_at = $10
			WHERE workspace_id = $1 AND id = $2`,
			m.WorkspaceID, run.ID, terminalState, outcome, resultMessageID,
			failureStage(req), failureRetryable(req), failureContinueKey(req), usageJSON, now,
			failureReason(req), failureDetail(req), attemptedSlots); err != nil {
			return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	// Void pending elevation requests when the run ends: late approvals no longer apply (AG-06).
	if !failoverQueued && !retryQueued {
		if voided, err := s.agents.VoidRunOperations(ctx, m.WorkspaceID, run.ID, "run_finished",
			agent.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID}); err != nil {
			s.logger().Error("run_void_operations_failed", "error", err, "run_id", run.ID)
		} else {
			_ = voided
		}
	}

	switch terminalState {
	case string(v1.RunQueued):
		if failoverQueued {
			s.emit(ctx, v1.EventEnvelope{
				WorkspaceID: m.WorkspaceID, Type: v1.EventRunQueued,
				Source:  v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
				Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID},
				Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID),
					CorrelationID: run.CorrelationID, InputWatermark: run.InputWatermark},
				Payload: mustPayload(v1.RunQueuedPayload{
					CorrelationID: run.CorrelationID, QueuePosition: 1, Reason: "failover",
				}),
			})
		}
	case string(v1.RunSucceeded):
		if outcome == "no_reply" {
			s.emit(ctx, v1.EventEnvelope{
				WorkspaceID: m.WorkspaceID, Type: v1.EventRunNoReply,
				Source:  v1.EventSource{Kind: v1.SourceKindAgent, ID: run.AgentID},
				Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID},
				Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID),
					CorrelationID: run.CorrelationID, InputWatermark: run.InputWatermark},
				Payload: mustPayload(v1.RunNoReplyPayload{Watermark: run.InputWatermark, Usage: req.Usage}),
			})
		} else {
			s.emit(ctx, v1.EventEnvelope{
				WorkspaceID: m.WorkspaceID, Type: v1.EventRunSucceeded,
				Source: v1.EventSource{Kind: v1.SourceKindAgent, ID: run.AgentID},
				Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
					AgentID: run.AgentID, AttemptID: attempt.ID},
				Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID),
					CorrelationID: run.CorrelationID, InputWatermark: run.InputWatermark},
				Payload: mustPayload(v1.RunSucceededPayload{
					AttemptID: attempt.ID, DurationMS: req.DurationMS, Usage: req.Usage,
					ResultMessageID: resultMessageID,
				}),
			})
		}
	case string(v1.RunCancelled):
		cancelledBy := run.CancelRequestedBy
		if cancelledBy == "" {
			cancelledBy = run.OriginUserID
		}
		s.emitCancelled(ctx, run, attempt.ID, cancelledBy, true, run)
	case string(v1.RunUnknown):
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: m.WorkspaceID, Type: v1.EventRunResultUnknown,
			Source: v1.EventSource{Kind: v1.SourceKindAgent, ID: run.AgentID},
			Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
				AgentID: run.AgentID, AttemptID: attempt.ID},
			Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID),
				CorrelationID: run.CorrelationID},
			Payload: mustPayload(v1.RunResultUnknownPayload{
				AttemptID: attempt.ID, VerifyKey: "run.verify_external_state",
			}),
		})
	default:
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: m.WorkspaceID, Type: v1.EventRunFailed,
			Source: v1.EventSource{Kind: v1.SourceKindAgent, ID: run.AgentID},
			Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
				AgentID: run.AgentID, AttemptID: attempt.ID},
			Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID),
				CorrelationID: run.CorrelationID, InputWatermark: run.InputWatermark},
			Payload: mustPayload(v1.RunFailedPayload{
				AttemptID: attempt.ID, Code: failureCode(req), FailureStage: failureStage(req),
				Retryable: failureRetryable(req), ContinueKey: failureContinueKey(req),
			}),
		})
	}

	return v1.RunResultResponse{
		RunID: run.ID, AttemptID: attempt.ID, State: terminalState, Outcome: outcome,
		ResultMessageID: resultMessageID,
	}, nil
}

// Reconcile reconciles after a reconnect. The executor reports local facts and the control
// plane returns the only allowed action, never re-running the same logical work in parallel (EX-09).
func (s *Service) Reconcile(ctx context.Context, m machine.Credential, runID string,
	req v1.RunReconcileRequest) (v1.RunReconcileResponse, error) {
	switch req.ProcessState {
	case "running", "exited", "unknown":
	default:
		return v1.RunReconcileResponse{}, invalid("process_state", "invalid_value")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.RunReconcileResponse{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	run, err := s.requireOwnedRun(ctx, tx, m, runID, true)
	if err != nil {
		return v1.RunReconcileResponse{}, err
	}
	attempt, err := s.loadAttempt(ctx, tx, m.WorkspaceID, run.ID, req.AttemptID)
	if err != nil {
		return v1.RunReconcileResponse{}, err
	}
	now := s.now()
	// A restarted daemon reconciles with a new instance ID: identity is proven by the machine
	// credential, so the old instance ID is not a rejection reason, but only the current
	// attempt can be reconciled (the superseded branch below).
	// Superseded by a new attempt: do not overwrite the new result or accept any progress from the old attempt.
	if run.CurrentAttemptID == "" || attempt.ID != run.CurrentAttemptID ||
		v1.IsTerminalRun(v1.RunState(run.State)) {
		_, _ = tx.Exec(ctx, `
			UPDATE run_attempts SET late_reports = late_reports + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, attempt.ID)
		if err := tx.Commit(ctx); err != nil {
			return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return v1.RunReconcileResponse{Action: v1.ReconcileSuperseded, RunState: run.State,
			Reason: "attempt_superseded"}, nil
	}

	// After reconciliation, take over the attempt: this instance submits later results and the instance ID is updated (observability only, not an auth credential).
	if _, err := tx.Exec(ctx, `
		UPDATE run_attempts SET daemon_instance = $3, updated_at = $4
		WHERE workspace_id = $1 AND id = $2`,
		m.WorkspaceID, attempt.ID, strings.TrimSpace(req.DaemonInstance), now); err != nil {
		return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	attempt.DaemonInstance = strings.TrimSpace(req.DaemonInstance)

	switch req.ProcessState {
	case "running":
		// The executor is still progressing: renew and return to running without starting a second executor.
		expiresAt := now.Add(s.opts.HeartbeatTimeout)
		if _, err := tx.Exec(ctx, `
			UPDATE run_attempts SET lease_expires_at = $3, last_heartbeat_at = $4, updated_at = $4
			WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, attempt.ID, expiresAt, now); err != nil {
			return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		nextState := string(v1.RunRunning)
		if attempt.StartedAt == nil {
			nextState = string(v1.RunLeased)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = $3, waiting_reason = '', updated_at = $4
			WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, run.ID, nextState, now); err != nil {
			return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return v1.RunReconcileResponse{Action: v1.ReconcileContinue, RunState: nextState,
			LeaseExpiresAt: expiresAt}, nil
	case "exited":
		if req.LocalResult {
			if _, err := tx.Exec(ctx, `
				UPDATE run_attempts SET lease_expires_at = NULL, updated_at = $3
				WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, attempt.ID, now); err != nil {
				return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if err := tx.Commit(ctx); err != nil {
				return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			return v1.RunReconcileResponse{Action: v1.ReconcileSubmitResult, RunState: run.State,
				Reason: "local_result_pending"}, nil
		}
		stage := strings.TrimSpace(req.FailureStage)
		if stage == "" {
			stage = "unknown"
		}
		if err := s.finishAttemptFailedTx(ctx, tx, run, attempt, stage, false, "run_process_exited"); err != nil {
			return v1.RunReconcileResponse{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: m.WorkspaceID, Type: v1.EventRunFailed,
			Source: v1.EventSource{Kind: v1.SourceKindDaemon, ID: attempt.DaemonInstance},
			Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
				AgentID: run.AgentID, AttemptID: attempt.ID},
			Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID},
			Payload: mustPayload(v1.RunFailedPayload{
				AttemptID: attempt.ID, Code: v1.ErrTimeout, FailureStage: stage,
				Retryable: false, ContinueKey: "run_process_exited",
			}),
		})
		return v1.RunReconcileResponse{Action: v1.ReconcileFail, RunState: string(v1.RunFailed),
			Reason: "process_exited_without_result"}, nil
	default:
		// Executor state cannot be confirmed: keep waiting without failing or re-running.
		if _, err := tx.Exec(ctx, `
			UPDATE run_attempts SET lease_expires_at = NULL, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, attempt.ID, now); err != nil {
			return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'waiting', waiting_reason = 'reconciling', updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, run.ID, now); err != nil {
			return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: m.WorkspaceID, Type: v1.EventRunWaiting,
			Source:    v1.EventSource{Kind: v1.SourceKindDaemon, ID: attempt.DaemonInstance},
			Subject:   v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID},
			Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID},
			Payload:   mustPayload(v1.RunWaitingPayload{Reason: "reconciling"}),
		})
		return v1.RunReconcileResponse{Action: v1.ReconcileUnknown, RunState: string(v1.RunWaiting),
			Reason: "executor_state_unknown"}, nil
	}
}

// AuthorizeTool is run-bound authorization for the tool proxy. Every request is decided against
// the latest config version: revocation applies immediately, and requests after the run ends are
// always rejected rather than allowed through the old session (AG-09, SEC-01).
func (s *Service) AuthorizeTool(ctx context.Context, m machine.Credential, runID string,
	req v1.RunToolRequest, meta RequestMeta) (v1.RunToolResponse, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.RunToolResponse{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	run, err := s.requireOwnedRun(ctx, tx, m, runID, true)
	if err != nil {
		return v1.RunToolResponse{}, err
	}
	attempt, err := s.requireCurrentAttempt(ctx, tx, run, req.AttemptID, req.DaemonInstance)
	if err != nil {
		return v1.RunToolResponse{}, err
	}
	if v1.IsTerminalRun(v1.RunState(run.State)) {
		return v1.RunToolResponse{}, v1.NewAPIError(v1.ErrOperationVoided, map[string]any{
			"reason": "run_finished", "run_id": run.ID,
		})
	}
	now := s.now()
	if attempt.LeaseExpiresAt != nil && !now.Before(*attempt.LeaseExpiresAt) {
		return v1.RunToolResponse{}, leaseLost(run.ID)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE run_attempts SET last_heartbeat_at = $3, updated_at = $3
		WHERE workspace_id = $1 AND id = $2`, m.WorkspaceID, attempt.ID, now); err != nil {
		return v1.RunToolResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.RunToolResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	pt := v1.PermissionPoint(req.PermissionPoint)
	if auth.IsExternalProvenance(run.Provenance) &&
		(pt == v1.PermAgentManageAny || pt == v1.PermAutomationManage) {
		return v1.RunToolResponse{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason":     "external_provenance_restricted",
			"provenance": run.Provenance,
		})
	}
	decision, err := s.agents.AuthorizeTool(ctx, agent.ToolRequest{
		WorkspaceID: m.WorkspaceID, AgentID: run.AgentID, RunID: run.ID, TopicID: run.TopicID,
		AttemptID: attempt.ID, RequestedBy: run.OriginUserID,
		Point: v1.PermissionPoint(req.PermissionPoint), AppID: req.AppID, Target: req.Target,
		Params: req.Params, SummaryKey: req.SummaryKey, OperationID: req.OperationID,
	}, agent.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID})
	if err != nil {
		return v1.RunToolResponse{}, err
	}
	response := v1.RunToolResponse{
		Allowed: decision.Allowed, Elevated: decision.Elevated,
		ConfigVersion: decision.ConfigVersion,
	}
	if decision.Operation != nil {
		response.Operation = &v1.RunElevation{
			ID: decision.Operation.ID, State: decision.Operation.State,
			PermissionPoint: decision.Operation.PermissionPoint, AppID: decision.Operation.AppID,
			TargetResource: decision.Operation.TargetResource,
			ParamsDigest:   decision.Operation.ParamsDigest, SummaryKey: decision.Operation.SummaryKey,
			ExpiresAt: decision.Operation.ExpiresAt,
		}
	}
	return response, nil
}

// finishAttemptFailedTx closes the attempt and run as failed (non-retryable); reused by the reconcile path.
func (s *Service) finishAttemptFailedTx(ctx context.Context, tx pgx.Tx, run Run, attempt Attempt,
	stage string, retryable bool, continueKey string) error {
	now := s.now()
	if _, err := tx.Exec(ctx, `
		UPDATE run_attempts SET state = 'failed', failure_stage = $3, retryable = $4,
		       continue_key = $5, lease_expires_at = NULL, finished_at = $6, updated_at = $6
		WHERE workspace_id = $1 AND id = $2`,
		run.WorkspaceID, attempt.ID, stage, retryable, continueKey, now); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE runs SET state = 'failed', failure_stage = $3, retryable = $4, continue_key = $5,
		       current_attempt_id = NULL, updated_at = $6
		WHERE workspace_id = $1 AND id = $2`,
		run.WorkspaceID, run.ID, stage, retryable, continueKey, now); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	// The triggering work and unconsumed inputs must be closed out and not stay claimed forever.
	if err := s.topics.FailWorkTx(ctx, tx, run.WorkspaceID, run.WorkItemID, false); err != nil {
		return err
	}
	return s.requeueInputsTx(ctx, tx, run)
}

// requeueInputsTx marks inputs the run did not consume as requeued for a later run (no input is
// lost). Inputs are not claimed when delivered and their work item is still pending, so this only
// unbinds them from this run.
func (s *Service) requeueInputsTx(ctx context.Context, tx pgx.Tx, run Run) error {
	if _, err := tx.Exec(ctx, `
		UPDATE run_inputs SET state = 'requeued'
		WHERE workspace_id = $1 AND run_id = $2 AND state = 'delivered'`,
		run.WorkspaceID, run.ID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func (s *Service) retryBackoff(attempts int) time.Duration {
	backoff := s.opts.RetryBackoffBase
	for index := 1; index < attempts; index++ {
		backoff *= 2
		if backoff >= maxRetryBackoff {
			return maxRetryBackoff
		}
	}
	if backoff > maxRetryBackoff {
		backoff = maxRetryBackoff
	}
	return backoff
}

func attemptStateFor(state string) string {
	switch state {
	case v1.AttemptResultSucceeded:
		return "succeeded"
	case v1.AttemptResultCancelled:
		return "cancelled"
	case v1.AttemptResultUnknown:
		return "unknown"
	default:
		return "failed"
	}
}

func failureStage(req v1.RunResultRequest) string {
	if req.Failure != nil && strings.TrimSpace(req.Failure.Stage) != "" {
		return req.Failure.Stage
	}
	return ""
}

func failureRetryable(req v1.RunResultRequest) bool {
	return req.Failure != nil && req.Failure.Retryable
}

// autoRetryable reports whether a failed attempt should be re-queued automatically.
// Idle timeouts settle as failed so a human decides whether to rerun a possibly hung command.
func autoRetryable(req v1.RunResultRequest) bool {
	return failureRetryable(req) && failureReason(req) != "tool_idle_timeout"
}

func failureContinueKey(req v1.RunResultRequest) string {
	if req.Failure == nil {
		return ""
	}
	return strings.TrimSpace(req.Failure.ContinueKey)
}

// failureReason is a stable machine reason code; empty means no recognizable reason was given.
func failureReason(req v1.RunResultRequest) string {
	if req.Failure == nil {
		return ""
	}
	return strings.TrimSpace(req.Failure.Reason)
}

// failureDetail is daemon-redacted diagnostic text; the server only caps its length and does not rewrite it.
func failureDetail(req v1.RunResultRequest) string {
	if req.Failure == nil {
		return ""
	}
	detail := []rune(strings.TrimSpace(req.Failure.Detail))
	if len(detail) > maxFailureDetailRunes {
		detail = append(detail[:maxFailureDetailRunes], '…')
	}
	return string(detail)
}

func failureCode(req v1.RunResultRequest) v1.ErrorCode {
	if req.Failure != nil && req.Failure.Code != "" {
		return req.Failure.Code
	}
	return v1.ErrInternal
}

// Server-side bounds for file change stats (ART-02): item count, path validity, and size are
// enforced here, matching daemon limits so old or faulty daemons cannot write unusable data.
const (
	maxFileChangeItems   = 200
	maxFileChangesBytes  = 64 << 10
	maxFileChangePathLen = 1024
)

// encodeFileChanges validates and serializes file_changes; nil means "no usable data".
// A false second return means the data was rejected (the caller logs it and saves the result anyway).
func encodeFileChanges(changes *v1.FileChanges) ([]byte, bool) {
	if changes == nil {
		return nil, true
	}
	if len(changes.Items) > maxFileChangeItems {
		return nil, false
	}
	if changes.TotalAdded < 0 || changes.TotalRemoved < 0 || changes.SampledFiles < 0 {
		return nil, false
	}
	for _, item := range changes.Items {
		if !validFileChangePath(item.Path) || (item.FromPath != "" && !validFileChangePath(item.FromPath)) {
			return nil, false
		}
		if item.Added < 0 || item.Removed < 0 {
			return nil, false
		}
	}
	payload, err := json.Marshal(map[string]any{"file_changes": changes})
	if err != nil || len(payload) > maxFileChangesBytes {
		return nil, false
	}
	return payload, true
}

// validFileChangePath accepts only workspace-relative paths: it rejects empty, absolute, parent-traversing, and control-character paths.
func validFileChangePath(name string) bool {
	if name == "" || len(name) > maxFileChangePathLen {
		return false
	}
	if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	if path.Clean(name) != name || strings.HasPrefix(name, "..") {
		return false
	}
	for _, char := range name {
		if char < 0x20 || char == 0x7f {
			return false
		}
	}
	return true
}

// isNoReplyToken reports whether a "successful reply" is actually the no-reply marker: the prompt
// requires outputting only NO_REPLY when there is nothing to say, and that line is not message
// body. Comparison ignores case and surrounding whitespace only.
func isNoReplyToken(body string) bool {
	return strings.EqualFold(strings.TrimSpace(body), v1.NoReplyToken)
}
