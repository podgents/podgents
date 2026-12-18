package machine

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func normalizeUpdateState(in UpdateState) (UpdateState, error) {
	phase := strings.TrimSpace(in.Phase)
	if !validUpdatePhases[phase] {
		return UpdateState{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_state.phase", "reason": "unknown_phase",
		})
	}
	errorCode := strings.TrimSpace(in.ErrorCode)
	if !validUpdateErrorCodes[errorCode] {
		return UpdateState{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_state.error_code", "reason": "unknown_error_code",
		})
	}
	targetVersion := strings.TrimSpace(in.TargetVersion)
	if len(targetVersion) > 64 {
		return UpdateState{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_state.target_version", "reason": "too_long",
		})
	}
	if in.Attempts < 0 || in.Attempts > 100 {
		return UpdateState{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_state.attempts", "reason": "out_of_range",
		})
	}
	if in.DeferredSeconds < 0 || in.DeferredSeconds > 30*24*3600 {
		return UpdateState{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_state.deferred_seconds", "reason": "out_of_range",
		})
	}
	return UpdateState{
		Phase: phase, TargetVersion: targetVersion, ErrorCode: errorCode,
		Attempts: in.Attempts, DeferredSeconds: in.DeferredSeconds,
	}, nil
}

func normalizeUpdateCapabilities(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, item := range in {
		name := strings.TrimSpace(item)
		if name == "" || len(name) > 64 || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) > 32 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "update_capabilities"})
	}
	return out, nil
}

func normalizeUpdatePolicy(policy string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(policy))
	if normalized == "" {
		return UpdatePolicyUnknown, nil
	}
	if !validUpdatePolicies[normalized] {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_policy", "reason": "unknown_policy",
		})
	}
	return normalized, nil
}

func skippedSummary(outcomes []UpdateTargetOutcome) map[string]int {
	summary := map[string]int{}
	for _, item := range outcomes {
		if item.Skipped != "" {
			summary[item.Skipped]++
		}
	}
	return summary
}

