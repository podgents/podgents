package infra

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// StepResult is the final step result submitted by an executor machine.
type StepResult struct {
	State   string            `json:"state"`
	Detail  string            `json:"detail"`
	Error   *FailureInput     `json:"error"`
	Result  map[string]any    `json:"result"`
	Secrets map[string]string `json:"secrets"`
}

// FailureInput is failure information reported by the executor.
type FailureInput struct {
	Stage   string `json:"stage"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ReportStepResult submits a step result. Repeating a terminal result returns the existing operation snapshot.
func (s *Service) ReportStepResult(ctx context.Context, workspaceID, machineID, stepID string, in StepResult) (Operation, error) {
	if in.State != "succeeded" && in.State != "failed" && in.State != "blocked" {
		return Operation{}, errInvalid("state", "must_be_succeeded_failed_or_blocked")
	}
	if len(in.Secrets) > 0 && s.vault == nil {
		return Operation{}, errSecretUnavailable()
	}
	type reportOutcome struct {
		operationID string
		settled     bool
	}
	outcome, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (reportOutcome, error) {
		var operationID, stepName, stepState, opState, ownerMachine string
		var clusterID, nodeID *string
		err := tx.QueryRow(ctx, `
			SELECT st.operation_id, st.name, st.state, op.state, coalesce(st.machine_id::text, ''), op.cluster_id, op.node_id
			FROM infra_operation_steps st JOIN infra_operations op ON op.id = st.operation_id
			WHERE st.workspace_id = $1 AND st.id = $2 FOR UPDATE OF st`, workspaceID, stepID,
		).Scan(&operationID, &stepName, &stepState, &opState, &ownerMachine, &clusterID, &nodeID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return reportOutcome{}, errNotFound()
			}
			return reportOutcome{}, errUnavailable("")
		}
		if ownerMachine != machineID {
			return reportOutcome{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "step_not_owned_by_machine"})
		}
		if opState == string(v1.InfraOpCancelled) ||
			stepState == "succeeded" || stepState == "failed" || stepState == "blocked" || stepState == "skipped" {
			return reportOutcome{operationID: operationID, settled: true}, nil
		}
		if stepState != "running" {
			return reportOutcome{}, errConflict("step_not_running", map[string]any{"state": stepState})
		}

		now := s.now()
		var failure *Failure
		if in.State != "succeeded" {
			failure = &Failure{Stage: stepName, Code: "step_failed", Message: in.Detail, At: now}
			if in.Error != nil {
				if in.Error.Stage != "" {
					failure.Stage = in.Error.Stage
				}
				if in.Error.Code != "" {
					failure.Code = in.Error.Code
				}
				if in.Error.Message != "" {
					failure.Message = in.Error.Message
				}
			}
			if failure.Code == "step_failed" && in.State == "blocked" {
				failure.Code = "step_blocked"
			}
		}
		result := make(map[string]any, len(in.Result))
		for key, value := range in.Result {
			result[key] = value
		}
		for key, value := range in.Secrets {
			if strings.TrimSpace(value) == "" {
				continue
			}
			secretID, err := s.storeSecretTx(ctx, tx, workspaceID, "infra."+stepName, key, value)
			if err != nil {
				return reportOutcome{}, err
			}
			result[key+"_secret_id"] = secretID
			result[key+"_configured"] = true
			if (stepName == "init_cluster" || stepName == "apply_control_plane_rbac") && key == "kube_token" {
				if exp := parseJWTCredentialExpiry(value); exp != nil {
					result["kube_token_expires_at"] = exp.Format(time.RFC3339)
				}
			}
		}
		if err := s.finishStepTx(ctx, tx, workspaceID, operationID, stepID, stepName, in.State, result, failure, in.Detail); err != nil {
			return reportOutcome{}, err
		}
		return reportOutcome{operationID: operationID}, nil
	})
	if err != nil {
		return Operation{}, mapTxError(err)
	}
	if !outcome.settled {
		if err := s.runClusterControlPlaneSteps(ctx, workspaceID, outcome.operationID); err != nil {
			return Operation{}, err
		}
	}
	return s.GetOperation(ctx, workspaceID, outcome.operationID)
}

// finishStepTx persists a step's terminal state and advances the operation state and side effects.
func (s *Service) finishStepTx(ctx context.Context, tx pgx.Tx, workspaceID, operationID, stepID, stepName,
	state string, result map[string]any, failure *Failure, detail string) error {
	now := s.now()
	var failurePayload []byte
	if failure != nil {
		failurePayload = marshaled(failure)
	}
	if result == nil {
		result = map[string]any{}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operation_steps
		SET state = $3, result = $4, error = $5, finished_at = $6, lease_expires_at = NULL, updated_at = $6
		WHERE workspace_id = $1 AND id = $2`, workspaceID, stepID, state, marshaled(result), nullableJSON(failurePayload), now); err != nil {
		return errUnavailable("")
	}
	attributes := map[string]any{"result": sanitizeResult(result)}
	if detail != "" {
		attributes["detail"] = detail
	}
	if err := s.appendLogTx(ctx, tx, operationID, levelFor(state), stepName, "step_"+state, attributes); err != nil {
		return errUnavailable("")
	}
	if state == "succeeded" {
		if err := s.propagateSecrets(ctx, tx, operationID, stepName, result); err != nil {
			return err
		}
		if err := s.applyStepExtras(ctx, tx, workspaceID, operationID, stepID, stepName, result); err != nil {
			return err
		}
	}
	operationState, err := s.refreshOperation(ctx, tx, operationID)
	if err != nil {
		return errUnavailable("")
	}
	if v1.IsTerminalInfraOperation(operationState) || operationState == v1.InfraOpBlocked ||
		operationState == v1.InfraOpFailed {
		if err := s.applyOperationOutcome(ctx, tx, workspaceID, operationID, operationState); err != nil {
			return err
		}
	}
	return nil
}

