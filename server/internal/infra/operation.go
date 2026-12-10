package infra

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// listWindowMax is a technical upper bound for one list query, not a product row limit.
const listWindowMax = 10000

// Operation is an external infrastructure action (adopt, create, release, destroy, node operations).
// Results are stored as steps, logs, and final state; failures keep the failing stage and retries only rerun unsuccessful steps.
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

// OperationStep is an independently executable step; an empty machine_id means the control plane runs it synchronously.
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

// OperationLog is a stage log. Logs keep only safe-to-display information, never secrets.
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

// createOperation writes the operation, steps, and first log entry in one transaction.
func (s *Service) createOperation(ctx context.Context, tx pgx.Tx, workspaceID, actorID string, spec operationSpec, meta RequestMeta) (string, error) {
	if spec.State == "" {
		spec.State = v1.InfraOpQueued
	}
	var operationID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO infra_operations (
			workspace_id, kind, state, cluster_id, node_id, environment_id, ingress_id, target, plan,
			created_by, started_at, updated_at
		) VALUES ($1,$2,$3,NULLIF($4,'')::uuid,NULLIF($5,'')::uuid,NULLIF($6,'')::uuid,NULLIF($7,'')::uuid,$8,$9,$10,$11,$11)
		RETURNING id`,
		workspaceID, spec.Kind, string(spec.State), spec.ClusterID, spec.NodeID, spec.EnvironmentID,
		spec.IngressID, marshaled(spec.Target), marshaled(spec.Plan), actorID, s.now()).Scan(&operationID); err != nil {
		return "", errUnavailable("")
	}
	for index, step := range spec.Steps {
		if _, err := tx.Exec(ctx, `
			INSERT INTO infra_operation_steps (workspace_id, operation_id, name, seq, machine_id, params)
			VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,$6)`,
			workspaceID, operationID, step.Name, index+1, step.MachineID, marshaled(step.Params)); err != nil {
			return "", errUnavailable("")
		}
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

// appendLogTx appends a stage log within a transaction; it locks the operation row first so seq stays monotonic per operation.
func (s *Service) appendLogTx(ctx context.Context, tx pgx.Tx, operationID, level, stage, message string, attributes map[string]any) error {
	if level != "info" && level != "warn" && level != "error" {
		level = "info"
	}
	if len(message) > 2000 {
		message = message[:2000]
	}
	var ignored string
	if err := tx.QueryRow(ctx, `SELECT id FROM infra_operations WHERE id = $1 FOR UPDATE`, operationID).Scan(&ignored); err != nil {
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var owner string
	if err := tx.QueryRow(ctx, `
		SELECT workspace_id FROM infra_operations WHERE id = $1 FOR UPDATE`, operationID).Scan(&owner); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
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
	if err := tx.Commit(ctx); err != nil {
		return errUnavailable("")
	}
	return nil
}

// refreshOperation derives operation state and progress from step states.
func (s *Service) refreshOperation(ctx context.Context, tx pgx.Tx, operationID string) (v1.InfraOperationState, error) {
	rows, err := tx.Query(ctx, `
		SELECT state, count(*) FROM infra_operation_steps
		WHERE operation_id = $1 GROUP BY state`, operationID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	counts := map[string]int{}
	total := 0
	for rows.Next() {
		var state string
		var count int
		if err := rows.Scan(&state, &count); err != nil {
			return "", err
		}
		counts[state] = count
		total += count
	}
	if err := rows.Err(); err != nil {
		return "", err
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
	var stage string
	_ = tx.QueryRow(ctx, `
		SELECT coalesce(name, '') FROM infra_operation_steps
		WHERE operation_id = $1 AND state IN ('running', 'queued') ORDER BY seq LIMIT 1`, operationID).Scan(&stage)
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
	var payload []byte
	if err := db.QueryRow(ctx, `
		SELECT error FROM infra_operation_steps
		WHERE operation_id = $1 AND state = 'failed' AND error IS NOT NULL
		ORDER BY seq LIMIT 1`, operationID).Scan(&payload); err == nil && len(payload) > 0 {
		var failure Failure
		if err := unmarshalFailure(payload, &failure); err == nil {
			return &failure
		}
	}
	if err := db.QueryRow(ctx, `SELECT error FROM infra_operations WHERE id = $1`, operationID).Scan(&payload); err == nil && len(payload) > 0 {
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

// GetOperation returns operation details, including steps and logs.
func (s *Service) GetOperation(ctx context.Context, workspaceID, operationID string) (Operation, error) {
	if !isUUID(operationID) {
		return Operation{}, errInvalid("operation_id", "")
	}
	var operation Operation
	var target, plan, result, failure []byte
	var clusterID, nodeID, environmentID *string
	var stage *string
	var startedAt, finishedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT id, kind, state, cluster_id, node_id, environment_id, target, plan, result,
		       error, stage, progress, attempt, created_at, started_at, finished_at, updated_at
		FROM infra_operations WHERE workspace_id = $1 AND id = $2`,
		workspaceID, operationID).Scan(&operation.ID, &operation.Kind, &operation.State,
		&clusterID, &nodeID, &environmentID, &target, &plan, &result, &failure, &stage,
		&operation.Progress, &operation.Attempt, &operation.CreatedAt, &startedAt, &finishedAt, &operation.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Operation{}, errNotFound()
		}
		return Operation{}, errUnavailable("")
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