// RequestUpdate writes the desired version for a batch or single machine.
func (s *Service) RequestUpdate(ctx context.Context, workspaceID, actorID string, req UpdateRequest, meta RequestMeta) (UpdateResult, error) {
	if _, err := uuid.Parse(workspaceID); err != nil {
		return UpdateResult{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	target := strings.TrimSpace(req.TargetVersion)
	if target == "" {
		target = strings.TrimSpace(s.opts.TargetVersion)
	}
	if target == "" {
		return UpdateResult{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "update_target_unconfigured"})
	}
	if len(target) > 64 || strings.ContainsAny(target, " \t\n\r\"'`") {
		return UpdateResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "target_version"})
	}
	if release := strings.TrimSpace(s.opts.TargetVersion); release != "" && target != release {
		return UpdateResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "target_not_in_release", "target_version": target, "release_version": release,
		})
	}
	if !req.All && len(req.MachineIDs) == 0 {
		return UpdateResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_ids"})
	}
	if len(req.MachineIDs) > 200 {
		return UpdateResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_ids", "reason": "too_many"})
	}
	ids := make([]string, 0, len(req.MachineIDs))
	for _, raw := range req.MachineIDs {
		parsed, err := uuid.Parse(strings.TrimSpace(raw))
		if err != nil {
			return UpdateResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_ids"})
		}
		ids = append(ids, parsed.String())
	}
	if s.opts.UpdateArtifacts == nil {
		return UpdateResult{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "artifact_unavailable"})
	}

	now := s.now()
	res, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (UpdateResult, error) {
		candidates, err := s.loadCandidates(ctx, tx, workspaceID, ids, req.All)
		if err != nil {
			return UpdateResult{}, err
		}
		if len(candidates) == 0 {
			return UpdateResult{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "no_machines"})
		}

		outcomes := make([]UpdateTargetOutcome, 0, len(candidates))
		accepted := make([]string, 0, len(candidates))
		hostOwner := map[string]string{}
		for _, item := range candidates {
			outcome := UpdateTargetOutcome{MachineID: item.ID, Name: item.Name}
			switch {
			case item.Revoked:
				outcome.Skipped = SkipMachineRevoked
			case !hasUpdateCapability(item.Capabilities):
				outcome.Skipped = SkipNoCapability
			case item.Policy == UpdatePolicyOff && !req.Force:
				outcome.Skipped = SkipPolicyOffForce
			case item.DaemonVersion != "" && item.DaemonVersion == target && item.UpdateState == UpdateStateIdle:
				outcome.Skipped = SkipAlreadyAtTarget
			case !targetIsNewer(target, item.DaemonVersion):
				outcome.Skipped = SkipTargetNotNewer
			case inUpdateFlight(item.UpdateState) && item.UpdateTarget != "" && item.UpdateTarget != target:
				outcome.Skipped = SkipUpdateInFlight
			case item.HostID != "" && hostOwner[item.HostID] != "":
				outcome.Skipped = SkipHostPeerSelected
			default:
				outcome.Accepted = true
				accepted = append(accepted, item.ID)
				if item.HostID != "" {
					hostOwner[item.HostID] = item.ID
				}
			}
			outcomes = append(outcomes, outcome)
		}

		operation := UpdateOperation{
			WorkspaceID: workspaceID, TargetVersion: target, State: OperationRunning,
			MachineTotal: len(accepted), Forced: req.Force, CreatedAt: now, UpdatedAt: now,
		}
		if len(accepted) == 0 {
			operation.State = OperationPartial
			return UpdateResult{Operation: operation, Targets: outcomes}, nil
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO machine_update_operations (workspace_id, actor_id, target_version, state, machine_total, forced)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING id, created_at, updated_at`,
			workspaceID, actorID, target, OperationRunning, len(accepted), req.Force,
		).Scan(&operation.ID, &operation.CreatedAt, &operation.UpdatedAt); err != nil {
			return UpdateResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE machines
			SET desired_daemon_version = $3, update_target_version = $3, update_state = $4,
			    update_error_code = NULL, update_attempts = 0, update_deferred_seconds = 0,
			    update_requested_at = $5, update_completed_at = NULL, update_operation_id = $6,
			    updated_at = $5
			WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
			workspaceID, accepted, target, UpdateStatePending, now, operation.ID); err != nil {
			return UpdateResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "machine.update.request", TargetKind: "machine_update_operation", TargetID: operation.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"target_version": target, "machine_total": len(accepted),
				"forced": req.Force, "skipped": skippedSummary(outcomes),
			},
		}); err != nil {
			return UpdateResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return UpdateResult{Operation: operation, Targets: outcomes}, nil
	})
	if err != nil {
		return UpdateResult{}, wrapAPIError(err, v1.ErrUnavailable)
	}
	return res, nil
}

func (s *Service) loadCandidates(ctx context.Context, tx pgx.Tx, workspaceID string, ids []string, all bool) ([]candidateMachine, error) {
	where := sqlkit.NewWhere().AndEq("workspace_id", workspaceID).And("kind = 'user'")
	if !all {
		where.And("id = ANY(?::uuid[])", ids)
	}
	out, err := sqlkit.QueryAllCap(ctx, tx, len(ids), `
		SELECT id, name, os, arch, coalesce(host_id, ''), coalesce(daemon_version, ''),
		       update_state, coalesce(update_target_version, ''), update_capabilities,
		       update_policy, revoked_at IS NOT NULL, coalesce(desired_daemon_version, '')
		FROM machines `+where.Clause(),
		func(sc sqlkit.Scanner) (candidateMachine, error) {
			var item candidateMachine
			return item, sc.Scan(&item.ID, &item.Name, &item.OS, &item.Arch, &item.HostID,
				&item.DaemonVersion, &item.UpdateState, &item.UpdateTarget, &item.Capabilities,
				&item.Policy, &item.Revoked, &item.DesiredVersion)
		}, where.Args()...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// GetUpdateOperation returns the batch operation and per-machine progress derived from machine rows.
func (s *Service) GetUpdateOperation(ctx context.Context, workspaceID, operationID string) (UpdateOperation, error) {
	parsed, err := uuid.Parse(operationID)
	if err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	operation, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil), `
		SELECT id, workspace_id, target_version, state, machine_total, forced, created_at, updated_at
		FROM machine_update_operations WHERE workspace_id = $1 AND id = $2`,
		func(sc sqlkit.Scanner) (UpdateOperation, error) {
			var op UpdateOperation
			return op, sc.Scan(&op.ID, &op.WorkspaceID, &op.TargetVersion,
				&op.State, &op.MachineTotal, &op.Forced, &op.CreatedAt, &op.UpdatedAt)
		}, workspaceID, parsed)
	if err != nil {
		return UpdateOperation{}, wrapAPIError(err, v1.ErrUnavailable)
	}
	machines, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id, name, coalesce(daemon_version, ''), coalesce(desired_daemon_version, ''),
		       update_state, coalesce(update_error_code, ''), update_attempts,
		       update_requested_at, update_completed_at
		FROM machines WHERE workspace_id = $1 AND update_operation_id = $2
		ORDER BY name`,
		func(sc sqlkit.Scanner) (UpdateOperationMachine, error) {
			var item UpdateOperationMachine
			return item, sc.Scan(&item.MachineID, &item.Name, &item.DaemonVersion, &item.DesiredVersion,
				&item.State, &item.ErrorCode, &item.Attempts, &item.RequestedAt, &item.CompletedAt)
		}, workspaceID, parsed)
	if err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	operation.Machines = machines
	operation.State = operationState(operation)
	return operation, nil
}

