package run

import (
	"context"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/machine"
)

// Reconcile reconciles after a reconnect. The executor reports local facts and the control
// plane returns the only allowed action, never re-running the same logical work in parallel.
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
	// Superseded by a new attempt or terminal run: record late report evidence and reject progress.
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

	// Update daemon instance ID for observability so this instance can submit later results.
	if _, err := tx.Exec(ctx, `
		UPDATE run_attempts SET daemon_instance = $3, updated_at = $4
		WHERE workspace_id = $1 AND id = $2`,
		m.WorkspaceID, attempt.ID, strings.TrimSpace(req.DaemonInstance), now); err != nil {
		return v1.RunReconcileResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	attempt.DaemonInstance = strings.TrimSpace(req.DaemonInstance)

	switch req.ProcessState {
	case "running":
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
// the latest config version; revocation applies immediately and requests after run end are rejected.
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