func (s *Service) operationSteps(ctx context.Context, operationID string) ([]OperationStep, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, seq, machine_id, state, params, result, error, attempt,
		       lease_expires_at, started_at, finished_at
		FROM infra_operation_steps WHERE operation_id = $1 ORDER BY seq`, operationID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	steps := make([]OperationStep, 0)
	for rows.Next() {
		var step OperationStep
		var params, result, failure []byte
		var machineID *string
		var lease, started, finished *time.Time
		if err := rows.Scan(&step.ID, &step.Name, &step.Seq, &machineID, &step.State,
			&params, &result, &failure, &step.Attempt, &lease, &started, &finished); err != nil {
			return nil, errUnavailable("")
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
		steps = append(steps, step)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return steps, nil
}

func (s *Service) operationLogs(ctx context.Context, operationID string, limit int) ([]OperationLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
		SELECT seq, at, level, coalesce(stage, ''), message, attributes
		FROM infra_operation_logs WHERE operation_id = $1 ORDER BY seq DESC LIMIT $2`,
		operationID, limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	logs := make([]OperationLog, 0)
	for rows.Next() {
		var item OperationLog
		var attributes []byte
		if err := rows.Scan(&item.Seq, &item.At, &item.Level, &item.Stage, &item.Message, &attributes); err != nil {
			return nil, errUnavailable("")
		}
		item.At = item.At.UTC()
		item.Attributes = unmarshalMap(attributes)
		logs = append(logs, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	// Return in ascending time order so the UI can show stages chronologically.
	for left, right := 0, len(logs)-1; left < right; left, right = left+1, right-1 {
		logs[left], logs[right] = logs[right], logs[left]
	}
	return logs, nil
}

// ListOperations returns operations in the workspace, optionally filtered by cluster.
func (s *Service) ListOperations(ctx context.Context, workspaceID, clusterID string, limit int) ([]Operation, error) {
	// Pagination window: callers may request offset+limit+1 rows to detect whether more
	// exist, so keep only a technical cap against unbounded memory instead of clamping to the default 50.
	if limit <= 0 {
		limit = 50
	}
	if limit > listWindowMax {
		limit = listWindowMax
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id FROM infra_operations
		WHERE workspace_id = $1 AND ($2 = '' OR cluster_id = NULLIF($2,'')::uuid)
		ORDER BY created_at DESC LIMIT $3`, workspaceID, clusterID, limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, errUnavailable("")
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	out := make([]Operation, 0, len(ids))
	for _, id := range ids {
		operation, err := s.GetOperation(ctx, workspaceID, id)
		if err != nil {
			return nil, err
		}
		operation.Logs = nil
		out = append(out, operation)
	}
	return out, nil
}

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

// ClaimStep lets an executor machine claim a pending step.
//
// Steps with an expired lease are not rerun automatically: repeating install actions can
// damage already-installed components, so they become blocked and require manual confirmation to retry.
func (s *Service) ClaimStep(ctx context.Context, workspaceID, machineID string) (*ClaimedStep, error) {
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	expired, err := tx.Query(ctx, `
		UPDATE infra_operation_steps SET state = 'blocked', lease_expires_at = NULL, updated_at = $3,
		       error = jsonb_build_object('code','lease_expired','message','执行租约到期，需确认后重试',
		                                  'stage', name, 'at', to_jsonb($3::timestamptz))
		WHERE workspace_id = $1 AND machine_id = $2 AND state = 'running'
		  AND lease_expires_at IS NOT NULL AND lease_expires_at < $3
		RETURNING operation_id`, workspaceID, machineID, now)
	if err != nil {
		return nil, errUnavailable("")
	}
	expiredOperations := make([]string, 0)
	for expired.Next() {
		var operationID string
		if err := expired.Scan(&operationID); err != nil {
			expired.Close()
			return nil, errUnavailable("")
		}
		expiredOperations = append(expiredOperations, operationID)
	}
	expired.Close()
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
			  -- Steps run in order: a later step cannot start until earlier steps succeed,
			  -- otherwise ingress installs or cluster checks run before a node has joined.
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
		if errors.Is(err, pgx.ErrNoRows) {
			// Commit lease-expiration updates even when no queued step is available to claim.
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
	// Write-only values such as join tokens are injected on claim for their purpose; secret references are not sent.
	if secretRef, ok := step.Params["join_token_secret_id"].(string); ok && secretRef != "" {
		token, err := s.openSecret(ctx, workspaceID, secretRef)
		if err != nil {
			// Token was purged or cannot be decrypted: tell the executor explicitly instead of joining with an empty token.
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		UPDATE infra_operation_steps SET state = 'blocked', lease_expires_at = NULL, updated_at = $1,
		       error = jsonb_build_object('code','lease_expired','message','执行租约到期，需确认后重试',
		                                  'stage', name, 'at', to_jsonb($1::timestamptz))
		WHERE state = 'running' AND lease_expires_at IS NOT NULL AND lease_expires_at < $1
		RETURNING operation_id, coalesce(machine_id::text, '')`, now)
	if err != nil {
		return 0, errUnavailable("")
	}
	type expiredItem struct {
		operationID string
		machineID   string
	}
	expired := make([]expiredItem, 0)
	seen := map[string]bool{}
	for rows.Next() {
		var item expiredItem
		if err := rows.Scan(&item.operationID, &item.machineID); err != nil {
			rows.Close()
			return 0, errUnavailable("")
		}
		if !seen[item.operationID] {
			seen[item.operationID] = true
			expired = append(expired, item)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, errUnavailable("")
	}
	if len(expired) == 0 {
		return 0, nil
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
	if err := tx.Commit(ctx); err != nil {
		return 0, errUnavailable("")
	}
	return len(expired), nil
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

// ReportStepProgress appends a stage log and updates the current stage without changing step state.
func (s *Service) ReportStepProgress(ctx context.Context, workspaceID, machineID, stepID string, in StepProgress) error {
	if strings.TrimSpace(in.Message) == "" {
		return errInvalid("message", "required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var operationID, stepName, stepState, ownerMachine string
	err = tx.QueryRow(ctx, `
		SELECT operation_id, name, state, coalesce(machine_id::text, '')
		FROM infra_operation_steps
		WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, stepID).Scan(&operationID, &stepName, &stepState, &ownerMachine)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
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
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operation_steps SET lease_expires_at = $3, updated_at = $4
		WHERE workspace_id = $1 AND id = $2`, workspaceID, stepID, s.now().Add(s.opts.StepLeaseTTL), s.now()); err != nil {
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
		UPDATE infra_operations SET stage = $2, updated_at = $3 WHERE id = $1`, operationID, stage, s.now()); err != nil {
		return errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return errUnavailable("")
	}
	return nil
}

// StepResult is the final step result submitted by an executor machine.
// Values in Secrets are write-only: they are encrypted, removed from the result, and only *_configured flags remain.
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

// ReportStepResult submits a step result. Repeating a terminal result returns the existing one without advancing the operation again.
func (s *Service) ReportStepResult(ctx context.Context, workspaceID, machineID, stepID string, in StepResult) (Operation, error) {
	if in.State != "succeeded" && in.State != "failed" && in.State != "blocked" {
		return Operation{}, errInvalid("state", "must_be_succeeded_failed_or_blocked")
	}
	if len(in.Secrets) > 0 && s.vault == nil {
		return Operation{}, errSecretUnavailable()
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var operationID, stepName, stepState, opState, ownerMachine string
	var clusterID, nodeID *string
	err = tx.QueryRow(ctx, `
		SELECT st.operation_id, st.name, st.state, op.state, coalesce(st.machine_id::text, ''), op.cluster_id, op.node_id
		FROM infra_operation_steps st JOIN infra_operations op ON op.id = st.operation_id
		WHERE st.workspace_id = $1 AND st.id = $2 FOR UPDATE OF st`, workspaceID, stepID,
	).Scan(&operationID, &stepName, &stepState, &opState, &ownerMachine, &clusterID, &nodeID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Operation{}, errNotFound()
		}
		return Operation{}, errUnavailable("")
	}
	if ownerMachine != machineID {
		return Operation{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "step_not_owned_by_machine"})
	}
	if opState == string(v1.InfraOpCancelled) {
		// Ignore late step reports after an operator cancelled the operation.
		if err := tx.Commit(ctx); err != nil {
			return Operation{}, errUnavailable("")
		}
		return s.GetOperation(ctx, workspaceID, operationID)
	}
	if stepState == "succeeded" || stepState == "failed" || stepState == "blocked" || stepState == "skipped" {
		// Idempotent: repeated reports do not change a settled result; return the current operation snapshot.
		if err := tx.Commit(ctx); err != nil {
			return Operation{}, errUnavailable("")
		}
		return s.GetOperation(ctx, workspaceID, operationID)
	}
	if stepState != "running" {
		return Operation{}, errConflict("step_not_running", map[string]any{"state": stepState})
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
	result := map[string]any{}
	for key, value := range in.Result {
		result[key] = value
	}
	for key, value := range in.Secrets {
		if strings.TrimSpace(value) == "" {
			continue
		}
		secretID, err := s.storeSecretTx(ctx, tx, workspaceID, "infra."+stepName, key, value)
		if err != nil {
			return Operation{}, err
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
		return Operation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Operation{}, errUnavailable("")
	}
	// After a machine step completes, immediately advance control-plane steps in the same
	// operation whose predecessors succeeded (control-plane reachability check for self-built
	// clusters); return at once when no step is runnable.
	if err := s.runClusterControlPlaneSteps(ctx, workspaceID, operationID); err != nil {
		return Operation{}, err
	}
	return s.GetOperation(ctx, workspaceID, operationID)
}

// finishStepTx persists a step's terminal state and advances the operation state and external results as needed.
//
// Machine reports and control-plane synchronous steps share this path so state derivation stays in one place.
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
	// Failures and blocks must also update cluster/node state: keep the recoverable cause instead of staying in installing.
	if v1.IsTerminalInfraOperation(operationState) || operationState == v1.InfraOpBlocked ||
		operationState == v1.InfraOpFailed {
		if err := s.applyOperationOutcome(ctx, tx, workspaceID, operationID, operationState); err != nil {
			return err
		}
	}
	return nil
}

// beginControlPlaneStep claims the operation's next control-plane step (empty machine_id) and marks it running.
//
// Returns nil when no step is runnable; it never skips ahead of unsuccessful predecessors, preserving stage order.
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
		if errors.Is(err, pgx.ErrNoRows) {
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

// completeControlPlaneStep writes a control-plane step result and shares the same state advancement as machine reports.
func (s *Service) completeControlPlaneStep(ctx context.Context, workspaceID, operationID, stepID, stepName,
	state string, result map[string]any, failure *Failure) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	detail := ""
	if failure != nil {
		detail = failure.Message
	}
	if err := s.finishStepTx(ctx, tx, workspaceID, operationID, stepID, stepName, state, result, failure, detail); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return errUnavailable("")
	}
	return nil
}

// propagateSecrets writes secret references and connection info produced by upstream steps into dependent steps' params.
//
// Join token, API address, and CA are produced by init_cluster, while join_node was persisted at
// creation, so fill them here; only empty fields are set and manual values are not overwritten.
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

// RetryOperation retries from the first unsuccessful step: succeeded steps are kept and failed/blocked steps return to the queue.
func (s *Service) RetryOperation(ctx context.Context, workspaceID, operationID, actorID string, meta RequestMeta) (Operation, error) {
	if !isUUID(operationID) {
		return Operation{}, errInvalid("operation_id", "")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var state string
	var kind string
	var clusterID, nodeID *string
	var targetRaw []byte
	if err := tx.QueryRow(ctx, `
		SELECT state, kind, cluster_id, node_id, target FROM infra_operations
		WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, operationID).Scan(&state, &kind, &clusterID, &nodeID, &targetRaw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Operation{}, errNotFound()
		}
		return Operation{}, errUnavailable("")
	}
	if state != string(v1.InfraOpFailed) && state != string(v1.InfraOpBlocked) && state != string(v1.InfraOpUnknown) {
		return Operation{}, errConflict("operation_not_retryable", map[string]any{"state": state})
	}
	switch kind {
	case "cluster.precheck", "cluster.create", "cluster.destroy", "cluster.reconcile",
		"node.join", "node.drain", "node.remove", "ingress.apply":
	default:
		// Control-plane one-shot operations such as cluster.adopt and cluster.detach have no machine claim loop.
		return Operation{}, errConflict("operation_not_retryable", map[string]any{
			"kind": kind, "detail": "该类型操作不支持重试，请使用重新核验或重新发起操作",
		})
	}
	now := s.now()
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operation_steps SET state = 'queued', error = NULL, lease_expires_at = NULL,
		       attempt = attempt + 1, started_at = NULL, finished_at = NULL, updated_at = $2
		WHERE operation_id = $1 AND state IN ('failed', 'blocked', 'skipped')`, operationID, now); err != nil {
		return Operation{}, errUnavailable("")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operations SET state = 'queued', error = NULL, finished_at = NULL,
		       attempt = attempt + 1, updated_at = $2, version = version + 1
		WHERE id = $1`, operationID, now); err != nil {
		return Operation{}, errUnavailable("")
	}
	if kind == "cluster.create" || kind == "node.join" {
		if clusterID != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET state = 'installing', updated_at = $3, version = version + 1
				WHERE workspace_id = $1 AND id = $2 AND state = 'failed'`, workspaceID, *clusterID, now); err != nil {
				return Operation{}, errUnavailable("")
			}
		}
	}
	if kind == "cluster.destroy" && clusterID != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE clusters SET state = 'destroying', updated_at = $3, version = version + 1
			WHERE workspace_id = $1 AND id = $2 AND state = 'failed'`, workspaceID, *clusterID, now); err != nil {
			return Operation{}, errUnavailable("")
		}
	}
	if err := s.appendLogTx(ctx, tx, operationID, "info", "", "operation_retried", map[string]any{"actor_id": actorID}); err != nil {
		return Operation{}, errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.operation.retry", TargetKind: "infra_operation", TargetID: operationID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return Operation{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Operation{}, errUnavailable("")
	}
	switch kind {
	case "ingress.apply":
		return s.runGatewayOperation(ctx, workspaceID, operationID)
	case "cluster.create", "cluster.reconcile":
		if err := s.runClusterControlPlaneSteps(ctx, workspaceID, operationID); err != nil {
			return Operation{}, err
		}
	case "node.drain":
		if clusterID != nil && nodeID != nil {
			target := unmarshalMap(targetRaw)
			timeout, _ := toInt(target["timeout_seconds"])
			return s.executeDrainOperation(ctx, workspaceID, operationID, *clusterID, *nodeID, timeout)
		}
	case "node.remove":
		if clusterID != nil && nodeID != nil {
			return s.retryRemoveNodeOperation(ctx, workspaceID, operationID, *clusterID, *nodeID)
		}
	}
	return s.GetOperation(ctx, workspaceID, operationID)
}

// CancelOperation cancels a queued, running, blocked, failed, or unknown infrastructure operation
// and reconciles cluster/node state so no resource remains stuck in a transitional state.
func (s *Service) CancelOperation(ctx context.Context, workspaceID, operationID, actorID string, meta RequestMeta) (Operation, error) {
	if !isUUID(operationID) {
		return Operation{}, errInvalid("operation_id", "")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var state, kind string
	var clusterID, nodeID *string
	if err := tx.QueryRow(ctx, `
		SELECT state, kind, cluster_id, node_id FROM infra_operations
		WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, operationID).Scan(&state, &kind, &clusterID, &nodeID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Operation{}, errNotFound()
		}
		return Operation{}, errUnavailable("")
	}
	if state == string(v1.InfraOpSucceeded) || state == string(v1.InfraOpCancelled) {
		return Operation{}, errConflict("operation_not_cancellable", map[string]any{"state": state})
	}
	now := s.now()
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operation_steps
		SET state = 'skipped', lease_expires_at = NULL, finished_at = coalesce(finished_at, $2), updated_at = $2
		WHERE operation_id = $1 AND state IN ('queued', 'running', 'blocked')`, operationID, now); err != nil {
		return Operation{}, errUnavailable("")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operations
		SET state = 'cancelled', finished_at = $2, updated_at = $2, version = version + 1
		WHERE id = $1`, operationID, now); err != nil {
		return Operation{}, errUnavailable("")
	}
	switch kind {
	case "cluster.create", "cluster.destroy":
		if clusterID != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET state = 'failed', updated_at = $3, version = version + 1
				WHERE workspace_id = $1 AND id = $2 AND state IN ('installing', 'destroying')`,
				workspaceID, *clusterID, now); err != nil {
				return Operation{}, errUnavailable("")
			}
		}
	case "node.join":
		if nodeID != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE cluster_nodes SET state = 'not_ready', updated_at = $3, version = version + 1
				WHERE workspace_id = $1 AND id = $2 AND state = 'joining'`,
				workspaceID, *nodeID, now); err != nil {
				return Operation{}, errUnavailable("")
			}
		}
	case "node.drain":
		if nodeID != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE cluster_nodes SET state = 'drain_failed', updated_at = $3, version = version + 1
				WHERE workspace_id = $1 AND id = $2 AND state = 'draining'`,
				workspaceID, *nodeID, now); err != nil {
				return Operation{}, errUnavailable("")
			}
		}
	case "node.remove":
		if nodeID != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE cluster_nodes SET state = 'not_ready', updated_at = $3, version = version + 1
				WHERE workspace_id = $1 AND id = $2 AND state = 'removing'`,
				workspaceID, *nodeID, now); err != nil {
				return Operation{}, errUnavailable("")
			}
		}
	}
	if err := s.appendLogTx(ctx, tx, operationID, "warn", "", "operation_cancelled", map[string]any{"actor_id": actorID}); err != nil {
		return Operation{}, errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.operation.cancel", TargetKind: "infra_operation", TargetID: operationID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"kind": kind, "previous_state": state},
	}); err != nil {
		return Operation{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Operation{}, errUnavailable("")
	}
	return s.GetOperation(ctx, workspaceID, operationID)
}

// applyOperationOutcome syncs the terminal operation state to the cluster/node and records the failure cause.
func (s *Service) applyOperationOutcome(ctx context.Context, tx pgx.Tx, workspaceID, operationID string, state v1.InfraOperationState) error {
	var kind string
	var clusterID, nodeID *string
	if err := tx.QueryRow(ctx, `
		SELECT kind, cluster_id, node_id FROM infra_operations WHERE id = $1`, operationID,
	).Scan(&kind, &clusterID, &nodeID); err != nil {
		return errUnavailable("")
	}
	now := s.now()
	failure := s.operationFailure(ctx, tx, operationID)
	if failure != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operations SET error = $2 WHERE id = $1`, operationID, marshaled(failure)); err != nil {
			return errUnavailable("")
		}
	}
	succeeded := state == v1.InfraOpSucceeded
	switch kind {
	case "cluster.create":
		if clusterID == nil {
			return nil
		}
		target := v1.ClusterReady
		if !succeeded {
			// Connectivity and control-plane credential issues are not a cluster outage: record unreachable, keep the cause, and allow retry.
			target = v1.ClusterFailed
			if failure != nil && failure.Category == "connect_failed" {
				target = v1.ClusterUnreachable
			}
		} else if ready, total := s.nodeReadiness(ctx, tx, *clusterID); total == 0 || ready < total {
			target = v1.ClusterDegraded
		}
		if err := setClusterState(ctx, tx, workspaceID, *clusterID, target, now); err != nil {
			var apiErr v1.APIError
			if errors.As(err, &apiErr) && apiErr.Code == v1.ErrConflict {
				return nil
			}
			return err
		}
		if !succeeded {
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET last_error = $2, updated_at = $3, version = version + 1
				WHERE workspace_id = $1 AND id = $4`, workspaceID, marshaled(failure), now, *clusterID); err != nil {
				return errUnavailable("")
			}
		}
		return s.syncNodeStates(ctx, tx, workspaceID, *clusterID, succeeded, now)
	case "cluster.reconcile":
		if clusterID == nil {
			return nil
		}
		if !succeeded {
			// Permission write failed: leave cluster state unchanged and keep the cause in the operation and logs,
			// so a possibly usable cluster is not misrecorded as failed.
			return nil
		}
		target := v1.ClusterReady
		if ready, total := s.nodeReadiness(ctx, tx, *clusterID); total == 0 || ready < total {
			target = v1.ClusterDegraded
		}
		if err := setClusterState(ctx, tx, workspaceID, *clusterID, target, now); err != nil {
			var apiErr v1.APIError
			if errors.As(err, &apiErr) && apiErr.Code == v1.ErrConflict {
				return nil
			}
			return err
		}
		return nil
	case "cluster.destroy":
		if clusterID == nil {
			return nil
		}
		target := v1.ClusterDestroyed
		if !succeeded {
			target = v1.ClusterFailed
		}
		if err := setClusterState(ctx, tx, workspaceID, *clusterID, target, now); err != nil {
			var apiErr v1.APIError
			if errors.As(err, &apiErr) && apiErr.Code == v1.ErrConflict {
				return nil
			}
			return err
		}
		if succeeded {
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET destroyed_at = $2, updated_at = $2, version = version + 1
				WHERE workspace_id = $1 AND id = $3 AND destroyed_at IS NULL`, workspaceID, now, *clusterID); err != nil {
				return errUnavailable("")
			}
			if err := s.markDestroyedNodes(ctx, tx, workspaceID, *clusterID, now); err != nil {
				return err
			}
		}
		return nil
	case "node.join", "node.drain", "node.remove":
		if nodeID == nil {
			return nil
		}
		if kind == "node.remove" && succeeded {
			// The legal removal transition is ready/not_ready/joining → removing → removed.
			// Jumping straight to removed is rejected by the state machine, leaving the row in not_ready and node_count unchanged.
			_ = setNodeState(ctx, tx, workspaceID, *nodeID, v1.NodeRemoving, now)
		}
		target := ""
		switch {
		case kind == "node.join" && succeeded:
			target = string(v1.NodeReady)
		case kind == "node.join" && !succeeded:
			target = string(v1.NodeNotReady)
		case kind == "node.drain" && succeeded:
			target = string(v1.NodeDrained)
		case kind == "node.drain" && !succeeded:
			target = string(v1.NodeDrainFailed)
		case kind == "node.remove" && succeeded:
			target = string(v1.NodeRemoved)
		}
		if target == "" {
			return nil
		}
		if err := setNodeState(ctx, tx, workspaceID, *nodeID, v1.NodeState(target), now); err != nil {
			var apiErr v1.APIError
			if errors.As(err, &apiErr) && apiErr.Code == v1.ErrConflict {
				return nil
			}
			return err
		}
		if failure != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE cluster_nodes SET observation = $2, updated_at = $3, version = version + 1
				WHERE workspace_id = $1 AND id = $4`, workspaceID, marshaled(map[string]any{"failure": failure}), now, *nodeID); err != nil {
				return errUnavailable("")
			}
		}
		if kind == "node.remove" && succeeded {
			// Release machine_id when a node is removed so the same machine can rejoin a cluster later.
			if _, err := tx.Exec(ctx, `
				UPDATE cluster_nodes SET removed_at = coalesce(removed_at, $2), ready = false, machine_id = NULL,
				       updated_at = $2, version = version + 1
				WHERE workspace_id = $1 AND id = $3`, workspaceID, now, *nodeID); err != nil {
				return errUnavailable("")
			}
		}
		if kind == "node.drain" && succeeded {
			if _, err := tx.Exec(ctx, `
				UPDATE cluster_nodes SET drained_at = $2, updated_at = $2, version = version + 1
				WHERE workspace_id = $1 AND id = $3 AND drained_at IS NULL`, workspaceID, now, *nodeID); err != nil {
				return errUnavailable("")
			}
		}
		return nil
	}
	return nil
}

func (s *Service) nodeReadiness(ctx context.Context, db querier, clusterID string) (ready int, total int) {
	_ = db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE ready), count(*)
		FROM cluster_nodes WHERE cluster_id = $1 AND state <> 'removed'`, clusterID).Scan(&ready, &total)
	return ready, total
}

// syncNodeStates marks nodes ready/not_ready from cluster observation; draining or removed nodes are not overwritten.
func (s *Service) syncNodeStates(ctx context.Context, tx pgx.Tx, workspaceID, clusterID string, succeeded bool, now time.Time) error {
	if succeeded {
		if _, err := tx.Exec(ctx, `
			UPDATE cluster_nodes SET state = CASE WHEN ready THEN 'ready' ELSE 'not_ready' END,
			       updated_at = $3, version = version + 1
			WHERE workspace_id = $1 AND cluster_id = $2 AND state IN ('joining', 'ready', 'not_ready')`,
			workspaceID, clusterID, now); err != nil {
			return errUnavailable("")
		}
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE cluster_nodes SET state = 'not_ready', updated_at = $3, version = version + 1
		WHERE workspace_id = $1 AND cluster_id = $2 AND state = 'joining'`,
		workspaceID, clusterID, now); err != nil {
		return errUnavailable("")
	}
	return nil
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

// redactSecretRefs strips internal secret references from outward-facing params/results, keeping only *_configured flags.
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