func operationState(operation UpdateOperation) string {
	if operation.State == OperationCanceled || len(operation.Machines) == 0 {
		return operation.State
	}
	succeeded, failed, running := 0, 0, 0
	for _, item := range operation.Machines {
		switch item.State {
		case UpdateStateIdle:
			if operation.TargetVersion != "" && item.DaemonVersion == operation.TargetVersion {
				succeeded++
			} else {
				running++
			}
		case UpdateStateFailed, UpdateStateRolledBack:
			failed++
		default:
			running++
		}
	}
	switch {
	case running > 0:
		return OperationRunning
	case failed == 0:
		return OperationSucceeded
	case succeeded == 0:
		return OperationFailed
	default:
		return OperationPartial
	}
}

// CancelUpdateOperation clears targets for machines not yet activated.
func (s *Service) CancelUpdateOperation(ctx context.Context, workspaceID, operationID, actorID string, meta RequestMeta) (UpdateOperation, error) {
	parsed, err := uuid.Parse(operationID)
	if err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	now := s.now()
	err = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE machine_update_operations SET state = $3, updated_at = $4
			WHERE workspace_id = $1 AND id = $2 AND state = $5`,
			workspaceID, parsed, OperationCanceled, now, OperationRunning)
		if err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if tag.RowsAffected() == 0 {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "operation_not_running"})
		}
		if _, err := tx.Exec(ctx, `
			UPDATE machines
			SET desired_daemon_version = NULL, update_state = $3, update_error_code = NULL,
			    update_deferred_seconds = 0, updated_at = $4
			WHERE workspace_id = $1 AND update_operation_id = $2 AND update_state = ANY($5::text[])`,
			workspaceID, parsed, UpdateStateIdle, now,
			[]string{UpdateStatePending, UpdateStateDownload}); err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "machine.update.cancel", TargetKind: "machine_update_operation", TargetID: parsed.String(),
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		return UpdateOperation{}, wrapAPIError(err, v1.ErrUnavailable)
	}
	return s.GetUpdateOperation(ctx, workspaceID, parsed.String())
}
