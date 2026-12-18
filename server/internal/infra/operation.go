package infra

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// listWindowMax is a technical upper bound for one list query, not a product row limit.
const listWindowMax = 10000

// Operation is an external infrastructure action (adopt, create, release, destroy, node operations).
type Operation struct {
	ID            string          `json:"id"`
	Kind          string          `json:"kind"`
	State         string          `json:"state"`
	ClusterID     *string         `json:"cluster_id,omitempty"`
	NodeID        *string         `json:"node_id,omitempty"`
	EnvironmentID *string         `json:"environment_id,omitempty"`
	Target        map[string]any  `json:"target"`
	Plan          map[string]any  `json:"plan"`
	Result        map[string]any  `json:"result"`
	Error         *Failure        `json:"error,omitempty"`
	Stage         string          `json:"stage,omitempty"`
	Progress      int             `json:"progress"`
	Attempt       int             `json:"attempt"`
	Steps         []OperationStep `json:"steps,omitempty"`
	Logs          []OperationLog  `json:"logs,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	StartedAt     *time.Time      `json:"started_at,omitempty"`
	FinishedAt    *time.Time      `json:"finished_at,omitempty"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

// OperationStep is an independently executable step; an empty machine_id means the control plane runs it.
type OperationStep struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Seq            int            `json:"seq"`
	MachineID      *string        `json:"machine_id,omitempty"`
	State          string         `json:"state"`
	Params         map[string]any `json:"params,omitempty"`
	Result         map[string]any `json:"result,omitempty"`
	Error          *Failure       `json:"error,omitempty"`
	Attempt        int            `json:"attempt"`
	LeaseExpiresAt *time.Time     `json:"lease_expires_at,omitempty"`
	StartedAt      *time.Time     `json:"started_at,omitempty"`
	FinishedAt     *time.Time     `json:"finished_at,omitempty"`
}

// OperationLog is a stage log containing only display-safe information.
type OperationLog struct {
	Seq        int64          `json:"seq"`
	At         time.Time      `json:"at"`
	Level      string         `json:"level"`
	Stage      string         `json:"stage,omitempty"`
	Message    string         `json:"message"`
	Attributes map[string]any `json:"attributes,omitempty"`
}

type stepSpec struct {
	Name      string
	MachineID string
	Params    map[string]any
}

type operationSpec struct {
	Kind          string
	State         v1.InfraOperationState
	ClusterID     string
	NodeID        string
	EnvironmentID string
	IngressID     string
	Target        map[string]any
	Plan          map[string]any
	Steps         []stepSpec
}

// createOperation writes the operation, batched steps, and initial log entry in one transaction.
func (s *Service) createOperation(ctx context.Context, tx pgx.Tx, workspaceID, actorID string, spec operationSpec, meta RequestMeta) (string, error) {
	if spec.State == "" {
		spec.State = v1.InfraOpQueued
	}
	operationID, err := sqlkit.QueryScalar[string](ctx, tx, `
		INSERT INTO infra_operations (
			workspace_id, kind, state, cluster_id, node_id, environment_id, ingress_id, target, plan,
			created_by, started_at, updated_at
		) VALUES ($1,$2,$3,NULLIF($4,'')::uuid,NULLIF($5,'')::uuid,NULLIF($6,'')::uuid,NULLIF($7,'')::uuid,$8,$9,$10,$11,$11)
		RETURNING id`,
		workspaceID, spec.Kind, string(spec.State), spec.ClusterID, spec.NodeID, spec.EnvironmentID,
		spec.IngressID, marshaled(spec.Target), marshaled(spec.Plan), actorID, s.now())
	if err != nil {
		return "", errUnavailable("")
	}
	var batch pgx.Batch
	for index, step := range spec.Steps {
		batch.Queue(`
			INSERT INTO infra_operation_steps (workspace_id, operation_id, name, seq, machine_id, params)
			VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,$6)`,
			workspaceID, operationID, step.Name, index+1, step.MachineID, marshaled(step.Params))
	}
	if err := sqlkit.ExecBatch(ctx, tx, &batch); err != nil {
		return "", errUnavailable("")
	}
	if err := s.appendLogTx(ctx, tx, operationID, "info", "", "operation_created", map[string]any{
		"kind": spec.Kind, "steps": len(spec.Steps),
	}); err != nil {
		return "", err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra." + spec.Kind, TargetKind: "infra_operation", TargetID: operationID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"kind": spec.Kind, "target": spec.Target, "cluster_id": spec.ClusterID},
	}); err != nil {
		return "", errUnavailable("")
	}
	return operationID, nil
}

