package infra

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/team"
)

// Reaper handles cleanup when a workspace with cluster and environment bindings is deleted.
//
// Deletion only releases platform bindings: it does not destroy real clusters, uninstall nodes,
// or delete namespaces and workloads on those clusters.
type Reaper struct{}

// Name implements team.Reaper.
func (Reaper) Name() string { return "clusters" }

// Inventory lists active clusters and in-flight infrastructure operations.
func (Reaper) Inventory(ctx context.Context, db *pgxpool.Pool, workspaceID string) (team.Inventory, error) {
	var inventory team.Inventory
	rows, err := db.Query(ctx, `
		SELECT id, name, origin FROM clusters
		WHERE workspace_id = $1 AND detached_at IS NULL AND destroyed_at IS NULL
		ORDER BY created_at`, workspaceID)
	if err != nil {
		return team.Inventory{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, origin string
		if err := rows.Scan(&id, &name, &origin); err != nil {
			return team.Inventory{}, err
		}
		_ = origin
		inventory.External = append(inventory.External, team.ExternalResource{
			Kind: "cluster", ID: id, Name: name, Action: "detach",
		})
	}
	if err := rows.Err(); err != nil {
		return team.Inventory{}, err
	}
	var inFlight int
	if err := db.QueryRow(ctx, `
		SELECT count(*) FROM infra_operations
		WHERE workspace_id = $1 AND state IN ('queued', 'running', 'unknown')`, workspaceID).Scan(&inFlight); err != nil {
		return team.Inventory{}, err
	}
	if inFlight > 0 {
		inventory.Blockers = append(inventory.Blockers, team.Blocker{
			Reason: "infra_operations_in_flight", Resource: "clusters", Count: inFlight,
			Detail: "集群/节点操作仍在排队或在途，必须先完成或取消，避免删除后留下不可收口的副作用",
		})
	}
	return inventory, nil
}

// Detach unbinds clusters and revokes credentials within a transaction; it does not touch real clusters.
func (Reaper) Detach(ctx context.Context, tx pgx.Tx, workspaceID string) (team.ReapResult, error) {
	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operations
		SET state = 'cancelled', finished_at = now(), updated_at = now(), version = version + 1
		WHERE workspace_id = $1 AND state IN ('queued', 'running')`, workspaceID); err != nil {
		return team.ReapResult{}, fmt.Errorf("cancel infra operations: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operation_steps SET state = 'skipped', finished_at = now(), updated_at = now()
		WHERE workspace_id = $1 AND state = 'queued'`, workspaceID); err != nil {
		return team.ReapResult{}, fmt.Errorf("skip queued steps: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE secrets SET cleared_at = now()
		WHERE workspace_id = $1 AND purpose LIKE 'infra.%' AND cleared_at IS NULL`, workspaceID); err != nil {
		return team.ReapResult{}, fmt.Errorf("clear infra secrets: %w", err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE clusters SET state = 'detached', detached_at = coalesce(detached_at, $2),
		       updated_at = $2, version = version + 1
		WHERE workspace_id = $1 AND detached_at IS NULL AND destroyed_at IS NULL`, workspaceID, now)
	if err != nil {
		return team.ReapResult{}, fmt.Errorf("detach clusters: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE environment_clusters SET state = 'detached', updated_at = $2
		WHERE workspace_id = $1 AND state = 'active'`, workspaceID, now); err != nil {
		return team.ReapResult{}, fmt.Errorf("detach environment clusters: %w", err)
	}
	return team.ReapResult{
		Resource: "clusters",
		State:    "detached",
		Affected: int(tag.RowsAffected()),
		Detail:   "已解除平台集群与环境绑定并撤销凭据；真实集群、节点与工作负载未被销毁",
	}, nil
}