// beginControlPlaneStep claims the operation's next control-plane step and marks it running.
func (s *Service) beginControlPlaneStep(ctx context.Context, workspaceID, operationID string) (*OperationStep, error) {
	now := s.now()
	var step OperationStep
	var params []byte
	err := s.pool.QueryRow(ctx, `
		WITH candidate AS (
			SELECT id FROM infra_operation_steps
			WHERE workspace_id = $1 AND operation_id = $2 AND machine_id IS NULL AND state = 'queued'
			  AND NOT EXISTS (
				SELECT 1 FROM infra_operation_steps prev
				WHERE prev.operation_id = $2 AND prev.seq < infra_operation_steps.seq
				  AND prev.state NOT IN ('succeeded', 'skipped')
			  )
			ORDER BY seq LIMIT 1
		)
		UPDATE infra_operation_steps SET state = 'running', started_at = coalesce(started_at, $3),
		       updated_at = $3
		FROM candidate WHERE infra_operation_steps.id = candidate.id
		RETURNING infra_operation_steps.id, name, seq, params, attempt`, workspaceID, operationID, now).
		Scan(&step.ID, &step.Name, &step.Seq, &params, &step.Attempt)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return nil, nil
		}
		return nil, errUnavailable("")
	}
	step.Params = unmarshalMap(params)
	if _, err := s.pool.Exec(ctx, `
		UPDATE infra_operations SET state = 'running', started_at = coalesce(started_at, $2), updated_at = $2
		WHERE workspace_id = $1 AND id = $3 AND state IN ('queued', 'running')`, workspaceID, now, operationID); err != nil {
		return nil, errUnavailable("")
	}
	if err := s.AppendOperationLog(ctx, workspaceID, operationID, "info", step.Name, "step_claimed", map[string]any{
		"step": step.Name, "executor": "control_plane", "attempt": step.Attempt,
	}); err != nil {
		return nil, err
	}
	return &step, nil
}

// completeControlPlaneStep writes a control-plane step result and advances operation state.
func (s *Service) completeControlPlaneStep(ctx context.Context, workspaceID, operationID, stepID, stepName,
	state string, result map[string]any, failure *Failure) error {
	detail := ""
	if failure != nil {
		detail = failure.Message
	}
	return mapTxError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		return s.finishStepTx(ctx, tx, workspaceID, operationID, stepID, stepName, state, result, failure, detail)
	}))
}

