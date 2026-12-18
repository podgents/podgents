package agent

import (
	"context"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// DecideOperation approves or rejects an elevation request without changing long-term permissions.
func (s *Service) DecideOperation(ctx context.Context, in DecisionInput, meta RequestMeta) (Operation, error) {
	if in.Decision != "approved" && in.Decision != "rejected" {
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "decision"})
	}
	if len([]rune(in.Note)) > 1000 || hasControlChars(in.Note) {
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "note"})
	}
	op, err := s.loadOperation(ctx, in.WorkspaceID, in.OperationID)
	if err != nil {
		return Operation{}, err
	}
	visible, err := s.canViewRun(ctx, in.WorkspaceID, op.RunID, in.ActorID, op.RequestedBy)
	if err != nil {
		return Operation{}, err
	}
	if !visible {
		return Operation{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}

	now := s.now()
	switch v1.OperationState(op.State) {
	case v1.OperationRequested:
		if !now.Before(op.ExpiresAt) {
			if _, err := s.expireOperation(ctx, in.WorkspaceID, op.ID, "ttl", meta); err != nil {
				return Operation{}, err
			}
			return Operation{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{"operation_id": op.ID})
		}
		if in.ParamsDigest != "" && in.ParamsDigest != op.ParamsDigest {
			return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "params_mismatch", "operation_id": op.ID,
			})
		}
		decision, specOK := approverDecision(op, operationActor{
			WorkspaceID: in.WorkspaceID, ActorID: in.ActorID, Role: in.Role,
			Permissions: in.Permissions, AppIDs: in.AppIDs,
		}, now)
		if !specOK {
			return Operation{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "operation_permission_point_invalid"})
		}
		if !decision.Allowed {
			return Operation{}, v1.NewAPIError(v1.ErrElevationDenied, map[string]any{
				"operation_id": op.ID, "permission_point": op.PermissionPoint,
				"reason": "approver_not_qualified", "code": string(decision.Code),
			})
		}
		updated, err := scanOperation(s.pool.QueryRow(ctx, `
			UPDATE operation_journal
			SET state = $3, decided_by = $4, decided_by_role = $5, decided_at = now(), note = $6
			WHERE workspace_id = $1 AND id = $2 AND state = 'requested'
			RETURNING `+operationColumns,
			in.WorkspaceID, op.ID, in.Decision, in.ActorID, string(in.Role), in.Note))
		if err != nil {
			if sqlkit.IsNotFound(err) {
				latest, loadErr := s.loadOperation(ctx, in.WorkspaceID, op.ID)
				if loadErr != nil {
					return Operation{}, loadErr
				}
				if latest.State == in.Decision {
					return latest, nil
				}
				return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
					"reason": "operation_already_decided", "state": latest.State,
				})
			}
			return Operation{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, s.pool, audit.Entry{
			WorkspaceID: in.WorkspaceID, ActorKind: "user", ActorID: in.ActorID,
			Action: "operation." + in.Decision, TargetKind: "operation", TargetID: op.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"permission_point": op.PermissionPoint, "approver_role": string(in.Role)},
		}); err != nil {
			s.logger().Error("operation_audit_failed", "error", err, "operation_id", op.ID)
		}
		s.emit(ctx, v1.EventEnvelope{
			Type: v1.EventOperationDecided, WorkspaceID: in.WorkspaceID,
			Source:    v1.EventSource{Kind: v1.SourceKindUser, ID: in.ActorID},
			Subject:   v1.Subject{TopicID: updated.TopicID, RunID: updated.RunID, AgentID: updated.AgentID, OperationID: updated.ID},
			Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
			Payload: mustPayload(v1.OperationDecidedPayload{
				Decision: in.Decision, DecidedBy: in.ActorID, ApproverRole: string(in.Role),
			}),
		})
		return updated, nil

	case v1.OperationApproved:
		if in.Decision == "approved" {
			return op, nil
		}
		return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "operation_already_decided", "state": op.State,
		})
	case v1.OperationApplied:
		return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "operation_already_applied", "state": op.State,
		})
	case v1.OperationRejected:
		if in.Decision == "rejected" {
			return op, nil
		}
		return Operation{}, v1.NewAPIError(v1.ErrElevationDenied, map[string]any{
			"operation_id": op.ID, "reason": "operation_rejected",
		})
	case v1.OperationExpired:
		return Operation{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{"operation_id": op.ID})
	case v1.OperationVoided:
		return Operation{}, v1.NewAPIError(v1.ErrOperationVoided, map[string]any{"operation_id": op.ID})
	default:
		return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "operation_not_decidable", "state": op.State,
		})
	}
}

// RecordResult reports the logical operation result and rejects illegal transitions via the state machine.
func (s *Service) RecordResult(ctx context.Context, in ResultInput, meta RequestMeta) (Operation, error) {
	next := v1.OperationState(in.State)
	switch next {
	case v1.OperationApplied, v1.OperationFailed, v1.OperationUnknown:
	default:
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "state"})
	}
	op, err := s.loadOperation(ctx, in.WorkspaceID, in.OperationID)
	if err != nil {
		return Operation{}, err
	}
	if op.State == string(next) {
		return op, nil
	}
	if !v1.CanTransitionOperation(v1.OperationState(op.State), next) {
		return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "invalid_state_transition", "state": op.State,
		})
	}
	resultPayload := map[string]any{"state": string(next)}
	if in.Code != "" {
		resultPayload["code"] = in.Code
	}
	if in.Evidence != "" {
		resultPayload["external_evidence"] = in.Evidence
	}
	resultJSON := sqlkit.MarshalJSONOr(resultPayload, []byte("{}"))
	updated, err := scanOperation(s.pool.QueryRow(ctx, `
		UPDATE operation_journal
		SET state = $3, result = $4, external_evidence = NULLIF($5, ''), note = $6
		WHERE workspace_id = $1 AND id = $2 AND state = $7
		RETURNING `+operationColumns,
		in.WorkspaceID, in.OperationID, string(next), resultJSON, in.Evidence, in.Note, op.State))
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "operation_state_changed", "operation_id": op.ID,
			})
		}
		return Operation{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: in.WorkspaceID, ActorKind: "agent", ActorID: op.AgentID,
		Action: "operation.result", TargetKind: "operation", TargetID: op.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"state": string(next), "code": in.Code},
	}); err != nil {
		s.logger().Error("operation_audit_failed", "error", err, "operation_id", op.ID)
	}
	s.emit(ctx, v1.EventEnvelope{
		Type: v1.EventOperationResult, WorkspaceID: in.WorkspaceID,
		Source:    v1.EventSource{Kind: v1.SourceKindAgent, ID: op.AgentID},
		Subject:   v1.Subject{TopicID: op.TopicID, RunID: op.RunID, AgentID: op.AgentID, OperationID: op.ID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
		Payload: mustPayload(v1.OperationResultPayload{
			State: next, Code: v1.ErrorCode(in.Code), ExternalEvidence: in.Evidence,
		}),
	})
	return updated, nil
}
