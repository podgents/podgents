package infra

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ClaimedStep is a single step handed to an executor machine.
type ClaimedStep struct {
	StepID         string         `json:"step_id"`
	OperationID    string         `json:"operation_id"`
	Kind           string         `json:"kind"`
	WorkspaceID    string         `json:"workspace_id"`
	ClusterID      string         `json:"cluster_id,omitempty"`
	EnvironmentID  string         `json:"environment_id,omitempty"`
	Name           string         `json:"name"`
	Seq            int            `json:"seq"`
	Attempt        int            `json:"attempt"`
	Params         map[string]any `json:"params"`
	LeaseExpiresAt time.Time      `json:"lease_expires_at"`
}

// ClaimStep lets an executor machine claim a pending step and expires stale leases for that machine.
func (s *Service) ClaimStep(ctx context.Context, workspaceID, machineID string) (*ClaimedStep, error) {
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	expiredOperations, err := sqlkit.QueryScalars[string](ctx, tx, `
		UPDATE infra_operation_steps SET state = 'blocked', lease_expires_at = NULL, updated_at = $3,
		       error = jsonb_build_object('code','lease_expired','message','执行租约到期，需确认后重试',
		                                  'stage', name, 'at', to_jsonb($3::timestamptz))
		WHERE workspace_id = $1 AND machine_id = $2 AND state = 'running'
		  AND lease_expires_at IS NOT NULL AND lease_expires_at < $3
		RETURNING operation_id`, workspaceID, machineID, now)
	if err != nil {
		return nil, errUnavailable("")
	}
	for _, operationID := range expiredOperations {
		if _, err := s.refreshOperation(ctx, tx, operationID); err != nil {
			return nil, errUnavailable("")
		}
		if err := s.appendLogTx(ctx, tx, operationID, "warn", "", "lease_expired", map[string]any{"machine_id": machineID}); err != nil {
			return nil, errUnavailable("")
		}
	}

	var step ClaimedStep
	var params []byte
	var clusterID, environmentID *string
	leaseUntil := now.Add(s.opts.StepLeaseTTL)
	err = tx.QueryRow(ctx, `
		WITH candidate AS (
			SELECT st.id
			FROM infra_operation_steps st
			JOIN infra_operations op ON op.id = st.operation_id
			WHERE st.workspace_id = $1 AND st.machine_id = $2 AND st.state = 'queued'
			  AND op.state IN ('queued', 'running')
			  AND NOT EXISTS (
				SELECT 1 FROM infra_operation_steps prev
				WHERE prev.operation_id = st.operation_id AND prev.seq < st.seq
				  AND prev.state NOT IN ('succeeded', 'skipped')
			  )
			ORDER BY op.created_at, st.seq
			LIMIT 1
			FOR UPDATE OF st SKIP LOCKED
		)
		UPDATE infra_operation_steps st
		SET state = 'running', started_at = coalesce(st.started_at, $3), lease_expires_at = $4,
		    updated_at = $3
		FROM candidate, infra_operations op
		WHERE st.id = candidate.id AND op.id = st.operation_id
		RETURNING st.id, st.operation_id, op.kind, st.name, st.seq, st.attempt, st.params,
		          op.cluster_id, op.environment_id, st.lease_expires_at`,
		workspaceID, machineID, now, leaseUntil).Scan(&step.StepID, &step.OperationID, &step.Kind,
		&step.Name, &step.Seq, &step.Attempt, &params, &clusterID, &environmentID, &step.LeaseExpiresAt)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			if len(expiredOperations) > 0 {
				if commitErr := tx.Commit(ctx); commitErr != nil {
					return nil, errUnavailable("")
				}
			}
			return nil, nil
		}
		return nil, errUnavailable("")
	}
	step.Params = unmarshalMap(params)
	if secretRef, ok := step.Params["join_token_secret_id"].(string); ok && secretRef != "" {
		token, err := s.openSecret(ctx, workspaceID, secretRef)
		if err != nil {
			step.Params["join_token_unavailable"] = true
		} else {
			step.Params["join_token"] = token
		}
		delete(step.Params, "join_token_secret_id")
	}
	step.WorkspaceID = workspaceID
	if clusterID != nil {
		step.ClusterID = *clusterID
	}
	if environmentID != nil {
		step.EnvironmentID = *environmentID
	}
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operations SET state = 'running', started_at = coalesce(started_at, $2), updated_at = $2
		WHERE id = $1 AND state = 'queued'`, step.OperationID, now); err != nil {
		return nil, errUnavailable("")
	}
	if err := s.appendLogTx(ctx, tx, step.OperationID, "info", step.Name, "step_claimed", map[string]any{
		"step": step.Name, "machine_id": machineID, "attempt": step.Attempt,
	}); err != nil {
		return nil, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, errUnavailable("")
	}
	return &step, nil
}

// ReapExpiredSteps transitions running steps whose leases have expired to blocked across all workspaces.
func (s *Service) ReapExpiredSteps(ctx context.Context) (int, error) {
	if s.pool == nil {
		return 0, nil
	}
	now := s.now()
	count, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (int, error) {
		type expiredItem struct {
			operationID string
			machineID   string
		}
		all, err := sqlkit.QueryAll(ctx, tx, `
			UPDATE infra_operation_steps SET state = 'blocked', lease_expires_at = NULL, updated_at = $1,
			       error = jsonb_build_object('code','lease_expired','message','执行租约到期，需确认后重试',
			                                  'stage', name, 'at', to_jsonb($1::timestamptz))
			WHERE state = 'running' AND lease_expires_at IS NOT NULL AND lease_expires_at < $1
			RETURNING operation_id, coalesce(machine_id::text, '')`,
			func(sc sqlkit.Scanner) (expiredItem, error) {
				var item expiredItem
				err := sc.Scan(&item.operationID, &item.machineID)
				return item, err
			}, now)
		if err != nil {
			return 0, errUnavailable("")
		}
		seen := make(map[string]bool, len(all))
		expired := make([]expiredItem, 0, len(all))
		for _, item := range all {
			if !seen[item.operationID] {
				seen[item.operationID] = true
				expired = append(expired, item)
			}
		}
		for _, item := range expired {
			if _, err := s.refreshOperation(ctx, tx, item.operationID); err != nil {
				return 0, errUnavailable("")
			}
			attrs := map[string]any{"source": "lease_reaper"}
			if item.machineID != "" {
				attrs["machine_id"] = item.machineID
			}
			if err := s.appendLogTx(ctx, tx, item.operationID, "warn", "", "lease_expired", attrs); err != nil {
				return 0, errUnavailable("")
			}
		}
		return len(expired), nil
	})
	if err != nil {
		return 0, mapTxError(err)
	}
	return count, nil
}

// StartOperationReaper periodically expires stale step leases so offline machines never leave operations stuck running.
func (s *Service) StartOperationReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reapCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			_, _ = s.ReapExpiredSteps(reapCtx)
			cancel()
		}
	}
}

// StepProgress is a stage log reported by an executor machine.
type StepProgress struct {
	Stage      string         `json:"stage"`
	Message    string         `json:"message"`
	Level      string         `json:"level"`
	Attributes map[string]any `json:"attributes"`
}

// ReportStepProgress appends a stage log and extends the step lease without changing step state.
func (s *Service) ReportStepProgress(ctx context.Context, workspaceID, machineID, stepID string, in StepProgress) error {
	if strings.TrimSpace(in.Message) == "" {
		return errInvalid("message", "required")
	}
	return mapTxError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var operationID, stepName, stepState, ownerMachine string
		err := tx.QueryRow(ctx, `
			SELECT operation_id, name, state, coalesce(machine_id::text, '')
			FROM infra_operation_steps
			WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, stepID).Scan(&operationID, &stepName, &stepState, &ownerMachine)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound()
			}
			return errUnavailable("")
		}
		if ownerMachine != machineID {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "step_not_owned_by_machine"})
		}
		if stepState != "running" {
			return errConflict("step_not_running", map[string]any{"state": stepState})
		}
		now := s.now()
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operation_steps SET lease_expires_at = $3, updated_at = $4
			WHERE workspace_id = $1 AND id = $2`, workspaceID, stepID, now.Add(s.opts.StepLeaseTTL), now); err != nil {
			return errUnavailable("")
		}
		stage := strings.TrimSpace(in.Stage)
		if stage == "" {
			stage = stepName
		}
		if err := s.appendLogTx(ctx, tx, operationID, in.Level, stage, in.Message, in.Attributes); err != nil {
			return errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operations SET stage = $2, updated_at = $3 WHERE id = $1`, operationID, stage, now); err != nil {
			return errUnavailable("")
		}
		return nil
	}))
}