// propagateSecrets copies secret references and connection info from upstream steps into queued join_node steps.
func (s *Service) propagateSecrets(ctx context.Context, tx pgx.Tx, operationID, stepName string, result map[string]any) error {
	patch := map[string]any{}
	if secretID, ok := result["join_token_secret_id"].(string); ok && secretID != "" {
		patch["join_token_secret_id"] = secretID
	}
	if apiServer, ok := result["api_server"].(string); ok && strings.TrimSpace(apiServer) != "" {
		patch["api_server"] = apiServer
	}
	if caPEM, ok := result["ca_cert_pem"].(string); ok && strings.TrimSpace(caPEM) != "" {
		patch["ca_cert_pem"] = caPEM
	}
	if len(patch) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operation_steps
		SET params = params || $2::jsonb, updated_at = $3
		WHERE operation_id = $1 AND name IN ('join_node') AND state = 'queued'`,
		operationID, string(marshaled(patch)), s.now()); err != nil {
		return errUnavailable("")
	}
	return nil
}

func scanOperationStep(sc sqlkit.Scanner) (OperationStep, error) {
	var step OperationStep
	var params, result, failure []byte
	var machineID *string
	var lease, started, finished *time.Time
	if err := sc.Scan(&step.ID, &step.Name, &step.Seq, &machineID, &step.State,
		&params, &result, &failure, &step.Attempt, &lease, &started, &finished); err != nil {
		return OperationStep{}, err
	}
	step.MachineID = machineID
	step.Params = redactSecretRefs(unmarshalMap(params))
	step.Result = redactSecretRefs(unmarshalMap(result))
	step.LeaseExpiresAt = utcPointer(lease)
	step.StartedAt = utcPointer(started)
	step.FinishedAt = utcPointer(finished)
	if len(failure) > 0 {
		var value Failure
		if err := unmarshalFailure(failure, &value); err == nil {
			step.Error = &value
		}
	}
	return step, nil
}

func (s *Service) operationSteps(ctx context.Context, operationID string) ([]OperationStep, error) {
	steps, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id, name, seq, machine_id, state, params, result, error, attempt,
		       lease_expires_at, started_at, finished_at
		FROM infra_operation_steps WHERE operation_id = $1 ORDER BY seq`,
		scanOperationStep, operationID)
	if err != nil {
		return nil, errUnavailable("")
	}
	return steps, nil
}

func (s *Service) operationLogs(ctx context.Context, operationID string, limit int) ([]OperationLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	logs, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT seq, at, level, coalesce(stage, ''), message, attributes
		FROM infra_operation_logs WHERE operation_id = $1 ORDER BY seq DESC LIMIT $2`,
		func(sc sqlkit.Scanner) (OperationLog, error) {
			var item OperationLog
			var attributes []byte
			if err := sc.Scan(&item.Seq, &item.At, &item.Level, &item.Stage, &item.Message, &attributes); err != nil {
				return OperationLog{}, err
			}
			item.At = item.At.UTC()
			item.Attributes = unmarshalMap(attributes)
			return item, nil
		}, operationID, limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	for left, right := 0, len(logs)-1; left < right; left, right = left+1, right-1 {
		logs[left], logs[right] = logs[right], logs[left]
	}
	return logs, nil
}

func levelFor(state string) string {
	switch state {
	case "failed":
		return "error"
	case "blocked":
		return "warn"
	default:
		return "info"
	}
}

// redactSecretRefs strips internal secret references from outward-facing params/results.
func redactSecretRefs(value map[string]any) map[string]any {
	out := make(map[string]any, len(value))
	for key, item := range value {
		if strings.HasSuffix(key, "_secret_id") {
			continue
		}
		out[key] = item
	}
	return out
}

func sanitizeResult(result map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range result {
		if strings.Contains(key, "token") || strings.Contains(key, "secret") || strings.Contains(key, "password") {
			continue
		}
		out[key] = value
	}
	return out
}

func nullableJSON(payload []byte) any {
	if len(payload) == 0 {
		return nil
	}
	return payload
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func utcPointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	utc := value.UTC()
	return &utc
}