// appendLogTx appends a stage log within a transaction, locking the operation row so seq stays monotonic.
func (s *Service) appendLogTx(ctx context.Context, tx pgx.Tx, operationID, level, stage, message string, attributes map[string]any) error {
	if level != "info" && level != "warn" && level != "error" {
		level = "info"
	}
	if len(message) > 2000 {
		message = message[:2000]
	}
	if _, err := sqlkit.QueryScalar[string](ctx, tx, `SELECT id FROM infra_operations WHERE id = $1 FOR UPDATE`, operationID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO infra_operation_logs (operation_id, seq, at, level, stage, message, attributes)
		SELECT $1, coalesce(max(seq), 0) + 1, $2, $3, NULLIF($4,''), $5, $6
		FROM infra_operation_logs WHERE operation_id = $1`,
		operationID, s.now(), level, stage, message, marshaled(attributes))
	return err
}

// AppendOperationLog lets control-plane synchronous steps record stage logs.
func (s *Service) AppendOperationLog(ctx context.Context, workspaceID, operationID, level, stage, message string, attributes map[string]any) error {
	return mapTxError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		owner, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT workspace_id FROM infra_operations WHERE id = $1 FOR UPDATE`, operationID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound()
			}
			return errUnavailable("")
		}
		if owner != workspaceID {
			return errNotFound()
		}
		if err := s.appendLogTx(ctx, tx, operationID, level, stage, message, attributes); err != nil {
			return errUnavailable("")
		}
		return nil
	}))
}

