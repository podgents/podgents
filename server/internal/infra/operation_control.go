package infra

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// RetryOperation retries from the first unsuccessful step, preserving already-succeeded steps.
func (s *Service) RetryOperation(ctx context.Context, workspaceID, operationID, actorID string, meta RequestMeta) (Operation, error) {
	if !isUUID(operationID) {
		return Operation{}, errInvalid("operation_id", "")
	}
	type retryInfo struct {
		kind      string
		clusterID *string
		nodeID    *string
		targetRaw []byte
	}
	info, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (retryInfo, error) {
		var state string
		var res retryInfo
		if err := tx.QueryRow(ctx, `
			SELECT state, kind, cluster_id, node_id, target FROM infra_operations
			WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, operationID).
			Scan(&state, &res.kind, &res.clusterID, &res.nodeID, &res.targetRaw); err != nil {
			if sqlkit.IsNotFound(err) {
				return retryInfo{}, errNotFound()
			}
			return retryInfo{}, errUnavailable("")
		}
		if state != string(v1.InfraOpFailed) && state != string(v1.InfraOpBlocked) && state != string(v1.InfraOpUnknown) {
			return retryInfo{}, errConflict("operation_not_retryable", map[string]any{"state": state})
		}
		switch res.kind {
		case "cluster.precheck", "cluster.create", "cluster.destroy", "cluster.reconcile",
			"node.join", "node.drain", "node.remove", "ingress.apply":
		default:
			return retryInfo{}, errConflict("operation_not_retryable", map[string]any{
				"kind": res.kind, "detail": "该类型操作不支持重试，请使用重新核验或重新发起操作",
			})
		}
		now := s.now()
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operation_steps SET state = 'queued', error = NULL, lease_expires_at = NULL,
			       attempt = attempt + 1, started_at = NULL, finished_at = NULL, updated_at = $2
			WHERE operation_id = $1 AND state IN ('failed', 'blocked', 'skipped')`, operationID, now); err != nil {
			return retryInfo{}, errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operations SET state = 'queued', error = NULL, finished_at = NULL,
			       attempt = attempt + 1, updated_at = $2, version = version + 1
			WHERE id = $1`, operationID, now); err != nil {
			return retryInfo{}, errUnavailable("")
		}
		if (res.kind == "cluster.create" || res.kind == "node.join") && res.clusterID != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET state = 'installing', updated_at = $3, version = version + 1
				WHERE workspace_id = $1 AND id = $2 AND state = 'failed'`, workspaceID, *res.clusterID, now); err != nil {
				return retryInfo{}, errUnavailable("")
			}
		}
		if res.kind == "cluster.destroy" && res.clusterID != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET state = 'destroying', updated_at = $3, version = version + 1
				WHERE workspace_id = $1 AND id = $2 AND state = 'failed'`, workspaceID, *res.clusterID, now); err != nil {
				return retryInfo{}, errUnavailable("")
			}
		}
		if err := s.appendLogTx(ctx, tx, operationID, "info", "", "operation_retried", map[string]any{"actor_id": actorID}); err != nil {
			return retryInfo{}, errUnavailable("")
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.operation.retry", TargetKind: "infra_operation", TargetID: operationID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return retryInfo{}, errUnavailable("")
		}
		return res, nil
	})
	if err != nil {
		return Operation{}, mapTxError(err)
	}
	switch info.kind {
	case "ingress.apply":
		return s.runGatewayOperation(ctx, workspaceID, operationID)
	case "cluster.create", "cluster.reconcile":
		if err := s.runClusterControlPlaneSteps(ctx, workspaceID, operationID); err != nil {
			return Operation{}, err
		}
	case "node.drain":
		if info.clusterID != nil && info.nodeID != nil {
			target := unmarshalMap(info.targetRaw)
			timeout, _ := toInt(target["timeout_seconds"])
			return s.executeDrainOperation(ctx, workspaceID, operationID, *info.clusterID, *info.nodeID, timeout)
		}
	case "node.remove":
		if info.clusterID != nil && info.nodeID != nil {
			return s.retryRemoveNodeOperation(ctx, workspaceID, operationID, *info.clusterID, *info.nodeID)
		}
	}
	return s.GetOperation(ctx, workspaceID, operationID)
}

// CancelOperation cancels a non-terminal operation and reconciles transitional cluster/node state.
func (s *Service) CancelOperation(ctx context.Context, workspaceID, operationID, actorID string, meta RequestMeta) (Operation, error) {
	if !isUUID(operationID) {
		return Operation{}, errInvalid("operation_id", "")
	}
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var state, kind string
		var clusterID, nodeID *string
		if err := tx.QueryRow(ctx, `
			SELECT state, kind, cluster_id, node_id FROM infra_operations
			WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, operationID).Scan(&state, &kind, &clusterID, &nodeID); err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound()
			}
			return errUnavailable("")
		}
		if state == string(v1.InfraOpSucceeded) || state == string(v1.InfraOpCancelled) {
			return errConflict("operation_not_cancellable", map[string]any{"state": state})
		}
		now := s.now()
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operation_steps
			SET state = 'skipped', lease_expires_at = NULL, finished_at = coalesce(finished_at, $2), updated_at = $2
			WHERE operation_id = $1 AND state IN ('queued', 'running', 'blocked')`, operationID, now); err != nil {
			return errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operations
			SET state = 'cancelled', finished_at = $2, updated_at = $2, version = version + 1
			WHERE id = $1`, operationID, now); err != nil {
			return errUnavailable("")
		}
		switch kind {
		case "cluster.create", "cluster.destroy":
			if clusterID != nil {
				if _, err := tx.Exec(ctx, `
					UPDATE clusters SET state = 'failed', updated_at = $3, version = version + 1
					WHERE workspace_id = $1 AND id = $2 AND state IN ('installing', 'destroying')`,
					workspaceID, *clusterID, now); err != nil {
					return errUnavailable("")
				}
			}
		case "node.join":
			if nodeID != nil {
				if _, err := tx.Exec(ctx, `
					UPDATE cluster_nodes SET state = 'not_ready', updated_at = $3, version = version + 1
					WHERE workspace_id = $1 AND id = $2 AND state = 'joining'`,
					workspaceID, *nodeID, now); err != nil {
					return errUnavailable("")
				}
			}
		case "node.drain":
			if nodeID != nil {
				if _, err := tx.Exec(ctx, `
					UPDATE cluster_nodes SET state = 'drain_failed', updated_at = $3, version = version + 1
					WHERE workspace_id = $1 AND id = $2 AND state = 'draining'`,
					workspaceID, *nodeID, now); err != nil {
					return errUnavailable("")
				}
			}
		case "node.remove":
			if nodeID != nil {
				if _, err := tx.Exec(ctx, `
					UPDATE cluster_nodes SET state = 'not_ready', updated_at = $3, version = version + 1
					WHERE workspace_id = $1 AND id = $2 AND state = 'removing'`,
					workspaceID, *nodeID, now); err != nil {
					return errUnavailable("")
				}
			}
		}
		if err := s.appendLogTx(ctx, tx, operationID, "warn", "", "operation_cancelled", map[string]any{"actor_id": actorID}); err != nil {
			return errUnavailable("")
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.operation.cancel", TargetKind: "infra_operation", TargetID: operationID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"kind": kind, "previous_state": state},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return Operation{}, mapTxError(err)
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
			target = v1.ClusterFailed
			if failure != nil && failure.Category == "connect_failed" {
				target = v1.ClusterUnreachable
			}
		} else if ready, total := s.nodeReadiness(ctx, tx, *clusterID); total == 0 || ready < total {
			target = v1.ClusterDegraded
		}
		if err := ignoreConflict(setClusterState(ctx, tx, workspaceID, *clusterID, target, now)); err != nil {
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
		if clusterID == nil || !succeeded {
			return nil
		}
		target := v1.ClusterReady
		if ready, total := s.nodeReadiness(ctx, tx, *clusterID); total == 0 || ready < total {
			target = v1.ClusterDegraded
		}
		return ignoreConflict(setClusterState(ctx, tx, workspaceID, *clusterID, target, now))
	case "cluster.destroy":
		if clusterID == nil {
			return nil
		}
		target := v1.ClusterDestroyed
		if !succeeded {
			target = v1.ClusterFailed
		}
		if err := ignoreConflict(setClusterState(ctx, tx, workspaceID, *clusterID, target, now)); err != nil {
			return err
		}
		if succeeded {
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET destroyed_at = $2, updated_at = $2, version = version + 1
				WHERE workspace_id = $1 AND id = $3 AND destroyed_at IS NULL`, workspaceID, now, *clusterID); err != nil {
				return errUnavailable("")
			}
			return s.markDestroyedNodes(ctx, tx, workspaceID, *clusterID, now)
		}
		return nil
	case "node.join", "node.drain", "node.remove":
		if nodeID == nil {
			return nil
		}
		if kind == "node.remove" && succeeded {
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
		if err := ignoreConflict(setNodeState(ctx, tx, workspaceID, *nodeID, v1.NodeState(target), now)); err != nil {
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
	}
	return nil
}

func ignoreConflict(err error) error {
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) && apiErr.Code == v1.ErrConflict {
		return nil
	}
	return err
}

func (s *Service) nodeReadiness(ctx context.Context, db querier, clusterID string) (ready int, total int) {
	_ = db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE ready), count(*)
		FROM cluster_nodes WHERE cluster_id = $1 AND state <> 'removed'`, clusterID).Scan(&ready, &total)
	return ready, total
}

// syncNodeStates updates node readiness after cluster creation without overwriting draining or removed nodes.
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
