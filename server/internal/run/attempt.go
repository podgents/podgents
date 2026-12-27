package run

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

// RenewLease extends the lease and refreshes the heartbeat.
//
// The lease is a liveness hint, not an ownership lock: renewal succeeds as long as
// this attempt is still current and the run has not been finalized.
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
	nextState := string(v1.RunLeased)
	if attempt.State == "running" {
		nextState = string(v1.RunRunning)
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

	leaseExpiresAt := now.Add(s.opts.HeartbeatTimeout)
	if attempt.LeaseExpiresAt != nil && attempt.LeaseExpiresAt.After(leaseExpiresAt) {
		leaseExpiresAt = *attempt.LeaseExpiresAt
	}

	// Idempotent retry of an already-started attempt restores lease/state without re-emitting run.started.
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

// Progress records a visible progress step, exposing only tool calls and phases.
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
	return s.inputsForLease(ctx, s.pool, m.WorkspaceID, runID)
}

// ConsumeInput confirms an appended input was handled by the current execution: it finishes
// the work item and advances the input watermark.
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
	if sqlkit.IsNotFound(err) {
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