// refreshOperation derives operation state and progress from step states.
func (s *Service) refreshOperation(ctx context.Context, tx pgx.Tx, operationID string) (v1.InfraOperationState, error) {
	counts, err := sqlkit.QueryMap(ctx, tx, `
		SELECT state, count(*)::int FROM infra_operation_steps
		WHERE operation_id = $1 GROUP BY state`,
		func(sc sqlkit.Scanner) (string, int, error) {
			var state string
			var count int
			err := sc.Scan(&state, &count)
			return state, count, err
		}, operationID)
	if err != nil {
		return "", err
	}
	total := 0
	for _, count := range counts {
		total += count
	}
	var current string
	var currentError []byte
	if err := tx.QueryRow(ctx, `
		SELECT state, error FROM infra_operations WHERE id = $1 FOR UPDATE`, operationID).Scan(&current, &currentError); err != nil {
		return "", err
	}
	next := v1.InfraOperationState(current)
	switch {
	case counts["failed"] > 0:
		next = v1.InfraOpFailed
	case counts["blocked"] > 0:
		next = v1.InfraOpBlocked
	case total > 0 && counts["succeeded"]+counts["skipped"] == total:
		next = v1.InfraOpSucceeded
	case counts["running"] > 0:
		next = v1.InfraOpRunning
	case counts["queued"] > 0 && v1.InfraOperationState(current) != v1.InfraOpQueued:
		next = v1.InfraOpRunning
	}
	progress := 0
	if total > 0 {
		progress = (counts["succeeded"] + counts["skipped"]) * 100 / total
	}
	now := s.now()
	finished := any(nil)
	if v1.IsTerminalInfraOperation(next) {
		finished = now
	}
	stage, _ := sqlkit.QueryScalar[string](ctx, tx, `
		SELECT coalesce(name, '') FROM infra_operation_steps
		WHERE operation_id = $1 AND state IN ('running', 'queued') ORDER BY seq LIMIT 1`, operationID)
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operations SET state = $2, progress = $3, finished_at = $4,
		       stage = NULLIF($5,''), updated_at = $6, version = version + 1
		WHERE id = $1`, operationID, string(next), progress, finished, stage, now); err != nil {
		return "", err
	}
	return next, nil
}

// operationFailure returns the first failure from the steps or the operation.
func (s *Service) operationFailure(ctx context.Context, db querier, operationID string) *Failure {
	if payload, err := sqlkit.QueryScalar[[]byte](ctx, db, `
		SELECT error FROM infra_operation_steps
		WHERE operation_id = $1 AND state = 'failed' AND error IS NOT NULL
		ORDER BY seq LIMIT 1`, operationID); err == nil && len(payload) > 0 {
		var failure Failure
		if err := unmarshalFailure(payload, &failure); err == nil {
			return &failure
		}
	}
	if payload, err := sqlkit.QueryScalar[[]byte](ctx, db, `SELECT error FROM infra_operations WHERE id = $1`, operationID); err == nil && len(payload) > 0 {
		var failure Failure
		if err := unmarshalFailure(payload, &failure); err == nil {
			return &failure
		}
	}
	return nil
}

func unmarshalFailure(payload []byte, out *Failure) error {
	return json.Unmarshal(payload, out)
}

const operationSelectColumns = `
	SELECT id, kind, state, cluster_id, node_id, environment_id, target, plan, result,
	       error, stage, progress, attempt, created_at, started_at, finished_at, updated_at
	FROM infra_operations`

func scanOperation(sc sqlkit.Scanner) (Operation, error) {
	var operation Operation
	var target, plan, result, failure []byte
	var clusterID, nodeID, environmentID, stage *string
	var startedAt, finishedAt *time.Time
	if err := sc.Scan(&operation.ID, &operation.Kind, &operation.State,
		&clusterID, &nodeID, &environmentID, &target, &plan, &result, &failure, &stage,
		&operation.Progress, &operation.Attempt, &operation.CreatedAt, &startedAt, &finishedAt, &operation.UpdatedAt); err != nil {
		return Operation{}, err
	}
	operation.ClusterID = clusterID
	operation.NodeID = nodeID
	operation.EnvironmentID = environmentID
	operation.Target = unmarshalMap(target)
	operation.Plan = unmarshalMap(plan)
	operation.Result = unmarshalMap(result)
	operation.Stage = deref(stage)
	operation.StartedAt = utcPointer(startedAt)
	operation.FinishedAt = utcPointer(finishedAt)
	operation.CreatedAt = operation.CreatedAt.UTC()
	operation.UpdatedAt = operation.UpdatedAt.UTC()
	if len(failure) > 0 {
		var value Failure
		if err := unmarshalFailure(failure, &value); err == nil {
			operation.Error = &value
		}
	}
	return operation, nil
}

// GetOperation returns operation details, including steps and logs.
func (s *Service) GetOperation(ctx context.Context, workspaceID, operationID string) (Operation, error) {
	if !isUUID(operationID) {
		return Operation{}, errInvalid("operation_id", "")
	}
	operation, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, errNotFound(), operationSelectColumns+`
		WHERE workspace_id = $1 AND id = $2`, scanOperation, workspaceID, operationID)
	if err != nil {
		return Operation{}, mapTxError(err)
	}
	steps, err := s.operationSteps(ctx, operationID)
	if err != nil {
		return Operation{}, err
	}
	operation.Steps = steps
	logs, err := s.operationLogs(ctx, operationID, 200)
	if err != nil {
		return Operation{}, err
	}
	operation.Logs = logs
	return operation, nil
}

// ListOperations returns operations in the workspace with batched step loading (no N+1).
func (s *Service) ListOperations(ctx context.Context, workspaceID, clusterID string, limit int) ([]Operation, error) {
	limit = sqlkit.ClampLimit(limit, 50, listWindowMax)
	out, err := sqlkit.QueryAll(ctx, s.pool, operationSelectColumns+`
		WHERE workspace_id = $1 AND ($2 = '' OR cluster_id = NULLIF($2,'')::uuid)
		ORDER BY created_at DESC LIMIT $3`, scanOperation, workspaceID, clusterID, limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	if len(out) == 0 {
		return out, nil
	}
	ids := make([]string, len(out))
	for i := range out {
		ids[i] = out[i].ID
	}
	stepsByOp, err := sqlkit.QueryGrouped(ctx, s.pool, `
		SELECT operation_id::text, id, name, seq, machine_id, state, params, result, error, attempt,
		       lease_expires_at, started_at, finished_at
		FROM infra_operation_steps
		WHERE operation_id = ANY($1::uuid[])
		ORDER BY seq`,
		func(sc sqlkit.Scanner) (string, OperationStep, error) {
			var opID string
			var step OperationStep
			var params, result, failure []byte
			var machineID *string
			var lease, started, finished *time.Time
			if err := sc.Scan(&opID, &step.ID, &step.Name, &step.Seq, &machineID, &step.State,
				&params, &result, &failure, &step.Attempt, &lease, &started, &finished); err != nil {
				return "", OperationStep{}, err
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
			return opID, step, nil
		}, ids)
	if err != nil {
		return nil, errUnavailable("")
	}
	for i := range out {
		steps := stepsByOp[out[i].ID]
		if steps == nil {
			steps = []OperationStep{}
		}
		out[i].Steps = steps
	}
	return out, nil
}
