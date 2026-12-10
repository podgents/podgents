package infra

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// ReconcileCluster re-applies the control-plane identity manifest to an existing
// platform-created cluster and re-verifies it. Permissions do not upgrade with
// Daemon releases, so this is the in-product repair path: re-apply the same
// minimal manifest (idempotent, limited to the platform's own ServiceAccount /
// ClusterRole / ClusterRoleBinding), then verify capabilities and nodes with
// real credentials and write the cluster record back. It does not touch user
// identities, skip TLS, or grant anything beyond the manifest; on failure the
// cluster state is unchanged and the operation keeps a retryable reason.
func (s *Service) ReconcileCluster(ctx context.Context, workspaceID, clusterID, actorID string,
	meta RequestMeta) (Operation, error) {
	if !isUUID(clusterID) {
		return Operation{}, errInvalid("cluster_id", "")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Operation{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var origin, state string
	if err := tx.QueryRow(ctx, `
		SELECT origin, state FROM clusters
		WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL
		FOR UPDATE`, workspaceID, clusterID).Scan(&origin, &state); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Operation{}, errNotFound()
		}
		return Operation{}, errUnavailable("")
	}
	// Only platform-created clusters: managed clusters keep their control-plane
	// identity under user control, so the platform never writes permissions there.
	if origin != "created" {
		return Operation{}, errConflict("cluster_origin_not_reconcilable", map[string]any{"origin": origin})
	}
	var inFlight int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM infra_operations
		WHERE workspace_id = $1 AND cluster_id = $2
		  AND state IN ('queued', 'running', 'blocked', 'unknown')`, workspaceID, clusterID).Scan(&inFlight); err != nil {
		return Operation{}, errUnavailable("")
	}
	if inFlight > 0 {
		return Operation{}, errConflict("cluster_operation_in_progress", map[string]any{
			"detail": "该集群仍有排队/在途基础设施操作，先完成或取消再重新应用权限",
		})
	}
	var machineID string
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(machine_id::text, '') FROM cluster_nodes
		WHERE workspace_id = $1 AND cluster_id = $2 AND role = 'control_plane'
		  AND machine_id IS NOT NULL AND state <> 'removed'
		ORDER BY created_at LIMIT 1`, workspaceID, clusterID).Scan(&machineID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Operation{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "control_plane_machine_missing",
				"detail": "集群没有关联的控制面机器，无法在机器上重新应用控制端权限",
			})
		}
		return Operation{}, errUnavailable("")
	}
	operationID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
		Kind:      "cluster.reconcile",
		State:     v1.InfraOpQueued,
		ClusterID: clusterID,
		Target: map[string]any{
			"cluster_id": clusterID, "machine_id": machineID,
			"detail": "重新应用平台控制端最小权限并核验集群能力与节点；只写平台自己的身份，不修改用户身份",
		},
		Steps: []stepSpec{
			{Name: "apply_control_plane_rbac", MachineID: machineID, Params: map[string]any{"cluster_id": clusterID, "rotate_token": true}},
			{Name: "verify_cluster", MachineID: machineID, Params: map[string]any{"cluster_id": clusterID}},
			{Name: "verify_reachability", Params: map[string]any{"cluster_id": clusterID}},
		},
	}, meta)
	if err != nil {
		return Operation{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.cluster.reconcile", TargetKind: "cluster", TargetID: clusterID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"machine_id": machineID, "state": state},
	}); err != nil {
		return Operation{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Operation{}, errUnavailable("")
	}
	return s.GetOperation(ctx, workspaceID, operationID)
}
